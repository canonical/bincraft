// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package lxdproxy

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// serveBlob serves a candidate blob path (anything not the top-level
// index and not ending in ".json" — see ServeHTTP): from cache on a hit;
// on a miss, only if reqPath was already learned from a parsed product
// catalog (Lookup.ExpectedSHA256) — the strict allowlist decided for this
// feature (docs/design/lxd.md §17.3). A path never seen that way is refused
// with 404 and no upstream fetch is attempted at all.
//
// A GET miss joins (or starts) the blob's fill (internal/fill), the same
// mechanism as apt's pool/** and the registry's blobs: every client,
// including Range resumes, follows the download as it is written, so a
// large VM disk image leaves nobody waiting in silence. A blob that does
// not hash to what the catalog says is not cached, but clients still get
// the upstream's bytes unmodified, as apt's do (docs/design/apt.md §8 step 7):
// LXD verifies the image itself. A HEAD miss is answered from the catalog
// without fetching anything.
func (h *Handler) serveBlob(w http.ResponseWriter, r *http.Request, remote string, upstream *url.URL, reqPath string) {
	key := remote + "/" + reqPath

	if meta, err := h.Store.Stat(r.Context(), key); err == nil {
		reqlog.SetOutcome(r, reqlog.OutcomeHit)
		h.Stats.RecordLxdServe(key, meta.Size, httprange.ObjectBodyLength(r, meta), true)
		h.serveFromStore(w, r, key, meta)

		return
	} else if !errors.Is(err, store.ErrNotFound) {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	expectedHex, size, ok := h.Lookup.ExpectedSHA256(remote, reqPath)
	if !ok {
		http.NotFound(w, r)

		return
	}

	if r.Method == http.MethodHead {
		reqlog.SetOutcome(r, reqlog.OutcomeSynthesised)
		w.Header().Set(httpheader.ContentType, contentTypeForKey(key))

		if size > 0 {
			w.Header().Set(httpheader.ContentLength, strconv.FormatInt(size, 10))
		}

		return
	}

	d := &fill.Download{
		Client:  h.httpClient(),
		URL:     upstreamURL(upstream, reqPath),
		Store:   h.Store,
		Key:     key,
		Algo:    "sha256",
		NewHash: sha256.New,
		Hex:     expectedHex,
		Now:     h.now,

		DrainTimeout: fill.DefaultDrainTimeout,
	}

	h.fills.Serve(w, r, fill.Spec{
		Store: h.Store,
		Key:   key,
		// Known from the catalog, so the headers need not wait for the
		// upstream's.
		Size: size,
		Fetch: func(ctx context.Context, f *fill.Fill) error {
			err := d.Fetch(ctx, f)

			switch {
			case errors.Is(err, fill.ErrHashMismatch):
				h.logger().Error(i18n.MarkForTranslation(hashMismatchMsg), logkey.Key, key, logkey.Error, err)
			case err != nil:
				h.logger().Error(i18n.MarkForTranslation(cannotFetchBlobMsg), logkey.Key, key, logkey.Error, err)
			}

			return err
		},
		Cached: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeHit)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordLxdServe(key, meta.Size, httprange.ObjectBodyLength(r, meta), hit)
			h.serveFromStore(w, r, key, meta)
		},
		Streaming: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeJoined)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordLxdServe(key, meta.Size, fill.BodyLength(r, meta), hit)
			w.Header().Set(httpheader.ContentType, contentTypeForKey(key))
			w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)
		},
		Failed: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, fill.ErrHashMismatch) {
				reqlog.SetOutcome(r, reqlog.OutcomePassthrough)
				fill.Passthrough(w, r, d.Client, d.URL)
				return
			}

			http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
		},
	})
}
