// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package gateway

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

func stubHandler(name string) (http.Handler, *bool) {
	called := new(bool)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*called = true

		_, _ = w.Write([]byte(name))
	}), called
}

// rawRequest dials proxyAddr directly and writes the given request line
// verbatim, so the test exercises real net/http server-side request
// parsing (the thing this package's dispatch decision depends on)
// instead of going through a client library that might normalize the
// request-target shape away.
func rawRequest(t *testing.T, addr, reqLine, hostHeader string) *http.Response {
	t.Helper()

	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	if _, err := fmt.Fprintf(conn, "%s\r\nHost: %s\r\n\r\n", reqLine, hostHeader); err != nil {
		t.Fatal(err)
	}

	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}

	return resp
}

func TestDispatch_AbsoluteURIGoesToApt(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET http://deb.debian.org/debian/pool/foo.deb HTTP/1.1", "deb.debian.org")
	_ = resp.Body.Close()

	if !*aptCalled || *snapCalled {
		t.Errorf("absolute-URI request: aptCalled=%v snapCalled=%v, want apt only", *aptCalled, *snapCalled)
	}
}

func TestDispatch_ConnectGoesToApt(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "CONNECT example.com:443 HTTP/1.1", "example.com:443")
	_ = resp.Body.Close()

	if !*aptCalled || *snapCalled {
		t.Errorf("CONNECT request: aptCalled=%v snapCalled=%v, want apt only", *aptCalled, *snapCalled)
	}
}

func TestDispatch_OriginFormGoesToSnap(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /v2/snaps/info/hello HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *aptCalled || !*snapCalled {
		t.Errorf("origin-form request: aptCalled=%v snapCalled=%v, want snap only", *aptCalled, *snapCalled)
	}
}

func TestDispatch_AbsoluteSnapAPIGoesToSnap(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	target := "http://" + srv.Listener.Addr().String() + "/v2/snaps/refresh"
	resp := rawRequest(t, srv.Listener.Addr().String(), "POST "+target+" HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *aptCalled || !*snapCalled {
		t.Errorf("absolute Snap API request: aptCalled=%v snapCalled=%v, want snap only", *aptCalled, *snapCalled)
	}
}

func TestDispatch_GoBasePathGoesToGo(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	goH, goCalled := stubHandler("go")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Go: goH, GoBasePath: "/go"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /go/example.com/foo/@v/list HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *aptCalled || *snapCalled || !*goCalled {
		t.Errorf("go-base-path request: aptCalled=%v snapCalled=%v goCalled=%v, want go only", *aptCalled, *snapCalled, *goCalled)
	}
}

func TestDispatch_GoBasePathExactMatchGoesToGo(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	goH, goCalled := stubHandler("go")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Go: goH, GoBasePath: "/go"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /go HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || !*goCalled {
		t.Errorf("exact go-base-path request: snapCalled=%v goCalled=%v, want go only", *snapCalled, *goCalled)
	}
}

func TestDispatch_SimilarPrefixIsNotFound(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	goH, goCalled := stubHandler("go")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Go: goH, GoBasePath: "/go"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /gopher HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || *goCalled || resp.StatusCode != http.StatusNotFound {
		t.Errorf("path merely prefixed by GoBasePath: snapCalled=%v goCalled=%v status=%d, want 404 from the gateway", *snapCalled, *goCalled, resp.StatusCode)
	}
}

func TestDispatch_NoGoConfiguredIsNotFound(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /go/example.com/foo/@v/list HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || resp.StatusCode != http.StatusNotFound {
		t.Errorf("no Go handler configured: snapCalled=%v status=%d, want 404 from the gateway", *snapCalled, resp.StatusCode)
	}
}

func TestDispatch_LxdBasePathGoesToLxd(t *testing.T) {
	apt, aptCalled := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	lxd, lxdCalled := stubHandler("lxd")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Lxd: lxd, LxdBasePath: "/lxd"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxd/images/streams/v1/index.json HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *aptCalled || *snapCalled || !*lxdCalled {
		t.Errorf("lxd-base-path request: aptCalled=%v snapCalled=%v lxdCalled=%v, want lxd only", *aptCalled, *snapCalled, *lxdCalled)
	}
}

func TestDispatch_LxdBasePathExactMatchGoesToLxd(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	lxd, lxdCalled := stubHandler("lxd")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Lxd: lxd, LxdBasePath: "/lxd"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxd HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || !*lxdCalled {
		t.Errorf("exact lxd-base-path request: snapCalled=%v lxdCalled=%v, want lxd only", *snapCalled, *lxdCalled)
	}
}

