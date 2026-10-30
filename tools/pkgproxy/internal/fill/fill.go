// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package fill serves large objects while they are being downloaded into
// a Store.
//
// A cache miss on a large blob must not leave the client waiting, with no
// response at all, until the whole file has been downloaded: clients (apt,
// snapd, LXD, container runtimes) give up on a connection that stays silent
// for ~30s, and a 300 MB package from a slow mirror takes longer than that.
// So the fetch runs on its own goroutine, detached from any one client, and
// every request for the object — the one that triggered it and any that
// arrive while it runs, including Range resumes — is served by tailing the
// bytes as they are written. A client that goes away neither cancels the
// download nor fails the other clients following it, and its retry finds
// the object cached. See docs/design/apt.md §8.1.
//
// What a client gets of content that fails verification is up to the
// backend. With Spec.HoldLastByte, the last byte is held back until the
// fetch commits, so a client is never handed a complete body that turned
// out to be wrong; its response is cut short instead. Without it, the
// fetch calls Fill.Abandon, and the clients already following the fill get
// the upstream's bytes unmodified (apt's rule, docs/design/apt.md §8 step 7).
package fill

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// DefaultDrainTimeout is how long a fill whose content failed verification
// keeps its pending bytes for clients still reading them; see Fill.Abandon.
const DefaultDrainTimeout = 10 * time.Minute

// Fill is one object being fetched from upstream into the Store.
//
// The fields before mu are written once, before ready is closed (meta, src)
// or before done is closed (err), and are read only after the respective
// channel is closed.
type Fill struct {
	group *Group
	key   string

	// ready is closed when the upstream's response headers are in: meta is
	// valid and src is set if the object can be tailed. It is also closed
	// (with src nil) if the fetch failed before that point.
	ready     chan struct{}
	readyOnce sync.Once
	meta      store.ObjectMeta
	src       io.ReaderAt

	// done is closed when the fetch has finished, successfully (the object
	// is committed to the Store) or not; err says which.
	done chan struct{}
	err  error

	mu      sync.Mutex
	written int64
	changed chan struct{} // closed, and replaced, whenever written grows

	// readers counts the requests following the fill; closing is set once
	// the fill is being abandoned and no more may join; drained is closed
	// when the last reader leaves while closing. See Abandon.
	readers int
	closing bool
	drained chan struct{}
}

func newFill(g *Group, key string) *Fill {
	return &Fill{group: g, key: key, ready: make(chan struct{}), done: make(chan struct{}), changed: make(chan struct{})}
}

// Begin publishes the object's metadata (Size -1 if unknown) once the
// upstream's response headers are in, and, if w can be read back while it
// is written and the size is known, makes the pending bytes available to
// followers.
func (f *Fill) Begin(meta store.ObjectMeta, w store.ObjectWriter) {
	f.meta = meta

	if ra, ok := w.(io.ReaderAt); ok && meta.Size >= 0 {
		f.src = ra
	}

	f.readyOnce.Do(func() { close(f.ready) })
}

// Writer returns a writer that writes to w, the Store's ObjectWriter (or a
// fan-out ending in it), and then makes the written bytes visible to the
// followers.
func (f *Fill) Writer(w io.Writer) io.Writer {
	return progressWriter{w: w, f: f}
}

// Err is the fetch's error. It may only be called once the fill is done.
func (f *Fill) Err() error {
	return f.err
}

// Abandon is called by the fetch, before it discards the pending bytes,
// when the fetched content turned out not to be cacheable: the object is
// not kept, but the requests already following the fill get the bytes they
// were promised. No more requests join it — they start a new fill — and it
// waits (bounded by timeout) for the ones that did to finish. A client that
// stalls for longer than timeout is cut off.
func (f *Fill) Abandon(timeout time.Duration) {
	f.group.forget(f.key, f)

	// With nothing to tail, the followers are waiting for the fill to
	// finish, which it cannot do while it waits for them.
	if f.src != nil {
		f.drain(timeout)
	}
}

func (f *Fill) drain(timeout time.Duration) {
	f.mu.Lock()
	f.closing = true

	// Wake readers waiting for bytes that will never come (an upstream
	// that delivered less than it promised), so they end their response
	// instead of holding the drain until timeout.
	close(f.changed)
	f.changed = make(chan struct{})

	if f.readers == 0 {
		f.mu.Unlock()
		return
	}

	f.drained = make(chan struct{})
	drained := f.drained
	f.mu.Unlock()

	t := time.NewTimer(timeout)
	defer t.Stop()

	select {
	case <-drained:
	case <-t.C:
	}
}

// progress returns how many bytes are readable from src, a channel that is
// closed when that number changes, and whether the fill is being abandoned.
// They are one snapshot: a fill is abandoned only after its last write, so
// written is final once closing is set.
func (f *Fill) progress() (written int64, changed <-chan struct{}, closing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.written, f.changed, f.closing
}

func (f *Fill) advance(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.written += int64(n)
	close(f.changed)
	f.changed = make(chan struct{})
}

