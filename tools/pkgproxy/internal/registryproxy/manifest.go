// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

const (
	acceptHeader        = "Accept"
	contentDigestHeader = "Docker-Content-Digest"
	// maxManifestSize bounds a manifest read into memory; the
	// distribution spec asks registries to reject manifests above 4 MiB.
	maxManifestSize = 4 << 20
	// manifestKeyPrefix is the cache key prefix of manifests, which are
	// stored once per digest regardless of the repository or tag they
	// were pulled through: the digest fully determines the bytes.
	manifestKeyPrefix = "manifests/sha256/"
)

var (
	// errUnknown is a reference the upstream registry does not serve to
	// an anonymous client (it does not exist, or is private).
	errUnknown = l10n.D.Errorf("not served by the upstream registry")
	// errDenied is errUnknown for an upstream 401 or 403. To an
	// anonymous client a repository that does not exist and one it may
	// not read look alike (Docker Hub answers 401 for both), so these are
	// reported as unknown; but unlike a 404 they do not say the reference
	// is gone, so a cached tag resolution is still served over one (see
	// staleOrError).
	errDenied = l10n.D.Errorf("%w: access denied", errUnknown)
	// errUpstream is any other upstream failure.
	errUpstream = l10n.D.Errorf("cannot use the upstream registry")
	// errDigestMismatch is content that does not hash to the digest it
	// was requested or announced by.
	errDigestMismatch = l10n.D.Errorf("the content does not match its digest")
)

// upstreamFailure wraps err (a transport or read failure) as errUpstream.
func upstreamFailure(err error) error {
	return l10n.D.Errorf("%w: %w", errUpstream, err)
}

// detailed adds detail to the sentinel error kind.
func detailed(kind error, detail string) error {
	return l10n.D.Errorf("%w: %s", kind, detail)
}

// manifest is a manifest document and what a client needs to know about
// it.
type manifest struct {
	digest      string
	contentType string
	body        []byte
	// outcome is how it was obtained, for the access log: one of the
	// reqlog Outcome constants.
	outcome string
}

func manifestKey(digest string) string {
	return manifestKeyPrefix + digest[len(sha256Prefix):]
}

// serveManifest serves GET/HEAD /v2/<name>/manifests/<digest>.
func (h *Handler) serveManifest(w http.ResponseWriter, r *http.Request, req request) {
	m, err := h.resolveManifest(r.Context(), req.name, req.reference, r.Header.Values(acceptHeader))
	if err != nil {
		h.writeManifestError(w, req, err)

		return
	}

	reqlog.SetOutcome(r, m.outcome)
	w.Header().Set(httpheader.ContentType, m.contentType)
	w.Header().Set(contentDigestHeader, m.digest)
	w.Header().Set(httpheader.ETag, `"`+m.digest+`"`)
	w.Header().Set(httpheader.ContentLength, strconv.Itoa(len(m.body)))
	w.Header().Set(apiVersionHeader, apiVersion)
	w.WriteHeader(http.StatusOK)

	if r.Method != http.MethodHead {
		_, _ = w.Write(m.body)
	}
}

func (h *Handler) writeManifestError(w http.ResponseWriter, req request, err error) {
	if errors.Is(err, errUnknown) {
		writeError(w, http.StatusNotFound, errCodeManifestUnknown, "manifest unknown")

		return
	}

	h.writeUnavailable(w, i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), req.name+"/"+req.reference, err)
}

// resolveManifest returns the manifest named by ref (a tag or a digest)
// in repository name: from the cache, or fetched from the upstream
// registry and cached.
func (h *Handler) resolveManifest(ctx context.Context, name, ref string, accept []string) (manifest, error) {
	if !isDigest(ref) {
		return h.resolveTag(ctx, name, ref, accept)
	}

	if m, ok := h.cachedManifest(ctx, ref); ok {
		return m, nil
	}

	// The fetch is shared by every request for ref that arrives while it
	// runs, so it must not be cancelled with the one that started it.
	v, err, shared := h.group.Do(manifestKey(ref), func() (manifest, error) {
		return h.fetchManifest(context.WithoutCancel(ctx), name, ref, accept)
	})

	return joined(v, shared), err
}

