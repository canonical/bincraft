// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package httprange is the one place pkgproxy's cache-serving handlers
// (apt, snap, LXD) interpret HTTP range and conditional requests: parsing
// the Range header, evaluating If-Range against the entity about to be
// served, answering If-None-Match/If-Modified-Since with 304, and writing
// 206/416 responses from a Store object.
//
// Only the single-range forms clients actually use to resume downloads are
// supported ("bytes=N-" and "bytes=N-M"); anything else is treated as "no
// range requested" and the whole body is served.
package httprange

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// Range is an inclusive [Start, End] byte range, mirroring HTTP's
// Range: bytes=<start>-<end> semantics. End < 0 means "to EOF".
type Range struct {
	Start int64
	End   int64
}

// Parse parses an HTTP Range header of the form "bytes=<start>-<end>" or
// "bytes=<start>-" (open-ended, End == -1). Multi-range and suffix-range
// ("bytes=-500") requests are not supported and report ok == false, which
// callers treat as "no range requested" (serve the full body).
func Parse(header string) (Range, bool) {
	const prefix = "bytes="
	if !strings.HasPrefix(header, prefix) {
		return Range{}, false
	}

	spec := strings.TrimPrefix(header, prefix)
	if strings.Contains(spec, ",") {
		return Range{}, false
	}

	startStr, endStr, found := strings.Cut(spec, "-")
	if !found || startStr == "" {
		return Range{}, false
	}

	start, err := strconv.ParseInt(startStr, 10, 64)
	if err != nil || start < 0 {
		return Range{}, false
	}

	if endStr == "" {
		return Range{Start: start, End: -1}, true
	}

	end, err := strconv.ParseInt(endStr, 10, 64)
	if err != nil || end < start {
		return Range{}, false
	}

	return Range{Start: start, End: end}, true
}

// Requested returns the byte range r asks for, or ok == false if the whole
// body must be served: no (supported) Range header, or an If-Range
// precondition that does not match the entity about to be served.
//
// apt resumes a partial download with "Range: bytes=N-" plus "If-Range:
// <Last-Modified of the partial>"; without this check, a cache entry that
// was refilled with newer content since would be spliced onto the stale
// partial (gitlab.com/zygoon/pkgproxy#22).
//
// etag and lastModified are the validators of the entity being served, and
// must be the very values the response advertises in ETag/Last-Modified.
func Requested(r *http.Request, etag string, lastModified time.Time) (Range, bool) {
	rng, ok := Parse(r.Header.Get(httpheader.Range))
	if !ok || !IfRangeMatches(r.Header.Get(httpheader.IfRange), etag, lastModified) {
		return Range{}, false
	}

	return rng, true
}

// IfRangeMatches implements the If-Range precondition of RFC 9110 §13.1.5
// against the validators of the entity about to be served. An absent
// header always matches. An entity tag must match strongly (a weak tag on
// either side never does); an HTTP-date must equal Last-Modified exactly.
// Anything unparseable, or a missing validator, fails closed — serving the
// whole body is always correct.
func IfRangeMatches(ifRange, etag string, lastModified time.Time) bool {
	ifRange = strings.TrimSpace(ifRange)
	if ifRange == "" {
		return true
	}

	if strings.HasPrefix(ifRange, `"`) || strings.HasPrefix(ifRange, "W/") {
		return !strings.HasPrefix(ifRange, "W/") && !strings.HasPrefix(etag, "W/") && etag != "" && ifRange == etag
	}

	t, err := http.ParseTime(ifRange)
	if err != nil || lastModified.IsZero() {
		return false
	}

	return t.Equal(lastModified.Truncate(time.Second))
}

// Bounds resolves rng against an entity of the given size, returning the
// inclusive [start, end] to send. ok is false if the range starts at or
// beyond the end of the entity (unsatisfiable).
func (rng Range) Bounds(size int64) (start, end int64, ok bool) {
	if rng.Start >= size {
		return 0, 0, false
	}

	end = rng.End
	if end < 0 || end >= size {
		end = size - 1
	}

	return rng.Start, end, true
}

