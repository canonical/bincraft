// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

var outcomeRE = regexp.MustCompile(`outcome=(\w+)`)

// logged serves one request through h wrapped in reqlog.Wrap and returns
// the status and the outcome the access log recorded for it.
func logged(h http.Handler, method, path string) (int, string) {
	var buf bytes.Buffer

	rec := httptest.NewRecorder()
	reqlog.Wrap(h, slog.New(slog.NewTextHandler(&buf, nil))).ServeHTTP(rec, httptest.NewRequest(method, path, nil))

	if m := outcomeRE.FindStringSubmatch(buf.String()); m != nil {
		return rec.Code, m[1]
	}

	return rec.Code, ""
}

type outcomeStep struct {
	name, method, path string
	status             int
	want               string
}

func checkOutcome(t *testing.T, h http.Handler, s outcomeStep) {
	t.Helper()

	if status, got := logged(h, s.method, s.path); status != s.status || got != s.want {
		t.Errorf("%s: status=%d outcome=%q, want %d %q", s.name, status, got, s.status, s.want)
	}
}

func TestAccessLog_BlobOutcomes(t *testing.T) {
	b := newBlobRegistry(t, testBlob)
	h := b.handler(t)
	path := blobPath("library/x", testBlob)

	for _, s := range []outcomeStep{
		{"HEAD miss", http.MethodHead, path, http.StatusOK, reqlog.OutcomePassthrough},
		{"miss", http.MethodGet, path, http.StatusOK, reqlog.OutcomeFetched},
		{"hit", http.MethodGet, path, http.StatusOK, reqlog.OutcomeHit},
		{"HEAD hit", http.MethodHead, path, http.StatusOK, reqlog.OutcomeHit},
	} {
		checkOutcome(t, h, s)
	}

	b.missing.Store(true)
	checkOutcome(t, h, outcomeStep{"unknown", http.MethodGet, blobPath("library/x", "other"), http.StatusNotFound, reqlog.OutcomeError})
}

func TestAccessLog_ManifestOutcomes(t *testing.T) {
	f := newTagFixture(t)
	digestPath := "/v2/library/x/manifests/" + digestOf(testManifest)

	checkOutcome(t, f.h, outcomeStep{"digest miss", http.MethodGet, digestPath, http.StatusOK, reqlog.OutcomeFetched})
	checkOutcome(t, f.h, outcomeStep{"digest hit", http.MethodGet, digestPath, http.StatusOK, reqlog.OutcomeHit})
	// The tag's manifest is cached by now, but the tag itself is not.
	checkOutcome(t, f.h, outcomeStep{"tag miss", http.MethodGet, tagPath, http.StatusOK, reqlog.OutcomeFetched})
	checkOutcome(t, f.h, outcomeStep{"tag fresh", http.MethodGet, tagPath, http.StatusOK, reqlog.OutcomeHit})

	f.now = f.now.Add(pastTTL)
	checkOutcome(t, f.h, outcomeStep{"tag unchanged", http.MethodGet, tagPath, http.StatusOK, reqlog.OutcomeRevalidated})

	f.reg.body.Store(otherManifest)
	f.now = f.now.Add(pastTTL)
	checkOutcome(t, f.h, outcomeStep{"tag moved", http.MethodGet, tagPath, http.StatusOK, reqlog.OutcomeRevalidated})

	f.reg.status.Store(http.StatusServiceUnavailable)
	f.now = f.now.Add(pastTTL)
	checkOutcome(t, f.h, outcomeStep{"tag stale", http.MethodGet, tagPath, http.StatusOK, reqlog.OutcomeStale})

	f.reg.status.Store(http.StatusNotFound)
	checkOutcome(t, f.h, outcomeStep{"unknown digest", http.MethodGet, "/v2/library/x/manifests/" + digestOf("nope"), http.StatusNotFound, reqlog.OutcomeError})
}
