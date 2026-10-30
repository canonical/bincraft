// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package integration runs the proxy against a real apt client inside a
// podman container: "apt-get update && apt-get install" against the real
// Debian/Ubuntu archives, proxied through our own Handler running
// in-process. This is the exploratory-but-scripted apt-interop check
// AGENTS.md asks for, made repeatable and skippable rather than pinned:
// it doesn't assert on specific archive content (that would break as
// archives change), only on proxy *behavior* — the install succeeds, and
// a second run reuses the cache instead of re-fetching.
//
// Skipped automatically when the "podman" binary isn't on PATH, when
// -short is set, or when a container can't reach back out to the host (the
// networking trick below relies on rootless podman's netavark backend
// aliasing host.containers.internal to the host, which is podman's default
// since ~4.7; skip rather than fail if that assumption doesn't hold in
// some other environment).
package integration

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/index"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/proxy"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// countingFetcher wraps a real origin.Fetcher and counts requests per URL,
// so a test can assert "the second apt run made zero origin requests" (a
// direct, in-process observation of cache behavior — no log-scraping or
// mtime-comparison needed).
type countingFetcher struct {
	inner origin.Fetcher

	mu     sync.Mutex
	counts map[string]int
}

func newCountingFetcher(inner origin.Fetcher) *countingFetcher {
	return &countingFetcher{inner: inner, counts: map[string]int{}}
}

func (f *countingFetcher) Fetch(ctx context.Context, url string, cond origin.ConditionalHeaders) (*origin.Response, error) {
	f.mu.Lock()
	f.counts[url]++
	f.mu.Unlock()

	return f.inner.Fetch(ctx, url, cond)
}

func (f *countingFetcher) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0
	for _, c := range f.counts {
		n += c
	}

	return n
}

func requirePodman(t *testing.T) string {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping podman integration test in -short mode")
	}

	path, err := exec.LookPath("podman")
	if err != nil {
		t.Skip("podman not found on PATH, skipping real apt-interop test")
	}

	return path
}

// startProxy starts a Handler in-process on all interfaces (0.0.0.0), so a
// podman container can reach it via host.containers.internal, and returns
// its port and the countingFetcher wrapping its real origin.HTTPFetcher.
func startProxy(t *testing.T) (port int, fetcher *countingFetcher) {
	t.Helper()

	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = ln.Close() })

	fetcher = newCountingFetcher(origin.NewHTTPFetcher(nil))

	h := &proxy.Handler{
		Resolver: cachekey.PathResolver{},
		Store:    memstore.New(),
		Origin:   fetcher,
		Index:    index.NewStore(),
	}
	go func() { _ = http.Serve(ln, h) }()

	return ln.Addr().(*net.TCPAddr).Port, fetcher
}

// canReachHost checks that a container can dial back out to the proxy
// port on the host via host.containers.internal, so a real networking
// failure produces a clear skip instead of a confusing apt failure deep in
// the real test. Uses bash's /dev/tcp rather than a separate tool (nc,
// curl, ...) so it doesn't depend on anything beyond bash being in the
// test images already in use below.
func canReachHost(t *testing.T, image string, port int) bool {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "podman", "run", "--rm", image,
		"bash", "-c", fmt.Sprintf("exec 3<>/dev/tcp/host.containers.internal/%d", port))

	return cmd.Run() == nil
}

// runApt runs "apt-get update && apt-get install" for pkg inside a fresh
// image container, proxied through the given port via apt's own
// Acquire::http::Proxy option (docs/design/apt.md §2.1) passed to each
// invocation with -o, rather than the container-wide http_proxy env var —
// that would proxy every other program in the container too (DNS
// lookups aside, anything else that happens to shell out to curl/wget for
// unrelated reasons), which is both more than this test needs and noisier
// to debug if something else in the image also honors that variable.
func runApt(t *testing.T, image string, proxyPort int, pkg string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	proxyOpt := fmt.Sprintf("-oAcquire::http::Proxy=http://host.containers.internal:%d", proxyPort)
	script := fmt.Sprintf(`set -e
apt-get %[1]s update -q
apt-get %[1]s install -y --no-install-recommends %[2]s -q
`, proxyOpt, pkg)

	cmd := exec.CommandContext(ctx, "podman", "run", "--rm", image, "bash", "-c", script)

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("podman run (%s) failed: %v\n%s", image, err, out)
	}

	return string(out)
}

