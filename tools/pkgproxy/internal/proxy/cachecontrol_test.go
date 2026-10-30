// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package proxy

import (
	"net/http"
	"testing"
	"time"
)

func TestClientMaxAge(t *testing.T) {
	cases := []struct {
		name   string
		hdr    http.Header
		want   time.Duration
		wantOK bool
	}{
		{name: "no preference"},
		{name: "no-cache", hdr: http.Header{"Cache-Control": {"no-cache"}}, wantOK: true},
		{name: "no-cache, any case and spacing", hdr: http.Header{"Cache-Control": {"max-stale=5,  No-Cache "}}, wantOK: true},
		{name: "no-cache with field list", hdr: http.Header{"Cache-Control": {`no-cache="Set-Cookie"`}}, wantOK: true},
		{name: "max-age=0", hdr: http.Header{"Cache-Control": {"max-age=0"}}, wantOK: true},
		{name: "max-age=90", hdr: http.Header{"Cache-Control": {"max-age=90"}}, want: 90 * time.Second, wantOK: true},
		{name: "max-age quoted", hdr: http.Header{"Cache-Control": {`max-age="90"`}}, want: 90 * time.Second, wantOK: true},
		{name: "smallest max-age wins", hdr: http.Header{"Cache-Control": {"max-age=90", "max-age=30"}}, want: 30 * time.Second, wantOK: true},
		{name: "garbage max-age is no preference", hdr: http.Header{"Cache-Control": {"max-age=soon"}}},
		{name: "negative max-age is no preference", hdr: http.Header{"Cache-Control": {"max-age=-5"}}},
		{name: "unrelated directives", hdr: http.Header{"Cache-Control": {"no-store, private"}}},
		{name: "Pragma no-cache alone", hdr: http.Header{"Pragma": {"no-cache"}}, wantOK: true},
		{name: "Pragma ignored next to Cache-Control", hdr: http.Header{"Pragma": {"no-cache"}, "Cache-Control": {"max-age=60"}}, want: time.Minute, wantOK: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := clientMaxAge(c.hdr)
			if got != c.want || ok != c.wantOK {
				t.Errorf("clientMaxAge = %v, %v; want %v, %v", got, ok, c.want, c.wantOK)
			}
		})
	}
}
