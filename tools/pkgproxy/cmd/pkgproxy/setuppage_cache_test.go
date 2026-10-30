// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/cacheusage"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/treemap"
)

// testCacheReport is what the cache tests measure.
var testCacheReport = &cacheusage.Report{
	Total: 3 << 30,
	Kinds: []cacheusage.Kind{
		{Kind: stats.TypeApt, Size: 2 << 30, Groups: []cacheusage.Group{
			{Name: "deb.debian.org/debian", Size: 2 << 30, Leaves: []cacheusage.Leaf{
				{Name: "linux", Size: 1 << 30},
				{Label: cacheusage.LabelIndexes, Size: 1 << 29},
			}, More: cacheusage.Rest{Count: 40, Size: 1 << 29}},
		}},
		{Kind: stats.TypeSnap, Size: 1 << 30, Groups: []cacheusage.Group{
			{Name: "core24", Size: 1 << 29, Leaves: []cacheusage.Leaf{{Name: "888", Size: 1 << 29}}},
			{Label: cacheusage.LabelUnknownSnap, Size: 1 << 29},
		}},
	},
}

// testSetupPageCache returns a cache section measuring with scan, on a
// machine called "box" at 192.0.2.7.
func testSetupPageCache(ctx context.Context, scan func(context.Context) (*cacheusage.Report, error)) *setupPageCache {
	return &setupPageCache{
		monitor: cacheusage.NewMonitor(ctx, scan),
		dir:     "/cache",
		space: func(string) (cacheusage.Space, error) {
			return cacheusage.Space{Free: 100 << 30, Total: 200 << 30}, nil
		},
		saved:    func() map[string]int64 { return map[string]int64{stats.TypeApt: 5 << 30} },
		metadata: func() int64 { return 12 << 20 },
		ownAddrs: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.0.2.7")} },
		hostname: func() (string, error) { return "box", nil },
	}
}

func fixedScan(context.Context) (*cacheusage.Report, error) { return testCacheReport, nil }

// getFrom sends a GET for target from remote, with Host host and the
// given header fields (name, value pairs), reporting whether it reached
// the next handler.
func getFrom(cfg *setupPageConfig, target, remote, host string, header ...string) (*httptest.ResponseRecorder, bool) {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.RemoteAddr, req.Host = remote, host

	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}

	return serveSetupPage(cfg, req)
}

// getLocal sends a GET for target from this machine, through getFrom,
// failing unless the page answers it.
func getLocal(t *testing.T, cfg *setupPageConfig, target string, header ...string) *httptest.ResponseRecorder {
	t.Helper()

	rec, reachedNext := getFrom(cfg, target, "127.0.0.1:5000", "localhost:3142", header...)
	if reachedNext {
		t.Fatalf("GET %s reached the next handler", target)
	}

	return rec
}

// notLocal are visitors that must not see the cache: from elsewhere on
// the LAN, and a web page that rebinds its name to this machine.
var notLocal = []struct{ remote, host string }{
	{"192.0.2.99:5000", "192.0.2.7:3142"},
	{"127.0.0.1:5000", "evil.example:3142"},
}

