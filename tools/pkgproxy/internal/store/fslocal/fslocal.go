// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package fslocal is a local-filesystem implementation of store.Store.
package fslocal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/relpath"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// Top-level directories under root.
const (
	objectsDir = "objects"
	tmpDir     = "tmp"
)

// Store stores each object as two files under root: the blob itself under
// objects/<key>, and its metadata as JSON under objects/<key>.meta.json.
// Writes go to a temp file under tmp/ and are renamed into place on
// Commit, so a reader never observes a partially written object.
//
// All filesystem access goes through an *os.Root rooted at dir: even if a
// key somehow contains "../" segments that cleanKey's own validation
// missed, os.Root refuses to resolve any path outside the root (and won't
// follow a symlink out of it either), so callers get a hard error instead
// of an escape.
type Store struct {
	root *os.Root
}

// New returns a Store rooted at dir, creating it if necessary.
func New(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}

	if err := root.MkdirAll(objectsDir, 0o755); err != nil {
		_ = root.Close()
		return nil, err
	}

	if err := root.MkdirAll(tmpDir, 0o755); err != nil {
		_ = root.Close()
		return nil, err
	}

	return &Store{root: root}, nil
}

// Close releases the underlying root directory handle. Not part of
// store.Store; callers that own the Store's lifetime should call it on
// shutdown.
func (s *Store) Close() error {
	return s.root.Close()
}

// cleanKey validates and normalizes a store key: a slash-separated relative
// path with no "." / ".." segments. This is a clear-error first line of
// defense; os.Root enforces the actual containment.
func cleanKey(key string) (string, error) {
	if key == "" {
		return "", l10n.D.Errorf("empty cache key")
	}

	clean, ok := relpath.Clean(key)
	if !ok {
		return "", l10n.D.Errorf("invalid cache key %q", key)
	}

	return clean, nil
}

func objectPath(key string) string {
	return path.Join(objectsDir, key)
}

func metaPath(key string) string {
	return objectPath(key) + ".meta.json"
}

func (s *Store) readMeta(key string) (store.ObjectMeta, error) {
	var meta store.ObjectMeta

	data, err := s.root.ReadFile(metaPath(key))
	if err != nil {
		if os.IsNotExist(err) {
			return meta, store.ErrNotFound
		}

		return meta, err
	}

	if err := json.Unmarshal(data, &meta); err != nil {
		return meta, l10n.D.Errorf("corrupt cache metadata for %q: %w", key, err)
	}

	return meta, nil
}

// Stat implements store.Store.
//
// An entry counts only when both its metadata sidecar and its object exist.
// A sidecar without its object is a miss (store.ErrNotFound): the object
// becomes visible only after Commit (docs/design/apt.md section 4), so a lone sidecar
// is never a committed entry.
func (s *Store) Stat(_ context.Context, key string) (store.ObjectMeta, error) {
	key, err := cleanKey(key)
	if err != nil {
		return store.ObjectMeta{}, err
	}

	meta, err := s.readMeta(key)
	if err != nil {
		return meta, err
	}

	// A sidecar without its object (a cache directory restored from a
	// partial snapshot, say) is no committed object: report a miss, so
	// callers refetch instead of failing on the later Open.
	if _, err := s.root.Stat(objectPath(key)); err != nil {
		if os.IsNotExist(err) {
			return store.ObjectMeta{}, store.ErrNotFound
		}

		return store.ObjectMeta{}, err
	}

	return meta, nil
}

// Open implements store.Store.
func (s *Store) Open(ctx context.Context, key string) (io.ReadCloser, store.ObjectMeta, error) {
	return s.OpenRange(ctx, key, 0, -1)
}

// OpenRange implements store.Store.
func (s *Store) OpenRange(_ context.Context, key string, offset, length int64) (io.ReadCloser, store.ObjectMeta, error) {
	key, err := cleanKey(key)
	if err != nil {
		return nil, store.ObjectMeta{}, err
	}

	meta, err := s.readMeta(key)
	if err != nil {
		return nil, store.ObjectMeta{}, err
	}

	f, err := s.root.Open(objectPath(key))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, store.ObjectMeta{}, store.ErrNotFound
		}

		return nil, store.ObjectMeta{}, err
	}

	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, store.ObjectMeta{}, err
		}
	}

	if length < 0 {
		return f, meta, nil
	}

	return limitedReadCloser{r: io.LimitReader(f, length), c: f}, meta, nil
}

type limitedReadCloser struct {
	r io.Reader
	c io.Closer
}

