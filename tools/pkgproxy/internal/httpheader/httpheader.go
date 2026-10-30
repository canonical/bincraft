// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package httpheader names the HTTP header and content-type strings that
// internal/origin, internal/proxy, and internal/snapproxy all read or
// write when relaying cache metadata — net/http doesn't export constants
// for these, so this package is the single spelling all three agree on.
package httpheader

// Header names.
const (
	Accept            = "Accept"
	AcceptLanguage    = "Accept-Language"
	AcceptEncoding    = "Accept-Encoding"
	AcceptRanges      = "Accept-Ranges"
	Allow             = "Allow"
	CacheControl      = "Cache-Control"
	Connection        = "Connection"
	ContentLanguage   = "Content-Language"
	ContentLength     = "Content-Length"
	ContentRange      = "Content-Range"
	ContentType       = "Content-Type"
	ContentEncoding   = "Content-Encoding"
	ETag              = "ETag"
	IfMatch           = "If-Match"
	IfModifiedSince   = "If-Modified-Since"
	IfNoneMatch       = "If-None-Match"
	IfRange           = "If-Range"
	IfUnmodifiedSince = "If-Unmodified-Since"
	LastModified      = "Last-Modified"
	Pragma            = "Pragma"
	Range             = "Range"
	RetryAfter        = "Retry-After"
	UserAgent         = "User-Agent"
	Vary              = "Vary"
)

// AllowGetHead is the Allow header value for a handler that only accepts
// GET and HEAD (every reverse-relay side's protocol surface — gomodproxy,
// lxdproxy — is GET-only by definition, with HEAD accepted for
// curl-based debugging).
const AllowGetHead = "GET, HEAD"

// Bytes is the Accept-Ranges/Content-Range unit pkgproxy speaks; it's the
// only range unit HTTP defines besides "none".
const Bytes = "bytes"

// OctetStream is the fallback Content-Type for blobs with no more
// specific media type.
const OctetStream = "application/octet-stream"

// JSON is the Content-Type for pkgproxy's own JSON responses — cached
// snap info bodies (relayed verbatim from the store) and internal/
// statsapi's reporting endpoints.
const JSON = "application/json"

// PlainText is the media type of a plain-text response.
const PlainText = "text/plain; charset=utf-8"

// Content-Range value formats, per RFC 9110 §14.4.
const (
	ContentRangeFormat        = "bytes %d-%d/%d"
	ContentRangeUnknownFormat = "bytes */%d"
)
