// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// What snapd asks the store in POST /v2/snaps/refresh is the one thing
// that is per client and cannot be cached: the context lists what the
// client has installed. But what the store answers an action is not per
// client: installing a snap from a channel, or refreshing it from a
// revision, has the same answer for every client that asks the same
// thing of the same store, which is why recording the answers lets this
// handler give them again when it is not contacting the store (see
// synthesise).
//
// The set of snaps that can be installed that way is the set whose answer
// was recorded and whose blob is cached, which is also the set whose blob
// URL pkgproxy ever learned: the store's answer is where the URL came from.

// maxRefreshBody bounds a refresh request: snapd sends one entry per
// installed snap.
const maxRefreshBody = 4 << 20

// refreshRequest is the body of POST /v2/snaps/refresh, as far as this
// package looks into it.
type refreshRequest struct {
	Context             []refreshContext `json:"context"`
	Actions             []refreshAction  `json:"actions"`
	Fields              []string         `json:"fields"`
	AssertionMaxFormats map[string]int   `json:"assertion-max-formats"`
}

// refreshContext is what a client has installed of one snap.
type refreshContext struct {
	SnapID           string          `json:"snap-id"`
	InstanceKey      string          `json:"instance-key"`
	Revision         int             `json:"revision"`
	TrackingChannel  string          `json:"tracking-channel"`
	Epoch            json.RawMessage `json:"epoch"`
	CohortKey        string          `json:"cohort-key"`
	IgnoreValidation bool            `json:"ignore-validation"`
	ValidationSets   json.RawMessage `json:"validation-sets"`
}

// refreshAction is one thing a client asks of the store.
type refreshAction struct {
	Action           string          `json:"action"`
	InstanceKey      string          `json:"instance-key"`
	SnapID           string          `json:"snap-id"`
	Name             string          `json:"name"`
	Channel          string          `json:"channel"`
	Revision         int             `json:"revision"`
	Key              string          `json:"key"`
	CohortKey        string          `json:"cohort-key"`
	IgnoreValidation bool            `json:"ignore-validation"`
	ValidationSets   json.RawMessage `json:"validation-sets"`
}

// constrained reports whether the client puts a condition on the answer
// that the key of a record does not hold: a cohort, which pins what the
// store answers to the revisions the cohort was given, or validation sets,
// which constrain which revisions may be chosen. The store's answer to such
// an action is not the one for any other, so none is recorded or given.
func (a refreshAction) constrained(c *refreshContext) bool {
	if a.CohortKey != "" || a.IgnoreValidation || hasJSON(a.ValidationSets) {
		return true
	}

	return a.Action == actionRefresh && c != nil && (c.CohortKey != "" || c.IgnoreValidation || hasJSON(c.ValidationSets))
}

// hasJSON reports whether v is a JSON value that says something: not
// missing, null, nor empty.
func hasJSON(v json.RawMessage) bool {
	var x any
	if json.Unmarshal(v, &x) != nil {
		// Not JSON at all; the client said something.
		return len(bytes.TrimSpace(v)) > 0
	}

	switch t := x.(type) {
	case nil:
		return false
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	default:
		return true
	}
}

// Actions of a refresh request.
const (
	actionInstall         = "install"
	actionRefresh         = "refresh"
	actionDownload        = "download"
	actionFetchAssertions = "fetch-assertions"
)

// Kinds of record, the part of a record's key that says what it is the
// answer to. kindInstallByID is the answer to an install, kept under the
// snap id as well as the name (see recordRefresh and actionKeys).
const (
	kindInstallByID  = "install-id"
	refreshKeyPrefix = "refresh/"
)

// Names in the results this package makes, and what it says about them.
const (
	resultError           = "error"
	resultFetchAssertions = actionFetchAssertions
	keyResult             = "result"
	keyMessage            = "message"
	keyCode               = "code"
	errCodeUnavailable    = "pkgproxy-offline"
	jsonNull              = "null"
)

// Headers of the store's API that this package reads or sets.
const (
	headerStoreVersion = "Snap-Store-Version"
	headerSynthesised  = "X-Pkgproxy-Synthesised"
)