// cachedManifest returns the cached manifest with the given digest.
func (h *Handler) cachedManifest(ctx context.Context, digest string) (manifest, bool) {
	rc, meta, err := h.Store.Open(ctx, manifestKey(digest))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			h.logger().Warn(i18n.MarkForTranslation("cannot read cached manifest"), logkey.Key, manifestKey(digest), logkey.Error, err)
		}

		return manifest{}, false
	}

	defer func() { _ = rc.Close() }()

	body, err := io.ReadAll(io.LimitReader(rc, maxManifestSize))
	if err != nil {
		return manifest{}, false
	}

	return manifest{digest: digest, contentType: meta.ContentType, body: body, outcome: reqlog.OutcomeHit}, true
}

// fetchManifest fetches the manifest named by ref from the upstream
// registry, verifies it hashes to the digest it is announced by, and
// caches it.
func (h *Handler) fetchManifest(ctx context.Context, name, ref string, accept []string) (manifest, error) {
	header := http.Header{}
	if len(accept) > 0 {
		header[acceptHeader] = accept
	}

	resp, err := h.upstreamDo(ctx, http.MethodGet, name, "/v2/"+name+manifestsMarker+ref, header)
	if err != nil {
		return manifest{}, upstreamFailure(err)
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return manifest{}, statusError(resp)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestSize+1))
	if err != nil {
		return manifest{}, upstreamFailure(err)
	}

	if len(body) > maxManifestSize {
		return manifest{}, l10n.D.Errorf("%w: manifest larger than %d bytes", errUpstream, maxManifestSize)
	}

	sum := sha256.Sum256(body)
	digest := sha256Prefix + hex.EncodeToString(sum[:])

	if isDigest(ref) && digest != ref {
		return manifest{}, l10n.D.Errorf("%w: %s fetched as %s", errDigestMismatch, digest, ref)
	}

	if announced := resp.Header.Get(contentDigestHeader); announced != "" && announced != digest {
		return manifest{}, l10n.D.Errorf("%w: %s announced as %s", errDigestMismatch, digest, announced)
	}

	contentType := resp.Header.Get(httpheader.ContentType)
	if contentType == "" {
		contentType = embeddedMediaType(body)
	}

	m := manifest{digest: digest, contentType: contentType, body: body, outcome: reqlog.OutcomeFetched}
	h.storeManifest(ctx, m)

	return m, nil
}

// joined returns m as obtained by a caller of a shared fetch: one that
// contacted the registry is joined (shared also holds for the request that
// started it, the price of not knowing which one that was), one answered
// from the cache stays a hit.
func joined(m manifest, shared bool) manifest {
	if shared && m.outcome != reqlog.OutcomeHit {
		m.outcome = reqlog.OutcomeJoined
	}

	return m
}

// embeddedMediaType returns the mediaType field of a manifest document,
// or "" if it has none. Clients pick how to parse a manifest by its
// Content-Type, so one served without that header is labelled with the
// media type it declares itself, which every manifest format current
// registries serve carries.
func embeddedMediaType(body []byte) string {
	var doc struct {
		MediaType string `json:"mediaType"`
	}

	if json.Unmarshal(body, &doc) != nil {
		return ""
	}

	return doc.MediaType
}

// statusError classifies a non-200 upstream response.
func statusError(resp *http.Response) error {
	switch resp.StatusCode {
	case http.StatusNotFound:
		return detailed(errUnknown, resp.Status)
	case http.StatusUnauthorized, http.StatusForbidden:
		return detailed(errDenied, resp.Status)
	default:
		return detailed(errUpstream, resp.Status)
	}
}

// storeManifest caches m under its digest. Failing to cache is logged but
// not fatal: the freshly fetched manifest is still served.
func (h *Handler) storeManifest(ctx context.Context, m manifest) {
	key := manifestKey(m.digest)

	if err := store.Put(ctx, h.Store, key, m.body, store.ObjectMeta{
		StoredAt:    h.now(),
		ContentHash: m.digest,
		ContentType: m.contentType,
		Immutable:   true,
	}); err != nil {
		h.logger().Error(i18n.MarkForTranslation(logmsg.CannotStoreCacheEntry), logkey.Key, key, logkey.Error, err)
	}
}
