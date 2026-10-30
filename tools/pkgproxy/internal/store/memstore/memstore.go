// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package memstore is an in-memory implementation of store.Store, for
// tests that need a real Store (not a hand-rolled fake) but shouldn't pay
// for — or assert on — filesystem behavior. fslocal is the implementation
// that actually owns disk-layout and atomicity guarantees; its own tests
// exercise that. Anything that just needs "a working Store" (the proxy
// handler tests, the podman integration test) should use this instead.
package memstore

import (
	"bytes"
	"context"
	"io"
	"sync"

	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// Store holds committed objects in memory, guarded by a mutex. The zero
// value is not usable; construct with New.
type Store struct {
	mu      sync.RWMutex
	objects map[string]object
}

type object struct {
	data []byte
	meta store.ObjectMeta
}

// New returns an empty Store.
func New() *Store {
	return &Store{objects: map[string]object{}}
}

// Stat implements store.Store.
func (s *Store) Stat(_ context.Context, key string) (store.ObjectMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	o, ok := s.objects[key]
	if !ok {
		return store.ObjectMeta{}, store.ErrNotFound
	}

	return o.meta, nil
}

// Open implements store.Store.
func (s *Store) Open(ctx context.Context, key string) (io.ReadCloser, store.ObjectMeta, error) {
	return s.OpenRange(ctx, key, 0, -1)
}

// OpenRange implements store.Store.
func (s *Store) OpenRange(_ context.Context, key string, offset, length int64) (io.ReadCloser, store.ObjectMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	o, ok := s.objects[key]
	if !ok {
		return nil, store.ObjectMeta{}, store.ErrNotFound
	}

	size := int64(len(o.data))

	if offset < 0 {
		offset = 0
	}

	if offset > size {
		offset = size
	}

	end := size
	if length >= 0 && offset+length < end {
		end = offset + length
	}

	// Copy out: the returned reader must be unaffected by a later
	// Create/Commit for the same key racing with an in-flight read,
	// exactly like a real Store backed by immutable committed files.
	data := make([]byte, end-offset)
	copy(data, o.data[offset:end])

	return io.NopCloser(bytes.NewReader(data)), o.meta, nil
}

// Create implements store.Store.
func (s *Store) Create(_ context.Context, key string) (store.ObjectWriter, error) {
	return &writer{store: s, key: key}, nil
}

// Delete implements store.Store.
func (s *Store) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.objects, key)

	return nil
}

// UpdateMeta implements store.Store.
func (s *Store) UpdateMeta(_ context.Context, key string, meta store.ObjectMeta) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	o, ok := s.objects[key]
	if !ok {
		return store.ErrNotFound
	}

	o.meta = meta
	s.objects[key] = o

	return nil
}

// writer buffers in memory until Commit, matching fslocal's
// write-to-temp-then-rename semantics: nothing is visible to
// Open/Stat/OpenRange until Commit runs.
type writer struct {
	store     *Store
	key       string
	mu        sync.Mutex
	buf       bytes.Buffer
	committed bool
}

func (w *writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.Write(p)
}

// ReadAt reads already-written, not yet committed bytes; it implements
// io.ReaderAt so an in-progress fill can be streamed (see store.ObjectWriter).
func (w *writer) ReadAt(p []byte, off int64) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	data := w.buf.Bytes()
	if off >= int64(len(data)) {
		return 0, io.EOF
	}

	n := copy(p, data[off:])
	if n < len(p) {
		return n, io.EOF
	}

	return n, nil
}

func (w *writer) Commit(_ context.Context, meta store.ObjectMeta) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	data := make([]byte, w.buf.Len())
	copy(data, w.buf.Bytes())

	w.store.mu.Lock()
	w.store.objects[w.key] = object{data: data, meta: meta}
	w.store.mu.Unlock()

	w.committed = true

	return nil
}

func (w *writer) Discard() error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.committed {
		return nil
	}

	w.buf.Reset()

	return nil
}
