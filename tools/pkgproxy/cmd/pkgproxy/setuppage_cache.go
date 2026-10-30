// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/cacheusage"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/stats"
	"gitlab.com/zygoon/pkgproxy/internal/treemap"
)

// cachePagePath is where withSetupPage serves the cache page, to local
// visitors only. It is under /pkgproxy/, pkgproxy's own part of the URL
// space (gitlab.com/zygoon/pkgproxy#75): no client protocol uses it, and
// no -go-base-path or -lxd-base-path is likely to.
const cachePagePath = "/pkgproxy/cache"

// setupPageCache is what the setup and cache pages need to show local
// visitors how the cache is doing. See docs/design/setup-page.md §20.7.
type setupPageCache struct {
	monitor *cacheusage.Monitor
	// dir is -cache-dir, whose file system's free space is shown.
	dir string
	// space measures the free space of dir's file system.
	space func(dir string) (cacheusage.Space, error)
	// saved returns the downloads the cache saved, by kind, and metadata
	// the bytes of metadata it served, which saved little.
	saved    func() map[string]int64
	metadata func() int64
	// ownAddrs returns this machine's addresses, and hostname its name.
	ownAddrs func() []netip.Addr
	hostname func() (string, error)
}

// newSetupPageCache returns what shows local visitors the cache in dir,
// with names and savings from recorder, measured in the background under
// ctx.
func newSetupPageCache(ctx context.Context, dir string, recorder *stats.Recorder) *setupPageCache {
	scan := func(ctx context.Context) (*cacheusage.Report, error) {
		return cacheusage.Scan(ctx, dir, cacheusage.Names{Snaps: recorder.SnapNames(), DockerRepos: recorder.DockerRepos()})
	}

	return &setupPageCache{
		monitor:  cacheusage.NewMonitor(ctx, scan),
		dir:      dir,
		space:    cacheusage.DiskSpace,
		saved:    recorder.BytesSaved,
		metadata: recorder.MetadataServed,
		ownAddrs: interfaceAddrs,
		hostname: os.Hostname,
	}
}

// interfaceAddrs returns the addresses of this machine's network
// interfaces.
func interfaceAddrs() []netip.Addr {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}

	out := make([]netip.Addr, 0, len(addrs))

	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(ipnet.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}

	return out
}

// forwardingHeaders are the header fields a reverse proxy adds: a request
// carrying any of them came from somewhere else, whatever its remote
// address says.
var forwardingHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip"}

// isLocal reports whether r comes from this machine, to whom the page may
// show what the cache holds: it reveals what the machine downloads, which
// any local user can already read from the stats socket, but nobody else.
// That is a request over TCP (never over a UNIX socket listener, which VM
// guests and other snaps reach), from a loopback address or one of this
// machine's own, without the header fields of a reverse proxy, for a Host
// that is an IP address, localhost or this machine's name: a web page
// that points a name of its own at 127.0.0.1 (DNS rebinding) must not be
// able to read it.
func (c *setupPageCache) isLocal(r *http.Request) bool {
	for _, h := range forwardingHeaders {
		if _, ok := r.Header[h]; ok {
			return false
		}
	}

	if la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		if _, isTCP := la.(*net.TCPAddr); !isTCP {
			return false
		}
	}

	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return false
	}

	ip := remote.Addr().Unmap().WithZone("")
	if !ip.IsLoopback() && !c.isOwnAddr(ip) {
		return false
	}

	return c.isLocalHost(r.Host)
}

func (c *setupPageCache) isOwnAddr(ip netip.Addr) bool {
	for _, a := range c.ownAddrs() {
		if a.WithZone("") == ip {
			return true
		}
	}

	return false
}

// isLocalHost reports whether hostport, a Host header, names this machine
// in a way no other web site's name can: an IP address, localhost, or its
// host name.
func (c *setupPageCache) isLocalHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}

	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" {
		return false
	}

	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}

	host = strings.TrimSuffix(host, ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}

	name, err := c.hostname()

	return err == nil && name != "" && strings.EqualFold(host, name)
}

// cacheSummary is the setup page's one line about the cache, for a local
// visitor, linking to the cache page.
type cacheSummary struct {
	Text string
	// Link is the text of the link to the cache page; empty for no link.
	// The HTML links to its Path, the plain text names its URL.
	Link string
	Path string
	URL  string
}

