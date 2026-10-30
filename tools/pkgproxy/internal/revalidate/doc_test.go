// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package revalidate_test

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/revalidate"
	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

// docFixture serves one document from a fake upstream whose answer the
// test sets, through ServeDoc.
type docFixture struct {
	status atomic.Int32 // what upstream answers; 200 serves body
	body   atomic.Value // string
	hits   atomic.Int32
	clock  clock
	st     store.Store
	group  revalidate.Group[revalidate.Fetched]
	doc    revalidate.Doc
}

func newDocFixture(t *testing.T) *docFixture {
	t.Helper()

	f := &docFixture{st: memstore.New()}
	f.status.Store(http.StatusOK)
	f.body.Store("v1")

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)

		if code := int(f.status.Load()); code != http.StatusOK {
			http.Error(w, "upstream says no", code)
			return
		}

		_, _ = io.WriteString(w, f.body.Load().(string))
	}))
	t.Cleanup(upstream.Close)

	f.doc = revalidate.Doc{
		Store:       f.st,
		Key:         "doc",
		URL:         upstream.URL + "/doc",
		ContentType: "text/plain",
		TTL:         time.Minute,
		Policy:      revalidate.Policy{Now: f.clock.now},
		Logger:      slog.New(slog.DiscardHandler),
	}

	return f
}

func (f *docFixture) get(t *testing.T) (int, string) {
	t.Helper()

	rec := httptest.NewRecorder()
	revalidate.ServeDoc(rec, httptest.NewRequest(http.MethodGet, "/doc", nil), &f.group, f.doc)

	return rec.Code, rec.Body.String()
}

func TestServeDoc(t *testing.T) {
	f := newDocFixture(t)

	if code, body := f.get(t); code != http.StatusOK || body != "v1" {
		t.Fatalf("miss: %d %q, want 200 v1", code, body)
	}

	f.body.Store("v2")

	if code, body := f.get(t); code != http.StatusOK || body != "v1" || f.hits.Load() != 1 {
		t.Errorf("fresh hit: %d %q after %d upstream hits, want 200 v1 after 1", code, body, f.hits.Load())
	}

	f.clock.advance(2 * time.Minute)

	if code, body := f.get(t); code != http.StatusOK || body != "v2" {
		t.Errorf("revalidated: %d %q, want 200 v2", code, body)
	}

	f.clock.advance(2 * time.Minute)
	f.status.Store(http.StatusServiceUnavailable)

	if code, body := f.get(t); code != http.StatusOK || body != "v2" {
		t.Errorf("upstream failing: %d %q, want the stale 200 v2", code, body)
	}
}

func TestServeDoc_RelaysStatusWithNothingCached(t *testing.T) {
	f := newDocFixture(t)
	f.status.Store(http.StatusGone)

	if code, _ := f.get(t); code != http.StatusGone {
		t.Errorf("status = %d, want the upstream's 410", code)
	}
}

func TestServeDoc_FetchedSeesTheDocument(t *testing.T) {
	f := newDocFixture(t)

	var seen string

	f.doc.Fetched = func(data []byte) { seen = string(data) }
	f.doc.Meta = func([]byte) store.ObjectMeta { return store.ObjectMeta{ContentHash: "x:1"} }

	f.get(t)

	if seen != "v1" {
		t.Errorf("Fetched saw %q, want v1", seen)
	}

	if meta, err := f.st.Stat(t.Context(), "doc"); err != nil || meta.ContentHash != "x:1" {
		t.Errorf("stored meta = %+v, %v; want ContentHash x:1", meta, err)
	}
}

// served is one serve ServeDoc recorded for stats.
type served struct {
	size int64
	hit  bool
}

// TestServeDoc_JoinedRevalidationIsAHit: of two requests for a stale
// document, the one that revalidates it counts as a fetch and the one
// that waits for that revalidation counts as a hit, as apt's do
// (docs/design/stats.md §13.2).
func TestServeDoc_JoinedRevalidationIsAHit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		upstream := httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release

			_, _ = io.WriteString(w, "v2")
		}))

		st := memstore.New()
		if err := store.Put(t.Context(), st, "doc", []byte("v1"), store.ObjectMeta{StoredAt: time.Now()}); err != nil {
			t.Fatal(err)
		}

		time.Sleep(2 * time.Minute) // the cached copy is stale now

		var (
			mu      sync.Mutex
			records []served
			group   revalidate.Group[revalidate.Fetched]
			wg      sync.WaitGroup
		)

		doc := revalidate.Doc{
			Store:       st,
			Key:         "doc",
			URL:         upstream.URL + "/doc",
			Client:      upstream.Client(),
			ContentType: "text/plain",
			TTL:         time.Minute,
			Logger:      slog.New(slog.DiscardHandler),
			Record: func(size, _ int64, hit bool) {
				mu.Lock()
				defer mu.Unlock()

				records = append(records, served{size, hit})
			},
		}

		get := func() {
			defer wg.Done()

			rec := httptest.NewRecorder()
			revalidate.ServeDoc(rec, httptest.NewRequest(http.MethodGet, "/doc", nil), &group, doc)

			if rec.Code != http.StatusOK || rec.Body.String() != "v2" {
				t.Errorf("got %d %q, want 200 v2", rec.Code, rec.Body.String())
			}
		}

		wg.Add(2)

		go get()

		synctest.Wait() // the first request is revalidating

		go get()

		synctest.Wait() // the second has joined it
		close(release)
		wg.Wait()

		var hits, fetches int

		for _, r := range records {
			if r.hit {
				hits++
			} else {
				fetches++
			}
		}

		if hits != 1 || fetches != 1 {
			t.Errorf("recorded %+v, want one hit and one fetch", records)
		}
	})
}
