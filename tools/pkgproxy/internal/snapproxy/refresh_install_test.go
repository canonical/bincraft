// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package snapproxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"gitlab.com/zygoon/pkgproxy/internal/offline"
)

func TestRefresh_ASnapOnlyInstalledThroughTheProxyIsRefreshedFromTheInstall(t *testing.T) {
	h, _, sw := newRefreshStore(t, map[string]storedSnap{"hello": hello})

	// Only an install is ever seen online: no refresh offered a newer
	// revision, so none was recorded.
	_, results := h.refresh(t, install("install-0", "hello", "stable"), "", nil)
	_ = h.fetchBlob(t, results[0])

	sw.SetMode(offline.ModeOffline)

	refreshFrom := func(revision int) map[string]any {
		t.Helper()

		_, results := h.refresh(t,
			`{"action":"refresh","instance-key":"helloid","snap-id":"helloid"}`,
			fmt.Sprintf(`{"snap-id":"helloid","instance-key":"helloid","revision":%d,"tracking-channel":"stable","epoch":%s}`, revision, hello.epoch), nil)
		if len(results) != 1 {
			t.Fatalf("results = %v", results)
		}

		return results[0]
	}

	if r := refreshFrom(42); r["result"] != "refresh" || r["snap"].(map[string]any)["revision"] != float64(42) {
		t.Errorf("at the installed revision: %v, want the same revision", r)
	}

	if r := refreshFrom(41); r["result"] != "refresh" || r["snap"].(map[string]any)["revision"] != float64(42) {
		t.Errorf("behind the installed revision: %v, want revision 42", r)
	}

	if r := refreshFrom(43); r["result"] != "error" {
		t.Errorf("ahead of the installed revision: %v, want an error result", r)
	}
}

func TestRefresh_AnUnparseableBodyOfflineIsRefusedAsTheStoreIsNotContacted(t *testing.T) {
	h, _, sw := newRefreshStore(t, nil)
	sw.SetMode(offline.ModeOffline)

	resp := h.do(t, http.MethodPost, refreshPath, []byte("not json"), refreshHeaders)
	_ = resp.Body.Close()

	if resp.StatusCode != http.StatusFailedDependency && resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 424 (502 before the offline middleware rewrites it)", resp.StatusCode)
	}

	if got := h.hitCount(refreshPath); got != 0 {
		t.Errorf("store hits = %d, want 0", got)
	}
}

func TestKeyedMutexSerialisesOneKeyAndForgetsIt(t *testing.T) {
	var k keyedMutex

	var inside, most atomic.Int32

	var wg sync.WaitGroup

	for range 8 {
		wg.Go(func() {
			unlock := k.lock("a")

			if n := inside.Add(1); n > most.Load() {
				most.Store(n)
			}

			inside.Add(-1)
			unlock()
		})
	}

	wg.Wait()

	if most.Load() != 1 {
		t.Errorf("holders at once = %d, want 1", most.Load())
	}

	if len(k.locks) != 0 {
		t.Errorf("locks left = %d, want 0", len(k.locks))
	}
}

func TestHasJSONTreatsBlankContainersAsEmpty(t *testing.T) {
	for in, want := range map[string]bool{"": false, "null": false, "[]": false, "[ ]": false, "{ }": false, " {} ": false, `["x"]`: true, `{"a":1}`: true, "0": true} {
		if got := hasJSON(json.RawMessage(in)); got != want {
			t.Errorf("hasJSON(%q) = %v, want %v", in, got, want)
		}
	}
}
