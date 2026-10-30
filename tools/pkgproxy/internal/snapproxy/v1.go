// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"io"
	"net/http"
	"sort"
	"strings"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
)

// Paths of the catalogue endpoints snapd queries that every client sees
// the same answer to, cached for RevalidateTTL (see serveCatalog): the
// legacy v1 search API ("clickindex" packages) and section and name
// lists, the v2 categories, and the repair service's assertions.
const (
	pathV1Snaps        = "/api/v1/snaps"
	pathV1Sections     = "/api/v1/snaps/sections"
	pathV1Names        = "/api/v1/snaps/names"
	pathV1Search       = "/api/v1/snaps/search"
	pathV1Details      = "/api/v1/snaps/details/"
	pathCategories     = "/v2/snaps/categories"
	pathCategoryPrefix = "/v2/snaps/category/"
	pathRepairsPrefix  = "/v2/repairs/"
)

// catalogHeaders are the request headers, besides those of keyedHeaders
// and the series and store, that select a different catalogue response:
// the legacy v1 API's own spelling of the series, architecture and store.
var catalogHeaders = []string{"X-Ubuntu-Series", "X-Ubuntu-Architecture", "X-Ubuntu-Store", "X-Ubuntu-Device-Channel"}

// registerV1 adds the routes that are not part of the v2 API proper to mux:
// the cached catalogue endpoints, and the downloads that redirect to the
// store's CDN. Everything else under the legacy prefixes (device
// sessions and serials, the "metadata" POST) is relayed uncached by the
// mux's catch-all, which is what those one-shot calls need.
func (h *Handler) registerV1(mux *http.ServeMux) {
	for _, p := range []string{pathV1Snaps, pathV1Sections, pathV1Names, pathV1Search, pathCategories} {
		mux.HandleFunc("GET "+p, h.serveCatalog)
	}

	for _, p := range []string{pathV1Details, pathCategoryPrefix, pathRepairsPrefix} {
		mux.HandleFunc("GET "+p+"{rest...}", h.serveCatalog)
	}

	for _, p := range []string{
		"/api/v1/snaps/download/",
		"/api/v1/snaps/dm-verity/download/",
		"/api/v1/snaps/resources/",
		"/api/v1/resources/download/",
		"/api/v1/media/download/",
	} {
		mux.HandleFunc("GET "+p+"{rest...}", h.serveRedirected)
	}
}

// serveCatalog serves a GET whose answer does not depend on the client:
// from the cache within RevalidateTTL, else relayed, rewritten and cached.
func (h *Handler) serveCatalog(w http.ResponseWriter, r *http.Request) {
	h.serveCacheable(w, r, catalogKey(r), false, nil)
}

// catalogKey builds the cache key for a catalogue request: the whole
// request target, with the query sorted, and the request headers that
// select a different response (keyedHeaders, catalogHeaders, the series
// and the store), hashed so that it fits a filename however long the
// query is (see infoKey).
func catalogKey(r *http.Request) string {
	var b strings.Builder

	b.WriteString(r.URL.Path)
	b.WriteByte('?')
	b.WriteString(r.URL.Query().Encode())

	names := append([]string{headerSeries, headerStore}, catalogHeaders...)
	for k := range keyedHeaders {
		names = append(names, k)
	}

	sort.Strings(names)

	for _, k := range names {
		if v := r.Header.Get(k); v != "" {
			b.WriteByte('\n')
			b.WriteString(k + "=" + v)
		}
	}

	return "catalog/" + hashExtra(b.String())
}