// TestPodmanAptInteropHTTPSSourceCONNECTTunneled exercises a real-world
// scenario: a client with a mix of http:// and https:// sources (e.g.
// Ubuntu mirrors plus a third-party vendor repo that's https-only, such as
// downloads.claude.ai/claude-code/apt) configured only with
// Acquire::http::Proxy, which is all apt needs to route both — see
// handleConnect in proxy.go and docs/design.md §1, docs/design/apt.md §3.
//
// example.invalid.test is deliberately unresolvable: the point of this
// test is that our CONNECT handling actually dials out (rather than
// rejecting the request outright, as it used to with a flat 501 — see the
// "Invalid response from proxy: HTTP/1.1 501 Not Implemented" this test
// used to reproduce, now gone), so the https:// source instead fails with
// an ordinary connection-level error while the http:// mirrors keep
// working exactly as before.
func TestPodmanAptInteropHTTPSSourceCONNECTTunneled(t *testing.T) {
	requirePodman(t)

	image := "ubuntu:noble"
	probePort, _ := startProxy(t)

	if !canReachHost(t, image, probePort) {
		t.Skip("container cannot reach the host proxy via host.containers.internal; " +
			"this environment's podman networking doesn't support the trick this test relies on")
	}

	port, _ := startProxy(t)

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	script := fmt.Sprintf(`set -e
echo 'deb [trusted=yes] https://example.invalid.test/repo ./' > /etc/apt/sources.list.d/https-source.list
apt-get -oAcquire::http::Proxy=http://host.containers.internal:%d update -q 2>&1
`, port)

	cmd := exec.CommandContext(ctx, "podman", "run", "--rm", image, "bash", "-c", script)
	out, err := cmd.CombinedOutput()
	// apt-get update exits 0 even when one source's InRelease fails (it's
	// reported as a W: warning, not a fatal error).
	t.Logf("apt-get update exited %v, output:\n%s", err, out)

	for _, unwanted := range []string{"HTTP/1.1 501", "Not Implemented"} {
		if strings.Contains(string(out), unwanted) {
			t.Errorf("apt-get update output still contains %q; CONNECT is being rejected instead of tunneled:\n%s", unwanted, out)
		}
	}
	// example.invalid.test doesn't resolve, so our dial fails and apt
	// sees a 502 from us — proof CONNECT was tunneled (accepted, then
	// failed downstream of us) rather than rejected outright.
	if !strings.Contains(string(out), "HTTP/1.1 502") {
		t.Errorf("expected the https:// source to fail with our 502 (dial failure), got:\n%s", out)
	}
	// The Ubuntu mirrors (http://, served through the same proxy) must
	// still succeed regardless of the https:// source's fate.
	// The mirror is archive.ubuntu.com on amd64 but ports.ubuntu.com on
	// other architectures.
	if !strings.Contains(string(out), "archive.ubuntu.com") && !strings.Contains(string(out), "ports.ubuntu.com") {
		t.Errorf("expected the http:// Ubuntu mirrors to still be fetched, got:\n%s", out)
	}

	if strings.Contains(string(out), "W: Failed to fetch") && !strings.Contains(string(out), "example.invalid.test") {
		t.Errorf("expected only the unresolvable https:// source to fail, got:\n%s", out)
	}
}

func TestPodmanAptInterop(t *testing.T) {
	requirePodman(t)

	cases := []struct {
		name  string
		image string
		pkg   string
	}{
		{name: "debian", image: "debian:bookworm-slim", pkg: "hello"},
		{name: "ubuntu", image: "ubuntu:noble", pkg: "hello"},
	}

	// One connectivity preflight (using the first case's image, which
	// every case below will pull anyway), so a networking mismatch
	// skips the whole test cleanly instead of failing every subtest
	// with a confusing apt-level error.
	probePort, _ := startProxy(t)
	if !canReachHost(t, cases[0].image, probePort) {
		t.Skip("container cannot reach the host proxy via host.containers.internal; " +
			"this environment's podman networking doesn't support the trick this test relies on")
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			port, fetcher := startProxy(t)

			out1 := runApt(t, c.image, port, c.pkg)
			if !strings.Contains(out1, "Setting up "+c.pkg) {
				t.Fatalf("first run: expected %q to be installed, got:\n%s", c.pkg, out1)
			}

			n1 := fetcher.total()
			if n1 == 0 {
				t.Fatal("first run made zero origin requests; the proxy path wasn't exercised at all")
			}

			// A second, independent container run against the same
			// cache should install successfully purely from cache: no
			// new origin requests at all (Release/InRelease/Packages
			// are all within the default revalidate TTL, and the pool
			// .deb is cached forever).
			out2 := runApt(t, c.image, port, c.pkg)
			if !strings.Contains(out2, "Setting up "+c.pkg) {
				t.Fatalf("second run: expected %q to be installed, got:\n%s", c.pkg, out2)
			}

			n2 := fetcher.total()
			if n2 != n1 {
				t.Errorf("second run made %d new origin request(s) (total %d -> %d); expected the cache to serve everything", n2-n1, n1, n2)
			}
		})
	}
}