// summary returns the setup page's line about the cache, for a request
// with ctx (carrying the visitor's locale) reaching pkgproxy at base,
// waiting briefly for a measurement in progress.
func (c *setupPageCache) summary(ctx context.Context, base string) *cacheSummary {
	st := c.monitor.Status(ctx)
	sum := &cacheSummary{Link: l10n.D.Tr(ctx, "See what is cached."), Path: cachePagePath, URL: base + cachePagePath}

	switch rep := st.Report; {
	case rep == nil && st.Err != nil:
		sum.Text = l10n.D.Tr(ctx, "pkgproxy cannot measure the cache.")
	case rep == nil:
		sum.Text = l10n.D.Tr(ctx, "pkgproxy is measuring the cache.")
	case rep.Total == 0:
		sum.Text, sum.Link = nothingCached(ctx), ""
	default:
		sum.Text = fmt.Sprintf(l10n.D.Tr(ctx, "The cache takes %s."), formatBytes(rep.Total))
		if space, err := c.space(c.dir); err == nil && space.Total > 0 {
			sum.Text = fmt.Sprintf(l10n.D.Tr(ctx, "The cache takes %s; its disk has %s free."), formatBytes(rep.Total), formatBytes(space.Free))
		}
	}

	return sum
}

// cachePage is the content of the cache page, rendered either as HTML
// (the "cachepage" template) or as plain text (guide).
type cachePage struct {
	Icon  template.URL
	Lang  string
	Base  string
	Title string
	// Back is the text of the link back to the setup page.
	Back    string
	Cache   *setupPageCacheView
	Version string
}

// cachePage returns the cache page for a visitor reaching pkgproxy at
// addr.
func (cfg *setupPageConfig) cachePage(ctx context.Context, addr string) *cachePage {
	locale, _ := i18n.LocaleFromContext(ctx)
	v := cfg.cache.view(ctx)

	return &cachePage{
		Icon:    setupPageIcon,
		Lang:    locale.String(),
		Base:    proxyBaseURL(addr),
		Title:   v.Heading,
		Back:    l10n.D.Tr(ctx, "Set up a machine"),
		Cache:   v,
		Version: cfg.version,
	}
}

// guide returns the plain-text rendering of page.
func (page *cachePage) guide() *guide {
	g := &guide{}
	g.para("pkgproxy " + page.Base)
	page.Cache.guide(g)

	return g
}

// setupPageCacheView is the cache page's content, translated.
type setupPageCacheView struct {
	Heading  string
	Usage    string
	Space    string
	Saved    string
	Measured string
	Problem  string
	Map      *treemapView
	// Table is the per-kind breakdown: the map's legend and its text
	// alternative.
	KindHeader  string
	SizeHeader  string
	SavedHeader string
	Rows        []cacheRow
}

// cacheRow is one kind's row of the table.
type cacheRow struct {
	Class string
	Name  string
	Size  string
	Saved string
}

