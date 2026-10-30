// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package origin

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
)

// UserAgent is sent on every origin request. It intentionally does not
// impersonate apt's own User-Agent (Debian APT-HTTP/1.3) — see
// docs/design/apt.md §2.5, where this is noted as not required for
// correctness, only useful for origin-side traffic attribution.
const UserAgent = "pkgproxy/0 (+forward-proxy cache)"

// HTTPFetcher is the real Fetcher implementation, backed by net/http.
type HTTPFetcher struct {
	Client *http.Client
}

// NewHTTPFetcher returns an HTTPFetcher. A nil client uses http.DefaultClient.
func NewHTTPFetcher(client *http.Client) *HTTPFetcher {
	if client == nil {
		client = http.DefaultClient
	}

	return &HTTPFetcher{Client: client}
}

// Fetch implements Fetcher.
func (f *HTTPFetcher) Fetch(ctx context.Context, url string, cond ConditionalHeaders) (*Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set(httpheader.UserAgent, UserAgent)

	if !cond.IfModifiedSince.IsZero() {
		req.Header.Set(httpheader.IfModifiedSince, cond.IfModifiedSince.UTC().Format(http.TimeFormat))
	}

	if cond.IfNoneMatch != "" {
		req.Header.Set(httpheader.IfNoneMatch, cond.IfNoneMatch)
	}

	if r := cond.Range; r != nil {
		if r.End < 0 {
			req.Header.Set(httpheader.Range, fmt.Sprintf("bytes=%d-", r.Start))
		} else {
			req.Header.Set(httpheader.Range, fmt.Sprintf("bytes=%d-%d", r.Start, r.End))
		}

		if cond.IfRange != "" {
			req.Header.Set(httpheader.IfRange, cond.IfRange)
		}
	}

	resp, err := f.Client.Do(req)
	if err != nil {
		return nil, err
	}

	var lastModified time.Time

	if v := resp.Header.Get(httpheader.LastModified); v != "" {
		if t, err := http.ParseTime(v); err == nil {
			lastModified = t
		}
	}

	return &Response{
		StatusCode:   resp.StatusCode,
		Body:         resp.Body,
		Size:         resp.ContentLength,
		ETag:         resp.Header.Get(httpheader.ETag),
		LastModified: lastModified,
		AcceptRanges: resp.Header.Get(httpheader.AcceptRanges) == httpheader.Bytes,
		ContentRange: resp.Header.Get(httpheader.ContentRange),
	}, nil
}