// serveRedirected relays a download the store answers with a redirect to
// its CDN: following the redirect here, instead of handing the client the
// CDN URL, keeps the traffic going through this handler, which has no hash
// to cache the blob under (the v2 API's download URLs, which carry one,
// are rewritten instead: see rewriteJSON). The client's Range and
// validators go upstream, so resuming a partial download works, and the
// credentials are dropped from a hop to another host.
func (h *Handler) serveRedirected(w http.ResponseWriter, r *http.Request) {
	target := *h.StoreURL
	target.Path = strings.TrimSuffix(target.Path, "/") + r.URL.Path
	target.RawQuery = r.URL.RawQuery

	req, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	for _, k := range []string{
		httpheader.Range, httpheader.IfRange, httpheader.IfNoneMatch, httpheader.IfModifiedSince, httpheader.Accept,
		headerAuth, headerDeviceAuth, httpheader.UserAgent,
	} {
		if v := r.Header.Values(k); len(v) > 0 {
			req.Header[http.CanonicalHeaderKey(k)] = v
		}
	}

	client := h.httpClient()
	client.CheckRedirect = dropCredentialsOnForeignRedirect

	resp, err := client.Do(req)
	if err != nil {
		h.logger().Error(i18n.MarkForTranslation(cannotFetchSnapBlobMsg), logkey.URL, target.String(), logkey.Error, err)
		http.Error(w, "cannot fetch from the snap store", http.StatusBadGateway)

		return
	}

	defer func() { _ = resp.Body.Close() }()

	for _, k := range []string{
		httpheader.ContentType, httpheader.ContentLength, httpheader.ContentRange, httpheader.AcceptRanges,
		httpheader.ETag, httpheader.LastModified, httpheader.ContentEncoding,
	} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}

	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// dropCredentialsOnForeignRedirect keeps the client's store credentials
// from being sent to the host (a CDN) a redirect leads to, whatever
// net/http's own rules about related domains: it already drops
// Authorization, but not the store's own Snap-Device-Authorization.
func dropCredentialsOnForeignRedirect(req *http.Request, via []*http.Request) error {
	const maxRedirects = 10

	if len(via) >= maxRedirects {
		return http.ErrUseLastResponse
	}

	if req.URL.Host != via[0].URL.Host {
		req.Header.Del(headerAuth)
		req.Header.Del(headerDeviceAuth)
	}

	return nil
}

// rewriteV1 rewrites what the legacy v1 API's HAL+JSON responses embed:
// every package ("download_url", "anon_download_url", with its
// "download_sha3_384" and "binary_filesize") has its URLs replaced by the
// content-addressed blob URL, so that the download is cached like a v2 one
// (the store's URL redirects to a CDN; the blob handler follows it), and
// every "_links" "href" is re-based to externalBase. The icon and
// screenshot URLs are left alone: they name public images that are served
// from the CDN directly.
func rewriteV1(v any, externalBase string, remember func(hexHash string, size int64, originURL, name string, revision int)) any {
	switch t := v.(type) {
	case map[string]any:
		rewriteV1Package(t, externalBase, remember)

		if links, ok := t["_links"].(map[string]any); ok {
			for _, l := range links {
				rebaseHref(l, externalBase)
			}
		}

		for k, vv := range t {
			t[k] = rewriteV1(vv, externalBase, remember)
		}

		return t

	case []any:
		for i, vv := range t {
			t[i] = rewriteV1(vv, externalBase, remember)
		}

		return t

	default:
		return v
	}
}

func rewriteV1Package(t map[string]any, externalBase string, remember func(string, int64, string, string, int)) {
	hash, _ := t["download_sha3_384"].(string)
	if hash == "" {
		return
	}

	// The anonymous URL is the one a client may use without credentials,
	// so it is the one the blob can be fetched from here.
	origin, _ := t["anon_download_url"].(string)
	if origin == "" {
		origin, _ = t["download_url"].(string)
	}

	if origin == "" {
		return
	}

	var size int64
	if sv, ok := t["binary_filesize"].(float64); ok {
		size = int64(sv)
	}

	name, _ := t["package_name"].(string)

	var revision int
	if rv, ok := t["revision"].(float64); ok {
		revision = int(rv)
	}

	remember(hash, size, origin, name, revision)

	local := externalBase + snap.DownloadPathPrefix + hash

	for _, k := range []string{"download_url", "anon_download_url"} {
		if _, ok := t[k].(string); ok {
			t[k] = local
		}
	}
}

// rebaseHref re-bases the "href" of a HAL link object (or each of a list
// of them).
func rebaseHref(link any, externalBase string) {
	switch l := link.(type) {
	case map[string]any:
		if href, ok := l["href"].(string); ok {
			l["href"] = rebase(href, externalBase)
		}
	case []any:
		for _, e := range l {
			rebaseHref(e, externalBase)
		}
	}
}

// isV1Path reports whether urlPath is under the legacy v1 API.
func isV1Path(urlPath string) bool {
	return strings.HasPrefix(urlPath, "/api/v1/")
}
