// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package revalidate

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// Doc is a small, mutable metadata document cached for TTL and served by
// ServeDoc: the Go module proxy's list/@latest/.info, LXD's simplestreams
// index and product catalogs.
type Doc struct {
	// Store caches the document at Key.
	Store store.Store
	Key   string
	// URL is the upstream's copy, fetched with Client (nil means
	// http.DefaultClient). Its host is the one Policy tracks.
	URL    string
	Client *http.Client
	// ContentType is what the document is served as.
	ContentType string
	// TTL is how long a cached copy is served without revalidation.
	TTL    time.Duration
	Policy Policy
	// Logger receives the fetch, store and stale-serve diagnostics. Nil
	// means slog.Default().
	Logger *slog.Logger
	// Record records one serve for stats: size is the document's, sent
	// how many of its bytes the response carries (httprange.BodyLength),
	// and hit means this request did not fetch, which includes one that
	// joined another's revalidation. Nil means don't record.
	Record func(size, sent int64, hit bool)
	// Fetched, if set, sees every successfully fetched document before
	// it is stored (LXD learns blob hashes from catalogs this way). It
	// may run after the request that started the fetch is gone.
	Fetched func(data []byte)
	// Meta, if set, returns the metadata to store data with, beyond
	// StoredAt (the Go side records a content hash).
	Meta func(data []byte) store.ObjectMeta
}

// Fetched is what ServeDoc's revalidation got from upstream: a 200's body
// (stored says whether it is in the Store now), or the status upstream
// answered with instead.
type Fetched struct {
	data   []byte
	code   int
	stored bool
}

// ServeDoc answers r with d: from the cache while fresh, otherwise fetched
// from upstream and stored. If the fetch fails but a stale copy is cached,
// the stale copy is served, with a warning, rather than failing the
// request; and then g bounds what the revalidation may cost r (see Do).
// With nothing cached, upstream's own status is relayed (a 404 or 410 must
// survive the trip), or 502 for a transport failure. It records how r was
// served for the access log (reqlog.SetOutcome).
func ServeDoc(w http.ResponseWriter, r *http.Request, g *Group[Fetched], d Doc) {
	ctx := r.Context()

	stale, err := d.Store.Stat(ctx, d.Key)

	hasStale := err == nil

	switch {
	case hasStale && d.Policy.now().Sub(stale.StoredAt) < d.TTL:
		reqlog.SetOutcome(r, reqlog.OutcomeHit)
		d.record(stale.Size, httprange.ObjectBodyLength(r, stale), true)
		httprange.ServeObject(w, r, d.Store, d.Key, stale, d.ContentType)

		return
	case err != nil && !errors.Is(err, store.ErrNotFound):
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	var (
		res Fetched
		// joined is true for a request that waited for another's
		// revalidation: it counts as a hit, as apt's do (see
		// docs/design/stats.md §13.2).
		joined bool
	)

	if hasStale {
		res, joined, err = g.Do(ctx, d.Policy, d.host(), d.Key, func(ctx context.Context) (Fetched, error) {
			return d.fetch(ctx, g)
		})

		if ctx.Err() != nil {
			return
		}
	} else {
		res, err = d.fetch(ctx, g)
	}

	switch {
	case err == nil && res.code == http.StatusOK && res.stored:
		meta, err := d.Store.Stat(ctx, d.Key)
		if err != nil {
			http.Error(w, logmsg.CacheEntryMissingAfterFetch, http.StatusInternalServerError)

			return
		}

		switch {
		case joined:
			reqlog.SetOutcome(r, reqlog.OutcomeJoined)
		case hasStale:
			reqlog.SetOutcome(r, reqlog.OutcomeRevalidated)
		default:
			reqlog.SetOutcome(r, reqlog.OutcomeFetched)
		}

		d.record(meta.Size, httprange.ObjectBodyLength(r, meta), joined)
		httprange.ServeObject(w, r, d.Store, d.Key, meta, d.ContentType)
	case err == nil && res.code == http.StatusOK:
		// Fetched but not storable: serve the fresh bytes anyway.
		reqlog.SetOutcome(r, reqlog.OutcomePassthrough)

		size := int64(len(res.data))
		d.record(size, httprange.BodyLength(r, size, "", time.Time{}), joined)
		httprange.ServeBytes(w, r, res.data, d.ContentType)
	case hasStale:
		d.logger().Warn(i18n.MarkForTranslation(logmsg.StaleServed), logkey.Key, d.Key, logkey.Error, err)
		reqlog.SetOutcome(r, reqlog.OutcomeStale)
		d.record(stale.Size, httprange.ObjectBodyLength(r, stale), true)
		httprange.ServeObject(w, r, d.Store, d.Key, stale, d.ContentType)
	default:
		status := res.code
		if status == 0 {
			status = http.StatusBadGateway
		}

		reqlog.SetOutcome(r, reqlog.OutcomeError)
		http.Error(w, http.StatusText(status), status)
	}
}

// fetch fetches d from upstream, notes the host's health in g, and stores
// a successful answer. It may outlive the request it is for (see Do), so
// it does everything a later request needs.
func (d Doc) fetch(ctx context.Context, g *Group[Fetched]) (Fetched, error) {
	data, code, err := d.get(ctx)

	g.Note(d.Policy, d.host(), code, err)

	if err != nil {
		d.logger().Error(i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), logkey.Key, d.Key, logkey.Error, err)

		return Fetched{}, err
	}

	if code != http.StatusOK {
		d.logger().Error(i18n.MarkForTranslation(logmsg.UnexpectedUpstreamStatus), logkey.Key, d.Key, logkey.Status, code)

		return Fetched{code: code}, nil
	}

	if d.Fetched != nil {
		d.Fetched(data)
	}

	var meta store.ObjectMeta
	if d.Meta != nil {
		meta = d.Meta(data)
	}

	meta.StoredAt = d.Policy.now()

	// A store failure doesn't lose the answer, it just means these bytes
	// aren't cached.
	stored := true

	if err := store.Put(ctx, d.Store, d.Key, data, meta); err != nil {
		d.logger().Error(i18n.MarkForTranslation(logmsg.CannotStoreCacheEntry), logkey.Key, d.Key, logkey.Error, err)

		stored = false
	}

	return Fetched{data: data, code: code, stored: stored}, nil
}

// get fetches d.URL, returning a 200's body, or the status upstream
// answered with instead.
func (d Doc) get(ctx context.Context) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return nil, 0, err
	}

	client := d.Client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, nil
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}

	return data, resp.StatusCode, nil
}

func (d Doc) host() string {
	u, err := url.Parse(d.URL)
	if err != nil {
		return ""
	}

	return u.Host
}

func (d Doc) record(size, sent int64, hit bool) {
	if d.Record != nil {
		d.Record(size, sent, hit)
	}
}

func (d Doc) logger() *slog.Logger {
	if d.Logger != nil {
		return d.Logger
	}

	return slog.Default()
}