// SetContentRange sets the Content-Range and Content-Length headers of a
// 206 response for [start, end] of an entity of the given size.
func SetContentRange(h http.Header, start, end, size int64) {
	h.Set(httpheader.ContentRange, fmt.Sprintf(httpheader.ContentRangeFormat, start, end, size))
	h.Set(httpheader.ContentLength, strconv.FormatInt(end-start+1, 10))
}

// NotModified reports whether a GET/HEAD request's If-None-Match or
// If-Modified-Since preconditions (RFC 9110 §13.1.2–3) are satisfied by the
// entity about to be served, i.e. whether the client's copy is current and a
// 304 should be sent instead of the body.
//
// If-None-Match takes precedence: when present, If-Modified-Since is
// ignored, whether or not the tag matched. Tags compare weakly ("W/" is
// ignored on both sides), "*" matches any existing entity. An unparseable or
// future-dated If-Modified-Since, and a missing Last-Modified, never yield a
// 304 — sending the body is always correct.
func NotModified(r *http.Request, etag string, lastModified time.Time) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}

	if inm := r.Header.Values(httpheader.IfNoneMatch); len(inm) > 0 {
		return noneMatchHits(strings.Join(inm, ","), etag)
	}

	ims := r.Header.Get(httpheader.IfModifiedSince)
	if ims == "" || lastModified.IsZero() {
		return false
	}

	t, err := http.ParseTime(ims)
	if err != nil || t.After(time.Now()) {
		return false
	}

	return !lastModified.Truncate(time.Second).After(t)
}

// noneMatchHits reports whether an If-None-Match field value ("*" or a
// comma-separated list of entity tags) matches etag under weak comparison.
func noneMatchHits(fieldValue, etag string) bool {
	opaque := func(tag string) string { return strings.TrimPrefix(strings.TrimSpace(tag), "W/") }

	for tag := range strings.SplitSeq(fieldValue, ",") {
		tag = strings.TrimSpace(tag)

		switch {
		case tag == "*":
			return true
		case etag != "" && opaque(tag) == opaque(etag):
			return true
		}
	}

	return false
}

// Entity describes a body of known size that Serve answers a request
// from: its validators, and how to read a slice of it.
type Entity struct {
	Size         int64
	ETag         string
	LastModified time.Time
	// Open returns the bytes [offset, offset+length) of the entity;
	// length < 0 means "to the end".
	Open func(offset, length int64) (io.ReadCloser, error)
	// FlushHeaders flushes the status line and headers as soon as they are
	// written, before any body byte is available — for an entity that is
	// still being produced, so the client sees a response immediately.
	FlushHeaders bool
}

// ServeStored writes the status and body for the object at key, which is
// size bytes long, from st. See Serve for the semantics.
func ServeStored(w http.ResponseWriter, r *http.Request, st store.Store, key string, size int64, etag string, lastModified time.Time) {
	Serve(w, r, Entity{
		Size:         size,
		ETag:         etag,
		LastModified: lastModified,
		Open: func(offset, length int64) (io.ReadCloser, error) {
			body, _, err := st.OpenRange(r.Context(), key, offset, length)
			return body, err
		},
	})
}

// ServeObject answers r with the cached object at key: a small object the
// cache holds no validator of its own for, so Last-Modified is when it was
// stored. It sets Content-Type, Accept-Ranges and Last-Modified, and then
// serves it as ServeStored does.
func ServeObject(w http.ResponseWriter, r *http.Request, st store.Store, key string, meta store.ObjectMeta, contentType string) {
	w.Header().Set(httpheader.ContentType, contentType)
	w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)

	if !meta.StoredAt.IsZero() {
		w.Header().Set(httpheader.LastModified, meta.StoredAt.UTC().Format(http.TimeFormat))
	}

	ServeStored(w, r, st, key, meta.Size, "", meta.StoredAt)
}

// ServeBytes answers r with data, a freshly fetched object that could not
// be cached, as ServeObject would have answered it from the cache.
func ServeBytes(w http.ResponseWriter, r *http.Request, data []byte, contentType string) {
	w.Header().Set(httpheader.ContentType, contentType)
	w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)

	Serve(w, r, Entity{
		Size: int64(len(data)),
		Open: func(offset, length int64) (io.ReadCloser, error) {
			end := int64(len(data))
			if length >= 0 {
				end = offset + length
			}

			return io.NopCloser(bytes.NewReader(data[offset:end])), nil
		},
	})
}

