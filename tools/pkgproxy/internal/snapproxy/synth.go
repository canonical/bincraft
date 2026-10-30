// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/snap"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// synthesise answers a refresh request without the store, from what was
// recorded of the store's answers (see recordRefresh). It is what a
// pkgproxy that is not contacting the store does, in place of a 503, so
// that a snap whose blob is cached can still be installed, downloaded and
// refreshed.
//
// Each action is answered on its own, and an action that cannot be is
// answered with an error result of its own, with a message snapd shows
// as it is, so that one snap that is not cached does not fail the others.
// What is offered is only ever what was the store's answer to the same
// question, and only when the whole install can succeed: the blob is
// cached, and nothing the client does next has to ask the store.
func (h *Handler) synthesise(w http.ResponseWriter, r *http.Request, req *refreshRequest) {
	h.writeSynthesised(w, r, h.synthesiseAll(r, req))
}

// synthesised is the answer to a refresh request made from the records.
type synthesised struct {
	results      []json.RawMessage
	storeVersion string
	// complete reports that every action was answered with a record, none
	// with an error result of its own.
	complete bool
}

// synthesiseAll answers every action of req from the records.
func (h *Handler) synthesiseAll(r *http.Request, req *refreshRequest) synthesised {
	ctx := r.Context()
	scope := refreshScope(r.Header, req.Fields)
	base := h.externalBaseFor(r)

	out := synthesised{results: make([]json.RawMessage, 0, len(req.Actions)), complete: true}

	for _, a := range req.Actions {
		result, version, answered := h.synthesiseAction(ctx, scope, req, a, base)
		out.results = append(out.results, result)
		out.complete = out.complete && answered

		if out.storeVersion == "" {
			out.storeVersion = version
		}
	}

	return out
}

func (h *Handler) writeSynthesised(w http.ResponseWriter, r *http.Request, s synthesised) {
	body, err := json.Marshal(struct {
		Results   []json.RawMessage `json:"results"`
		ErrorList []json.RawMessage `json:"error-list"`
	}{s.results, []json.RawMessage{}})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	// snapd learns the store's API version from this header, as it does
	// from the real store's.
	if s.storeVersion != "" {
		w.Header().Set(headerStoreVersion, s.storeVersion)
	}

	w.Header().Set(httpheader.ContentType, httpheader.JSON)
	w.Header().Set(headerSynthesised, h.Offline.Mode().String())

	reqlog.SetOutcome(r, reqlog.OutcomeSynthesised)

	_, _ = w.Write(body)
}

// synthesiseAction answers one action, with the store version of the
// record it used, if any, and whether it could be answered from a record.
func (h *Handler) synthesiseAction(ctx context.Context, scope string, req *refreshRequest, a refreshAction, base string) (result json.RawMessage, storeVersion string, answered bool) {
	if a.Action == actionFetchAssertions {
		// Nothing is newer than what the client has, as far as it can
		// be told; the assertions it needs for an install are fetched
		// from the cache one by one, which is what it does when it is
		// not told otherwise.
		return mustMarshal(map[string]any{keyResult: resultFetchAssertions, "key": a.Key, "assertion-stream-urls": []string{}}), "", true
	}

	c := req.contextFor(a)

	key, installKey, ok := actionKeys(scope, a, c)
	if !ok {
		if a.constrained(c) {
			return errorResult(a, fmt.Sprintf(msgConstrained, describeAction(a, c))), "", false
		}

		return errorResult(a, fmt.Sprintf(msgActionUnsupported, a.Action)), "", false
	}

	rec, ok := h.loadRecord(ctx, key)

	// A snap that was only installed through the proxy has no record of a
	// refresh: nothing newer was ever offered. What the install was
	// answered with is then the newest the proxy knows of, and either is
	// what the client has, or is newer or older than it, as for a refresh.
	if installKey != "" {
		if inst, found := h.loadRecord(ctx, installKey); found && (!ok || inst.Revision > rec.Revision) {
			rec, ok = inst, true
		}
	}

	if !ok {
		return errorResult(a, fmt.Sprintf(msgNoRecord, describeAction(a, c))), "", false
	}

	if msg := h.unavailable(ctx, req, a, c, rec); msg != "" {
		return errorResult(a, msg), "", false
	}

	var v map[string]any
	if json.Unmarshal(rec.Result, &v) != nil {
		return errorResult(a, fmt.Sprintf(msgUnreadable, describeAction(a, c))), "", false
	}

	// The answer is the store's, but it is for this request: the key is
	// the one this client chose, and the URLs are for the way it reached
	// this proxy.
	v["instance-key"] = a.InstanceKey

	// An install record answers a refresh of the same snap, as the action
	// it answers is what the client matches the result to.
	v[keyResult] = a.Action

	// snapd tries a delta first and falls back to the full blob only after
	// retrying it for a minute and a half; whether a delta is cached is
	// not what the check of the blob says, so none is offered.
	dropDeltas(v)

	// The callback is told of each blob URL rewritten, to remember where to
	// fetch it from; nothing is to be fetched for an answer made from a
	// record, whose blob is cached already, so it is a no-op.
	out, ok := rewriteJSON(v, base, func(string, int64, string, string, int) {}).(map[string]any)
	if !ok {
		return errorResult(a, fmt.Sprintf(msgUnreadable, describeAction(a, c))), "", false
	}

	return mustMarshal(out), rec.StoreVersion, true
}