// Limits and defaults.
const (
	defaultRefreshChannel  = "stable"
	maxRecordedResultBytes = 1 << 20
)

// refreshResult is one entry of the response's "results", as far as this
// package looks into it.
type refreshResult struct {
	Result      string `json:"result"`
	InstanceKey string `json:"instance-key"`
	SnapID      string `json:"snap-id"`
	Snap        struct {
		SnapID   string `json:"snap-id"`
		Revision int    `json:"revision"`
		// Private is whether the snap is private; snapd always asks.
		Private  *bool `json:"private"`
		Download struct {
			SHA3 string `json:"sha3-384"`
			Size int64  `json:"size"`
		} `json:"download"`
	} `json:"snap"`
}

// refreshRecord is what is kept of one result: the store's answer to an
// action, as the store gave it, before its URLs were rewritten.
type refreshRecord struct {
	RecordedAt   time.Time `json:"recorded-at"`
	StoreVersion string    `json:"store-version,omitempty"`
	// ContextEpoch is the epoch the client that was refreshed had; a
	// refresh is only ever answered with a revision to a client with the
	// same one, as the store would not hop across epochs the same way.
	ContextEpoch        json.RawMessage `json:"context-epoch,omitempty"`
	AssertionMaxFormats map[string]int  `json:"assertion-max-formats,omitempty"`
	Revision            int             `json:"revision"`
	Result              json.RawMessage `json:"result"`
}

// normaliseChannel spells a channel as the store is asked for it: as sent,
// but for the empty one, which is "stable". "stable" is not "latest/stable":
// snapd says it supports default tracks (Snap-Device-Capabilities), and the
// store reads a channel without a track as one of the snap's default track,
// which for a snap that has one is not "latest". A revision asked for by
// number has none.
func normaliseChannel(channel string, revision int) string {
	if revision != 0 {
		return ""
	}

	if channel = strings.TrimSpace(channel); channel == "" {
		return defaultRefreshChannel
	}

	return channel
}

// refreshScope identifies what the store's answer to an action depends on
// besides the action: the series, architecture and store the client is
// in, whether it is classic, what it says it supports (default tracks, for
// one) and the fields it asked for.
func refreshScope(h http.Header, fields []string) string {
	series := h.Get(headerSeries)
	if series == "" {
		series = "16"
	}

	sum := sha256.Sum256([]byte(strings.Join([]string{
		series, h.Get(headerArch), h.Get(headerStore), h.Get(headerClassic), h.Get(headerCapabilities), strings.Join(fields, ","),
	}, "\x00")))

	return hex.EncodeToString(sum[:16])
}

// recordKey is the store key of the answer to an action of kind (install,
// download or refresh) for the snap id (a name, or a snap id for a
// refresh), from channel or revision.
func recordKey(scope, kind, id, channel string, revision int) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{id, normaliseChannel(channel, revision), strconv.Itoa(revision)}, "\x00")))

	return refreshKeyPrefix + scope + "/" + kind + "/" + hex.EncodeToString(sum[:16])
}

// actionKeys are the store keys of what action is answered with: key, and,
// for a refresh, also the key of the install of the same snap id from the
// same channel, which answers a refresh of a snap that was only ever
// installed through the proxy, with no newer revision offered by an online
// refresh to record.
func actionKeys(scope string, a refreshAction, ctx *refreshContext) (key, installKey string, ok bool) {
	if a.constrained(ctx) {
		return "", "", false
	}

	switch a.Action {
	case actionInstall, actionDownload:
		if a.Name == "" {
			return "", "", false
		}

		return recordKey(scope, a.Action, a.Name, a.Channel, a.Revision), "", true
	case actionRefresh:
		if ctx == nil {
			return "", "", false
		}

		channel := a.Channel
		if channel == "" && a.Revision == 0 {
			channel = ctx.TrackingChannel
		}

		return recordKey(scope, actionRefresh, ctx.SnapID, channel, a.Revision),
			recordKey(scope, kindInstallByID, ctx.SnapID, channel, a.Revision), true
	default:
		return "", "", false
	}
}