func TestSetupPageCache_IsLocal(t *testing.T) {
	c := testSetupPageCache(t.Context(), fixedScan)

	for _, tc := range []struct {
		name, remote, host string
		header             []string
		unix               bool
		want               bool
	}{
		{name: "loopback", remote: "127.0.0.1:5000", host: "localhost:3142", want: true},
		{name: "loopback v6", remote: "[::1]:5000", host: "[::1]:3142", want: true},
		{name: "loopback ip host", remote: "127.0.0.1:5000", host: "127.0.0.1:3142", want: true},
		{name: "mapped loopback", remote: "[::ffff:127.0.0.1]:5000", host: "localhost", want: true},
		{name: "own address", remote: "192.0.2.7:5000", host: "192.0.2.7:3142", want: true},
		{name: "hostname", remote: "127.0.0.1:5000", host: "BOX:3142", want: true},
		{name: "localhost dot", remote: "127.0.0.1:5000", host: "localhost.:3142", want: true},
		{name: "lan visitor", remote: "192.0.2.99:5000", host: "192.0.2.7:3142"},
		{name: "rebinding", remote: "127.0.0.1:5000", host: "evil.example:3142"},
		{name: "no host", remote: "127.0.0.1:5000", host: ""},
		{name: "forwarded", remote: "127.0.0.1:5000", host: "localhost", header: []string{"X-Forwarded-For", "203.0.113.1"}},
		{name: "forwarded std", remote: "127.0.0.1:5000", host: "localhost", header: []string{"Forwarded", "for=203.0.113.1"}},
		{name: "real ip", remote: "127.0.0.1:5000", host: "localhost", header: []string{"X-Real-IP", "203.0.113.1"}},
		{name: "unix socket", remote: "@", host: "localhost"},
		{name: "unix listener", remote: "127.0.0.1:5000", host: "localhost", unix: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr, req.Host = tc.remote, tc.host

			for i := 0; i+1 < len(tc.header); i += 2 {
				req.Header.Set(tc.header[i], tc.header[i+1])
			}

			if tc.unix {
				ctx := context.WithValue(req.Context(), http.LocalAddrContextKey, &net.UnixAddr{Name: "/run/pkgproxy.sock", Net: "unix"})
				req = req.WithContext(ctx)
			}

			if got := c.isLocal(req); got != tc.want {
				t.Errorf("isLocal = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCachePage_LocalVisitor(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), fixedScan)

	rec := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html")
	body := rec.Body.String()

	for _, want := range []string{
		`<title>pkgproxy: Cache</title>`,
		`<nav><a href="/">Set up a machine</a></nav>`,
		`<section id="cache">`,
		`<p>The cache takes 3.0 GB on disk. Its disk has 100.0 GB free of 200.0 GB.</p>`,
		`<p>Serving from the cache has saved 5.0 GB of downloads. Indexes and other metadata served from the cache came to 12.0 MB; they do not count as downloads saved.</p>`,
		`<svg class="map" viewBox="0 0 1000 500" role="img" aria-labelledby="cache-map-title cache-map-desc">`,
		`<title id="cache-map-title">What fills the cache</title>`,
		`<desc id="cache-map-desc">apt, 2.0 GB in all; the largest: deb.debian.org/debian 2.0 GB. snap, 1.0 GB in all; the largest: core24 512.0 MB, snaps of unknown name 512.0 MB.</desc>`,
		`<title>apt › deb.debian.org/debian › linux: 1.0 GB</title>`,
		`<title>apt › deb.debian.org/debian › package indexes: 512.0 MB</title>`,
		`<title>apt › deb.debian.org/debian › 40 more items: 512.0 MB</title>`,
		`<title>snap › snaps of unknown name: 512.0 MB</title>`,
		`class="kl" aria-hidden="true">apt 2.0 GB</text>`,
		`>deb.debian.org/debian</text>`,
		`<tr><td><span class="swatch k-apt"></span>apt</td><td>2.0 GB</td><td>5.0 GB</td></tr>`,
		`<tr><td><span class="swatch k-snap"></span>snap</td><td>1.0 GB</td><td></td></tr>`,
		`<p class="label">Sizes measured just now.</p>`,
		`<footer>pkgproxy v0.9.0</footer>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}
	}

	if strings.Contains(body, "curl") {
		t.Errorf("the cache page has setup commands:\n%s", body)
	}

	if cc := rec.Header().Get(httpheader.CacheControl); cc != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", cc)
	}

	rec = getLocal(t, cfg, cachePagePath)
	if ct := rec.Header().Get(httpheader.ContentType); ct != textContentType {
		t.Errorf("Content-Type %q, want %q", ct, textContentType)
	}

	if cc := rec.Header().Get(httpheader.CacheControl); cc != "no-store" {
		t.Errorf("plain text: Cache-Control %q, want no-store", cc)
	}

	want := "pkgproxy http://localhost:3142\n" +
		"\n" +
		"Cache: The cache takes 3.0 GB on disk. Its disk has 100.0 GB free of 200.0\n" +
		"GB. Serving from the cache has saved 5.0 GB of downloads. Indexes and\n" +
		"other metadata served from the cache came to 12.0 MB; they do not count as\n" +
		"downloads saved. Sizes measured just now.\n" +
		"\n" +
		"    apt: 2.0 GB (Downloads saved: 5.0 GB)\n" +
		"    snap: 1.0 GB\n" +
		"\n"
	if text := rec.Body.String(); text != want {
		t.Errorf("plain-text page:\n%s\nwant:\n%s", text, want)
	}
}

// TestCachePage_NotForOthers checks that the cache page does not exist
// for anyone else: their request goes on to the gateway, which answers
// 404 as for any path it does not know.
func TestCachePage_NotForOthers(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), fixedScan)

	for _, tc := range notLocal {
		for _, accept := range []string{"text/html", "*/*"} {
			if rec, reachedNext := getFrom(cfg, cachePagePath, tc.remote, tc.host, httpheader.Accept, accept); !reachedNext || rec.Body.Len() != 0 || len(rec.Header()) != 0 {
				t.Errorf("%s via %s (%s): the page answered %d %v:\n%s", tc.remote, tc.host, accept, rec.Code, rec.Header(), rec.Body)
			}
		}
	}

	// Nor without the cache section at all.
	cfg.cache = nil
	if _, reachedNext := getFrom(cfg, cachePagePath, "127.0.0.1:5000", "localhost"); !reachedNext {
		t.Error("the cache page answered without a cache")
	}
}

func TestSetupPage_CacheSummaryForLocalVisitor(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), fixedScan)
	// What the summary links to is where this visitor reached pkgproxy,
	// as it may not reach the public URL.
	cfg.publicAddr = "proxy.example.org"

	rec := getLocal(t, cfg, setupPagePath, httpheader.Accept, "text/html")
	body := rec.Body.String()

	if want := `<p class="cache">The cache takes 3.0 GB; its disk has 100.0 GB free. <a href="/pkgproxy/cache">See what is cached.</a></p>`; !strings.Contains(body, want) {
		t.Errorf("page lacks %q:\n%s", want, body)
	}

	// The rest is on the cache page.
	for _, unwanted := range []string{"<svg", `id="cache"`, "deb.debian.org", "saved"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("setup page has %q:\n%s", unwanted, body)
		}
	}

	if cc := rec.Header().Get(httpheader.CacheControl); cc != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", cc)
	}

	text := getLocal(t, cfg, setupPagePath).Body.String()
	if want := "\nThe cache takes 3.0 GB; its disk has 100.0 GB free. See what is cached:\nhttp://localhost:3142/pkgproxy/cache\n"; !strings.Contains(text, want) {
		t.Errorf("plain-text page lacks %q:\n%s", want, text)
	}
}

func TestSetupPage_NoCacheForOthers(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), fixedScan)

	for _, tc := range notLocal {
		for _, accept := range []string{"text/html", "*/*"} {
			rec, _ := getFrom(cfg, setupPagePath, tc.remote, tc.host, httpheader.Accept, accept)
			body := rec.Body.String()

			for _, unwanted := range []string{"GB", "cache takes", "pkgproxy/cache", `class="cache"`} {
				if strings.Contains(body, unwanted) {
					t.Errorf("%s via %s (%s) sees %q:\n%s", tc.remote, tc.host, accept, unwanted, body)
				}
			}

			if cc := rec.Header().Get(httpheader.CacheControl); cc != "no-cache" {
				t.Errorf("Cache-Control %q, want no-cache", cc)
			}
		}
	}
}

func TestSetupPage_CacheSummaryStates(t *testing.T) {
	for _, tc := range []struct {
		name string
		scan func(context.Context) (*cacheusage.Report, error)
		// noSpace makes the free space unknown.
		noSpace bool
		want    string
	}{
		{
			name: "no disk space", scan: fixedScan, noSpace: true,
			want: `<p class="cache">The cache takes 3.0 GB. <a href="/pkgproxy/cache">See what is cached.</a></p>`,
		},
		{
			name: "empty",
			scan: func(context.Context) (*cacheusage.Report, error) { return &cacheusage.Report{}, nil },
			want: `<p class="cache">Nothing is cached yet.</p>`,
		},
		{
			name: "failed",
			scan: func(context.Context) (*cacheusage.Report, error) { return nil, errors.New("permission denied") },
			want: `<p class="cache">pkgproxy cannot measure the cache. <a href="/pkgproxy/cache">See what is cached.</a></p>`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testSetupPageConfig(t)
			cfg.cache = testSetupPageCache(t.Context(), tc.scan)

			if tc.noSpace {
				cfg.cache.space = func(string) (cacheusage.Space, error) { return cacheusage.Space{}, errors.New("nope") }
			}

			if body := getLocal(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String(); !strings.Contains(body, tc.want) {
				t.Errorf("page lacks %q:\n%s", tc.want, body)
			}
		})
	}
}

func TestCachePage_BeingMeasured(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		cfg := testSetupPageConfig(t)
		cfg.cache = testSetupPageCache(t.Context(), func(ctx context.Context) (*cacheusage.Report, error) {
			<-release
			return testCacheReport, nil
		})

		front := getLocal(t, cfg, setupPagePath, httpheader.Accept, "text/html").Body.String()
		if want := `<p class="cache">pkgproxy is measuring the cache. <a href="/pkgproxy/cache">See what is cached.</a></p>`; !strings.Contains(front, want) {
			t.Errorf("setup page lacks %q:\n%s", want, front)
		}

		body := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()
		for _, want := range []string{
			`<p>Its disk has 100.0 GB free of 200.0 GB.</p>`,
			`<p class="label">pkgproxy is measuring the cache. Reload the page in a moment to see what is cached.</p>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("page lacks %q:\n%s", want, body)
			}
		}

		if strings.Contains(body, "<svg") {
			t.Errorf("page has a map before the measurement:\n%s", body)
		}

		close(release)
		synctest.Wait()

		if body := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String(); !strings.Contains(body, "<svg") {
			t.Errorf("page has no map after the measurement:\n%s", body)
		}
	})
}

func TestCachePage_MeasuredAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{}, 2)
		release <- struct{}{}

		cfg := testSetupPageConfig(t)
		cfg.cache = testSetupPageCache(t.Context(), func(ctx context.Context) (*cacheusage.Report, error) {
			<-release
			return testCacheReport, nil
		})

		getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html")
		time.Sleep(cacheusage.DefaultMaxAge)

		// The sizes are a minute old: the view starts measuring them
		// again and, while that runs, shows the old ones and says so.
		body := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()
		if want := `<p class="label">Sizes measured 1 minute ago. pkgproxy is measuring them again: reload the page in a moment to see the new sizes.</p>`; !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}

		release <- struct{}{}

		synctest.Wait()

		body = getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()
		if want := `<p class="label">Sizes measured just now.</p>`; !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}
	})
}

