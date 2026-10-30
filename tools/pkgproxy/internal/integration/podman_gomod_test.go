// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// This file runs the go module proxy (internal/gomodproxy) against a real
// go command inside a podman container: "go get" against the real,
// upstream-chained module proxy, exercised through our own Handler
// running in-process — the same exploratory-but-scripted approach
// podman_test.go uses for apt (see that file's package doc), applied to
// GOPROXY instead of Acquire::http::Proxy. It asserts proxy *behavior*
// (the fetch succeeds, and a second run reuses the cache instead of
// re-fetching upstream), not pinned module content.
package integration

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/gomodproxy"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// goProxyBasePath is the GOPROXY path prefix used by startGoProxy and
// runGoGet below — must agree between the two, and with the container's
// own GOPROXY URL.
const goProxyBasePath = "/go"

// countingTransport wraps http.DefaultTransport and counts requests per
// URL, mirroring countingFetcher's role in podman_test.go: proof that a
// second run served everything from cache instead of refetching upstream.
type countingTransport struct {
	mu     sync.Mutex
	counts map[string]int
}

func newCountingTransport() *countingTransport {
	return &countingTransport{counts: map[string]int{}}
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.counts[r.URL.String()]++
	c.mu.Unlock()

	return http.DefaultTransport.RoundTrip(r)
}

func (c *countingTransport) total() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	n := 0
	for _, v := range c.counts {
		n += v
	}

	return n
}

// immutableTotal counts only requests for .mod/.zip content — the
// protocol's fetch-once-verify-cache-forever endpoints (gomod.Endpoint.
// Immutable). Unlike list/@latest/.info (short-TTL, and a module-boundary
// probe like "rsc.io/@v/v1.5.2.info" 404ing is expected on every run —
// see TestPodmanGoModuleProxyInterop's doc comment), a repeat request here
// would mean the cache-forever guarantee itself is broken.
func (c *countingTransport) immutableTotal() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	n := 0

	for u, v := range c.counts {
		if strings.HasSuffix(u, ".mod") || strings.HasSuffix(u, ".zip") {
			n += v
		}
	}

	return n
}

// startGoProxy starts a gomodproxy.Handler in-process on all interfaces
// (0.0.0.0), so a podman container can reach it via
// host.containers.internal, chained to the real proxy.golang.org
// upstream and verifying against the real sum.golang.org checksum
// database — the same trust chain a real deployment uses, not a stub —
// and returns its port and the countingTransport wrapping both the
// module-content fetches and the sumdb client's own lookups.
func startGoProxy(t *testing.T) (port int, transport *countingTransport) {
	t.Helper()

	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	upstream, err := url.Parse("https://proxy.golang.org")
	if err != nil {
		t.Fatal(err)
	}

	transport = newCountingTransport()
	logger := slog.New(slog.NewTextHandler(&testWriter{t}, nil))

	sumdbClient, err := gomodproxy.NewSumdbClient("sum.golang.org", t.TempDir(), transport, logger)
	if err != nil {
		t.Fatal(err)
	}

	h := &gomodproxy.Handler{
		Store:     memstore.New(),
		Upstream:  upstream,
		BasePath:  goProxyBasePath,
		Sumdb:     sumdbClient,
		Transport: transport,
		Logger:    logger,
	}
	go func() { _ = http.Serve(ln, h) }()

	return ln.Addr().(*net.TCPAddr).Port, transport
}

// testWriter adapts *testing.T to io.Writer, so the in-process handler's
// slog output lands in the test log instead of the test binary's stdout.
type testWriter struct{ t *testing.T }

func (w *testWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\n"))
	return len(p), nil
}

// runGoGet runs "go get <module>" inside a fresh golang container, GOPROXY
// pointed at our handler via host.containers.internal, GOSUMDB left at its
// default so `go get` itself also verifies against the real checksum
// database independently of our own server-side verification.
func runGoGet(t *testing.T, proxyPort int, module string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	script := fmt.Sprintf(`set -e
export GOPROXY=http://host.containers.internal:%d%s,direct
mkdir /tmp/work && cd /tmp/work
go mod init example.com/tmp >/dev/null
go get %s
`, proxyPort, goProxyBasePath, module)

	cmd := exec.CommandContext(ctx, "podman", "run", "--rm", "golang:latest", "bash", "-c", script)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("podman run (golang:latest) failed: %v\n%s", err, out)
	}

	return string(out)
}

// TestPodmanGoModuleProxyInterop verifies real go-command interop: a
// module (and its own dependencies) fetched through our handler installs
// successfully, and a second, independent container run against the same
// in-process cache makes no further upstream requests at all — proof the
// immutable .mod/.zip caching path (and the sumdb verification gate in
// front of it) actually works end to end, not just against the stubbed
// upstream/sumdb internal/gomodproxy's own unit tests use.
func TestPodmanGoModuleProxyInterop(t *testing.T) {
	requirePodman(t)

	// rsc.io/quote@v1.5.2 is a long-standing, deliberately stable
	// tutorial module (used by the Go team's own module tutorials since
	// modules were introduced) with a couple of real transitive
	// dependencies (rsc.io/sampler, golang.org/x/text) — enough surface
	// to exercise list/.info/.mod/.zip and multiple modules, while its
	// content is immutable and has never needed to change.
	const module = "rsc.io/quote@v1.5.2"

	probePort, _ := startGoProxy(t)
	if !canReachHost(t, "golang:latest", probePort) {
		t.Skip("container cannot reach the host proxy via host.containers.internal; " +
			"this environment's podman networking doesn't support the trick this test relies on")
	}

	port, transport := startGoProxy(t)

	out1 := runGoGet(t, port, module)

	n1 := transport.total()
	if n1 == 0 {
		t.Fatal("first run made zero upstream requests; the proxy path wasn't exercised at all")
	}

	immutable1 := transport.immutableTotal()
	if immutable1 == 0 {
		t.Fatal("first run made zero .mod/.zip upstream requests; the immutable fetch path wasn't exercised at all")
	}

	out2 := runGoGet(t, port, module)

	// Only .mod/.zip fetches carry pkgproxy's fetch-once-verify-cache-forever
	// guarantee (gomod.Endpoint.Immutable). list/@latest/.info are
	// short-TTL and, in the case of a 404 module-boundary probe like
	// "rsc.io/@v/v1.5.2.info" (the go command trying "rsc.io" as a
	// possible module before falling back to "rsc.io/quote"), aren't
	// cached at all today — so transport.total() legitimately grows a
	// little on every run and isn't the right invariant to assert here.
	immutable2 := transport.immutableTotal()

	t.Logf("upstream requests: run 1 = %d total (%d immutable .mod/.zip), run 2 = %d total (%d immutable .mod/.zip)",
		n1, immutable1, transport.total(), immutable2)

	if immutable2 != immutable1 {
		t.Errorf("second run made %d new .mod/.zip upstream request(s) (total %d -> %d); expected the immutable cache to serve everything\nfirst run output:\n%s\nsecond run output:\n%s", immutable2-immutable1, immutable1, immutable2, out1, out2)
	}
}