// answer is what Serve answers a request with: its status and, for a 206,
// the inclusive [start, end] of the entity it sends.
type answer struct {
	status     int
	start, end int64
}

// plan decides how Serve answers r from an entity of the given size and
// validators.
func plan(r *http.Request, size int64, etag string, lastModified time.Time) answer {
	if NotModified(r, etag, lastModified) {
		return answer{status: http.StatusNotModified}
	}

	if rng, ranged := Requested(r, etag, lastModified); ranged {
		start, end, ok := rng.Bounds(size)
		if !ok {
			return answer{status: http.StatusRequestedRangeNotSatisfiable}
		}

		return answer{status: http.StatusPartialContent, start: start, end: end}
	}

	return answer{status: http.StatusOK}
}

// BodyLength returns how many bytes of the entity Serve sends in answer
// to r, for an entity of the given size and validators (the very ones
// Serve is given): all of them for a 200, the range for a 206, and none
// for a HEAD, a 304 or a 416. It is what a cache hit saved, so the
// handlers record it before they serve.
func BodyLength(r *http.Request, size int64, etag string, lastModified time.Time) int64 {
	if r.Method == http.MethodHead {
		return 0
	}

	switch a := plan(r, size, etag, lastModified); a.status {
	case http.StatusOK:
		return size
	case http.StatusPartialContent:
		return a.end - a.start + 1
	default:
		return 0
	}
}

// ObjectBodyLength is BodyLength for the cached object ServeObject
// answers r with.
func ObjectBodyLength(r *http.Request, meta store.ObjectMeta) int64 {
	return BodyLength(r, meta.Size, "", meta.StoredAt)
}

// Serve writes the status and body for e: 304 if the client's
// If-None-Match/If-Modified-Since say its copy is current (see
// NotModified), else 206 for a satisfiable, validated Range, 416 for one
// starting past the end, 200 with the whole body otherwise. The caller sets
// every other header (Content-Type, Accept-Ranges, ETag, Last-Modified)
// beforehand — a 304 carries them, per RFC 9110 §15.4.5 — and e.ETag and
// e.LastModified are those same validators, against which the
// preconditions are evaluated.
func Serve(w http.ResponseWriter, r *http.Request, e Entity) {
	var (
		offset, length = int64(0), int64(-1)
		a              = plan(r, e.Size, e.ETag, e.LastModified)
	)

	switch a.status {
	case http.StatusNotModified:
		w.WriteHeader(http.StatusNotModified)

		return
	case http.StatusRequestedRangeNotSatisfiable:
		w.Header().Set(httpheader.ContentRange, fmt.Sprintf(httpheader.ContentRangeUnknownFormat, e.Size))
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)

		return
	case http.StatusPartialContent:
		offset, length = a.start, a.end-a.start+1
		SetContentRange(w.Header(), a.start, a.end, e.Size)
	default:
		w.Header().Set(httpheader.ContentLength, strconv.FormatInt(e.Size, 10))
	}

	body, err := e.Open(offset, length)
	if err != nil {
		w.Header().Del(httpheader.ContentRange)
		w.Header().Del(httpheader.ContentLength)
		http.Error(w, err.Error(), http.StatusInternalServerError)

		return
	}

	defer func() { _ = body.Close() }()

	w.WriteHeader(a.status)

	if !e.FlushHeaders {
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, body)
		}

		return
	}

	rc := http.NewResponseController(w)
	_ = rc.Flush()

	if r.Method != http.MethodHead {
		_, _ = io.Copy(flushWriter{w: w, rc: rc}, body)
	}
}

// flushWriter flushes every write of an entity that is still being
// produced, so the client gets each chunk as it arrives instead of once
// the server's write buffer fills. Over TCP the server mostly does this on
// its own, by handing the copy to the socket, but not for a chunked
// response or a connection of any other kind. It is not an io.ReaderFrom,
// so io.Copy goes through Write. A failed flush is left to the next Write
// to report: one that cannot flush at all still gets the whole body.
type flushWriter struct {
	w  io.Writer
	rc *http.ResponseController
}

func (fw flushWriter) Write(p []byte) (int, error) {
	n, err := fw.w.Write(p)
	if err == nil {
		_ = fw.rc.Flush()
	}

	return n, err
}
