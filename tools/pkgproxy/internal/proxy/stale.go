// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"net/http"
	"net/url"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/cachekey"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultRevalidateWait is how long a request waits for the revalidation of
// a dists/** entry it could answer from the cache before it does so; see
// Handler.RevalidateWait.
const DefaultRevalidateWait = revalidate.DefaultWait

// DefaultOriginRetryInterval is how long an origin that failed is left
// alone before a revalidation tries it again; see
// Handler.OriginRetryInterval.
const DefaultOriginRetryInterval = revalidate.DefaultRetryInterval

func (h *Handler) revalidatePolicy() revalidate.Policy {
	return revalidate.Policy{Wait: h.RevalidateWait, RetryInterval: h.OriginRetryInterval, Now: h.now, Epoch: h.Offline.Epoch}
}

// originHost is the host whose health a fetch of resolved tells about.
func originHost(resolved cachekey.Resolved) string {
	u, err := url.Parse(resolved.OriginURL)
	if err != nil {
		return ""
	}

	return u.Host
}

// serveStale answers r from the cached entry whose revalidation failed
// (or was not attempted) for reason.
func (h *Handler) serveStale(w http.ResponseWriter, r *http.Request, resolved cachekey.Resolved, meta store.ObjectMeta, reason error) {
	h.logger().Warn(i18n.MarkForTranslation(logmsg.StaleServed), logkey.Key, resolved.Key, logkey.Error, reason)
	reqlog.SetOutcome(r, reqlog.OutcomeStale)
	h.Stats.RecordAptServe(resolved.Key, meta.Size, storeBodyLength(r, meta), true)
	h.serveFromStore(w, r, resolved.Key, meta)
}
