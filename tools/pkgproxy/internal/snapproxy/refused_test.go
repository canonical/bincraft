// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

func TestRefusedAnswer_IsA424WithTheStoresErrorList(t *testing.T) {
	for _, tc := range []struct {
		mode    offline.Mode
		message string
	}{
		{offline.ModeOffline, "pkgproxy is offline and the content is not in its cache"},
		{offline.ModeStoreOverloaded, "pkgproxy is giving the store a rest, as it looked overloaded, and the content is not in its cache"},
	} {
		status, contentType, body := RefusedAnswer(httptest.NewRequest(http.MethodGet, "/v2/assertions/account/x", nil), 0, tc.mode)

		if status != http.StatusFailedDependency || contentType != httpheader.JSON {
			t.Errorf("%v: status %d, content type %q, want %d, %q", tc.mode, status, contentType, http.StatusFailedDependency, httpheader.JSON)
		}

		var got struct {
			ErrorList []struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error-list"`
		}

		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("%v: body %q: %v", tc.mode, body, err)
		}

		if len(got.ErrorList) != 1 || got.ErrorList[0].Code != errCodeUnavailable || got.ErrorList[0].Message != tc.message {
			t.Errorf("%v: error list %+v, want one %q error saying %q", tc.mode, got.ErrorList, errCodeUnavailable, tc.message)
		}
	}
}