func TestCachePage_Problems(t *testing.T) {
	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), func(context.Context) (*cacheusage.Report, error) {
		return nil, errors.New("permission denied")
	})
	cfg.cache.space = func(string) (cacheusage.Space, error) { return cacheusage.Space{}, errors.New("nope") }

	body := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()
	if want := `<p class="problem">pkgproxy cannot measure the cache: permission denied</p>`; !strings.Contains(body, want) {
		t.Errorf("page lacks %q:\n%s", want, body)
	}

	if strings.Contains(body, "free of") || strings.Contains(body, "<svg") {
		t.Errorf("page shows what it could not measure:\n%s", body)
	}

	cfg.cache = testSetupPageCache(t.Context(), func(context.Context) (*cacheusage.Report, error) {
		return &cacheusage.Report{}, nil
	})

	body = getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()
	if want := "<p>Nothing is cached yet. Its disk has"; !strings.Contains(body, want) {
		t.Errorf("page lacks %q:\n%s", want, body)
	}
}

// realLikeReport is a cache like a real one of about 8 GB: two apt
// archives of 630 and 70 source packages, 59 snaps, 157 Go modules, six
// Docker repositories and four LXD images, about 980 items, sized with
// the long tails real caches have.
func realLikeReport() *cacheusage.Report {
	const mb = 1 << 20

	names := cacheusage.Names{Snaps: map[string]stats.SnapName{}, DockerRepos: map[string]string{}}
	tally := cacheusage.NewTally(names)

	for i, size := range zipfSizes(630, 3300*mb) {
		tally.Add(fmt.Sprintf("apt/objects/deb.debian.org/debian/pool/main/p/pkg%d/pkg%d_1_amd64.deb", i, i), size)
	}

	for i, size := range zipfSizes(70, 600*mb) {
		tally.Add(fmt.Sprintf("apt/objects/archive.ubuntu.com/ubuntu/pool/main/p/pkg%d/pkg%d_1_amd64.deb", i, i), size)
	}

	tally.Add("apt/objects/deb.debian.org/debian/dists/sid/main/binary-amd64/Packages.xz", 150*mb)
	tally.Add("apt/objects/archive.ubuntu.com/ubuntu/dists/noble/main/binary-amd64/Packages.xz", 90*mb)

	for i, size := range zipfSizes(89, 3300*mb) {
		hash := fmt.Sprintf("%096x", i)
		names.Snaps[hash] = stats.SnapName{Name: fmt.Sprintf("snap%d", i%59), Revision: 100 + i}

		tally.Add("snap/objects/sha3-384/"+hash, size)
	}

	for i, size := range zipfSizes(157, 104*mb) {
		tally.Add(fmt.Sprintf("go/objects/example.com/module%d/@v/v1.0.0.zip", i), size)
	}

	for i, size := range zipfSizes(30, 450*mb) {
		digest := fmt.Sprintf("%064x", i)
		names.DockerRepos[digest] = fmt.Sprintf("library/image%d", i%6)

		tally.Add("docker/objects/blobs/sha256/"+digest, size)
	}

	tally.Add("lxd/objects/pkgproxy-ubuntu/server/releases/noble/release-20251015/ubuntu-24.04-server-cloudimg-amd64.squashfs", 280*mb)
	tally.Add("lxd/objects/pkgproxy-ubuntu/server/releases/plucky/release-20251010/ubuntu-25.04-server-cloudimg-amd64.squashfs", 260*mb)
	tally.Add("lxd/objects/pkgproxy-images/images/debian/trixie/amd64/default/20251020_05:24/rootfs.squashfs", 110*mb)
	tally.Add("lxd/objects/pkgproxy-images/images/alpine/3.22/amd64/default/20251020_13:00/rootfs.squashfs", 3*mb)
	tally.Add("stats.json", mb)

	return tally.Report()
}

