// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"net/url"

	"gitlab.com/zygoon/pkgproxy/internal/snap"
)

// snapContext is the ambient "which snap are we currently inside" state
// rewriteJSON threads down through the recursion, so a "download" object
// nested a level or two below its owning snap's "name"/"revision" fields
// (the real Snap Store API's actual shape — e.g. a refresh result's
// {"name": ..., "snap": {"revision": ..., "download": {...}}}) can still
// be attributed to the right snap. Zero value means "unknown so far."
type snapContext struct {
	name     string
	revision int
}

// rewriteJSON recurses through a decoded JSON value (as produced by
// json.Unmarshal into `any`), rewriting every download object's "url" to
// point back at externalBase's /v2/download/sha3-384/<hex> and every
// "assertion-stream-urls" entry to externalBase's own /v2/assertions/...
// mirror. remember is called for every (hash, size, original-URL,
// snap-name, revision) tuple observed, so a later request for the
// rewritten URL knows where to actually fetch from and how large a
// response to declare upfront (see pending.go and serveDownload's
// streaming path), and internal/stats can attribute the download to a
// snap name. name/revision are "" / 0 when no enclosing object carried
// them — best-effort, not guaranteed (see snapContext).
//
// A delta ("deltas": [{"format", "source", "target", "url", "sha3-384",
// "size"}]) has the same shape as a full download, so it is rewritten and
// cached the same way as one: the store's deltas are relayed, never
// generated here.
//
// This walks generically by key shape (any object with sibling "url" +
// "sha3-384" keys, any object with an "assertion-stream-urls" key, any
// object with a "name" and/or "revision" key updating the ambient
// snapContext) rather than hardcoded per-endpoint field paths, so unknown
// fields survive untouched and minor Snap Store API version drift doesn't
// break rewriting — pkgproxy is a real origin here (unlike the apt side,
// which never touches response bytes), so it must not silently drop data
// it doesn't understand. The name/revision heuristic is intentionally
// permissive (any "name" string, any numeric "revision", wherever they
// appear) since a false attribution only affects stats reporting, not
// caching correctness.
func rewriteJSON(v any, externalBase string, remember func(hexHash string, size int64, originURL, name string, revision int)) any {
	return rewriteJSONCtx(v, externalBase, snapContext{}, remember)
}

func rewriteJSONCtx(v any, externalBase string, ctx snapContext, remember func(hexHash string, size int64, originURL, name string, revision int)) any {
	switch t := v.(type) {
	case map[string]any:
		if name, ok := t["name"].(string); ok && name != "" {
			ctx.name = name
		}

		if rev, ok := t["revision"].(float64); ok {
			ctx.revision = int(rev)
		}

		if urlVal, ok := t["url"].(string); ok {
			if hashVal, ok := t["sha3-384"].(string); ok && hashVal != "" {
				// JSON numbers decode to float64 in `any`; the API's
				// "size" field is always an integer byte count in
				// practice, but a missing/non-numeric field just yields
				// size 0 ("unknown"), not an error — see
				// pendingRecord's doc comment.
				var size int64
				if sv, ok := t["size"].(float64); ok {
					size = int64(sv)
				}

				remember(hashVal, size, urlVal, ctx.name, ctx.revision)
				t["url"] = externalBase + snap.DownloadPathPrefix + hashVal
			}
		}

		if urls, ok := t["assertion-stream-urls"].([]any); ok {
			for i, u := range urls {
				if s, ok := u.(string); ok {
					urls[i] = rebase(s, externalBase)
				}
			}
		}

		for k, vv := range t {
			t[k] = rewriteJSONCtx(vv, externalBase, ctx, remember)
		}

		return t

	case []any:
		for i, vv := range t {
			t[i] = rewriteJSONCtx(vv, externalBase, ctx, remember)
		}

		return t

	default:
		return v
	}
}

// rebase replaces rawURL's scheme and host with externalBase's, keeping
// its path and query untouched — used for assertion-stream-urls, which
// already point at a /v2/assertions/... shape pkgproxy mirrors 1:1.
// Either URL failing to parse leaves rawURL unchanged (fail open).
func rebase(rawURL, externalBase string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}

	base, err := url.Parse(externalBase)
	if err != nil {
		return rawURL
	}

	u.Scheme = base.Scheme
	u.Host = base.Host

	return u.String()
}