// view returns the cache page's content for a request with ctx (carrying the
// visitor's locale), waiting briefly for a measurement in progress.
func (c *setupPageCache) view(ctx context.Context) *setupPageCacheView {
	st := c.monitor.Status(ctx)
	saved := c.saved()

	v := &setupPageCacheView{
		Heading:     l10n.D.Tr(ctx, "Cache"),
		KindHeader:  l10n.D.Tr(ctx, "Kind"),
		SizeHeader:  l10n.D.Tr(ctx, "On disk"),
		SavedHeader: l10n.D.Tr(ctx, "Downloads saved"),
	}

	if space, err := c.space(c.dir); err == nil && space.Total > 0 {
		v.Space = fmt.Sprintf(l10n.D.Tr(ctx, "Its disk has %s free of %s."), formatBytes(space.Free), formatBytes(space.Total))
	}

	var totalSaved int64
	for _, n := range saved {
		totalSaved += n
	}

	var lines []string

	if totalSaved > 0 {
		lines = append(lines, fmt.Sprintf(l10n.D.Tr(ctx, "Serving from the cache has saved %s of downloads."), formatBytes(totalSaved)))
	}

	if n := c.metadata(); n > 0 {
		// TRANSLATORS: %s is a size, such as 12.0 MB. Indexes and other
		// metadata say what packages, modules or images there are; they
		// change, so pkgproxy checks them with the internet as they age.
		lines = append(lines, fmt.Sprintf(l10n.D.Tr(ctx, "Indexes and other metadata served from the cache came to %s; they do not count as downloads saved."), formatBytes(n)))
	}

	v.Saved = strings.Join(lines, " ")

	if st.Err != nil {
		v.Problem = fmt.Sprintf(l10n.D.Tr(ctx, "pkgproxy cannot measure the cache: %s"), l10n.D.LocalizedError(ctx, st.Err))
	}

	rep := st.Report
	if rep == nil {
		if st.Measuring {
			v.Measured = l10n.D.Tr(ctx, "pkgproxy is measuring the cache. Reload the page in a moment to see what is cached.")
		}

		return v
	}

	// The sizes are as of the last walk of the cache, unlike the
	// downloads saved, counted as they happen: say how old they are, and
	// that newer ones are coming.
	v.Measured = measuredAgo(ctx, st.Age)
	if st.Measuring {
		v.Measured += " " + l10n.D.Tr(ctx, "pkgproxy is measuring them again: reload the page in a moment to see the new sizes.")
	}

	if rep.Total == 0 {
		v.Usage = nothingCached(ctx)

		return v
	}

	v.Usage = fmt.Sprintf(l10n.D.Tr(ctx, "The cache takes %s on disk."), formatBytes(rep.Total))

	for _, k := range rep.Kinds {
		row := cacheRow{Class: kindClass(k.Kind), Name: kindName(ctx, k.Kind), Size: formatBytes(k.Size)}
		if n := saved[k.Kind]; n > 0 {
			row.Saved = formatBytes(n)
		}

		v.Rows = append(v.Rows, row)
	}

	v.Map = newTreemapView(ctx, rep)

	return v
}

// nothingCached says that the cache is empty.
func nothingCached(ctx context.Context) string {
	return l10n.D.Tr(ctx, "Nothing is cached yet.")
}

// measuredAgo says how long ago the sizes were measured.
func measuredAgo(ctx context.Context, age time.Duration) string {
	switch {
	case age < time.Minute:
		return l10n.D.Tr(ctx, "Sizes measured just now.")
	case age < time.Hour:
		n := int(age / time.Minute)

		return fmt.Sprintf(l10n.D.TrN(ctx, "Sizes measured %d minute ago.", "Sizes measured %d minutes ago.", n), n)
	case age < 48*time.Hour:
		n := int(age / time.Hour)

		return fmt.Sprintf(l10n.D.TrN(ctx, "Sizes measured %d hour ago.", "Sizes measured %d hours ago.", n), n)
	default:
		n := int(age / (24 * time.Hour))

		return fmt.Sprintf(l10n.D.TrN(ctx, "Sizes measured %d day ago.", "Sizes measured %d days ago.", n), n)
	}
}

// kindName is the name the page gives a kind of download.
func kindName(ctx context.Context, kind string) string {
	switch kind {
	case stats.TypeApt, stats.TypeSnap:
		return kind // the names of the tools, as the setup sections say
	case stats.TypeGoMod:
		return l10n.D.Tr(ctx, "Go modules")
	case stats.TypeLxd:
		return l10n.D.Tr(ctx, "LXD images")
	case stats.TypeDocker:
		return l10n.D.Tr(ctx, "Docker images")
	}

	return l10n.D.Tr(ctx, "Other pkgproxy data")
}

// kindClass is the CSS class that colours a kind, in the map and the
// table.
func kindClass(kind string) string {
	switch kind {
	case stats.TypeApt, stats.TypeSnap, stats.TypeGoMod, stats.TypeLxd, stats.TypeDocker:
		return "k-" + kind
	}

	return "k-other"
}

// labelName is the name a group or leaf without one of its own is shown
// with.
func labelName(ctx context.Context, name string, label cacheusage.Label) string {
	switch label {
	case cacheusage.LabelIndexes:
		return l10n.D.Tr(ctx, "package indexes")
	case cacheusage.LabelUnknownSnap:
		return l10n.D.Tr(ctx, "snaps of unknown name")
	case cacheusage.LabelSnapMetadata:
		return l10n.D.Tr(ctx, "store metadata")
	case cacheusage.LabelUnknownRepo:
		return l10n.D.Tr(ctx, "unknown repositories")
	case cacheusage.LabelRegistryMetadata:
		return l10n.D.Tr(ctx, "manifests and tags")
	case cacheusage.LabelOther:
		return l10n.D.Tr(ctx, "other pkgproxy data")
	case cacheusage.NoLabel:
	}

	return name
}