// zipfSizes returns n sizes summing to about total, the i-th of them
// proportional to 1/i.
func zipfSizes(n int, total int64) []int64 {
	var h float64
	for i := 1; i <= n; i++ {
		h += 1 / float64(i)
	}

	sizes := make([]int64, n)
	for i := range sizes {
		sizes[i] = max(1, int64(float64(total)/(float64(i+1)*h)))
	}

	return sizes
}

// stressReport is a report drawing as many rectangles as cacheusage's
// limits nearly allow: in each kind one group large enough for a leaf
// budget of many leaves, and as many groups too small for leaves as it
// keeps, apt taking most of the cache.
func stressReport() *cacheusage.Report {
	tally := cacheusage.NewTally(cacheusage.Names{})

	for _, kind := range []struct {
		dir           string
		size          int64
		leaves, small int
	}{
		{cacheusage.AptDir, 95 << 30, 400, cacheusage.MaxGroups - 1},
		{cacheusage.GoDir, 1 << 30, 30, cacheusage.MinKindBudget/2 - 1},
		{cacheusage.LxdDir, 1 << 30, 30, cacheusage.MinKindBudget/2 - 1},
		{cacheusage.SnapDir, 1 << 30, 30, cacheusage.MinKindBudget/2 - 1},
		{cacheusage.DockerDir, 1 << 30, 30, cacheusage.MinKindBudget/2 - 1},
	} {
		// Paths giving each object group g and leaf l of its kind.
		path := func(g, l int) string {
			switch kind.dir {
			case cacheusage.AptDir:
				return fmt.Sprintf("apt/objects/host%d/pool/main/p/pkg%d/x.deb", g, l)
			case cacheusage.GoDir:
				return fmt.Sprintf("go/objects/example.com/m%d/@v/v0.0.%d.zip", g, l)
			case cacheusage.LxdDir:
				return fmt.Sprintf("lxd/objects/r/images/os%d/rel/amd64/default/s%d/rootfs", g, l)
			case cacheusage.SnapDir:
				return fmt.Sprintf("snap/objects/sha3-384/%d-%d", g, l)
			}

			return fmt.Sprintf("docker/objects/blobs/sha256/%d-%d", g, l)
		}

		big := kind.size / 10 * 9
		for l := range kind.leaves {
			tally.Add(path(0, l), big/int64(kind.leaves))
		}

		for g := 1; g <= kind.small; g++ {
			tally.Add(path(g, 0), (kind.size-big)/int64(kind.small))
		}
	}

	tally.Add("stats.json", 1<<20)

	return tally.Report()
}

