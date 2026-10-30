// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/data"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

// setupPagePath is where withSetupPage serves the landing page, and
// setupScriptPrefix is where it serves one shell script per tool, as
// setupScriptPrefix + the "pkgproxyctl setup" subcommand name. See
// docs/design/setup-page.md §20.
const (
	setupPagePath     = "/"
	setupScriptPrefix = "/setup/"
)

// setupPageHandlerName names withSetupPage's routes in the access log (see
// reqlog.SetHandler).
const setupPageHandlerName = "setup-page"

// Media types withSetupPage serves. Scripts are text/plain rather than
// text/x-shellscript so that a browser shows a script for reading before
// it is piped to sh, instead of downloading it.
const (
	htmlContentType = "text/html; charset=utf-8"
	textContentType = "text/plain; charset=utf-8"
)

// setupPageConfig is what withSetupPage needs to know about the daemon:
// the addresses it serves on, and which of its sides are enabled.
type setupPageConfig struct {
	// addr is -addr: the fallback when a request's Host can't be used.
	addr string
	// publicAddr is -public-url's host[:port], used instead of the
	// request's Host when set.
	publicAddr string
	goBasePath string
	docker     bool
	// lxdRemotes is empty when the LXD side, or its HTTPS listener, is
	// disabled: there is no working lxd-remote setup then.
	lxdRemotes  map[string]*url.URL
	lxdBasePath string
	lxdTLSAddr  string
	// offline is the daemon's offline switch, read at each request for
	// the page's notice. Nil shows none.
	offline *offline.Switch
	// version is the daemon's build version, shown in the page's footer
	// so that a visitor reporting a problem can say which build it was.
	version string
	// cache shows local visitors how the cache is doing; nil shows
	// nobody.
	cache *setupPageCache
}

// setupTool is one tool the setup page offers, with its prose already
// translated.
type setupTool struct {
	name  string
	title string
	about string
	// asUser is true for a script that must run as the invoking user,
	// not root: it is piped to sh rather than sudo sh.
	asUser bool
	// script returns the script for a client reaching pkgproxy at addr.
	script func(addr string, undo bool) []string
}

// tools returns the tools a visitor can set up from another machine, in
// the order "pkgproxyctl setup" lists them. "setup lxd" and "setup
// snapcraft" are absent: their scripts call pkgproxy's local admin socket
// (gitlab.com/zygoon/pkgproxy#51).
func (cfg *setupPageConfig) tools(ctx context.Context) []setupTool {
	tools := []setupTool{
		{
			name:  aptSetupSubcommandName,
			title: aptSetupSubcommandName,
			about: l10n.D.Tr(ctx, "Cache apt packages and indexes on Debian and Ubuntu machines. Sources using HTTPS keep working, but pass through uncached."),
			script: func(addr string, undo bool) []string {
				return aptScript(proxyBaseURL(addr), undo)
			},
		},
		{
			name:  snapSetupSubcommandName,
			title: snapSetupSubcommandName,
			about: l10n.D.Tr(ctx, "Cache snaps and assertions from the Snap Store. This restarts snapd."),
			script: func(addr string, undo bool) []string {
				return snapScript(proxyBaseURL(addr), undo)
			},
		},
		{
			name:   goSetupSubcommandName,
			title:  "Go",
			about:  l10n.D.Tr(ctx, "Cache Go modules by setting GOPROXY for your user. Run it as yourself, not as root."),
			asUser: true,
			script: func(addr string, undo bool) []string {
				return goScript(goProxyURL(addr, cfg.goBasePath), undo)
			},
		},
	}

	if cfg.docker {
		tools = append(tools, setupTool{
			name:  dockerSetupSubcommandName,
			title: "Docker",
			about: l10n.D.Tr(ctx, "Use this proxy as a Docker Hub mirror. This restarts the Docker daemon."),
			script: func(addr string, undo bool) []string {
				return dockerScript(ctx, dockerMirrorURL(addr), undo)
			},
		})
	}

	if len(cfg.lxdRemotes) > 0 && cfg.lxdTLSAddr != offSentinel {
		tools = append(tools, setupTool{
			name:   lxdRemoteSetupSubcommandName,
			title:  "LXD",
			about:  l10n.D.Tr(ctx, "Fetch LXD images through this proxy, by pointing your lxc image remotes at it and trusting its certificate. Run it as yourself, not as root."),
			asUser: true,
			script: func(addr string, undo bool) []string {
				base, _ := lxdRemoteBaseURL(addr, cfg.lxdTLSAddr)

				return lxdRemoteInstructionLines(ctx, base, cfg.lxdBasePath, lxdCertDownloadURL(addr), cfg.lxdRemotes, undo)
			},
		})
	}

	return tools
}

