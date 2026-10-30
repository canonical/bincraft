// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
)

// assertionMediaType is what snapd accepts from the assertions service.
const assertionMediaType = "application/x.ubuntu.assertion"

// assertionFormat is the max-format a client would ask for an assertion
// of assertionType with, and so the one it is cached under: what the
// refresh request's assertion-max-formats gives it (maxFormats, which
// snapd sends only with assertions to resolve, and without the types at
// 0), else what clients last asked for, else what snapd asks for.
func (h *Handler) assertionFormat(maxFormats map[string]int, assertionType string) int {
	if n, ok := maxFormats[assertionType]; ok {
		return n
	}

	if len(maxFormats) > 0 {
		return 0
	}

	if n, ok := h.assertionFormats.Load(assertionType); ok {
		return n.(int)
	}

	return snap.MaxSupportedFormats[assertionType]
}

// prefetchAssertions fetches from the store, and caches, the assertions
// that vouch for the snap of each result and that the cache lacks, as
// snapd would fetch them, with the formats it would ask for
// (assertionFormat). It returns how many assertions it fetched, and how
// many of results still lack some of theirs.
// snapd asks only for those it does not have: a snap it installed before
// it used this proxy, or whose assertions it kept when it was removed,
// would otherwise be recorded but not installable offline. A fetch is
// shared with a client's request for the same assertion in progress.
func (h *Handler) prefetchAssertions(ctx context.Context, externalBase string, maxFormats map[string]int, results []refreshResult) (nFetched, incomplete int) {
	cached := h.assertionLookup(ctx, maxFormats)

	look := func(assertionType string, primaryKey ...string) ([]byte, bool) {
		if data, ok := cached(assertionType, primaryKey...); ok {
			return data, true
		}

		n := h.assertionFormat(maxFormats, assertionType)
		path := snap.PathAssertionsPrefix + assertionType + "/" + strings.Join(primaryKey, "/")
		q := url.Values{snap.QueryMaxFormat: {strconv.Itoa(n)}}
		mut, recognized := snap.MutabilityFor(assertionType, false)
		d := &cacheDecision{key: assertionKey(path, q), immutable: recognized && mut == snap.AssertionImmutable}

		r, err := http.NewRequestWithContext(ctx, http.MethodGet, path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, false
		}

		r.Header.Set("Accept", assertionMediaType)

		out := <-h.flights.DoChan(storeKey(d.key, externalBase), func() (*fetched, error) {
			fctx, cancel := context.WithTimeout(ctx, h.fetchTimeout())
			defer cancel()

			return h.fetch(fctx, r, nil, d, externalBase, nil)
		})

		if out.Err != nil || out.Val.status != http.StatusOK {
			return nil, false
		}

		nFetched++

		return out.Val.body, true
	}

	for _, res := range results {
		snapID := res.SnapID
		if snapID == "" {
			snapID = res.Snap.SnapID
		}

		if err := snap.CheckChain(look, res.Snap.Download.SHA3, snapID, res.Snap.Revision); err != nil {
			incomplete++

			h.logger().Warn(i18n.MarkForTranslation("cannot fetch the assertions of a snap ahead of an offline install"), logkey.Key, snapID, logkey.Error, err)
		}
	}

	return nFetched, incomplete
}