// renderCachePage renders the cache page's HTML for rep.
func renderCachePage(t *testing.T, rep *cacheusage.Report) (*treemapView, string) {
	t.Helper()

	cfg := testSetupPageConfig(t)
	cfg.cache = testSetupPageCache(t.Context(), func(context.Context) (*cacheusage.Report, error) { return rep, nil })

	body := getLocal(t, cfg, cachePagePath, httpheader.Accept, "text/html").Body.String()

	return newTreemapView(t.Context(), rep), body
}

// maxMapRects is the most rectangles cacheusage's limits allow a map:
// see the comment on cacheusage.MapBudget.
const maxMapRects = (3*(cacheusage.MapBudget+6*cacheusage.MinKindBudget))/2 + 12

// TestTreemapViewBounds checks that a map draws within its bounds, with
// no more rectangles than the report's limits allow, and that the page
// stays small: for a real-like cache, and for one at those limits.
func TestTreemapViewBounds(t *testing.T) {
	for _, tc := range []struct {
		name      string
		rep       *cacheusage.Report
		maxRects  int
		maxBytes  int
		minLeaves int
	}{
		// About 240 rectangles and a page of 48 KB.
		{name: "real-like", rep: realLikeReport(), maxRects: 450, maxBytes: 100_000},
		{name: "stress", rep: stressReport(), maxRects: maxMapRects, maxBytes: 200_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, body := renderCachePage(t, tc.rep)

			t.Logf("%d rectangles, %d labels, page of %d bytes", len(m.Rects), len(m.Labels), len(body))

			if len(m.Rects) > tc.maxRects {
				t.Errorf("%d rects, want at most %d", len(m.Rects), tc.maxRects)
			}

			if len(body) > tc.maxBytes {
				t.Errorf("page of %d bytes, want at most %d", len(body), tc.maxBytes)
			}

			for _, r := range m.Rects {
				x, _ := strconv.ParseFloat(r.X, 64)
				y, _ := strconv.ParseFloat(r.Y, 64)
				w, _ := strconv.ParseFloat(r.W, 64)
				h, _ := strconv.ParseFloat(r.H, 64)

				if x < 0 || y < 0 || w <= 0 || h <= 0 || x+w > mapWidth+0.2 || y+h > mapHeight+0.2 {
					t.Errorf("rect %+v is outside the map", r)
				}

				if r.Title == "" {
					t.Errorf("rect %+v has no title", r)
				}
			}

			for _, l := range m.Labels {
				if strings.Count(l.Text, "") > 200 {
					t.Errorf("label %q is too long", l.Text)
				}
			}
		})
	}
}