// withSetupPage serves, ahead of next, a page telling a visitor how to use
// this pkgproxy from their own machine, the shell scripts that page pipes
// to sh, and to a local visitor the cache page. Only the exact path "/",
// paths under "/setup/" and, for a local visitor, cachePagePath are
// taken, and only for GET and HEAD; everything else, including any
// forward-proxy request and anyone else's request for the cache page,
// goes to next: to the gateway, which answers 404, as for any path it
// does not know.
func withSetupPage(next http.Handler, cfg *setupPageConfig) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		isForwardProxyShaped := r.Method == http.MethodConnect || r.URL.Host != ""
		if isForwardProxyShaped || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
			next.ServeHTTP(w, r)
			return
		}

		name, isScript := strings.CutPrefix(r.URL.Path, setupScriptPrefix)
		isCachePage := r.URL.Path == cachePagePath

		if !isScript && !isCachePage && r.URL.Path != setupPagePath {
			next.ServeHTTP(w, r)
			return
		}

		// What the cache holds is for a local visitor only. Anyone else
		// asking for the cache page gets what any unknown path gets.
		isLocal := !isScript && cfg.cache != nil && cfg.cache.isLocal(r)
		if isCachePage && !isLocal {
			next.ServeHTTP(w, r)
			return
		}

		reqlog.SetHandler(r, setupPageHandlerName)

		// The locale lives only in this context, which renders the
		// response and is never logged with: per
		// gitlab.com/zygoon/pkgproxy#28, a request context carrying the
		// client's locale would put log lines in the client's language.
		locale := l10n.AcceptLanguage(r.Header.Get(httpheader.AcceptLanguage))
		ctx := i18n.WithLocale(r.Context(), locale)

		h := w.Header()
		h.Set(httpheader.Vary, httpheader.Accept+", "+httpheader.AcceptLanguage+", Host")
		h.Set(httpheader.CacheControl, "no-cache")
		h.Set(httpheader.ContentLanguage, locale.String())

		addr := cfg.clientAddr(r)

		if isScript {
			cfg.serveScript(ctx, w, r, addr, name)
			return
		}

		if isLocal {
			// Answers with the cache's figures are for this visitor only.
			h.Set(httpheader.CacheControl, "no-store")
		}

		html := prefersHTML(r.Header.Get(httpheader.Accept))
		if html {
			h.Set(httpheader.ContentType, htmlContentType)
		} else {
			h.Set(httpheader.ContentType, textContentType)
		}

		if isCachePage {
			page := cfg.cachePage(ctx, addr)
			if html {
				_ = setupPageTemplates.ExecuteTemplate(w, cachePageTemplateName, page)
			} else {
				_, _ = page.guide().WriteTo(w)
			}

			return
		}

		page := cfg.page(ctx, addr)

		if isLocal {
			// The address this visitor used, not -public-url's, which
			// may not work from this machine (as in §20.5).
			local := cfg.addr
			if isPlainHostPort(r.Host) {
				local = r.Host
			}

			page.Cache = cfg.cache.summary(ctx, proxyBaseURL(local))
		}

		if html {
			_ = setupPageTemplates.ExecuteTemplate(w, setupPageTemplateName, page)
		} else {
			_, _ = page.guide().WriteTo(w)
		}
	})
}

