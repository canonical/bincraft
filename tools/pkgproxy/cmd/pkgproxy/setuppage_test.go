// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/gomod"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/simplestreams"
)

// testLxdTLSAddr is the -lxd-tls-addr the setup page tests configure.
const testLxdTLSAddr = ":8443"

// testSetupPageConfig returns a setup page configuration with every side
// enabled, the LXD side serving only the remote lxdRemoteOnlyUbuntu
// configures.
func testSetupPageConfig(t *testing.T) *setupPageConfig {
	t.Helper()

	var remotes lxdRemoteFlag

	for i := 1; i < len(lxdRemoteOnlyUbuntu); i += 2 {
		if err := remotes.Set(lxdRemoteOnlyUbuntu[i]); err != nil {
			t.Fatal(err)
		}
	}

	resolved, err := resolveLxdRemotes(remotes)
	if err != nil {
		t.Fatal(err)
	}

	return &setupPageConfig{
		addr:        defaultListenAddr,
		goBasePath:  gomod.DefaultBasePath,
		docker:      true,
		lxdRemotes:  resolved,
		lxdBasePath: simplestreams.DefaultBasePath,
		lxdTLSAddr:  testLxdTLSAddr,
		version:     "v0.9.0",
	}
}

// serveSetupPage sends req through withSetupPage(next, cfg), reporting
// whether it reached next instead.
func serveSetupPage(cfg *setupPageConfig, req *http.Request) (rec *httptest.ResponseRecorder, reachedNext bool) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reachedNext = true
	})
	rec = httptest.NewRecorder()

	withSetupPage(next, cfg).ServeHTTP(rec, req)

	return rec, reachedNext
}

// getSetupPage sends a GET for target, with Host testAddr and the given
// header fields (name, value pairs), through serveSetupPage.
func getSetupPage(t *testing.T, cfg *setupPageConfig, target string, header ...string) *httptest.ResponseRecorder {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = testAddr

	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}

	rec, reachedNext := serveSetupPage(cfg, req)
	if reachedNext {
		t.Fatalf("GET %s reached the next handler", target)
	}

	return rec
}

// TestSetupPage_ScriptsMatchCtl checks that each script the page serves is
// what "pkgproxyctl setup <tool>" prints when piped, for the address the
// request was sent to.
func TestSetupPage_ScriptsMatchCtl(t *testing.T) {
	noDaemon(t)

	cfg := testSetupPageConfig(t)

	for _, tc := range []struct {
		tool string
		args []string
	}{
		{tool: aptSetupSubcommandName},
		{tool: snapSetupSubcommandName},
		{tool: goSetupSubcommandName},
		{tool: dockerSetupSubcommandName},
		{tool: lxdRemoteSetupSubcommandName, args: append([]string{"-lxd-tls-addr", testLxdTLSAddr}, lxdRemoteOnlyUbuntu...)},
	} {
		for _, undo := range []bool{false, true} {
			argv := append([]string{ctlName, setupSubcommandName, tc.tool, "-addr", testAddr}, tc.args...)
			target := setupScriptPrefix + tc.tool

			if undo {
				argv = append(argv, "-undo")
				target += "?undo=1"
			}

			inv := invoke(t, argv...)
			check(t, inv.ExpectExitCode(0), inv.ExpectStderr(""))

			rec := getSetupPage(t, cfg, target)
			if rec.Code != http.StatusOK {
				t.Errorf("GET %s: status %d, want 200", target, rec.Code)
			}

			if want := "#!/bin/sh\n" + inv.Stdout.String(); rec.Body.String() != want {
				t.Errorf("GET %s:\n%s\nwant:\n%s", target, rec.Body, want)
			}

			if ct := rec.Header().Get(httpheader.ContentType); ct != textContentType {
				t.Errorf("GET %s: Content-Type %q, want %q", target, ct, textContentType)
			}
		}
	}
}

func TestSetupPage_UnknownToolIsNotFound(t *testing.T) {
	cfg := testSetupPageConfig(t)

	for _, target := range []string{
		setupScriptPrefix,
		setupScriptPrefix + "nope",
		// Not reachable from another machine; see setupPageConfig.tools.
		setupScriptPrefix + lxdSetupSubcommandName,
		setupScriptPrefix + snapcraftSetupSubcommandName,
	} {
		if rec := getSetupPage(t, cfg, target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: status %d, want 404", target, rec.Code)
		}
	}
}

