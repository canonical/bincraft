// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package stats

import "time"

// clampSince pushes since forward to now's ladderHorizon if it's older
// than any ladder can ever answer exactly — the same clamp applies
// uniformly to every key, since ladderHorizon depends only on the fixed
// tier schedule and now, not on any particular key's history.
func clampSince(since, now time.Time) time.Time {
	if horizon := ladderHorizon(now); since.Before(horizon) {
		return horizon
	}

	return since
}

// TopSinceByBytesSaved is TopByBytesSaved windowed to [since, now):
// hits/fetches are summed from each key's Trace ladder instead of read
// from its all-time counters. actualSince is since, clamped forward if it
// predates what the ladder can exactly answer — the caller should surface
// this back to the user rather than silently reporting a wider window
// than requested.
func (r *Recorder) TopSinceByBytesSaved(since time.Time, limit int) (entries []Entry, actualSince time.Time) {
	if r == nil {
		return nil, since
	}

	now := r.now()
	actualSince = clampSince(since, now)

	r.mu.Lock()

	entries = make([]Entry, 0, len(r.apt)+len(r.goMod)+len(r.lxd)+len(r.docker)+len(r.snap))
	entries = appendEntriesSince(entries, TypeApt, r.apt, actualSince, now)
	entries = appendEntriesSince(entries, TypeGoMod, r.goMod, actualSince, now)
	entries = appendEntriesSince(entries, TypeLxd, r.lxd, actualSince, now)
	entries = appendEntriesSince(entries, TypeDocker, r.docker, actualSince, now)
	entries = appendSnapEntriesSince(entries, r.snap, actualSince, now)

	r.mu.Unlock()

	entries = sortAndLimitByBytesSaved(entries, limit)

	return entries, actualSince
}

// appendEntriesSince is appendEntries windowed to [since, now) — see
// TopSinceByBytesSaved.
func appendEntriesSince(entries []Entry, typ string, m map[string]entry, since, now time.Time) []Entry {
	for key, e := range m {
		hits, fetches, saved := e.Trace.sum(since, now)
		if hits == 0 {
			continue
		}

		entries = append(entries, Entry{
			Type:       typ,
			Key:        key,
			Content:    IsContent(typ, key),
			SizeBytes:  e.Size,
			Hits:       hits,
			Fetches:    fetches,
			BytesSaved: saved,
		})
	}

	return entries
}

// appendSnapEntriesSince is appendSnapEntries windowed to [since, now) —
// see TopSinceByBytesSaved. SizeBytes picks the most-recently-active
// revision's size the same way appendSnapEntries does (by global
// lastTouch, not scoped to the window itself — the window only affects
// which hits/fetches count toward Hits/Fetches/BytesSaved).
func appendSnapEntriesSince(entries []Entry, m map[string]snapEntry, since, now time.Time) []Entry {
	byName := make(map[string]*Entry, len(m))
	lastTouch := make(map[string]int64, len(m))

	for _, e := range m {
		hits, fetches, saved := e.Trace.sum(since, now)

		se, ok := byName[e.Name]
		if !ok {
			se = &Entry{Type: TypeSnap, Key: e.Name, Content: true}
			byName[e.Name] = se
		}

		se.Fetches += hits + fetches
		se.Hits += hits
		se.BytesSaved += saved

		if touch := e.Trace.lastTouch(); touch > lastTouch[e.Name] {
			lastTouch[e.Name] = touch
			se.SizeBytes = e.Size
		}
	}

	for _, se := range byName {
		if se.Hits == 0 {
			continue
		}

		entries = append(entries, *se)
	}

	return entries
}
