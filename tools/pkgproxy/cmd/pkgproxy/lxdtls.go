// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

// lxdTLSAddrFlagName is "-lxd-tls-addr"'s flag name, shared by the
// daemon (cmd_pkgproxy.go) and `pkgproxyctl setup lxd-remote`
// (cmd_setup_lxd_remote.go), which both register a flag of this name —
// the setup subcommand needs it to derive the same https:// port the
// running daemon actually bound, without querying the daemon itself.
const lxdTLSAddrFlagName = "lxd-tls-addr"

// lxdTLSSocketPathFlagName is "-lxd-tls-socket-path"'s flag name — the
// daemon-only counterpart to -socket-path (flagNameSocketPath,
// cmd_pkgproxy.go) for the LXD HTTPS listener. Unlike -lxd-tls-addr,
// `pkgproxyctl setup lxd-remote` never registers a flag of this name: it
// only ever constructs URLs, never binds anything, and -lxd-tls-addr
// alone already supplies the port it needs (see newLxdTLSServer's doc
// comment).
const lxdTLSSocketPathFlagName = "lxd-tls-socket-path"

// lxdTLSContentSocketPathFlagName is "-lxd-tls-content-socket-path"'s flag
// name — shared between its FlagSet registration and RunFlag's
// warnIgnoredLxdTLSSocketFlag call (cmd_pkgproxy.go) so the two don't
// drift out of sync.
const lxdTLSContentSocketPathFlagName = "lxd-tls-content-socket-path"

// defaultLxdTLSAddr is -lxd-tls-addr's default: a second listener,
// separate from -addr's plain-HTTP port, dedicated to serving the LXD
// side over HTTPS — required because lxc's own client refuses a plain
// http:// simplestreams remote (see ensureLxdTLSCert's doc comment and
// docs/design/lxd.md §17.10). "off" disables this listener entirely.
const defaultLxdTLSAddr = ":3143"

// lxdTLSCertFile and lxdTLSKeyFile name the self-signed certificate
// pkgproxy generates once (and persists) to serve the LXD simplestreams
// side over HTTPS. This exists because lxc's own client hard-requires an
// https:// URL for `--protocol=simplestreams` remotes — verified live
// against a real `lxc remote add`, which refuses a plain http:// URL
// client-side with "Only https URLs are supported for simplestreams",
// before any network call and with no override flag — unlike every other
// pkgproxy side, which is plain HTTP throughout.
//
// **Important, verified live against a real lxc/LXD daemon**: `lxc
// remote add --protocol=simplestreams --accept-certificate` does *not*
// pin this certificate's fingerprint — reading lxc's own source
// (github.com/canonical/lxd, lxc/remote.go's "Fast track simplestreams"
// branch) confirms --accept-certificate is silently ignored for
// simplestreams remotes; only the "lxd" protocol's peer-to-peer add flow
// actually uses it. A bare `lxc image list` against a self-signed
// simplestreams remote fails client-side with "x509: certificate signed
// by unknown authority" — confirmed live. What *does* work, also
// confirmed live end-to-end (`lxc image list` and a real `lxc launch`,
// both succeeding through a caching pkgproxy instance): dropping this
// exact certificate's PEM bytes at
// `<lxc config dir>/servercerts/<remote-name>.crt` (one copy per remote
// name; `~/.config/lxc` normally, `~/snap/lxd/common/config` for the
// snap-packaged client, per lxc/config/config.go's ServerCertPath and
// lxc/main.go's config-dir resolution). lxc's own client reads that file
// directly (lxc/config/remote.go's getConnectionArgs) for its own
// simplestreams fetches, and — critically — also forwards it as
// api.InstanceSource.Certificate on a `launch`/`image copy`, so the LXD
// daemon's own download step trusts it too, with no system-wide CA
// changes or daemon restart needed at all. See docs/design/lxd.md §17.10 and
// cmd_setup_lxd_remote.go's printed instructions, which drive exactly
// this recipe. pkgproxy serves this certificate's raw PEM bytes at
// lxdCertDownloadPath on the plain-HTTP listener so a piped setup script
// can `curl` it straight into place.
const (
	lxdTLSCertFile = "cert.pem"
	lxdTLSKeyFile  = "key.pem"
)

// lxdTLSCertValidity is how long the generated self-signed certificate is
// valid for — long enough that routine restarts never need
// regeneration. Regeneration matters because a certificate that changed
// on every restart would silently invalidate every client's already-
// pinned servercerts/<name>.crt copy (see this file's package doc
// comment) until the operator noticed and re-fetched it.
const lxdTLSCertValidity = 10 * 365 * 24 * time.Hour