func TestSetupPage_DisabledSidesAreLeftOut(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.docker = false
	cfg.lxdRemotes = nil

	for _, tool := range []string{dockerSetupSubcommandName, lxdRemoteSetupSubcommandName} {
		if rec := getSetupPage(t, cfg, setupScriptPrefix+tool); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s with the side disabled: status %d, want 404", setupScriptPrefix+tool, rec.Code)
		}
	}

	body := getSetupPage(t, cfg, setupPagePath).Body.String()

	for _, tool := range []string{dockerSetupSubcommandName, lxdRemoteSetupSubcommandName} {
		if strings.Contains(body, setupScriptPrefix+tool) {
			t.Errorf("page offers %s with the side disabled:\n%s", tool, body)
		}
	}

	if !strings.Contains(body, setupScriptPrefix+aptSetupSubcommandName) {
		t.Errorf("page does not offer apt:\n%s", body)
	}
}

func TestSetupPage_OtherRequestsReachNext(t *testing.T) {
	cfg := testSetupPageConfig(t)

	for _, tc := range []struct{ method, target string }{
		// Forward-proxy traffic, even for a path the page owns.
		{http.MethodGet, "http://deb.debian.org/"},
		{http.MethodGet, "http://deb.debian.org/setup/apt"},
		{http.MethodConnect, "example.com:443"},
		// Other origin-form traffic: snap, docker, go, lxd.
		{http.MethodGet, "/v2/snaps/info/hello"},
		{http.MethodGet, "/v2/"},
		{http.MethodGet, "/go/example.com/foo/@v/list"},
		{http.MethodGet, "/lxd/pkgproxy-ubuntu/streams/v1/index.json"},
		{http.MethodGet, "/setup"},
		{http.MethodGet, "/index.html"},
		// Methods other than GET and HEAD.
		{http.MethodPost, setupPagePath},
		{http.MethodPost, setupScriptPrefix + aptSetupSubcommandName},
	} {
		req := httptest.NewRequest(tc.method, tc.target, nil)
		if tc.method == http.MethodConnect {
			req.URL.Host = tc.target
		}

		if _, reachedNext := serveSetupPage(cfg, req); !reachedNext {
			t.Errorf("%s %s did not reach the next handler", tc.method, tc.target)
		}
	}
}

func TestSetupPage_HeadIsServed(t *testing.T) {
	req := httptest.NewRequest(http.MethodHead, setupPagePath, nil)

	rec, reachedNext := serveSetupPage(testSetupPageConfig(t), req)
	if reachedNext || rec.Code != http.StatusOK {
		t.Errorf("HEAD /: reachedNext=%v status=%d, want served with 200", reachedNext, rec.Code)
	}
}

func TestSetupPage_Text(t *testing.T) {
	cfg := testSetupPageConfig(t)

	for _, accept := range []string{"", "*/*", "text/plain"} {
		rec := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, accept)

		if ct := rec.Header().Get(httpheader.ContentType); ct != textContentType {
			t.Errorf("Accept %q: Content-Type %q, want %q", accept, ct, textContentType)
		}

		body := rec.Body.String()
		for _, want := range []string{
			"pkgproxy http://192.0.2.1:3142\n",
			"    curl -fsSL 'http://192.0.2.1:3142/setup/apt' | sudo sh\n",
			"    curl -fsSL 'http://192.0.2.1:3142/setup/apt?undo=1' | sudo sh\n",
			"    echo 'Acquire::http::Proxy \"http://192.0.2.1:3142\";' > /etc/apt/apt.conf.d/99pkgproxy\n",
			"    curl -fsSL 'http://192.0.2.1:3142/setup/go' | sh\n",
			"    curl -fsSL 'http://192.0.2.1:3142/setup/lxd-remote' | sh\n",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("Accept %q: page lacks %q:\n%s", accept, want, body)
			}
		}
	}
}

// TestSetupPage_TextApt checks one tool's whole section: each one-liner,
// setup and undo, is followed by the commands it runs.
func TestSetupPage_TextApt(t *testing.T) {
	const want = `apt: Cache apt packages and indexes on Debian and Ubuntu machines. Sources
using HTTPS keep working, but pass through uncached.

To set it up, run:

    curl -fsSL 'http://192.0.2.1:3142/setup/apt' | sudo sh

Or run the same commands yourself, as root:

    mkdir -p /etc/apt/apt.conf.d
    echo 'Acquire::http::Proxy "http://192.0.2.1:3142";' > /etc/apt/apt.conf.d/99pkgproxy
    if dpkg --compare-versions "$(dpkg-query -W -f='${Version}' apt)" lt 3.1.3; then echo 'Acquire::Retries::Delay "false";' >> /etc/apt/apt.conf.d/99pkgproxy; fi

To undo it, run:

    curl -fsSL 'http://192.0.2.1:3142/setup/apt?undo=1' | sudo sh

Or run the same commands yourself, as root:

    rm -f /etc/apt/apt.conf.d/99pkgproxy

`

	body := getSetupPage(t, testSetupPageConfig(t), setupPagePath).Body.String()
	if !strings.Contains(body, "\n\n\n"+want+"\n") {
		t.Errorf("page lacks the apt section:\n%s\nwant:\n%s", body, want)
	}
}

