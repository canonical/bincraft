// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package fill

import (
	"context"
	"encoding/hex"
	"hash"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// ErrHashMismatch is wrapped by the error of a Download whose content did
// not hash to what it was requested by. Nothing is cached.
var ErrHashMismatch = l10n.D.Errorf("cannot cache download: content does not match its hash")

// Download fetches a content-addressed object from a plain URL: the snap
// and LXD blobs, whose hash is known before the download starts.
type Download struct {
	// Client performs the request. Nil means http.DefaultClient.
	Client *http.Client
	URL    string
	Store  store.Store
	Key    string
	// Algo names the hash for the committed ContentHash ("sha256"),
	// NewHash makes one, and Hex is the digest the content must have.
	Algo    string
	NewHash func() hash.Hash
	Hex     string
	// Now stamps the committed object. Nil means time.Now.
	Now func() time.Time
	// DrainTimeout, if positive, hands content that fails verification
	// to the clients already following the fill anyway, waiting up to
	// this long for them (Fill.Abandon). Zero leaves it to
	// Spec.HoldLastByte.
	DrainTimeout time.Duration
}

// Fetch is a Fetch for d: it streams the body into the Store through f,
// and commits it only if it hashes to d.Hex.
func (d *Download) Fetch(ctx context.Context, f *Fill) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.URL, nil)
	if err != nil {
		return err
	}

	client := d.Client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)

		return l10n.D.Errorf("cannot download %s: upstream answered %d", d.URL, resp.StatusCode)
	}

	w, err := d.Store.Create(ctx, d.Key)
	if err != nil {
		return err
	}

	defer func() { _ = w.Discard() }()

	f.Begin(store.ObjectMeta{Size: resp.ContentLength}, w)

	hasher := d.NewHash()

	n, err := io.Copy(f.Writer(io.MultiWriter(w, hasher)), resp.Body)
	if err != nil {
		return err
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(sum, d.Hex) {
		if d.DrainTimeout > 0 {
			f.Abandon(d.DrainTimeout)
		}

		return l10n.D.Errorf("%w: %s:%s, want %s", ErrHashMismatch, d.Algo, sum, d.Hex)
	}

	now := time.Now
	if d.Now != nil {
		now = d.Now
	}

	return w.Commit(ctx, store.ObjectMeta{
		Size:        n,
		StoredAt:    now(),
		ContentHash: d.Algo + ":" + sum,
		Immutable:   true,
	})
}

// Passthrough answers r with a fresh, uncached GET of url, streamed: the
// best-effort answer for a client whose fill failed verification before
// anything could be streamed to it (docs/design/apt.md §8 step 7).
func Passthrough(w http.ResponseWriter, r *http.Request, client *http.Client, url string) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}

	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "cannot fetch from upstream: "+err.Error(), http.StatusBadGateway)
		return
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.ContentLength >= 0 {
		w.Header().Set(httpheader.ContentLength, strconv.FormatInt(resp.ContentLength, 10))
	}

	w.WriteHeader(resp.StatusCode)

	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}
