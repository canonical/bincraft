// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"io"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/store"
	"gitlab.com/zygoon/pkgproxy/internal/store/memstore"
)

func TestPut(t *testing.T) {
	st := memstore.New()
	storedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	if err := store.Put(t.Context(), st, "k", []byte("hello"), store.ObjectMeta{StoredAt: storedAt, Size: 99}); err != nil {
		t.Fatal(err)
	}

	body, meta, err := st.Open(t.Context(), "k")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = body.Close() }()

	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "hello" {
		t.Errorf("body = %q, want %q", got, "hello")
	}

	if meta.Size != 5 || !meta.StoredAt.Equal(storedAt) {
		t.Errorf("meta = %+v, want Size 5 (from the data) and the given StoredAt", meta)
	}
}
