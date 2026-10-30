// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/origin"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultFillDrainTimeout is how long a fill whose content failed
// verification keeps its pending bytes for clients still reading them; see
// Handler.FillDrainTimeout.
const DefaultFillDrainTimeout = fill.DefaultDrainTimeout

// cannotParseIndexMsg is logged when an apt index, plain or by-hash, is
// cached but cannot be parsed, so the pool files it lists get no expected
// hash from it.
const cannotParseIndexMsg = "cannot parse an apt index, so the hashes it lists are not used"

const cannotDownloadFromUpstreamMsg = "cannot download from upstream"

// streamable reports whether a miss on resolved is filled by streaming:
// pool blobs, which are large and never parsed. Index files (dists/**) are
// small and buffered for parsing, and stay on the fetch-then-serve path.
func streamable(resolved cachekey.Resolved, immutable bool) bool {
	return immutable && !strings.HasPrefix(resolved.ArchivePath, distsPrefix)
}

// serveFilled serves a cache miss on a streamable object from its fill
// (internal/fill), so that the client never waits for the whole download.
// Content that fails verification is not cached, but the clients already
// following the fill get the origin's bytes unmodified (storeResponseBody
// drains the fill), and a client whose fill could not be tailed gets them
// from the origin directly — docs/design/apt.md §8 step 7.
func (h *Handler) serveFilled(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved) {
	h.fills.Serve(w, r, fill.Spec{
		Store: h.Store,
		Key:   resolved.Key,
		Fetch: func(ctx context.Context, fl *fill.Fill) error {
			err := h.fetchStoreAndIndex(ctx, resolved, true, origin.ConditionalHeaders{}, fl)
			if err != nil && !errors.Is(err, errOriginNotFound) {
				h.logger().Error(i18n.MarkForTranslation(cannotDownloadFromUpstreamMsg), logkey.Key, resolved.Key, logkey.Error, err)
			}

			return err
		},
		Cached: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeHit)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordAptServe(resolved.Key, meta.Size, storeBodyLength(r, meta), hit)
			h.serveFromStore(w, r, resolved.Key, meta)
		},
		Streaming: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeJoined)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordAptServe(resolved.Key, meta.Size, fill.BodyLength(r, meta), hit)

			w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)

			if meta.ETag != "" {
				w.Header().Set(httpheader.ETag, meta.ETag)
			}

			if !meta.LastModified.IsZero() {
				w.Header().Set(httpheader.LastModified, meta.LastModified.UTC().Format(http.TimeFormat))
			}
		},
		Failed: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, errHashMismatch) {
				// Unlike passthroughFallback, which buffers the whole
				// body to share it, stream the origin's answer: this
				// is a package, possibly hundreds of MB, and each
				// waiter would hold its own copy
				// (gitlab.com/zygoon/pkgproxy#34). The price is one
				// origin request per waiter, not one shared by all of
				// them.
				h.passthrough(w, r, resolved)
				return
			}

			h.handleFetchError(w, r, resolved, err)
		},
	})
}
