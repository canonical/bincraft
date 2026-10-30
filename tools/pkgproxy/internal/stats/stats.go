// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package stats tracks apt, snap, go module, LXD image-mirror, and
// container registry mirror cache-serve counters (hits, origin fetches, sizes, and — for snaps — a
// best-effort name/revision association) for the read-only reporting API
// in internal/statsapi. See docs/design/stats.md.
package stats

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/logkey"
)

// DefaultCheckpointInterval is how often Run persists accumulated counters
// to disk. Counters between checkpoints are lost on a crash (not a clean
// shutdown — Run always checkpoints once more before returning) — an
// accepted tradeoff for not fsyncing on every single cache hit.
const DefaultCheckpointInterval = 30 * time.Second

// counters are one cache key's serve counters: how many requests were
// answered from the cache (Hits) or fetched (Fetches), how many bytes the
// hits sent (Saved), the object's latest size, and when (Trace).
type counters struct {
	Hits    int64   `json:"hits"`
	Fetches int64   `json:"fetches"`
	Saved   int64   `json:"saved"`
	Size    int64   `json:"size"`
	Trace   *ladder `json:"trace,omitempty"`
}

// serve counts one request served at now, for an object of size bytes,
// sent bytes of which the response carries.
func (c *counters) serve(now time.Time, size, sent int64, hit bool) {
	c.Size = size

	if c.Trace == nil {
		c.Trace = newLadder()
	}

	c.Trace.touch(now, hit, sent)

	if hit {
		c.Hits++
		c.Saved += sent
	} else {
		c.Fetches++
	}
}

// fillSaved sets Saved, in c and its trace, as a checkpoint from before
// Saved was recorded says: every hit sent the whole object.
func (c *counters) fillSaved() {
	c.Saved = c.Size * c.Hits
	c.Trace.fillSaved(c.Size)
}

// entry is one apt, go module, LXD or container registry cache key's
// counters.
type entry struct {
	counters
}

func (e entry) clone() entry {
	e.Trace = e.Trace.clone()
	return e
}

// snapEntry is one sha3-384 hash's counters, plus the best-known owning
// snap name/revision — see AssociateSnap.
type snapEntry struct {
	counters

	Name     string `json:"name,omitempty"`
	Revision int    `json:"revision,omitempty"`
}

func (e snapEntry) clone() snapEntry {
	e.Trace = e.Trace.clone()
	return e
}

// checkpointVersion is the version of the checkpoint format Checkpoint
// writes. Version 0, with no "version" field, did not record the bytes
// saved: every hit counted the whole object, so Open fills them in as
// size times hits.
const checkpointVersion = 1

// checkpoint is the on-disk snapshot format written by Checkpoint and read
// by Open.
type checkpoint struct {
	Version int                  `json:"version,omitempty"`
	Apt     map[string]entry     `json:"apt"`
	Snap    map[string]snapEntry `json:"snap"`
	Go      map[string]entry     `json:"go"`
	Lxd     map[string]entry     `json:"lxd"`
	Docker  map[string]entry     `json:"docker"`
}

// Recorder tracks apt and snap cache-serve counters in memory, periodically
// checkpointed to a JSON file on disk so they survive a restart. All
// methods (including on a nil *Recorder, which is a silent no-op —
// convenient for wiring into a Handler whose Stats field is optional) are
// safe for concurrent use.
type Recorder struct {
	path   string
	logger *slog.Logger

	// Now returns the current time, used to place hits/fetches into each
	// entry's Trace ladder (see -r/since in internal/statsapi). Nil means
	// time.Now; overridable for tests.
	Now func() time.Time

	mu     sync.Mutex
	apt    map[string]entry
	snap   map[string]snapEntry
	goMod  map[string]entry
	lxd    map[string]entry
	docker map[string]entry
	dirty  bool
}

func (r *Recorder) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}

	return time.Now()
}

// Open loads path's last checkpoint, if any — a missing file is not an
// error, just an empty starting point (first run, or a fresh -cache-dir).
// logger receives checkpoint-write failures from Run; nil means
// slog.Default().
func Open(path string, logger *slog.Logger) (*Recorder, error) {
	if logger == nil {
		logger = slog.Default()
	}

	r := &Recorder{
		path:   path,
		logger: logger,
		apt:    map[string]entry{},
		snap:   map[string]snapEntry{},
		goMod:  map[string]entry{},
		lxd:    map[string]entry{},
		docker: map[string]entry{},
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return r, nil
		}

		return nil, err
	}

	var cp checkpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, err
	}

	if cp.Version < 1 {
		cp.fillSaved()
	}

	if cp.Apt != nil {
		r.apt = cp.Apt
	}

	if cp.Snap != nil {
		r.snap = cp.Snap
	}

	if cp.Go != nil {
		r.goMod = cp.Go
	}

	if cp.Lxd != nil {
		r.lxd = cp.Lxd
	}

	if cp.Docker != nil {
		r.docker = cp.Docker
	}

	return r, nil
}

// RecordAptServe records one apt request served for key: hit means served
// straight from the cache (no origin contact by this request — including
// one that joined someone else's in-flight fetch); size is the object's
// current size in bytes, and sent how many of them the response carries
// (httprange.BodyLength: none for a HEAD or a 304, the range for a 206),
// which is what a hit saved.
func (r *Recorder) RecordAptServe(key string, size, sent int64, hit bool) {
	if r != nil {
		r.record(r.apt, key, size, sent, hit)
	}
}