// serveScript writes the named tool's script, or its undo script when the
// query has a true undo parameter (as in "?undo=1").
func (cfg *setupPageConfig) serveScript(ctx context.Context, w http.ResponseWriter, r *http.Request, addr, name string) {
	for _, tool := range cfg.tools(ctx) {
		if tool.name != name {
			continue
		}

		undo, _ := strconv.ParseBool(r.URL.Query().Get(undoFlagName))

		w.Header().Set(httpheader.ContentType, textContentType)

		_, _ = w.Write([]byte("#!/bin/sh\n"))
		printScript(w, tool.script(addr, undo))

		return
	}

	http.NotFound(w, r)
}

// clientAddr returns the host[:port] a visitor reaches pkgproxy at, for
// use in place of -addr when deriving the URLs the page and scripts
// embed: -public-url's if set, otherwise the request's Host when it is a
// plain host name or IP address with an optional port, otherwise -addr.
// The Host check matters: the result ends up in shell commands.
func (cfg *setupPageConfig) clientAddr(r *http.Request) string {
	if cfg.publicAddr != "" {
		return cfg.publicAddr
	}

	if isPlainHostPort(r.Host) {
		return r.Host
	}

	return cfg.addr
}

// isPlainHostPort reports whether s is a DNS name, an IPv4 address or a
// bracketed IPv6 address (without a zone), optionally followed by a port:
// nothing that needs quoting in a URL or a shell command.
func isPlainHostPort(s string) bool {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		host, port = s, ""
	} else if port == "" {
		return false
	}

	if port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return false
		}
	}

	// net.SplitHostPort strips the brackets around an IPv6 address
	// followed by a port, but not around one without a port; only s
	// says for certain whether they were there.
	if strings.HasPrefix(s, "[") {
		host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
		ip, err := netip.ParseAddr(host)

		return err == nil && ip.Is6() && !ip.Is4In6() && ip.Zone() == ""
	}

	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Is4()
	}

	return isDNSName(host)
}

// isDNSName reports whether s is a host name of letters, digits and
// hyphens, in dot-separated labels of 1 to 63 characters that neither
// start nor end with a hyphen.
func isDNSName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}

	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}

		for _, c := range label {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}

	return true
}

// prefersHTML reports whether an Accept header ranks text/html above
// text/plain: true for a browser, false for curl's default "*/*" and for
// no header at all.
func prefersHTML(accept string) bool {
	var htmlQ, textQ float64

	for _, part := range strings.Split(accept, ",") {
		mediaType, params, err := mime.ParseMediaType(strings.TrimSpace(part))
		if err != nil {
			continue
		}

		q := 1.0

		if s, ok := params["q"]; ok {
			if v, err := strconv.ParseFloat(s, 64); err == nil {
				q = v
			}
		}

		switch mediaType {
		case "text/html":
			htmlQ = max(htmlQ, q)
		case "text/plain":
			textQ = max(textQ, q)
		}
	}

	return htmlQ > 0 && htmlQ > textQ
}

// setupPage is the content of the landing page, rendered either as HTML
// (the "setuppage" template) or as plain text (guide).
type setupPage struct {
	Icon   template.URL
	Lang   string
	Base   string
	Intro  string
	Trust  string
	Copy   string
	Copied string
	// Notice says that pkgproxy is refusing some or all upstreams; nil
	// when it is not.
	Notice *setupPageNotice
	// Cache is one line on the cache, linking to the cache page, for a
	// local visitor only; nil for anyone else.
	Cache *cacheSummary
	Tools []setupPageTool
	// Version is the footer's build version, or empty for no footer.
	Version string
}

