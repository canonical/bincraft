// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"strings"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

// maxDecodedBody bounds what a compressed store response may expand to,
// so a hostile or broken upstream cannot exhaust memory: the API's JSON
// responses are small, and assertions smaller still.
const maxDecodedBody = 256 << 20

var (
	errUnsupportedEncoding = l10n.D.Errorf("unsupported Content-Encoding")
	errDecodedTooLarge     = l10n.D.Errorf("the decompressed answer is too large")
)

// decodeBody undoes the Content-Encoding of body, a response body read
// from the store, so that it can be parsed and rewritten. It handles what
// the standard library can: gzip, and deflate (zlib-wrapped, or raw as
// some servers send it). An empty or "identity" encoding returns body
// as is; an encoding it cannot undo (br, zstd) is errUnsupportedEncoding.
//
// The store never has to be asked for compression: the Accept-Encoding of
// the client is dropped on the way upstream, and a response that is
// compressed anyway (as the store has been seen to do) is still decoded
// here, so its URLs are rewritten and the body cached in the clear.
func decodeBody(body []byte, encoding string) ([]byte, error) {
	encodings := splitEncodings(encoding)

	// Content-Encoding lists the encodings in the order they were applied,
	// so they are undone in reverse.
	for i := len(encodings) - 1; i >= 0; i-- {
		var (
			r   io.Reader
			err error
		)

		switch encodings[i] {
		case "gzip", "x-gzip":
			r, err = gzip.NewReader(bytes.NewReader(body))
		case "deflate":
			r, err = newDeflateReader(body)
		default:
			return nil, errUnsupportedEncoding
		}

		if err != nil {
			return nil, err
		}

		decoded, err := io.ReadAll(io.LimitReader(r, maxDecodedBody+1))
		if err != nil {
			return nil, err
		}

		if len(decoded) > maxDecodedBody {
			return nil, errDecodedTooLarge
		}

		body = decoded
	}

	return body, nil
}

// newDeflateReader reads body as the zlib-wrapped "deflate" HTTP means,
// falling back to the raw DEFLATE stream some servers send instead.
func newDeflateReader(body []byte) (io.Reader, error) {
	if r, err := zlib.NewReader(bytes.NewReader(body)); err == nil {
		return r, nil
	}

	return flate.NewReader(bytes.NewReader(body)), nil
}

// splitEncodings returns the non-identity content codings named by a
// Content-Encoding header value, lower-cased, in the order given.
func splitEncodings(value string) []string {
	var out []string

	for _, e := range strings.Split(value, ",") {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" && e != "identity" {
			out = append(out, e)
		}
	}

	return out
}
