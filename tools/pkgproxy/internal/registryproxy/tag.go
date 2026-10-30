// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

const staleServedMsg = "cannot check a Docker tag for updates, serving the cached one"

func (h *Handler) ttl() time.Duration {
	if h.RevalidateTTL > 0 {
		return h.Offline.TTL(h.RevalidateTTL)
	}

	return h.Offline.TTL(DefaultRevalidateTTL)
}

// tagKey is the cache key of the pointer from a tag to the digest it
// last resolved to. The pointer is per set of accepted media types,
// because a registry may answer a tag with a different manifest (a
// single-platform manifest instead of an index, or a different schema)
// depending on what the client accepts. The "_" path component keeps keys
// of different repositories from colliding: repository name components
// cannot start with an underscore.
func tagKey(name, tag string, accept []string) string {
	id := "any"

	if types := acceptedTypes(accept); len(types) > 0 {
		sum := sha256.Sum256([]byte(strings.Join(types, ",")))
		id = hex.EncodeToString(sum[:8])
	}

	return "tags/" + name + "/_/" + tag + "/" + id
}

// acceptedTypes returns the media types the values of a request's Accept
// headers accept, as a sorted set: clients spell the same set
// differently (one header per type or one comma-separated header, with or
// without spaces, in whatever order, sometimes with q-values), and
// registries choose a manifest by which types are in the set, not by
// their order or weight, so every spelling of a set must share one tag
// pointer — a pointer missed is a full GET of the manifest upstream,
// counted against Docker Hub's pull rate limit. A type weighted q=0 is
// excluded, since that means "not acceptable".
func acceptedTypes(accept []string) []string {
	var types []string

	for _, v := range accept {
		for t := range strings.SplitSeq(v, ",") {
			mediaType, params, _ := strings.Cut(t, ";")

			mediaType = strings.ToLower(strings.TrimSpace(mediaType))
			if mediaType == "" || zeroWeight(params) {
				continue
			}

			types = append(types, mediaType)
		}
	}

	slices.Sort(types)

	return slices.Compact(types)
}

// zeroWeight reports whether the parameters of an Accept element give it
// the weight q=0.
func zeroWeight(params string) bool {
	for p := range strings.SplitSeq(params, ";") {
		k, v, _ := strings.Cut(p, "=")
		if !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}

		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)

		return err == nil && q == 0
	}

	return false
}

// resolveTag returns the manifest tag currently names in repository
// name. A tag is the one mutable thing the registry API serves: the
// pointer to its digest is trusted for the revalidation TTL, then
// checked against the registry with a HEAD request, which unlike a GET
// does not count against Docker Hub's anonymous pull rate limit. Only
// when the digest moved is the new manifest fetched.
func (h *Handler) resolveTag(ctx context.Context, name, tag string, accept []string) (manifest, error) {
	key := tagKey(name, tag, accept)

	// Shared like resolveManifest's fetch, so detached likewise.
	v, err, shared := h.group.Do(key, func() (manifest, error) {
		return h.resolveTagUncoalesced(context.WithoutCancel(ctx), name, tag, key, accept)
	})

	return joined(v, shared), err
}

func (h *Handler) resolveTagUncoalesced(ctx context.Context, name, tag, key string, accept []string) (manifest, error) {
	pointed, meta, havePointer := h.readTagPointer(ctx, key)

	var cached manifest

	if havePointer {
		var ok bool

		cached, ok = h.cachedManifest(ctx, pointed)
		havePointer = ok
	}

	if havePointer && h.now().Sub(meta.StoredAt) < h.ttl() {
		return cached, nil
	}

	if havePointer {
		return h.revalidateTag(ctx, name, tag, key, accept, cached, meta)
	}

	m, err := h.resolveUncachedTag(ctx, name, tag, accept)
	if err != nil {
		return manifest{}, err
	}

	h.writeTagPointer(ctx, key, m.digest)

	// The tag was resolved upstream and cached, whether or not the
	// manifest it points to already was.
	m.outcome = reqlog.OutcomeFetched

	return m, nil
}