// installByIDKey is the store key under which the answer to the install
// action a, which res answered, is kept for the snap id.
func installByIDKey(scope string, a refreshAction, res *refreshResult) string {
	id := res.SnapID
	if id == "" {
		id = res.Snap.SnapID
	}

	if id == "" {
		return ""
	}

	return recordKey(scope, kindInstallByID, id, a.Channel, a.Revision)
}

// contextFor returns the context entry an action refers to.
func (req *refreshRequest) contextFor(a refreshAction) *refreshContext {
	for i := range req.Context {
		if req.Context[i].InstanceKey == a.InstanceKey {
			return &req.Context[i]
		}
	}

	return nil
}

// serveRefresh serves POST /v2/snaps/refresh: relayed to the store and its
// answers recorded, or, when the store is not being contacted, answered
// from the records (see synthesise).
func (h *Handler) serveRefresh(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRefreshBody))
	if err != nil {
		status := http.StatusBadRequest

		if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
			status = http.StatusRequestEntityTooLarge
		}

		http.Error(w, err.Error(), status)

		return
	}

	var req refreshRequest

	parsed := json.Unmarshal(body, &req) == nil

	if parsed && h.Offline.Refusing(h.StoreURL.Host) {
		h.synthesise(w, r, &req)

		return
	}

	var raw []byte

	res, err := h.fetch(r.Context(), r, body, nil, h.externalBaseFor(r), func(b []byte) { raw = b })

	switch {
	case err == nil && !res.failed():
		// A brand store's answers may depend on the device, and are not
		// recorded. A user's are, for public snaps only (recordRefresh).
		var recorded []refreshResult
		if parsed && res.status == http.StatusOK && !brandStoreSession(r) {
			recorded = h.recordRefresh(r, &req, raw, res.header.Get(headerStoreVersion))
		}

		reqlog.SetOutcome(r, reqlog.OutcomePassthrough)
		writeFetched(w, res)

		// Once snapd has its answer, fetch what it may not ask for.
		if len(recorded) > 0 {
			_ = http.NewResponseController(w).Flush()

			fetched, incomplete := h.prefetchAssertions(context.WithoutCancel(r.Context()), h.externalBaseFor(r), req.AssertionMaxFormats, recorded)

			// The request's access-log line, written when this handler
			// returns, so after the fetch ahead, says what it did: that
			// it is there tells a test, or a reader, that it is done.
			reqlog.SetAttr(r, logkey.AssertionsFetched, fetched)
			reqlog.SetAttr(r, logkey.ChainsIncomplete, incomplete)
		}
	case parsed && h.Offline.Mode() == offline.ModeStoreOverloaded && h.canFallBack(w, r, &req):
		// The store has trouble, and what was recorded answers all of it.
	case err != nil:
		h.logger().Error(i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), logkey.URL, r.URL.String(), logkey.Error, err)
		http.Error(w, logmsg.CannotFetchFromUpstream, http.StatusBadGateway)
	default:
		writeFetched(w, res)
	}
}

// canFallBack answers req from the records, and reports true, when every
// action can be answered from them. Otherwise it does nothing: when the
// store fails once, its failure is what the client should hear, so that
// snapd retries, as it does a 5xx, instead of taking an error result of
// its own, which it does not, for a store that was in fact contacted.
func (h *Handler) canFallBack(w http.ResponseWriter, r *http.Request, req *refreshRequest) bool {
	s := h.synthesiseAll(r, req)
	if !s.complete {
		return false
	}

	h.writeSynthesised(w, r, s)

	return true
}