func TestDispatch_SimilarLxdPrefixIsNotFound(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")
	lxd, lxdCalled := stubHandler("lxd")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Lxd: lxd, LxdBasePath: "/lxd"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxdfoo HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || *lxdCalled || resp.StatusCode != http.StatusNotFound {
		t.Errorf("path merely prefixed by LxdBasePath: snapCalled=%v lxdCalled=%v status=%d, want 404 from the gateway", *snapCalled, *lxdCalled, resp.StatusCode)
	}
}

func TestDispatch_NoLxdConfiguredIsNotFound(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxd/images/streams/v1/index.json HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || resp.StatusCode != http.StatusNotFound {
		t.Errorf("no Lxd handler configured: snapCalled=%v status=%d, want 404 from the gateway", *snapCalled, resp.StatusCode)
	}
}

// TestDispatch_UnconfiguredLxdIsNotFound verifies the genuinely
// unconfigured case: Handler.Lxd left at its zero value (a literal nil
// interface, the same as every other "not configured" test above) is
// answered with 404 by the gateway. This is *not* a test of the nil-typed-pointer-in-
// interface footgun (see TestDispatch_NilConcretePointerInInterface
// StillDispatches below for that, and why they're two different
// scenarios in Go) — this one only shows the field's ordinary optional-
// zero-value contract holds.
func TestDispatch_UnconfiguredLxdIsNotFound(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Lxd: nil, LxdBasePath: "/lxd"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxd/images/streams/v1/index.json HTTP/1.1", srv.Listener.Addr().String())
	_ = resp.Body.Close()

	if *snapCalled || resp.StatusCode != http.StatusNotFound {
		t.Errorf("nil Lxd handler: snapCalled=%v status=%d, want 404 from the gateway", *snapCalled, resp.StatusCode)
	}
}

// nilPointerStub is an http.Handler whose zero value (a nil pointer) is
// still safely callable: its ServeHTTP never dereferences the receiver,
// only using the w/r parameters. This lets a test box a nil
// *nilPointerStub into an http.Handler interface value and actually
// invoke it through that interface, reproducing the real nil-typed-
// pointer-in-interface footgun without panicking.
type nilPointerStub struct{}

func (*nilPointerStub) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("nil-pointer-stub"))
}

// TestDispatch_NilConcretePointerInInterfaceStillDispatches constructs
// the scenario the previous test's name once claimed to cover but
// didn't: a nil *concreteType assigned straight into the Lxd
// http.Handler field. Boxing a nil pointer into an interface produces a
// *non-nil* interface value (it carries a concrete type, even though the
// pointer itself is nil), so `h.Lxd != nil` is true here and
// gateway.Handler dispatches to it — proven by the response actually
// coming from nilPointerStub, not Snap. gateway.Handler cannot protect
// against this itself (detecting a nil concrete pointer behind an
// interface needs reflection, which this package deliberately doesn't
// use); the real guard lives in cmd_pkgproxy.go's RunFlag, which never
// assigns a possibly-nil *lxdproxy.Handler straight into a struct-
// literal Lxd field. This test exists to document why that guard is
// necessary, not to claim gateway itself handles the case.
func TestDispatch_NilConcretePointerInInterfaceStillDispatches(t *testing.T) {
	apt, _ := stubHandler("apt")
	snap, snapCalled := stubHandler("snap")

	var nilLxd *nilPointerStub // nil concrete pointer, not a nil interface

	srv := httptest.NewServer(&Handler{Apt: apt, Snap: snap, Lxd: nilLxd, LxdBasePath: "/lxd"})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /lxd/images/streams/v1/index.json HTTP/1.1", srv.Listener.Addr().String())

	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()

	if err != nil {
		t.Fatal(err)
	}

	if *snapCalled {
		t.Error("dispatched to Snap instead of the nil-pointer (but non-nil-interface) Lxd handler")
	}

	if string(body) != "nil-pointer-stub" {
		t.Errorf("body = %q, want the nil-pointer stub's own response, confirming dispatch actually reached it", body)
	}
}