// unavailable returns the message of the error result that says why a
// recorded answer cannot be given now, or is empty when it can.
func (h *Handler) unavailable(ctx context.Context, req *refreshRequest, a refreshAction, c *refreshContext, rec refreshRecord) string {
	what := describeAction(a, c)

	var res refreshResult
	if json.Unmarshal(rec.Result, &res) != nil {
		return fmt.Sprintf(msgUnreadable, what)
	}

	if a.Action == actionRefresh && c != nil {
		switch {
		case res.Snap.Revision == c.Revision:
			// What the client has is what the store last said: the
			// snap is up to date, as snapd understands a result that
			// names the revision it already has.
			return ""
		case res.Snap.Revision < c.Revision:
			return fmt.Sprintf(msgNoNewer, what, c.Revision)
		case !sameEpoch(rec.ContextEpoch, c.Epoch):
			return fmt.Sprintf(msgOtherEpoch, what)
		}
	}

	if _, err := h.Store.Stat(ctx, "sha3-384/"+strings.ToLower(res.Snap.Download.SHA3)); err != nil {
		return fmt.Sprintf(msgBlobNotCached, what, res.Snap.Revision)
	}

	// The install must not fail halfway: snapd goes on to fetch the
	// assertions that vouch for the blob.
	maxFormats := req.AssertionMaxFormats
	if len(maxFormats) == 0 {
		maxFormats = rec.AssertionMaxFormats
	}

	snapID := res.SnapID
	if snapID == "" {
		snapID = res.Snap.SnapID
	}

	if err := snap.CheckChain(h.assertionLookup(ctx, maxFormats), res.Snap.Download.SHA3, snapID, res.Snap.Revision); err != nil {
		return fmt.Sprintf(msgAssertionsNotCached, what, res.Snap.Revision, err)
	}

	return ""
}