func TestSetupPage_HTML(t *testing.T) {
	const firefox = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

	rec := getSetupPage(t, testSetupPageConfig(t), setupPagePath, httpheader.Accept, firefox)

	if ct := rec.Header().Get(httpheader.ContentType); ct != htmlContentType {
		t.Errorf("Content-Type %q, want %q", ct, htmlContentType)
	}

	body := rec.Body.String()
	for _, want := range []string{
		`<html lang="en">`,
		`<section id="apt">`,
		`<link rel="icon" type="image/svg+xml" href="data:image/svg&#43;xml;base64,`,
		`<h1><img src="data:image/svg&#43;xml;base64,`,
		// html/template escapes the quotes in commands.
		`<pre>curl -fsSL &#39;http://192.0.2.1:3142/setup/apt&#39; | sudo sh</pre>`,
		`<pre>curl -fsSL &#39;http://192.0.2.1:3142/setup/apt?undo=1&#39; | sudo sh</pre>`,
		`<pre>rm -f /etc/apt/apt.conf.d/99pkgproxy</pre>`,
		`button.textContent = "Copied";`,
		`<footer>pkgproxy v0.9.0</footer>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}
	}

	if vary := rec.Header().Get(httpheader.Vary); vary != "Accept, Accept-Language, Host" {
		t.Errorf("Vary %q", vary)
	}
}

// TestSetupPage_HTMLWithoutVersion checks that the footer is left out
// rather than left half empty when the version is not known.
func TestSetupPage_HTMLWithoutVersion(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.version = ""

	body := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String()
	if strings.Contains(body, "<footer>") {
		t.Errorf("page has a footer without a version:\n%s", body)
	}
}

func TestSetupPage_Polish(t *testing.T) {
	rec := getSetupPage(t, testSetupPageConfig(t), setupPagePath, httpheader.AcceptLanguage, "pl-PL,pl;q=0.9,en;q=0.5")

	if lang := rec.Header().Get(httpheader.ContentLanguage); lang != "pl" {
		t.Errorf("Content-Language %q, want pl", lang)
	}

	if body := rec.Body.String(); !strings.Contains(body, "To jest pkgproxy") {
		t.Errorf("page is not in Polish:\n%s", body)
	}
}

func TestSetupPage_ClientAddr(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.addr = "192.0.2.9:3142"

	for _, tc := range []struct{ host, want string }{
		{"pi-drive.local:3142", "http://pi-drive.local:3142/setup/apt"},
		{"192.168.0.50:3142", "http://192.168.0.50:3142/setup/apt"},
		{"proxy.example.com", "http://proxy.example.com/setup/apt"},
		{"[2001:db8::1]:3142", "http://[2001:db8::1]:3142/setup/apt"},
		// Anything that is not a plain host[:port] falls back to -addr.
		{"", "http://192.0.2.9:3142/setup/apt"},
		{"evil;rm -rf /:3142", "http://192.0.2.9:3142/setup/apt"},
		{"it's:3142", "http://192.0.2.9:3142/setup/apt"},
		{"host:99999", "http://192.0.2.9:3142/setup/apt"},
	} {
		req := httptest.NewRequest(http.MethodGet, setupPagePath, nil)
		req.Host = tc.host

		rec, _ := serveSetupPage(cfg, req)
		if !strings.Contains(rec.Body.String(), "curl -fsSL '"+tc.want+"'") {
			t.Errorf("Host %q: page does not use %s:\n%s", tc.host, tc.want, rec.Body)
		}
	}

	cfg.publicAddr = "proxy.example.com:8080"

	req := httptest.NewRequest(http.MethodGet, setupPagePath, nil)
	req.Host = "192.168.0.50:3142"

	rec, _ := serveSetupPage(cfg, req)
	if !strings.Contains(rec.Body.String(), "curl -fsSL 'http://proxy.example.com:8080/setup/apt'") {
		t.Errorf("-public-url does not take precedence over Host:\n%s", rec.Body)
	}
}

func TestIsPlainHostPort(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want bool
	}{
		{"example.com", true},
		{"example.com:3142", true},
		{"pi-drive.local:3142", true},
		{"localhost", true},
		{"192.168.0.50", true},
		{"192.168.0.50:3142", true},
		{"[::1]", true},
		{"[::1]:3142", true},
		{"[2001:db8::1]:3142", true},
		{"", false},
		{":3142", false},
		{"example.com:", false},
		{"example.com:0", false},
		{"example.com:65536", false},
		{"example.com:03142", false},
		{"example.com:http", false},
		{"::1", false},
		{"[fe80::1%25eth0]:3142", false},
		{"[192.168.0.50]:3142", false},
		{"-example.com", false},
		{"example-.com", false},
		{"example..com", false},
		{"exa_mple.com", false},
		{"ex ample.com", false},
		{"example.com/path", false},
		{"$(id)", false},
		{"`id`", false},
		{"it's", false},
		{"user@example.com", false},
		{strings.Repeat("a", 64) + ".com", false},
	} {
		if got := isPlainHostPort(tc.s); got != tc.want {
			t.Errorf("isPlainHostPort(%q) = %v, want %v", tc.s, got, tc.want)
		}
	}
}

func TestPrefersHTML(t *testing.T) {
	for _, tc := range []struct {
		accept string
		want   bool
	}{
		{"", false},
		{"*/*", false},
		{"text/plain", false},
		{"text/html", true},
		{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", true},
		{"text/plain, text/html;q=0.5", false},
		{"text/plain;q=0.5, text/html", true},
		{"text/html;q=0", false},
		{"garbage;;;", false},
	} {
		if got := prefersHTML(tc.accept); got != tc.want {
			t.Errorf("prefersHTML(%q) = %v, want %v", tc.accept, got, tc.want)
		}
	}
}

func TestPublicURLFlag(t *testing.T) {
	for _, tc := range []struct {
		s, addr string
		ok      bool
	}{
		{"", "", true},
		{"http://proxy.example.com", "proxy.example.com", true},
		{"http://proxy.example.com/", "proxy.example.com", true},
		{"http://192.168.0.50:3142", "192.168.0.50:3142", true},
		{"http://[2001:db8::1]:3142", "[2001:db8::1]:3142", true},
		{"https://proxy.example.com", "", false},
		{"proxy.example.com", "", false},
		{"http://proxy.example.com/pkgproxy", "", false},
		{"http://proxy.example.com/?x=1", "", false},
		{"http://user@proxy.example.com", "", false},
		{"http://proxy.example.com:http", "", false},
		{"http://", "", false},
	} {
		var f publicURLFlag

		err := f.Set(tc.s)
		if (err == nil) != tc.ok || f.addr != tc.addr {
			t.Errorf("Set(%q): addr=%q err=%v, want addr=%q ok=%v", tc.s, f.addr, err, tc.addr, tc.ok)
		}
	}
}

func TestPkgproxy_CheckConfigBadPublicURL(t *testing.T) {
	inv := invoke(t, appName, "-check-config", "-public-url", "https://proxy.example.com")
	check(t,
		inv.ExpectExitCode(1),
		inv.ExpectStdout(""),
		inv.ExpectStderrFragment(`pkgproxy error: invalid value "https://proxy.example.com" for flag -public-url: cannot use "https://proxy.example.com" as the public URL: it must look like http://host or http://host:port, with no path`+"\n"))
}

// roundTripFunc is an http.RoundTripper made of a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// openBreaker makes sw, in the mode "store-overloaded", leave host alone
// for retryAfter seconds, as a 429 with that Retry-After does.
func openBreaker(t *testing.T, sw *offline.Switch, host, retryAfter string) {
	t.Helper()

	rt := sw.Transport(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {retryAfter}}, Body: http.NoBody}, nil
	}))

	resp, err := rt.RoundTrip(httptest.NewRequest(http.MethodGet, "http://"+host+"/", nil))
	if err != nil {
		t.Fatal(err)
	}

	_ = resp.Body.Close()
}

