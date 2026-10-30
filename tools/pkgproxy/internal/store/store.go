// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package store defines the backend-agnostic blob store used to cache apt
// archive content. See docs/design/apt.md §7.1.
package store

import (
	"context"
	"io"
	"time"
)

// ObjectMeta is what we know about a stored object without reading its body.
type ObjectMeta struct {
	Size         int64
	ETag         string    // origin ETag, if any — used for revalidation
	LastModified time.Time // origin Last-Modified, if any
	StoredAt     time.Time
	ContentHash  string // "sha256:<hex>", set once verified
	Immutable    bool   // true for pool/** and by-hash/** entries
	// ContentType is the origin's Content-Type, for objects whose media
	// type can't be inferred from the key (e.g. container registry
	// manifests, keyed by digest). Empty for everything else.
	ContentType string `json:",omitempty"`
	// MaxAge is the freshness lifetime the origin announced for the object
	// (Cache-Control: max-age), for objects whose origin states one that
	// differs from the handler's own revalidation interval. Zero means
	// none was announced.
	MaxAge time.Duration `json:",omitempty"`
}

// Store is the backend-agnostic blob store. Implementations: fslocal, and
// (later) s3.
type Store interface {
	// Open returns the object body and its metadata. Callers that only
	// need metadata should use Stat instead of discarding the body.
	Open(ctx context.Context, key string) (io.ReadCloser, ObjectMeta, error)

	// OpenRange returns [offset, offset+length) of the object, for apt's
	// Range-request resume support. length < 0 means "to EOF".
	OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, ObjectMeta, error)

	Stat(ctx context.Context, key string) (ObjectMeta, error)

	// Create returns a writer; the object is only visible to Open/Stat
	// after Commit is called, so partial writes from a failed origin
	// fetch never appear as cache hits. Callers pass the metadata they
	// want stored once the write is verified (e.g. after a hash check).
	Create(ctx context.Context, key string) (ObjectWriter, error)

	Delete(ctx context.Context, key string) error

	// UpdateMeta replaces an existing committed object's metadata without
	// touching its body — for a revalidation 304, where the point is
	// specifically to avoid rewriting a (possibly large) unchanged body
	// just to refresh StoredAt. Returns an error wrapping ErrNotFound if
	// key has no committed object.
	UpdateMeta(ctx context.Context, key string, meta ObjectMeta) error
}

// ObjectWriter is a write-then-commit handle. Discard must be safe to call
// after Commit (a no-op) so callers can defer Discard() unconditionally.
//
// A writer may additionally implement io.ReaderAt over the bytes written so
// far (concurrently with further Writes), which lets the caller serve an
// in-progress fill to clients before Commit. ReadAt may fail once Commit or
// Discard has returned; the caller then reads the committed object instead.
type ObjectWriter interface {
	io.Writer
	Commit(ctx context.Context, meta ObjectMeta) error
	Discard() error
}

// Put stores data, a small object already in memory, at key in one go:
// Create, Write and Commit, discarding the entry if any of them fails.
// meta.Size is set from data.
func Put(ctx context.Context, st Store, key string, data []byte, meta ObjectMeta) error {
	w, err := st.Create(ctx, key)
	if err != nil {
		return err
	}

	defer func() { _ = w.Discard() }()

	if _, err := w.Write(data); err != nil {
		return err
	}

	meta.Size = int64(len(data))

	return w.Commit(ctx, meta)
}

// ErrNotFound is returned by Open/OpenRange/Stat when key has no committed
// object.
var ErrNotFound = errNotFound{}

type errNotFound struct{}

func (errNotFound) Error() string { return "store: object not found" }