// resolveUncachedTag resolves a tag that has no usable pointer. It asks
// with a HEAD first, which does not count against Docker Hub's pull rate
// limit, so that a digest already cached — pulled by digest, through
// another tag, or for another set of accepted media types the registry
// answers alike — costs no pull; only a digest not cached is fetched (by
// digest). A HEAD that fails other than by saying the tag is unknown
// falls back to a GET of the tag.
func (h *Handler) resolveUncachedTag(ctx context.Context, name, tag string, accept []string) (manifest, error) {
	digest, err := h.headTag(ctx, name, tag, accept)

	switch {
	case err == nil:
		return h.resolveManifest(ctx, name, digest, accept)
	case errors.Is(err, errUnknown):
		return manifest{}, err
	default:
		return h.fetchManifest(ctx, name, tag, accept)
	}
}

// revalidateTag checks whether tag still resolves to cached's digest. If
// the registry cannot be asked, the stale resolution is served instead of
// failing the pull; if it says the tag is gone, that is reported.
func (h *Handler) revalidateTag(ctx context.Context, name, tag, key string, accept []string, cached manifest, meta store.ObjectMeta) (manifest, error) {
	current, err := h.headTag(ctx, name, tag, accept)

	switch {
	case err == nil && current == cached.digest:
		meta.StoredAt = h.now()

		if uerr := h.Store.UpdateMeta(ctx, key, meta); uerr != nil {
			h.logger().Warn(i18n.MarkForTranslation(logmsg.CannotCommitCacheEntry), logkey.Key, key, logkey.Error, uerr)
		}

		cached.outcome = reqlog.OutcomeRevalidated

		return cached, nil
	case err == nil:
		m, ferr := h.resolveManifest(ctx, name, current, accept)
		if ferr != nil {
			return h.staleOrError(key, cached, ferr)
		}

		h.writeTagPointer(ctx, key, m.digest)

		m.outcome = reqlog.OutcomeRevalidated

		return m, nil
	default:
		return h.staleOrError(key, cached, err)
	}
}

// staleOrError serves the stale cached manifest unless err says the tag
// is gone: a 404. A transient failure does not, and neither does a 401 or
// 403 (errDenied), which may as well be a token the registry turned down
// as a repository that no longer exists or is no longer public — so a
// tag that resolved before keeps resolving rather than becoming
// unpullable over an answer that does not say which.
func (h *Handler) staleOrError(key string, cached manifest, err error) (manifest, error) {
	if errors.Is(err, errUnknown) && !errors.Is(err, errDenied) {
		return manifest{}, err
	}

	h.logger().Warn(i18n.MarkForTranslation(staleServedMsg), logkey.Key, key, logkey.Error, err)

	cached.outcome = reqlog.OutcomeStale

	return cached, nil
}

// headTag asks the upstream registry which digest tag resolves to.
func (h *Handler) headTag(ctx context.Context, name, tag string, accept []string) (string, error) {
	header := http.Header{}
	if len(accept) > 0 {
		header[acceptHeader] = accept
	}

	resp, err := h.upstreamDo(ctx, http.MethodHead, name, "/v2/"+name+manifestsMarker+tag, header)
	if err != nil {
		return "", upstreamFailure(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", statusError(resp)
	}

	digest := resp.Header.Get(contentDigestHeader)
	if !isDigest(digest) {
		return "", detailed(errUpstream, "no usable "+contentDigestHeader+" in HEAD response")
	}

	return digest, nil
}

// readTagPointer returns the digest key's pointer holds.
func (h *Handler) readTagPointer(ctx context.Context, key string) (string, store.ObjectMeta, bool) {
	rc, meta, err := h.Store.Open(ctx, key)
	if err != nil {
		return "", store.ObjectMeta{}, false
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(io.LimitReader(rc, int64(len(sha256Prefix))+64+1))
	if err != nil || !isDigest(string(body)) {
		return "", store.ObjectMeta{}, false
	}

	return string(body), meta, true
}

// writeTagPointer records that the tag at key now resolves to digest.
func (h *Handler) writeTagPointer(ctx context.Context, key, digest string) {
	if err := store.Put(ctx, h.Store, key, []byte(digest), store.ObjectMeta{
		StoredAt:    h.now(),
		ContentType: httpheader.OctetStream,
	}); err != nil {
		h.logger().Error(i18n.MarkForTranslation(logmsg.CannotStoreCacheEntry), logkey.Key, key, logkey.Error, err)
	}
}