// setupPageNotice tells a visitor that pkgproxy is not contacting some or
// all of its upstream servers right now, so that what it has not cached
// fails. See docs/design/setup-page.md §20.6.
type setupPageNotice struct {
	Text string
	// Upstreams has one line per upstream host left alone, with when it
	// is tried again.
	Upstreams []string
	Action    string
}

// offlineNotice returns the notice for the switch's state now, or nil
// while nothing is refused. In the mode "store-overloaded" a notice shows
// only while some breaker is not closed. The upstream hosts are shown,
// and nothing else of the requests that opened their breakers: they are
// what a visitor needs to tell whether their own tools are affected.
func offlineNotice(ctx context.Context, sw *offline.Switch) *setupPageNotice {
	if sw == nil {
		return nil
	}

	state := sw.State()
	if !state.Refusing() {
		return nil
	}

	notice := &setupPageNotice{
		Action: l10n.D.Tr(ctx, "Try again later or, if you need something now, undo the setup below to download directly."),
	}

	switch {
	case state.Automatic == offline.AutomaticAirplaneMode:
		notice.Text = l10n.D.Tr(ctx, "This pkgproxy is offline because of airplane mode on the machine it runs on: it serves only what it has already cached and contacts no upstream server. Anything else fails until airplane mode is turned off.")

		return notice
	case state.Automatic != "":
		notice.Text = l10n.D.Tr(ctx, "This pkgproxy is offline because the machine it runs on has no network: it serves only what it has already cached and contacts no upstream server. Anything else fails until that machine is online again.")

		return notice
	case state.Mode == offline.ModeOffline.String():
		notice.Text = l10n.D.Tr(ctx, "This pkgproxy is in the offline mode \"offline\": it serves only what it has already cached and contacts no upstream server. Anything else fails until whoever runs it switches it back.")

		return notice
	}

	notice.Text = l10n.D.Tr(ctx, "This pkgproxy is leaving some upstream servers alone for now, because they recently failed or asked it to slow down. What it has cached from them is still served; anything else from them fails until the next attempt:")

	for _, u := range state.Upstreams {
		line := fmt.Sprintf(l10n.D.Tr(ctx, "%s: being tried again now"), u.Host)
		if u.State == offline.UpstreamOpen {
			line = fmt.Sprintf(l10n.D.Tr(ctx, "%s: next attempt in %d s"), u.Host, u.RetryInSeconds)
		}

		notice.Upstreams = append(notice.Upstreams, line)
	}

	return notice
}

// setupPageTool is one tool's section of setupPage.
type setupPageTool struct {
	ID          string
	Title       string
	About       string
	RunLabel    string
	Run         string
	UndoLabel   string
	Undo        string
	ManualLabel string
	Manual      string
	ManualUndo  string
}

// page returns the landing page for a visitor reaching pkgproxy at addr.
func (cfg *setupPageConfig) page(ctx context.Context, addr string) *setupPage {
	base := proxyBaseURL(addr)
	locale, _ := i18n.LocaleFromContext(ctx)

	page := &setupPage{
		Icon:    setupPageIcon,
		Lang:    locale.String(),
		Base:    base,
		Intro:   l10n.D.Tr(ctx, "This is pkgproxy, a caching proxy for software packages. To use it from your machine, run the command for each tool you use."),
		Trust:   l10n.D.Tr(ctx, "Each command downloads a short shell script over plain HTTP and runs it. That trusts the network between you and this proxy, just as using the proxy does. To read a script first, open its address in a browser."),
		Copy:    l10n.D.Tr(ctx, "Copy"),
		Copied:  l10n.D.Tr(ctx, "Copied"),
		Notice:  offlineNotice(ctx, cfg.offline),
		Version: cfg.version,
	}

	for _, tool := range cfg.tools(ctx) {
		pipe, manualLabel := " | sudo sh", l10n.D.Tr(ctx, "Or run the same commands yourself, as root:")
		if tool.asUser {
			pipe, manualLabel = " | sh", l10n.D.Tr(ctx, "Or run the same commands yourself:")
		}

		scriptURL := base + setupScriptPrefix + tool.name

		page.Tools = append(page.Tools, setupPageTool{
			ID:          tool.name,
			Title:       tool.title,
			About:       tool.about,
			RunLabel:    l10n.D.Tr(ctx, "To set it up, run:"),
			Run:         "curl -fsSL " + shellQuote(scriptURL) + pipe,
			UndoLabel:   l10n.D.Tr(ctx, "To undo it, run:"),
			Undo:        "curl -fsSL " + shellQuote(scriptURL+"?"+undoFlagName+"=1") + pipe,
			ManualLabel: manualLabel,
			Manual:      strings.Join(tool.script(addr, false), "\n"),
			ManualUndo:  strings.Join(tool.script(addr, true), "\n"),
		})
	}

	return page
}

