// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

// TestAccessLog_BlobOutcomes checks that a snap download logs how it was
// served: fetched the first time, a hit after, and synthesised for a HEAD
// answered from what the store said of a blob not yet cached. The offline
// spread tests require every request served offline to say hit,
// synthesised or error, and a blob served from the cache said nothing.
func TestAccessLog_BlobOutcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := storedSnap{id: "otherid", revision: 7, blob: "other blob", epoch: `{"read":[0],"write":[0]}`}
		h, _, _ := newRefreshStore(t, map[string]storedSnap{"hello": hello, "other": other})
		buf, srv := logged(t, h)
		client := srv.Client() // which also sets srv.URL

		path := func(name string) string {
			t.Helper()

			_, results := h.refresh(t, install("install-0", name, "stable"), "", nil)
			if len(results) != 1 {
				t.Fatalf("refresh of %s: %v", name, results)
			}

			url := results[0]["snap"].(map[string]any)["download"].(map[string]any)["url"].(string)

			return strings.TrimPrefix(url, h.snapSrv.URL)
		}

		do := func(method, target string) string {
			t.Helper()
			buf.Reset()

			req, err := http.NewRequest(method, srv.URL+target, nil)
			if err != nil {
				t.Fatal(err)
			}

			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}

			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			// The line is logged when the handler returns, which may be after
			// the client has read the whole body.
			synctest.Wait()

			for _, line := range strings.Split(buf.String(), "\n") {
				if strings.Contains(line, "url="+target) {
					return line
				}
			}

			t.Fatalf("no log line for %s %s:\n%s", method, target, buf.String())

			return ""
		}

		blob := path("hello")

		for _, c := range []struct{ method, want string }{
			{http.MethodGet, "outcome=fetched"},
			{http.MethodGet, "outcome=hit"},
			{http.MethodHead, "outcome=hit"},
		} {
			if line := do(c.method, blob); !strings.Contains(line, c.want) {
				t.Errorf("%s %s: %s, want %s", c.method, blob, line, c.want)
			}
		}

		if line := do(http.MethodHead, path("other")); !strings.Contains(line, "outcome=synthesised") {
			t.Errorf("HEAD of an uncached blob: %s, want outcome=synthesised", line)
		}
	})
}
