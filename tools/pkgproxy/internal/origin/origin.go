// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package origin fetches content from upstream apt archives over HTTP.
package origin

import (
	"context"
	"io"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httprange"
)

// ByteRange is an inclusive [Start, End] byte range, mirroring HTTP's
// Range: bytes=<start>-<end> semantics. End < 0 means "to EOF".
type ByteRange = httprange.Range

// ConditionalHeaders carries the request-side caching hints the proxy may
// send upstream: a conditional-GET timestamp and/or a byte range.
type ConditionalHeaders struct {
	IfModifiedSince time.Time // zero value: no If-Modified-Since sent
	// IfNoneMatch is the client's If-None-Match value, relayed verbatim
	// by passthrough. Empty: not sent.
	IfNoneMatch string
	Range       *ByteRange
	// IfRange is the client's If-Range value (an entity tag or HTTP-date),
	// relayed verbatim next to Range so the origin itself ignores a Range
	// that belongs to a different generation of the entity. Empty: not sent.
	IfRange string
}

// Response is an origin HTTP response, normalized to the fields the proxy
// cares about. Callers must close Body when non-nil.
type Response struct {
	StatusCode   int // 200, 304, 206, 404, ...
	Body         io.ReadCloser
	Size         int64 // Content-Length if known, else -1
	ETag         string
	LastModified time.Time
	AcceptRanges bool
	// ContentRange is the Content-Range header of a 206 or 416, relayed
	// verbatim; empty if the origin sent none.
	ContentRange string
}

// Fetcher fetches one URL from an origin archive.
type Fetcher interface {
	Fetch(ctx context.Context, url string, cond ConditionalHeaders) (*Response, error)
}