// guide returns the plain-text rendering of page.
func (page *setupPage) guide() *guide {
	g := &guide{}
	g.para("pkgproxy " + page.Base)
	g.para(page.Intro)

	if c := page.Cache; c != nil {
		text := c.Text
		if c.Link != "" {
			text += " " + strings.TrimSuffix(c.Link, ".") + ": " + c.URL
		}

		g.para(text)
	}

	if n := page.Notice; n != nil {
		g.para(n.Text)

		if len(n.Upstreams) > 0 {
			g.code(n.Upstreams...)
		}

		g.para(n.Action)
	}

	g.para(page.Trust)

	for _, tool := range page.Tools {
		g.section()
		g.para(tool.Title + ": " + tool.About)
		g.para(tool.RunLabel)
		g.code(tool.Run)
		g.para(tool.ManualLabel)
		g.code(tool.Manual)
		g.para(tool.UndoLabel)
		g.code(tool.Undo)
		g.para(tool.ManualLabel)
		g.code(tool.ManualUndo)
	}

	return g
}

// setupPageIcon is the application icon as a data: URI, so that the page
// stays self-contained (see setuppage.html.tmpl) and needs no route of its
// own for it. template.URL marks it as safe: html/template would otherwise
// replace a data: URI in src or href with "#ZgotmplZ".
var setupPageIcon = template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString(data.Icon))

// The pages' HTML templates: setupPageTemplateName renders setupPage and
// cachePageTemplateName cachePage, sharing the "style" template.
const (
	setupPageTemplateName = "setuppage"
	cachePageTemplateName = "cachepage"
)

var (
	//go:embed setuppage.html.tmpl
	setupPageHTML string
	//go:embed cachepage.html.tmpl
	cachePageHTML string
)

var setupPageTemplates = template.Must(template.Must(template.New(setupPageTemplateName).Parse(setupPageHTML)).New(cachePageTemplateName).Parse(cachePageHTML))

// httpScheme is the only scheme -public-url accepts: every URL the setup
// page hands out is plain HTTP.
const httpScheme = "http"

// publicURLFlag is -public-url: the http://host[:port] base URL visitors
// reach this pkgproxy at, overriding each request's Host on the setup
// page. Checked when set, so -check-config and PKGPROXY_PUBLIC_URL reject
// a bad value up front.
type publicURLFlag struct {
	// addr is the URL's host[:port]; empty when the flag is unset.
	addr string
}

func (f *publicURLFlag) String() string {
	if f == nil || f.addr == "" {
		return ""
	}

	return httpScheme + "://" + f.addr
}

func (f *publicURLFlag) Set(s string) error {
	if s == "" {
		f.addr = ""

		return nil
	}

	u, err := url.Parse(s)
	if err != nil || u.Scheme != httpScheme || u.User != nil || (u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || !isPlainHostPort(u.Host) {
		return l10n.D.Errorf("cannot use %q as the public URL: it must look like http://host or http://host:port, with no path", s)
	}

	f.addr = u.Host

	return nil
}