// join registers a request that is, or may be, following the fill. It is
// called with the group locked, so a fill that has been forgotten (see
// Abandon) never gains a reader.
func (f *Fill) join() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.readers++
}

// leave undoes join.
func (f *Fill) leave() {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.readers--

	if f.closing && f.readers == 0 && f.drained != nil {
		close(f.drained)
		f.drained = nil
	}
}

func (f *Fill) finish(err error) {
	f.err = err
	f.readyOnce.Do(func() { close(f.ready) })
	close(f.done)
}

// progressWriter makes bytes visible to followers once they have been
// written to the destination.
type progressWriter struct {
	w io.Writer
	f *Fill
}

func (p progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.f.advance(n)
	}

	return n, err
}

// Fetch downloads the object into the Store on behalf of f: it calls
// f.Begin once the upstream's headers are in, writes the body through
// f.Writer, and commits the object only if it verifies. ctx is detached
// from every client.
type Fetch func(ctx context.Context, f *Fill) error

// Group is the fills in progress for one Store, by key. The zero value is
// ready to use.
type Group struct {
	mu    sync.Mutex
	fills map[string]*Fill
}

// join returns the fill in progress for key, starting one with fetch if
// there is none, and registers the caller as following it: the caller must
// call f.leave when it is done with f. started reports whether this call
// started it. If the object turns out to be in the Store already (a fill
// finished between the caller's miss and now), f is nil and meta describes
// the object.
func (g *Group) join(ctx context.Context, st store.Store, key string, fetch Fetch) (f *Fill, started bool, meta store.ObjectMeta, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if f, ok := g.fills[key]; ok {
		f.join()
		return f, false, store.ObjectMeta{}, nil
	}

	// A fill commits to the Store before leaving the map (see run), so a
	// key that is in neither place really is missing.
	meta, err = st.Stat(ctx, key)

	switch {
	case err == nil:
		return nil, false, meta, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, false, meta, err
	}

	f = newFill(g, key)

	if g.fills == nil {
		g.fills = map[string]*Fill{}
	}

	f.join()

	g.fills[key] = f

	// Detached from this request: the download must outlive a client that
	// gives up, so that its retry finds the object cached.
	go g.run(context.WithoutCancel(ctx), key, f, fetch)

	return f, true, store.ObjectMeta{}, nil
}

func (g *Group) run(ctx context.Context, key string, f *Fill, fetch Fetch) {
	err := fetch(ctx, f)

	g.forget(key, f)
	f.finish(err)
}

// forget removes f from the fills in progress, if it still is one, so that
// no more requests join it.
func (g *Group) forget(key string, f *Fill) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.fills[key] == f {
		delete(g.fills, key)
	}
}

// Spec is the object Serve answers a request for, and what it needs from
// the backend.
type Spec struct {
	// Store holds the object, committed or pending, at Key.
	Store store.Store
	Key   string
	// Fetch starts the download if the object is neither in the Store
	// nor being filled.
	Fetch Fetch
	// HoldLastByte holds back the object's last byte from the followers
	// until the fetch has committed it; see the package documentation.
	HoldLastByte bool
	// Size, if positive, is the object's size known before the download
	// starts: a miss is then answered at once, without waiting for the
	// upstream's headers.
	Size int64

	// Cached answers from the committed object. hit is false when this
	// request started the fill that fetched it.
	Cached func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool)
	// Streaming sets the backend's own headers (and records the serve,
	// sending BodyLength(r, meta) bytes) before a response is streamed
	// from a fill in progress. Serve sets Content-Length, Content-Range
	// and the status itself, from meta.
	Streaming func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool)
	// Failed answers a request whose fill failed before anything could
	// be streamed to it, or whose object could not be looked up.
	Failed func(w http.ResponseWriter, r *http.Request, err error)
}

// Serve answers a request for the object s describes: from the Store if it
// is there, otherwise from the fill for it, joined or started with s.Fetch. As
// soon as the upstream's headers are in it answers (200, 206 for a Range
// resume, or 304) and then follows the download. A fill that cannot be
// tailed (unknown length, or a Store that cannot read pending bytes)
// degrades to waiting for it and answering from the committed object;
// with s.Size it cannot degrade, having answered already, and its
// response waits for the committed object instead.
func (g *Group) Serve(w http.ResponseWriter, r *http.Request, s Spec) {
	ctx := r.Context()

	f, started, meta, err := g.join(ctx, s.Store, s.Key, s.Fetch)
	if err != nil {
		s.Failed(w, r, err)
		return
	}

	if f == nil {
		s.Cached(w, r, meta, true)
		return
	}

	leave := sync.OnceFunc(f.leave)
	defer leave()

	if s.Size > 0 {
		// Known in advance, so answer before the upstream does; the
		// reader waits for it.
		meta = store.ObjectMeta{Size: s.Size}
	} else {
		select {
		case <-f.ready:
		case <-ctx.Done():
			return
		}

		if f.src == nil {
			// Nothing to tail, so nothing for a drain to wait for.
			leave()
			serveAfterwards(w, r, s, f, started)

			return
		}

		meta = f.meta
	}

	s.Streaming(w, r, meta, !started)

	httprange.Serve(w, r, httprange.Entity{
		Size:         meta.Size,
		ETag:         meta.ETag,
		LastModified: meta.LastModified,
		FlushHeaders: true,
		Open: func(offset, length int64) (io.ReadCloser, error) {
			end := meta.Size
			if length >= 0 {
				end = offset + length
			}

			return &reader{ctx: ctx, f: f, st: s.Store, key: s.Key, hold: s.HoldLastByte, pos: offset, end: end}, nil
		},
	})
}

