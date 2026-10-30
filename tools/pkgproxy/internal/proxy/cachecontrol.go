// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
)

// Request Cache-Control directives (and the Pragma value) clientMaxAge
// understands.
const (
	directiveNoCache = "no-cache"
	directiveMaxAge  = "max-age"
)

// clientMaxAge extracts the oldest cached response the client will accept,
// from its request Cache-Control (RFC 9111 §5.2.1): "no-cache" means "check
// with the origin first", which is max-age=0; "max-age=N" is N seconds.
// Pragma: no-cache is the HTTP/1.0 spelling and only counts when there is
// no Cache-Control at all. ok is false if the client expressed no
// preference. apt emits these for Acquire::http::No-Cache and ::Max-Age.
func clientMaxAge(h http.Header) (maxAge time.Duration, ok bool) {
	cc := h.Values(httpheader.CacheControl)
	if len(cc) == 0 {
		if strings.Contains(strings.ToLower(strings.Join(h.Values(httpheader.Pragma), ",")), directiveNoCache) {
			return 0, true
		}

		return 0, false
	}

	for _, line := range cc {
		for directive := range strings.SplitSeq(line, ",") {
			name, value, _ := strings.Cut(strings.TrimSpace(directive), "=")

			switch strings.ToLower(name) {
			case directiveNoCache:
				return 0, true
			case directiveMaxAge:
				secs, err := strconv.ParseInt(strings.Trim(value, `" `), 10, 64)
				if err == nil && secs >= 0 {
					if !ok || time.Duration(secs)*time.Second < maxAge {
						maxAge, ok = time.Duration(secs)*time.Second, true
					}
				}
			}
		}
	}

	return maxAge, ok
}