func TestDispatch_RegistryPathsGoToDockerSnapPathsStayWithSnap(t *testing.T) {
	const sum = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	for _, tc := range []struct {
		path       string
		wantDocker bool
	}{
		{"/v2/", true},
		{"/v2/library/ubuntu/referrers/" + sum, true},
		{"/v2/library/ubuntu/manifests/latest", true},
		{"/v2/library/ubuntu/blobs/" + sum, true},
		{"/v2/snaps/info/hello", false},
		{"/v2/snaps/find", false},
		{"/v2/assertions/snap-declaration/16/abc", false},
		{"/v2/download/sha3-384/abc", false},
	} {
		docker, dockerCalled := stubHandler("docker")
		snap, snapCalled := stubHandler("snap")

		srv := httptest.NewServer(&Handler{Apt: http.NotFoundHandler(), Snap: snap, Docker: docker})

		resp := rawRequest(t, srv.Listener.Addr().String(), "GET "+tc.path+" HTTP/1.1", "localhost")
		_ = resp.Body.Close()

		srv.Close()

		if *dockerCalled != tc.wantDocker || *snapCalled == tc.wantDocker {
			t.Errorf("%s: dockerCalled=%v snapCalled=%v, want docker=%v", tc.path, *dockerCalled, *snapCalled, tc.wantDocker)
		}
	}
}

func TestDispatch_RegistryPathsFallBackToSnapWithoutDocker(t *testing.T) {
	snap, snapCalled := stubHandler("snap")

	srv := httptest.NewServer(&Handler{Apt: http.NotFoundHandler(), Snap: snap})
	defer srv.Close()

	resp := rawRequest(t, srv.Listener.Addr().String(), "GET /v2/library/ubuntu/manifests/latest HTTP/1.1", "localhost")
	_ = resp.Body.Close()

	if !*snapCalled {
		t.Error("with no Docker handler, a registry-shaped path should reach snap like any other /v2/ path")
	}
}

func TestDispatch_SnapdStoreAPIPathsGoToSnap(t *testing.T) {
	for _, path := range []string{
		"/v2/snaps/info/hello",
		"/api/v1/snaps/sections",
		"/api/v1/snaps/names",
		"/api/v1/snaps/auth/nonces",
		"/api/v1/snaps/download/abc_1.snap",
		"/v1/serial",
	} {
		snap, snapCalled := stubHandler("snap")

		srv := httptest.NewServer(&Handler{Apt: http.NotFoundHandler(), Snap: snap, Docker: http.NotFoundHandler()})

		resp := rawRequest(t, srv.Listener.Addr().String(), "GET "+path+" HTTP/1.1", "localhost")
		_ = resp.Body.Close()

		srv.Close()

		if !*snapCalled {
			t.Errorf("%s: snapCalled=false, want snap", path)
		}
	}
}

func TestDispatch_UnclaimedPathsAreNotRelayedToSnap(t *testing.T) {
	for _, path := range []string{"/", "/setup", "/api", "/api/v2/snaps", "/v3/snaps/info/hello", "/v2foo", "/v1foo"} {
		snap, snapCalled := stubHandler("snap")

		srv := httptest.NewServer(&Handler{Apt: http.NotFoundHandler(), Snap: snap, Docker: http.NotFoundHandler()})

		resp := rawRequest(t, srv.Listener.Addr().String(), "GET "+path+" HTTP/1.1", "localhost")
		_ = resp.Body.Close()

		srv.Close()

		if *snapCalled || resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s: snapCalled=%v status=%d, want 404 from the gateway", path, *snapCalled, resp.StatusCode)
		}
	}
}

func TestDispatch_NamesHandlerInAccessLog(t *testing.T) {
	gw := &Handler{
		Apt: http.NotFoundHandler(), Snap: http.NotFoundHandler(),
		Go: http.NotFoundHandler(), GoBasePath: "/go",
		Lxd: http.NotFoundHandler(), LxdBasePath: "/lxd",
		Docker: http.NotFoundHandler(),
	}

	tests := []struct {
		method, target, want string
	}{
		{http.MethodGet, "http://deb.debian.org/debian/dists/stable/InRelease", NameApt},
		{http.MethodGet, "/v2/snaps/info/hello", NameSnap},
		{http.MethodGet, "/go/golang.org/x/mod/@v/list", NameGo},
		{http.MethodGet, "/lxd/pkgproxy-images/streams/v1/index.json", NameLxd},
		{http.MethodHead, "/v2/library/ubuntu/manifests/26.04", NameDocker},
	}

	for _, tt := range tests {
		var buf bytes.Buffer

		reqlog.Wrap(gw, slog.New(slog.NewTextHandler(&buf, nil))).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt.method, tt.target, nil))

		if line := buf.String(); !strings.Contains(line, "handler="+tt.want+" ") {
			t.Errorf("%s %s: log line %q, want handler=%s", tt.method, tt.target, line, tt.want)
		}
	}
}