// TestSetupPage_NoOfflineNotice checks that the page says nothing of the
// offline mode while nothing is refused: in the mode "never", and in the
// mode "store-overloaded" while every breaker is closed.
func TestSetupPage_NoOfflineNotice(t *testing.T) {
	for _, mode := range []offline.Mode{offline.ModeNever, offline.ModeStoreOverloaded} {
		cfg := testSetupPageConfig(t)
		cfg.offline = new(offline.Switch)
		cfg.offline.SetMode(mode)

		for _, accept := range []string{"text/plain", "text/html"} {
			body := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, accept).Body.String()
			if strings.Contains(body, `class="notice"`) || strings.Contains(body, "upstream server") {
				t.Errorf("%v, %s: page has an offline notice:\n%s", mode, accept, body)
			}
		}
	}
}

// TestSetupPage_OfflineNotice checks the notice in the mode "offline", in
// text and in HTML.
func TestSetupPage_OfflineNotice(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.offline = new(offline.Switch)
	cfg.offline.SetMode(offline.ModeOffline)

	text := getSetupPage(t, cfg, setupPagePath).Body.String()
	if want := `This is pkgproxy, a caching proxy for software packages. To use it from
your machine, run the command for each tool you use.

This pkgproxy is in the offline mode "offline": it serves only what it has
already cached and contacts no upstream server. Anything else fails until
whoever runs it switches it back.

Try again later or, if you need something now, undo the setup below to
download directly.

Each command`; !strings.Contains(text, want) {
		t.Errorf("text page lacks the notice:\n%s\nwant:\n%s", text, want)
	}

	html := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String()
	if want := `<div class="notice" role="status">
<p>This pkgproxy is in the offline mode &#34;offline&#34;: it serves only what it has already cached and contacts no upstream server. Anything else fails until whoever runs it switches it back.</p>
<p>Try again later or, if you need something now, undo the setup below to download directly.</p>
</div>`; !strings.Contains(html, want) {
		t.Errorf("HTML page lacks the notice:\n%s\nwant:\n%s", html, want)
	}
}

