// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package memstore

import (
	"errors"
	"io"
	"testing"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/store"
)

func TestCreateCommitOpen(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(w, "hello apt"); err != nil {
		t.Fatal(err)
	}

	meta := store.ObjectMeta{
		Size:        9,
		ContentHash: "sha256:deadbeef",
		Immutable:   true,
		StoredAt:    time.Now().Truncate(time.Second),
	}
	if err := w.Commit(ctx, meta); err != nil {
		t.Fatalf("Commit: %v", err)
	}

	if err := w.Discard(); err != nil {
		t.Fatalf("Discard after Commit should be a no-op: %v", err)
	}

	rc, gotMeta, err := s.Open(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}

	if string(body) != "hello apt" {
		t.Errorf("body = %q", body)
	}

	if gotMeta.Size != 9 || gotMeta.ContentHash != "sha256:deadbeef" || !gotMeta.Immutable {
		t.Errorf("meta = %+v", gotMeta)
	}

	if !gotMeta.StoredAt.Equal(meta.StoredAt) {
		t.Errorf("StoredAt = %v, want %v", gotMeta.StoredAt, meta.StoredAt)
	}
}

func TestStatNotFound(t *testing.T) {
	ctx := t.Context()
	s := New()

	if _, err := s.Stat(ctx, "debian/pool/does/not/exist.deb"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

func TestDiscardWithoutCommit(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(w, "partial"); err != nil {
		t.Fatal(err)
	}

	if err := w.Discard(); err != nil {
		t.Fatalf("Discard: %v", err)
	}

	if _, err := s.Stat(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("discarded write should not be visible, got err=%v", err)
	}
}

func TestOpenRange(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb")
	if err != nil {
		t.Fatal(err)
	}

	content := "0123456789"
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatal(err)
	}

	if err := w.Commit(ctx, store.ObjectMeta{Size: int64(len(content))}); err != nil {
		t.Fatal(err)
	}

	rc, _, err := s.OpenRange(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb", 3, 4)
	if err != nil {
		t.Fatalf("OpenRange: %v", err)
	}

	defer func() { _ = rc.Close() }()

	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "3456" {
		t.Errorf("got %q, want %q", got, "3456")
	}

	rc2, _, err := s.OpenRange(ctx, "debian/pool/main/a/apt/apt_2.6.1_amd64.deb", 8, -1)
	if err != nil {
		t.Fatalf("OpenRange to EOF: %v", err)
	}

	defer func() { _ = rc2.Close() }()

	got2, err := io.ReadAll(rc2)
	if err != nil {
		t.Fatal(err)
	}

	if string(got2) != "89" {
		t.Errorf("got %q, want %q", got2, "89")
	}
}

func TestDelete(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "debian/pool/x")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.WriteString(w, "x")

	if err := w.Commit(ctx, store.ObjectMeta{Size: 1}); err != nil {
		t.Fatal(err)
	}

	if err := s.Delete(ctx, "debian/pool/x"); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	if _, err := s.Stat(ctx, "debian/pool/x"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after Delete, got %v", err)
	}
	// Deleting an already-deleted key is idempotent.
	if err := s.Delete(ctx, "debian/pool/x"); err != nil {
		t.Fatalf("Delete of missing key should be idempotent, got %v", err)
	}
}

func TestUpdateMeta(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "debian/pool/x")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.WriteString(w, "unchanged body")

	if err := w.Commit(ctx, store.ObjectMeta{Size: 14, ETag: "old-etag"}); err != nil {
		t.Fatal(err)
	}

	newStoredAt := time.Now().Add(time.Hour).Truncate(time.Second)
	if err := s.UpdateMeta(ctx, "debian/pool/x", store.ObjectMeta{Size: 14, ETag: "new-etag", StoredAt: newStoredAt}); err != nil {
		t.Fatalf("UpdateMeta: %v", err)
	}

	rc, meta, err := s.Open(ctx, "debian/pool/x")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}

	if string(body) != "unchanged body" {
		t.Errorf("body = %q, want unchanged", body)
	}

	if meta.ETag != "new-etag" {
		t.Errorf("ETag = %q, want %q", meta.ETag, "new-etag")
	}

	if !meta.StoredAt.Equal(newStoredAt) {
		t.Errorf("StoredAt = %v, want %v", meta.StoredAt, newStoredAt)
	}
}

func TestUpdateMeta_NotFound(t *testing.T) {
	ctx := t.Context()
	s := New()

	if err := s.UpdateMeta(ctx, "debian/pool/does/not/exist", store.ObjectMeta{}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want store.ErrNotFound", err)
	}
}

// TestOpenSurvivesLaterCommit confirms an already-open reader is unaffected
// by a subsequent Create/Commit for the same key — the same "readers never
// see a half-written or since-replaced object" guarantee fslocal gets from
// write-temp-then-rename.
func TestOpenSurvivesLaterCommit(t *testing.T) {
	ctx := t.Context()
	s := New()

	w, err := s.Create(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.WriteString(w, "v1")

	if err := w.Commit(ctx, store.ObjectMeta{Size: 2}); err != nil {
		t.Fatal(err)
	}

	rc, _, err := s.Open(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = rc.Close() }()

	w2, err := s.Create(ctx, "k")
	if err != nil {
		t.Fatal(err)
	}

	_, _ = io.WriteString(w2, "v2-longer")

	if err := w2.Commit(ctx, store.ObjectMeta{Size: 9}); err != nil {
		t.Fatal(err)
	}

	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "v1" {
		t.Errorf("in-flight reader saw %q, want the pre-overwrite content %q", got, "v1")
	}
}