// lxdCertDownloadPath is the fixed, unauthenticated path pkgproxy serves
// its LXD TLS certificate's raw PEM bytes at, on the plain-HTTP listener
// only (fetching it via HTTPS first would be circular — the whole point
// is to establish trust in that certificate). Deliberately outside
// LxdBasePath ("/lxd/..."), which internal/lxdproxy.Handler owns
// entirely and would otherwise treat "ca.pem"-shaped requests as an
// unknown remote name. Not a secret: a TLS certificate's public half is
// public information by definition.
const lxdCertDownloadPath = "/pkgproxy-lxd-cert.pem"

// ensureLxdTLSCert loads a previously generated self-signed certificate
// from dir (named lxdTLSCertFile/lxdTLSKeyFile), generating and
// persisting a new one on first use — see lxdTLSCertValidity for why
// this must persist rather than regenerate per process start. Returns
// both the parsed tls.Certificate (for the HTTPS listener's TLSConfig)
// and the raw certificate PEM bytes (for lxdCertDownloadPath).
func ensureLxdTLSCert(dir string) (cert tls.Certificate, certPEM []byte, err error) {
	certPath := filepath.Join(dir, lxdTLSCertFile)
	keyPath := filepath.Join(dir, lxdTLSKeyFile)

	if existingPEM, err := os.ReadFile(certPath); err == nil {
		if cert, err := tls.LoadX509KeyPair(certPath, keyPath); err == nil {
			return cert, existingPEM, nil
		}
	}

	cert, certPEM, keyPEM, err := generateSelfSignedCert()
	if err != nil {
		return tls.Certificate{}, nil, err
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return tls.Certificate{}, nil, err
	}

	if err := os.WriteFile(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, nil, err
	}

	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, nil, err
	}

	return cert, certPEM, nil
}

// generateSelfSignedCert creates a fresh ECDSA P-256 self-signed
// certificate covering every locally reachable address (loopback,
// hostname, and any detected non-loopback IP addresses), so it's usable
// regardless of which address a client actually connects through — a
// broad SAN list costs nothing and keeps this cert valid for any client
// that does check hostname/SAN (lxc's servercerts-based trust, see this
// file's package doc comment, doesn't).
func generateSelfSignedCert() (cert tls.Certificate, certPEM, keyPEM []byte, err error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: appName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(lxdTLSCertValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  lxdTLSCertIPs(),
		DNSNames:     lxdTLSCertDNSNames(),
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})

	keyBytes, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	cert, err = tls.X509KeyPair(certPEM, keyPEM)

	return cert, certPEM, keyPEM, err
}

// lxdTLSCertIPs returns the IP SANs generateSelfSignedCert embeds:
// loopback (v4 and v6) plus every non-loopback address this host's
// network interfaces currently report.
func lxdTLSCertIPs() []net.IP {
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}

	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ips
	}

	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP.IsLoopback() {
			continue
		}

		ips = append(ips, ipNet.IP)
	}

	return ips
}

// lxdTLSCertDNSNames returns the DNS-name SANs generateSelfSignedCert
// embeds: "localhost" plus this machine's own hostname, if resolvable.
func lxdTLSCertDNSNames() []string {
	names := []string{localhostName}

	if hostname, err := os.Hostname(); err == nil {
		names = append(names, hostname)
	}

	return names
}

// withLxdCertDownload wraps next with one extra route, served ahead of
// everything else: a plain, unauthenticated GET/HEAD of
// lxdCertDownloadPath returns certPEM verbatim, for a setup script to
// `curl` into place at servercerts/<name>.crt (see this file's package
// doc comment). Every other request falls through to next unchanged —
// including, deliberately, an apt forward-proxy request whose absolute-
// URI path happens to equal lxdCertDownloadPath (e.g. GET
// http://some-mirror.example/pkgproxy-lxd-cert.pem): that must still
// reach the real mirror through gw's own apt dispatch, not be shadowed
// here before gateway.Handler.ServeHTTP ever inspects r.URL.Host. This
// mirrors gateway.Handler's own forward-proxy-shape check exactly
// (method == CONNECT, or r.URL.Host != "" for an absolute-URI request
// line) rather than duplicating an approximation of it.
func withLxdCertDownload(next http.Handler, certPEM []byte) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isForwardProxyShaped := r.Method == http.MethodConnect || r.URL.Host != ""

		if isForwardProxyShaped || r.URL.Path != lxdCertDownloadPath || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}

		reqlog.SetHandler(r, lxdCertHandlerName)
		w.Header().Set(httpheader.ContentType, pemContentType)
		w.Header().Set(httpheader.ContentLength, strconv.Itoa(len(certPEM)))

		if r.Method == http.MethodGet {
			_, _ = w.Write(certPEM)
		}
	})
}

// lxdCertHandlerName names withLxdCertDownload's own route in the access
// log (see reqlog.SetHandler).
const lxdCertHandlerName = "lxd-cert"

// pemContentType is the media type served for lxdCertDownloadPath.
const pemContentType = "application/x-pem-file"
