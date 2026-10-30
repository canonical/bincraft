// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// pendingRecord remembers where a rewritten download URL originally
// pointed, so a later cache-miss on /v2/download/sha3-384/<hex> knows
// what to fetch. This is required, not optional: the real CDN URL is
// opaque (an arbitrary filename/path, sometimes tokenized) and cannot be
// reconstructed from the hash alone — it only exists because pkgproxy
// happened to observe it in a relayed find/info/refresh response.
//
// Size (from the "size" field the store API always sends as a sibling
// of "url"/"sha3-384") lets a cache-miss response declare a correct
// Content-Length and start streaming immediately — see serveDownload's
// doc comment for why that matters.
type pendingRecord struct {
	URL       string    `json:"url"`
	Size      int64     `json:"size"`
	FirstSeen time.Time `json:"first-seen"`
}

func pendingKey(hexHash string) string {
	return "pending/sha3-384/" + hexHash
}

// rememberPending durably records hexHash -> (url, size) through the
// same Store every other object uses, rather than an in-memory-only map:
// a client that holds a previously rewritten download URL across a
// pkgproxy restart (e.g. a queued/retried download) can still have it
// resolve. Failures are logged, not returned — this is a best-effort
// side effect of relaying a response, and must never fail the response
// itself.
func (h *Handler) rememberPending(ctx context.Context, hexHash string, size int64, url string) {
	key := pendingKey(hexHash)

	// Pending records are immutable once written (a given hash always
	// maps to the same content, so a re-observed mapping is redundant) —
	// skip the write if we already have one.
	if _, err := h.Store.Stat(ctx, key); err == nil {
		return
	}

	data, err := json.Marshal(pendingRecord{URL: url, Size: size, FirstSeen: h.now()})
	if err != nil {
		h.logger().Warn(i18n.MarkForTranslation("cannot encode a pending snap download"), logkey.Hash, hexHash, logkey.Error, err)
		return
	}

	if err := store.Put(ctx, h.Store, key, data, store.ObjectMeta{StoredAt: h.now()}); err != nil {
		h.logger().Warn(i18n.MarkForTranslation("cannot record a pending snap download"), logkey.Hash, hexHash, logkey.Error, err)
	}
}

// resolvePending looks up the origin URL and declared size previously
// recorded for hexHash. size is 0 for a record written before this field
// existed — callers must treat that as "unknown," not as an empty file.
// ok is false both when nothing was ever recorded and when the blob is
// already cached and its pending record was cleaned up — callers treat
// either the same way: consult the blob cache first, and only fall back
// to resolvePending on a miss there.
func (h *Handler) resolvePending(ctx context.Context, hexHash string) (originURL string, size int64, ok bool, err error) {
	body, _, err := h.Store.Open(ctx, pendingKey(hexHash))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", 0, false, nil
		}

		return "", 0, false, err
	}

	defer func() { _ = body.Close() }()

	var rec pendingRecord
	if err := json.NewDecoder(body).Decode(&rec); err != nil {
		return "", 0, false, err
	}

	return rec.URL, rec.Size, true, nil
}