// TestTreemapView_RealLike checks that a real-like cache shows each
// kind's own largest members: the Go modules beside 7 GB of the rest,
// and more than a handful of the packages of a large archive.
func TestTreemapView_RealLike(t *testing.T) {
	rep := realLikeReport()

	for _, k := range rep.Kinds {
		switch k.Kind {
		case stats.TypeGoMod:
			if len(k.Groups) < cacheusage.MinKindBudget/2 {
				t.Errorf("Go modules: %d groups shown, want at least %d", len(k.Groups), cacheusage.MinKindBudget/2)
			}
		case stats.TypeApt:
			if g := k.Groups[0]; len(g.Leaves) < 50 {
				t.Errorf("%s: %d leaves shown, want at least 50", g.Name, len(g.Leaves))
			}
		case stats.TypeSnap:
			if len(k.Groups) != cacheusage.MaxGroups || k.More.Size*20 > k.Size {
				t.Errorf("snaps: %d shown, %d of %d bytes folded; want %d shown, the rest under 5%%", len(k.Groups), k.More.Size, k.Size, cacheusage.MaxGroups)
			}
		}
	}
}

func TestKindLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    treemap.Rect
		want string
	}{
		{name: "wide", r: treemap.Rect{W: 400, H: 200}, want: "Docker images 4.0 GB"},
		{name: "name only", r: treemap.Rect{W: 120, H: 200}, want: "Docker images"},
		{name: "too narrow", r: treemap.Rect{W: 80, H: 200}},
		{name: "too low", r: treemap.Rect{W: 400, H: 50}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := kindLabel(tc.r, "Docker images", "4.0 GB"); got != tc.want {
				t.Errorf("kindLabel = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestTreemapView_LxdLabel checks that an LXD image is labelled with its
// remote and release, its tooltips keeping the whole path.
func TestTreemapView_LxdLabel(t *testing.T) {
	const group = "pkgproxy-ubuntu/server/releases/noble"

	rep := &cacheusage.Report{Total: 1 << 30, Kinds: []cacheusage.Kind{
		{Kind: stats.TypeLxd, Size: 1 << 30, Groups: []cacheusage.Group{
			{Name: group, Size: 1 << 30, Leaves: []cacheusage.Leaf{{Name: "release-20251015", Size: 1 << 30}}},
		}},
	}}

	m := newTreemapView(t.Context(), rep)

	if !slices.ContainsFunc(m.Labels, func(l treemapLabel) bool { return l.Text == "pkgproxy-ubuntu noble" }) {
		t.Errorf("no label pkgproxy-ubuntu noble in %+v", m.Labels)
	}

	if want := "LXD images › " + group + " › release-20251015: 1.0 GB"; !slices.ContainsFunc(m.Rects, func(r treemapRect) bool { return r.Title == want }) {
		t.Errorf("no rect titled %q in %+v", want, m.Rects)
	}

	if !strings.Contains(m.Desc, "pkgproxy-ubuntu noble 1.0 GB") {
		t.Errorf("desc %q lacks the short name", m.Desc)
	}
}

// TestTreemapViewLabel checks how a group's label is cut to fit.
func TestTreemapViewLabel(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h float64
		want string
	}{
		{name: "fits", w: 200, h: 40, want: "library/postgres"},
		{name: "cut", w: 6 + 9*charWidth, h: 40, want: "library/…"},
		{name: "too little left", w: 6 + 5*charWidth, h: 40},
		{name: "too low", w: 200, h: labelHeight - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &treemapView{}
			m.label(treemap.Rect{W: tc.w, H: tc.h}, "gl", "library/postgres")

			var got string
			if len(m.Labels) > 0 {
				got = m.Labels[0].Text
			}

			if got != tc.want {
				t.Errorf("label %q, want %q", got, tc.want)
			}
		})
	}
}