// BodyLength is how many bytes of the object meta describes Serve streams
// in answer to r from a fill in progress: see httprange.BodyLength.
func BodyLength(r *http.Request, meta store.ObjectMeta) int64 {
	return httprange.BodyLength(r, meta.Size, meta.ETag, meta.LastModified)
}

// serveAfterwards is the non-streaming flavour of Serve: wait for the fill
// to finish, then answer from what it committed.
func serveAfterwards(w http.ResponseWriter, r *http.Request, s Spec, f *Fill, started bool) {
	select {
	case <-f.done:
	case <-r.Context().Done():
		return
	}

	if f.err != nil {
		s.Failed(w, r, f.err)
		return
	}

	meta, err := s.Store.Stat(r.Context(), s.Key)
	if err != nil {
		s.Failed(w, r, err)
		return
	}

	s.Cached(w, r, meta, !started)
}

// reader reads [pos, end) of an object as it is being filled: from the
// pending bytes while the fetch runs, then from the committed object once
// it is done. With hold, the object's last byte is only read from the
// committed object.
type reader struct {
	ctx   context.Context
	f     *Fill
	st    store.Store
	key   string
	hold  bool
	pos   int64
	end   int64
	ready bool          // the fill's headers are in
	tail  io.ReadCloser // committed object, once switched to
}

func (rd *reader) Read(p []byte) (int, error) {
	if rd.tail != nil {
		return rd.readTail(p)
	}

	if !rd.ready {
		// Only a Spec.Size response gets here before the upstream's
		// headers are in.
		select {
		case <-rd.f.ready:
		case <-rd.ctx.Done():
			return 0, rd.ctx.Err()
		}

		rd.ready = true
	}

	if rd.pos >= rd.end {
		if rd.end == rd.f.meta.Size {
			if err := rd.settle(); err != nil {
				return 0, err
			}
		}

		return 0, io.EOF
	}

	if rd.f.src == nil {
		// Nothing to tail: wait for the committed object.
		return rd.switchToTail(p)
	}

	for {
		avail, changed, closing := rd.f.progress()
		if rd.hold {
			avail = min(avail, rd.f.meta.Size-1)
		}

		if avail > rd.pos {
			limit := min(int64(len(p)), avail-rd.pos, rd.end-rd.pos)

			n, _ := rd.f.src.ReadAt(p[:limit], rd.pos)
			if n > 0 {
				rd.pos += int64(n)
				return n, nil
			}

			// The pending bytes are gone: the fill finished (Commit or
			// Discard closed them) and the committed object has them.
			return rd.switchToTail(p)
		}

		if closing {
			return 0, io.ErrUnexpectedEOF
		}

		select {
		case <-changed:
		case <-rd.f.done:
			return rd.switchToTail(p)
		case <-rd.ctx.Done():
			return 0, rd.ctx.Err()
		}
	}
}

// settle is called once the whole object has been read from the pending
// bytes. It waits for the fill to commit the object, so that a client that
// has read a whole object finds it cached when it asks again, or to
// abandon it. With hold, the fill's error ends the read instead: that is
// what holds back the end of an empty object, which has no last byte.
func (rd *reader) settle() error {
	for {
		_, changed, closing := rd.f.progress()

		if !rd.hold && closing {
			return nil
		}

		select {
		case <-rd.f.done:
			if rd.hold {
				return rd.f.err
			}

			return nil
		case <-changed:
		case <-rd.ctx.Done():
			return rd.ctx.Err()
		}
	}
}

// waitDone waits for the fill to finish and returns its error.
func (rd *reader) waitDone() error {
	select {
	case <-rd.f.done:
		return rd.f.err
	case <-rd.ctx.Done():
		return rd.ctx.Err()
	}
}

// switchToTail continues from the committed object, once the fetch is over.
// A fetch that failed ends the read with its error: the client has been
// promised more bytes than will arrive, so its response must be cut short.
func (rd *reader) switchToTail(p []byte) (int, error) {
	if err := rd.waitDone(); err != nil {
		return 0, err
	}

	body, _, err := rd.st.OpenRange(rd.ctx, rd.key, rd.pos, rd.end-rd.pos)
	if err != nil {
		return 0, err
	}

	rd.tail = body

	return rd.readTail(p)
}

func (rd *reader) readTail(p []byte) (int, error) {
	n, err := rd.tail.Read(p)
	rd.pos += int64(n)

	return n, err
}

func (rd *reader) Close() error {
	if rd.tail != nil {
		return rd.tail.Close()
	}

	return nil
}