// recordRefresh keeps the store's answer to every action of req that has
// one worth keeping, from raw, the response's JSON as the store sent it,
// and returns the results it kept.
func (h *Handler) recordRefresh(r *http.Request, req *refreshRequest, raw []byte, storeVersion string) []refreshResult {
	var resp struct {
		Results []json.RawMessage `json:"results"`
	}

	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}

	var recorded []refreshResult

	actions := make(map[string]refreshAction, len(req.Actions))
	for _, a := range req.Actions {
		actions[a.InstanceKey] = a
	}

	scope := refreshScope(r.Header, req.Fields)
	ctx := r.Context()

	for _, rawResult := range resp.Results {
		var res refreshResult
		if json.Unmarshal(rawResult, &res) != nil || res.Snap.Download.SHA3 == "" || len(rawResult) > maxRecordedResultBytes {
			continue
		}

		// The answer to a logged-in user is recorded, for anyone, only
		// for a snap the store says is public: the answer for one does
		// not depend on who asks. A private snap's, or one the store
		// does not say, would show it to others.
		if userAuthenticated(r) && !(snapPrivacy{res.Snap.Private}).public() {
			continue
		}

		a, ok := actions[res.InstanceKey]
		if !ok || a.Action != res.Result {
			continue
		}

		c := req.contextFor(a)

		key, _, ok := actionKeys(scope, a, c)
		if !ok {
			continue
		}

		rec := refreshRecord{
			RecordedAt:          h.now(),
			StoreVersion:        storeVersion,
			AssertionMaxFormats: req.AssertionMaxFormats,
			Revision:            res.Snap.Revision,
			Result:              rawResult,
		}

		if c != nil {
			rec.ContextEpoch = c.Epoch
		}

		// A refresh only ever moves forward: the newest revision seen
		// is the one worth giving again.
		h.putRecord(ctx, key, rec, a.Action == actionRefresh)

		if a.Action == actionInstall {
			if idKey := installByIDKey(scope, a, &res); idKey != "" {
				h.putRecord(ctx, idKey, rec, true)
			}
		}

		recorded = append(recorded, res)
	}

	return recorded
}

// putRecord stores rec at key. When newestWins, a record of a newer
// revision that is already there is kept. The check and the write are one
// step with respect to other putRecord calls for the key, or two clients
// recording at once could leave the older one.
func (h *Handler) putRecord(ctx context.Context, key string, rec refreshRecord, newestWins bool) {
	unlock := h.recordLocks.lock(key)
	defer unlock()

	if old, ok := h.loadRecord(ctx, key); ok && newestWins && old.Revision > rec.Revision {
		return
	}

	data, err := json.Marshal(rec)
	if err != nil {
		return
	}

	if err := store.Put(ctx, h.Store, key, data, store.ObjectMeta{StoredAt: h.now(), ContentType: httpheader.JSON}); err != nil {
		h.logger().Warn(i18n.MarkForTranslation(cannotCacheRelayedRespMsg), logkey.Key, key, logkey.Error, err)
	}
}

// keyedMutex is a mutex per key, forgotten when no one holds or waits for it.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	sync.Mutex
	users int
}

// lock takes the mutex of key and returns the function that releases it.
func (k *keyedMutex) lock(key string) (unlock func()) {
	k.mu.Lock()

	if k.locks == nil {
		k.locks = make(map[string]*keyedLock)
	}

	l := k.locks[key]
	if l == nil {
		l = new(keyedLock)
		k.locks[key] = l
	}

	l.users++
	k.mu.Unlock()

	l.Lock()

	return func() {
		l.Unlock()
		k.mu.Lock()

		if l.users--; l.users == 0 {
			delete(k.locks, key)
		}

		k.mu.Unlock()
	}
}

// loadRecord reads the record at key.
func (h *Handler) loadRecord(ctx context.Context, key string) (refreshRecord, bool) {
	rc, _, err := h.Store.Open(ctx, key)
	if err != nil {
		return refreshRecord{}, false
	}

	defer func() { _ = rc.Close() }()

	data, err := io.ReadAll(io.LimitReader(rc, maxRecordedResultBytes*2))
	if err != nil {
		return refreshRecord{}, false
	}

	var rec refreshRecord
	if json.Unmarshal(data, &rec) != nil {
		return refreshRecord{}, false
	}

	return rec, true
}

// sameJSON reports whether a and b are the same JSON, however spelled.
func sameJSON(a, b json.RawMessage) bool {
	var av, bv any
	if json.Unmarshal(a, &av) != nil || json.Unmarshal(b, &bv) != nil {
		return false
	}

	return reflect.DeepEqual(av, bv)
}