func (l limitedReadCloser) Read(p []byte) (int, error) { return l.r.Read(p) }
func (l limitedReadCloser) Close() error               { return l.c.Close() }

// randomName returns a filename-safe random suffix for a temp file.
func randomName(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}

	return prefix + "-" + hex.EncodeToString(b[:]), nil
}

func (s *Store) createTemp(prefix string) (*os.File, string, error) {
	for range 10 {
		name, err := randomName(prefix)
		if err != nil {
			return nil, "", err
		}

		tmpName := path.Join(tmpDir, name)
		f, err := s.root.OpenFile(tmpName, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)

		if err == nil {
			return f, tmpName, nil
		}

		if !os.IsExist(err) {
			return nil, "", err
		}
	}

	return nil, "", l10n.D.Errorf("cannot create a temporary file after 10 attempts")
}

// Create implements store.Store.
func (s *Store) Create(_ context.Context, key string) (store.ObjectWriter, error) {
	key, err := cleanKey(key)
	if err != nil {
		return nil, err
	}

	f, tmpName, err := s.createTemp("obj")
	if err != nil {
		return nil, err
	}

	return &writer{store: s, key: key, f: f, tmpName: tmpName}, nil
}

// Delete implements store.Store.
func (s *Store) Delete(_ context.Context, key string) error {
	key, err := cleanKey(key)
	if err != nil {
		return err
	}

	if err := s.root.Remove(objectPath(key)); err != nil && !os.IsNotExist(err) {
		return err
	}

	if err := s.root.Remove(metaPath(key)); err != nil && !os.IsNotExist(err) {
		return err
	}

	return nil
}

// writeMeta writes meta to key's sidecar file via the usual
// temp-then-rename atomicity (readers never observe a half-written meta
// file).
func (s *Store) writeMeta(key string, meta store.ObjectMeta) error {
	data, err := json.Marshal(meta)
	if err != nil {
		return err
	}

	metaTmpF, metaTmpName, err := s.createTemp("meta")
	if err != nil {
		return err
	}

	if _, err := metaTmpF.Write(data); err != nil {
		_ = metaTmpF.Close()
		_ = s.root.Remove(metaTmpName)

		return err
	}

	if err := metaTmpF.Close(); err != nil {
		_ = s.root.Remove(metaTmpName)
		return err
	}

	return s.root.Rename(metaTmpName, metaPath(key))
}

// UpdateMeta replaces key's metadata without touching its (possibly large)
// body — the fast path for a 304 revalidation, which only needs to refresh
// StoredAt.
func (s *Store) UpdateMeta(_ context.Context, key string, meta store.ObjectMeta) error {
	key, err := cleanKey(key)
	if err != nil {
		return err
	}

	if _, err := s.root.Stat(objectPath(key)); err != nil {
		if os.IsNotExist(err) {
			return store.ErrNotFound
		}

		return err
	}

	return s.writeMeta(key, meta)
}

type writer struct {
	store     *Store
	key       string
	tmpName   string
	f         *os.File
	closed    bool
	committed bool
}

func (w *writer) Write(p []byte) (int, error) {
	return w.f.Write(p)
}

// ReadAt reads already-written, not yet committed bytes; it implements
// io.ReaderAt so an in-progress fill can be streamed (see
// store.ObjectWriter). It fails once Commit or Discard has closed the file.
func (w *writer) ReadAt(p []byte, off int64) (int, error) {
	return w.f.ReadAt(p, off)
}

func (w *writer) Commit(_ context.Context, meta store.ObjectMeta) error {
	if err := w.f.Sync(); err != nil {
		w.closed = true
		_ = w.f.Close()

		return err
	}

	if err := w.f.Close(); err != nil {
		return err
	}

	w.closed = true

	finalPath := objectPath(w.key)
	if err := w.store.root.MkdirAll(path.Dir(finalPath), 0o755); err != nil {
		return err
	}

	if err := w.store.root.Rename(w.tmpName, finalPath); err != nil {
		return err
	}

	if err := w.store.writeMeta(w.key, meta); err != nil {
		return err
	}

	w.committed = true

	return nil
}

func (w *writer) Discard() error {
	if w.committed {
		return nil
	}

	if !w.closed {
		w.closed = true
		if err := w.f.Close(); err != nil {
			return err
		}
	}

	if err := w.store.root.Remove(w.tmpName); err != nil && !os.IsNotExist(err) {
		return err
	}

	return nil
}