// TestSetupPage_AutomaticNotice checks that the notice says why pkgproxy
// is offline by itself (-auto-offline), whatever its configured mode.
func TestSetupPage_AutomaticNotice(t *testing.T) {
	for _, tc := range []struct {
		reason, want string
	}{
		{offline.AutomaticNoNetwork, "<p>This pkgproxy is offline because the machine it runs on has no network: it serves only what it has already cached and contacts no upstream server. Anything else fails until that machine is online again.</p>"},
		{offline.AutomaticAirplaneMode, "<p>This pkgproxy is offline because of airplane mode on the machine it runs on: it serves only what it has already cached and contacts no upstream server. Anything else fails until airplane mode is turned off.</p>"},
	} {
		cfg := testSetupPageConfig(t)
		cfg.offline = new(offline.Switch)
		cfg.offline.SetMode(offline.ModeStoreOverloaded)
		cfg.offline.SetAutomatic(tc.reason)

		html := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String()
		if !strings.Contains(html, tc.want) {
			t.Errorf("%s: HTML page lacks the notice:\n%s\nwant:\n%s", tc.reason, html, tc.want)
		}
	}
}

// TestSetupPage_BreakerNotice checks the notice in the mode
// "store-overloaded" while breakers are open or half-open: it names each
// host, with when it is tried again.
func TestSetupPage_BreakerNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testSetupPageConfig(t)
		cfg.offline = new(offline.Switch)
		cfg.offline.SetMode(offline.ModeStoreOverloaded)

		openBreaker(t, cfg.offline, "store.example", "30")
		openBreaker(t, cfg.offline, "archive.example", "120")

		time.Sleep(31 * time.Second)

		text := getSetupPage(t, cfg, setupPagePath).Body.String()
		if want := `This pkgproxy is leaving some upstream servers alone for now, because they
recently failed or asked it to slow down. What it has cached from them is
still served; anything else from them fails until the next attempt:

    archive.example: next attempt in 89 s
    store.example: being tried again now

Try again later`; !strings.Contains(text, want) {
			t.Errorf("text page lacks the notice:\n%s\nwant:\n%s", text, want)
		}

		html := getSetupPage(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String()
		if want := `<ul><li>archive.example: next attempt in 89 s</li><li>store.example: being tried again now</li></ul>`; !strings.Contains(html, want) {
			t.Errorf("HTML page lacks the upstreams:\n%s\nwant:\n%s", html, want)
		}

		pl := getSetupPage(t, cfg, setupPagePath, httpheader.AcceptLanguage, "pl").Body.String()
		if want := "    archive.example: następna próba za 89 s\n"; !strings.Contains(pl, want) {
			t.Errorf("Polish page lacks %q:\n%s", want, pl)
		}
	})
}