// RecordSnapBlobServe records one snap blob request served for hexHash,
// mirroring RecordAptServe.
func (r *Recorder) RecordSnapBlobServe(hexHash string, size, sent int64, hit bool) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	e := r.snap[hexHash]
	e.serve(r.now(), size, sent, hit)
	r.snap[hexHash] = e
	r.dirty = true
}

// RecordGoServe records one go module request served for key (a
// protocol URL-space key like "golang.org/x/mod/@v/v0.35.0.zip"): hit
// means served straight from the cache (no upstream contact by this
// request — including one that joined someone else's in-flight fetch);
// size and sent are as for RecordAptServe.
func (r *Recorder) RecordGoServe(key string, size, sent int64, hit bool) {
	if r != nil {
		r.record(r.goMod, key, size, sent, hit)
	}
}

// RecordLxdServe records one LXD image-mirror request served for key (a
// "<remote>/<path>"-shaped cache key — see internal/lxdproxy), mirroring
// RecordGoServe.
func (r *Recorder) RecordLxdServe(key string, size, sent int64, hit bool) {
	if r != nil {
		r.record(r.lxd, key, size, sent, hit)
	}
}

// RecordDockerServe records one container registry mirror blob request
// served for key (a "<repository>@<digest>"-shaped key — see
// internal/registryproxy), mirroring RecordGoServe.
func (r *Recorder) RecordDockerServe(key string, size, sent int64, hit bool) {
	if r != nil {
		r.record(r.docker, key, size, sent, hit)
	}
}

// record counts one request served for key in m, one of r's maps.
func (r *Recorder) record(m map[string]entry, key string, size, sent int64, hit bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	e := m[key]
	e.serve(r.now(), size, sent, hit)
	m[key] = e
	r.dirty = true
}

// AssociateSnap records hexHash's owning snap name/revision, best-effort —
// see internal/snapproxy/rewrite.go's ambient-context JSON walk, which is
// the only source of this association (blob caching itself is purely
// hash-addressed, with no name anywhere in the cache key). A blob observed
// before any association exists (or one this walk's heuristics never
// recognized) stays tracked under an empty name rather than being dropped
// — appendSnapEntries (see report.go/since.go) groups those under the ""
// bucket instead of losing their counts.
func (r *Recorder) AssociateSnap(hexHash, name string, revision int) {
	if r == nil || name == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	e := r.snap[hexHash]
	e.Name = name

	if revision > 0 {
		e.Revision = revision
	}

	r.snap[hexHash] = e
	r.dirty = true
}

// Checkpoint writes the current counters to disk if they've changed since
// the last checkpoint, atomically (temp file + rename, same shape as
// fslocal's writes — a reader never observes a half-written file).
func (r *Recorder) Checkpoint() error {
	if r == nil {
		return nil
	}

	r.mu.Lock()

	if !r.dirty {
		r.mu.Unlock()
		return nil
	}

	cp := checkpoint{
		Version: checkpointVersion,
		Apt:     cloneMap(r.apt, entry.clone),
		Snap:    cloneMap(r.snap, snapEntry.clone),
		Go:      cloneMap(r.goMod, entry.clone),
		Lxd:     cloneMap(r.lxd, entry.clone),
		Docker:  cloneMap(r.docker, entry.clone),
	}
	r.dirty = false

	r.mu.Unlock()

	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}

	dir := filepath.Dir(r.path)

	tmp, err := os.CreateTemp(dir, ".stats-*.json.tmp")
	if err != nil {
		return err
	}

	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // no-op once Rename below succeeds

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpName, r.path)
}

// Run checkpoints every interval until ctx is canceled, then checkpoints
// once more for a clean final snapshot before returning. Intended to run
// in its own goroutine for the process's lifetime.
func (r *Recorder) Run(ctx context.Context, interval time.Duration) {
	if r == nil {
		return
	}

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			r.checkpointAndLog()
		case <-ctx.Done():
			r.checkpointAndLog()
			return
		}
	}
}

func (r *Recorder) checkpointAndLog() {
	if err := r.Checkpoint(); err != nil {
		r.logger.Error(i18n.MarkForTranslation("cannot save the statistics"), logkey.Error, err)
	}
}

// fillSaved fills in the bytes saved of a version 0 checkpoint; see
// checkpointVersion.
func (cp *checkpoint) fillSaved() {
	for _, m := range []map[string]entry{cp.Apt, cp.Go, cp.Lxd, cp.Docker} {
		for k, e := range m {
			e.fillSaved()
			m[k] = e
		}
	}

	for k, e := range cp.Snap {
		e.fillSaved()
		cp.Snap[k] = e
	}
}

// cloneMap deep-copies each entry's Trace ladder (not just the map
// itself): maps.Clone only shallow-copies values, and a *ladder's Rows
// slices would otherwise stay shared with the live map, letting a
// concurrent Record*Serve mutate a ladder that Checkpoint is marshaling
// unlocked (see Checkpoint's comment).
func cloneMap[E any](m map[string]E, clone func(E) E) map[string]E {
	out := make(map[string]E, len(m))

	for k, e := range m {
		out[k] = clone(e)
	}

	return out
}