// assertionLookup reads the assertions the cache holds, under the keys
// serveAssertion caches them by: snapd asks for each with the max-format
// it supports (store.Config.AssertionMaxFormats, the map it sends in a
// refresh), so a type that map does not name is looked for under any.
func (h *Handler) assertionLookup(ctx context.Context, maxFormats map[string]int) snap.AssertionLookup {
	return func(assertionType string, primaryKey ...string) ([]byte, bool) {
		path := snap.PathAssertionsPrefix + assertionType + "/" + strings.Join(primaryKey, "/")

		var queries []url.Values

		if n, ok := maxFormats[assertionType]; ok {
			queries = append(queries, url.Values{snap.QueryMaxFormat: {strconv.Itoa(n)}})
		} else {
			for n := range maxAssertionFormatGuess {
				queries = append(queries, url.Values{snap.QueryMaxFormat: {strconv.Itoa(n)}})
			}
		}

		queries = append(queries, nil)

		for _, q := range queries {
			rc, _, err := h.Store.Open(ctx, assertionKey(path, q))
			if err != nil {
				if !errors.Is(err, store.ErrNotFound) {
					// Not that it is absent: the store is failing, and
					// the install is then not offered.
					h.logger().Warn(i18n.MarkForTranslation("cannot read a cached assertion"), logkey.Path, path, logkey.Error, err)
				}

				continue
			}

			data, err := io.ReadAll(io.LimitReader(rc, maxRecordedResultBytes))
			_ = rc.Close()

			if err == nil {
				return data, true
			}
		}

		return nil, false
	}
}

// maxAssertionFormatGuess is how many formats (0 up to, not including, this)
// an assertion type is tried under when the client did not say which it
// supports: no assertion type has had anywhere near that many.
const maxAssertionFormatGuess = 10

// Messages of the error results, which snapd shows as they are. They are
// in English, whole sentences with the snap and revision filled in, and not
// translated: they are protocol payload read by snapd, which has no locale
// of the client's to ask for, and a message that varies with the daemon's
// locale could not be matched on by tests or by people searching for it
// (see docs/design/l10n.md section 22). The one error that is spliced in is the
// error of the check of the assertion chain, whose Error() is English.
const (
	msgConstrained         = "pkgproxy is not contacting the store and cannot answer %s with a cohort or validation sets"
	msgActionUnsupported   = "pkgproxy is not contacting the store and cannot answer a %s action"
	msgNoRecord            = "pkgproxy is not contacting the store and has no recorded answer for %s"
	msgUnreadable          = "pkgproxy is not contacting the store and its record of %s is unreadable"
	msgNoNewer             = "pkgproxy is not contacting the store and has no newer revision of %s than revision %d recorded"
	msgOtherEpoch          = "pkgproxy is not contacting the store and has a newer revision of %s recorded, but for a client with another epoch"
	msgBlobNotCached       = "pkgproxy is not contacting the store and has %s revision %d recorded, but its blob is not cached"
	msgAssertionsNotCached = "pkgproxy is not contacting the store and has %s revision %d cached, but its assertions are incomplete: %v"
)

// sameEpoch reports whether two epochs, recorded and current, are the
// same. A missing epoch is the epoch 0.
func sameEpoch(recorded, current json.RawMessage) bool {
	zero := json.RawMessage(`{"read":[0],"write":[0]}`)

	if len(recorded) == 0 || string(recorded) == jsonNull {
		recorded = zero
	}

	if len(current) == 0 || string(current) == jsonNull {
		current = zero
	}

	return sameJSON(recorded, current)
}

func describeAction(a refreshAction, c *refreshContext) string {
	switch {
	case a.Name != "":
		return a.Name
	case a.SnapID != "":
		return "snap " + a.SnapID
	case c != nil:
		return "snap " + c.SnapID
	default:
		return "the snap"
	}
}

// errorResult is the result that tells snapd one action failed. The code
// is none of those snapd knows, so the message is what it shows.
func errorResult(a refreshAction, message string) json.RawMessage {
	res := map[string]any{
		keyResult:      resultError,
		"instance-key": a.InstanceKey,
		"error":        map[string]any{keyCode: errCodeUnavailable, keyMessage: message},
	}

	if a.Name != "" {
		res["name"] = a.Name
	}

	if a.SnapID != "" {
		res["snap-id"] = a.SnapID
	}

	return mustMarshal(res)
}

func mustMarshal(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}

	return data
}

// dropDeltas empties the deltas of the download of the snap in result, a
// store result.
func dropDeltas(result map[string]any) {
	if snapObj, ok := result["snap"].(map[string]any); ok {
		if download, ok := snapObj["download"].(map[string]any); ok {
			download["deltas"] = []any{}
		}
	}
}