func moreName(ctx context.Context, n int) string {
	return fmt.Sprintf(l10n.D.TrN(ctx, "%d more item", "%d more items", n), n)
}

// The treemap's coordinate space (its viewBox), and the spacing within
// it: the gap around each kind and each group, and the strip at the top
// of a kind for its name, drawn only when the kind is large enough.
const (
	mapWidth     = 1000
	mapHeight    = 500
	kindGap      = 2
	groupGap     = 1
	kindStrip    = 18
	minStripArea = 90 * 45
	labelHeight  = 15
	labelPadding = 6
	// charWidth and kindCharWidth are the widths of a character of the
	// 12px label font, roughly, and of its bold.
	charWidth     = 7
	kindCharWidth = 7.5
)

// treemapView is the cache treemap, as SVG elements.
type treemapView struct {
	Width, Height int
	Title, Desc   string
	Rects         []treemapRect
	Labels        []treemapLabel
}

type treemapRect struct {
	X, Y, W, H string
	Class      string
	Title      string
}

type treemapLabel struct {
	X, Y  string
	Class string
	Text  string
}

func coord(f float64) string {
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func (m *treemapView) rect(r treemap.Rect, class, title string) {
	if r.W <= 0 || r.H <= 0 {
		return
	}

	m.Rects = append(m.Rects, treemapRect{X: coord(r.X), Y: coord(r.Y), W: coord(r.W), H: coord(r.H), Class: class, Title: title})
}

// minCutLabel is the fewest characters a label cut to fit keeps: "li…"
// says nothing the tooltip does not say better.
const minCutLabel = 6

// label adds text at the top left of r, cut to fit r's width, when r is
// large enough to hold enough of it.
func (m *treemapView) label(r treemap.Rect, class, text string) {
	if r.H < labelHeight {
		return
	}

	fit := int((r.W - labelPadding) / charWidth)
	if utf8.RuneCountInString(text) > fit {
		if fit-1 < minCutLabel {
			return
		}

		text = string([]rune(text)[:fit-1]) + "…"
	}

	m.Labels = append(m.Labels, treemapLabel{X: coord(r.X + 3), Y: coord(r.Y + 12), Class: class, Text: text})
}

// mapItem is one rectangle to lay out: a group, a leaf, or the rest.
type mapItem struct {
	// name is what the map writes on it, and full what its tooltip
	// calls it, when that is longer.
	name, full string
	size       int64
	leaves     []mapItem
}

// tooltipName is what it is called in tooltips.
func (it mapItem) tooltipName() string {
	if it.full != "" {
		return it.full
	}

	return it.name
}

// newTreemapView lays rep out as a treemap: one rectangle per kind,
// divided into its groups, divided into their leaves, each coloured by
// kind, with the group names written on them where they fit. Every
// rectangle has a title (a tooltip) saying what it is and how large.
func newTreemapView(ctx context.Context, rep *cacheusage.Report) *treemapView {
	m := &treemapView{Width: mapWidth, Height: mapHeight, Title: l10n.D.Tr(ctx, "What fills the cache")}

	sizes := make([]float64, len(rep.Kinds))
	for i, k := range rep.Kinds {
		sizes[i] = float64(k.Size)
	}

	var desc []string

	for i, kr := range treemap.Squarify(treemap.Rect{W: mapWidth, H: mapHeight}, sizes) {
		k := rep.Kinds[i]
		kname := kindName(ctx, k.Kind)
		class := kindClass(k.Kind)
		items := kindItems(ctx, k)

		desc = append(desc, kindDesc(ctx, kname, k, items))

		kr = kr.Inset(kindGap)
		m.rect(kr, "kind "+class, kname+": "+formatBytes(k.Size))

		inner := kr

		if text := kindLabel(kr, kname, formatBytes(k.Size)); text != "" {
			m.Labels = append(m.Labels, treemapLabel{X: coord(kr.X + 3), Y: coord(kr.Y + 12), Class: "kl", Text: text})
			inner = treemap.Rect{X: kr.X, Y: kr.Y + kindStrip, W: kr.W, H: kr.H - kindStrip}
		}

		m.groups(inner, class, kname, items)
	}

	m.Desc = strings.Join(desc, " ")

	return m
}

// kindLabel returns the label of a kind drawn in r: its name and size,
// or its name alone when both do not fit, never cut (the tooltip and the
// table give the size), or nothing for a kind too small for a label.
func kindLabel(r treemap.Rect, kname, size string) string {
	if r.W*r.H < minStripArea || r.H <= 3*kindStrip {
		return ""
	}

	fits := func(s string) bool {
		return float64(utf8.RuneCountInString(s))*kindCharWidth <= r.W-labelPadding
	}

	if text := kname + " " + size; fits(text) {
		return text
	}

	if fits(kname) {
		return kname
	}

	return ""
}

// kindItems returns k's groups as items to lay out, the rest last.
func kindItems(ctx context.Context, k cacheusage.Kind) []mapItem {
	items := make([]mapItem, 0, len(k.Groups)+1)

	for _, g := range k.Groups {
		it := mapItem{name: labelName(ctx, g.Name, g.Label), size: g.Size}
		if k.Kind == stats.TypeLxd && g.Label == cacheusage.NoLabel {
			// "pkgproxy-ubuntu noble", not the image's whole path.
			it.name, it.full = cacheusage.LxdShortName(g.Name), g.Name
		}

		for _, l := range g.Leaves {
			it.leaves = append(it.leaves, mapItem{name: labelName(ctx, l.Name, l.Label), size: l.Size})
		}

		if g.More.Count > 0 && len(it.leaves) > 0 {
			it.leaves = append(it.leaves, mapItem{name: moreName(ctx, g.More.Count), size: g.More.Size})
		}

		items = append(items, it)
	}

	if k.More.Count > 0 {
		items = append(items, mapItem{name: moreName(ctx, k.More.Count), size: k.More.Size})
	}

	return items
}

// kindDesc describes a kind and its largest groups in a sentence, for
// the map's text alternative.
func kindDesc(ctx context.Context, kname string, k cacheusage.Kind, items []mapItem) string {
	var parts []string

	for i, it := range items {
		if i == 3 {
			break
		}

		parts = append(parts, it.name+" "+formatBytes(it.size))
	}

	return fmt.Sprintf(l10n.D.Tr(ctx, "%s, %s in all; the largest: %s."), kname, formatBytes(k.Size), strings.Join(parts, ", "))
}

// groups lays items out in r, and their leaves within them.
func (m *treemapView) groups(r treemap.Rect, class, kname string, items []mapItem) {
	sizes := make([]float64, len(items))
	for i, it := range items {
		sizes[i] = float64(it.size)
	}

	type labelled struct {
		r    treemap.Rect
		text string
	}

	var labels []labelled

	for i, gr := range treemap.Squarify(r, sizes) {
		it := items[i]
		gr = gr.Inset(groupGap)
		shade := " s" + strconv.Itoa(i%2)
		path := kname + " › " + it.tooltipName()
		title := path + ": " + formatBytes(it.size)

		if len(it.leaves) == 0 {
			m.rect(gr, "leaf "+class+shade, title)
		} else {
			lsizes := make([]float64, len(it.leaves))
			for j, l := range it.leaves {
				lsizes[j] = float64(l.size)
			}

			for j, lr := range treemap.Squarify(gr, lsizes) {
				l := it.leaves[j]
				m.rect(lr.Inset(0.5), "leaf "+class+shade, path+" › "+l.name+": "+formatBytes(l.size))
			}
		}

		labels = append(labels, labelled{gr, it.name})
	}

	// Labels go after every rectangle of the kind, so none is hidden.
	for _, l := range labels {
		m.label(l.r, "gl", l.text)
	}
}

// guide adds the plain-text rendering of v, if any, to g: the summary and
// one line per kind, without the map.
func (v *setupPageCacheView) guide(g *guide) {
	if v == nil {
		return
	}

	var summary []string

	for _, s := range []string{v.Usage, v.Space, v.Saved, v.Measured, v.Problem} {
		if s != "" {
			summary = append(summary, s)
		}
	}

	g.para(v.Heading + ": " + strings.Join(summary, " "))

	if len(v.Rows) == 0 {
		return
	}

	lines := make([]string, 0, len(v.Rows))

	for _, row := range v.Rows {
		line := row.Name + ": " + row.Size
		if row.Saved != "" {
			line += " (" + v.SavedHeader + ": " + row.Saved + ")"
		}

		lines = append(lines, line)
	}

	g.code(lines...)
}
