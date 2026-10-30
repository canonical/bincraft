// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"net/http"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

// RefusedAnswer is the offline.Answer for the snap side: what snapd is
// answered with when what it asked for is not in the cache and the store is
// not being contacted.
//
// It is not a 503, which every other client is answered with. snapd retries
// every 5xx for about half a minute (defaultRetryStrategy), for every
// request, before it reports "unexpected HTTP status code 503": an install
// that cannot succeed would stall for that long at each of its requests,
// and the explanation, which snapd never shows from a body it does not
// parse, would not reach the user. A 424 (the request failed because a
// dependency did, here the store) is not retried; with the store's own JSON
// error list, which snapd decodes for assertions, its message is the one
// snapd reports ("assertion service error: ..."), and, as the code is not
// "not-found", it is not mistaken for the assertion being absent.
func RefusedAnswer(_ *http.Request, _ time.Duration, mode offline.Mode) (int, string, string) {
	// English, whole sentences, not translated: see the messages in synth.go.
	message := "pkgproxy is offline and the content is not in its cache"
	if mode != offline.ModeOffline {
		message = "pkgproxy is giving the store a rest, as it looked overloaded, and the content is not in its cache"
	}

	body, _ := json.Marshal(map[string]any{"error-list": []map[string]string{{keyCode: errCodeUnavailable, keyMessage: message}}})

	return http.StatusFailedDependency, httpheader.JSON, string(body)
}
