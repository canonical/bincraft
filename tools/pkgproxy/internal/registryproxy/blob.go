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
	"strconv"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/fill"
	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/httprange"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
	"gitlab.com/zygoon/pkgproxy/internal/store"
)

// blobKeyPrefix is the cache key prefix of blobs, which like manifests
// are stored once per digest regardless of the repository they were
// pulled through.
const blobKeyPrefix = "blobs/sha256/"

const cannotFetchBlobMsg = "cannot fetch part of a Docker image"

func blobKey(digest string) string {
	return blobKeyPrefix + digest[len(sha256Prefix):]
}

// statsKey is the stats.Recorder key of a blob served through repository
// name: Docker's own "<repository>@<digest>" reference syntax, so the
// report names the image a layer was pulled for. A layer shared by
// several images is counted under each repository it is pulled through.
func statsKey(req request) string {
	return req.name + "@" + req.reference
}

// serveBlob serves GET/HEAD /v2/<name>/blobs/<digest>: image layers and
// configs, which are immutable and content-addressed — fetched once,
// verified against the digest, and cached forever.
//
// A GET miss joins (or starts) the blob's fill and streams from it, so a
// multi-hundred-MB layer does not leave the client without a response
// until it has been downloaded in full (see internal/fill). A HEAD miss is
// answered by asking the registry, without caching anything.
func (h *Handler) serveBlob(w http.ResponseWriter, r *http.Request, req request) {
	key := blobKey(req.reference)
	ctx := r.Context()

	meta, err := h.Store.Stat(ctx, key)
	if err == nil {
		reqlog.SetOutcome(r, reqlog.OutcomeHit)
		h.recordServe(r, req, meta, true)
		h.serveStoredBlob(w, r, req.reference, meta)

		return
	}

	if !errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, errCodeUnavailable, err.Error())

		return
	}

	if r.Method == http.MethodHead {
		h.headBlob(w, r, req)

		return
	}

	h.serveFilled(w, r, req)
}

// recordServe records one blob served to the client from the committed
// cache entry meta, for stats.
func (h *Handler) recordServe(r *http.Request, req request, meta store.ObjectMeta, hit bool) {
	sent := httprange.BodyLength(r, meta.Size, blobETag(req.reference), meta.StoredAt)
	h.Stats.RecordDockerServe(statsKey(req), meta.Size, sent, hit)
}

// blobETag is the entity tag of the blob with digest.
func blobETag(digest string) string {
	return `"` + digest + `"`
}

// setBlobHeaders sets the headers of a blob response other than those
// httprange sets.
func setBlobHeaders(w http.ResponseWriter, digest string) {
	w.Header().Set(httpheader.ContentType, httpheader.OctetStream)
	w.Header().Set(httpheader.AcceptRanges, httpheader.Bytes)
	w.Header().Set(httpheader.ETag, blobETag(digest))
	w.Header().Set(contentDigestHeader, digest)
	w.Header().Set(apiVersionHeader, apiVersion)
}

func (h *Handler) serveStoredBlob(w http.ResponseWriter, r *http.Request, digest string, meta store.ObjectMeta) {
	setBlobHeaders(w, digest)

	httprange.ServeStored(w, r, h.Store, blobKey(digest), meta.Size, blobETag(digest), meta.StoredAt)
}

// headBlob answers a HEAD for an uncached blob from the registry's own
// HEAD response.
func (h *Handler) headBlob(w http.ResponseWriter, r *http.Request, req request) {
	resp, err := h.upstreamDo(r.Context(), http.MethodHead, req.name, "/v2/"+req.name+blobsMarker+req.reference, nil)
	if err != nil {
		h.writeBlobError(w, req, upstreamFailure(err))

		return
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		h.writeBlobError(w, req, statusError(resp))

		return
	}

	reqlog.SetOutcome(r, reqlog.OutcomePassthrough)
	w.Header().Set(httpheader.ContentType, httpheader.OctetStream)
	w.Header().Set(contentDigestHeader, req.reference)
	w.Header().Set(apiVersionHeader, apiVersion)

	if resp.ContentLength >= 0 {
		w.Header().Set(httpheader.ContentLength, strconv.FormatInt(resp.ContentLength, 10))
	}
}

func (h *Handler) writeBlobError(w http.ResponseWriter, req request, err error) {
	if errors.Is(err, errUnknown) {
		writeError(w, http.StatusNotFound, errCodeBlobUnknown, "blob unknown")

		return
	}

	h.writeUnavailable(w, i18n.MarkForTranslation(cannotFetchBlobMsg), req.name+"/"+req.reference, err)
}

// openUpstreamBlob starts the upstream fetch of a blob. The caller closes
// the returned response's body.
func (h *Handler) openUpstreamBlob(ctx context.Context, req request) (*http.Response, error) {
	resp, err := h.upstreamDo(ctx, http.MethodGet, req.name, "/v2/"+req.name+blobsMarker+req.reference, nil)
	if err != nil {
		return nil, upstreamFailure(err)
	}

	if resp.StatusCode != http.StatusOK {
		err := statusError(resp)

		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()

		return nil, err
	}

	return resp, nil
}

// serveFilled serves a GET miss from the blob's fill (internal/fill). A
// blob that fails verification is never handed out whole: the fill holds
// back its last byte until it is committed, so a client following it gets
// a response cut short instead.
func (h *Handler) serveFilled(w http.ResponseWriter, r *http.Request, req request) {
	h.fills.Serve(w, r, fill.Spec{
		Store: h.Store,
		Key:   blobKey(req.reference),
		Fetch: func(ctx context.Context, fl *fill.Fill) error {
			err := h.fetchBlob(ctx, req, fl)
			if err != nil && !errors.Is(err, errUnknown) {
				h.logger().Error(i18n.MarkForTranslation(cannotFetchBlobMsg), logkey.Path, req.name+"/"+req.reference, logkey.Error, err)
			}

			return err
		},
		HoldLastByte: true,
		Cached: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeHit)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.recordServe(r, req, meta, hit)
			h.serveStoredBlob(w, r, req.reference, meta)
		},
		Streaming: func(w http.ResponseWriter, r *http.Request, meta store.ObjectMeta, hit bool) {
			if hit {
				reqlog.SetOutcome(r, reqlog.OutcomeJoined)
			} else {
				reqlog.SetOutcome(r, reqlog.OutcomeFetched)
			}

			h.Stats.RecordDockerServe(statsKey(req), meta.Size, fill.BodyLength(r, meta), hit)
			setBlobHeaders(w, req.reference)
		},
		Failed: func(w http.ResponseWriter, _ *http.Request, err error) {
			h.writeBlobError(w, req, err)
		},
	})
}

// fetchBlob fetches the blob from the upstream registry into the Store
// on behalf of fl, committing it only if it hashes to the digest it was
// requested by.
func (h *Handler) fetchBlob(ctx context.Context, req request, fl *fill.Fill) error {
	resp, err := h.openUpstreamBlob(ctx, req)
	if err != nil {
		return err
	}

	defer func() { _ = resp.Body.Close() }()

	sw, err := h.Store.Create(ctx, blobKey(req.reference))
	if err != nil {
		return err
	}

	defer func() { _ = sw.Discard() }()

	fl.Begin(store.ObjectMeta{Size: resp.ContentLength, ETag: blobETag(req.reference)}, sw)

	hasher := sha256.New()

	n, err := io.Copy(fl.Writer(io.MultiWriter(sw, hasher)), resp.Body)
	if err != nil {
		return upstreamFailure(err)
	}

	if got := sha256Prefix + hex.EncodeToString(hasher.Sum(nil)); got != req.reference {
		return detailed(errDigestMismatch, got+" fetched as "+req.reference)
	}

	return sw.Commit(ctx, store.ObjectMeta{
		Size:        n,
		StoredAt:    h.now(),
		ContentHash: req.reference,
		Immutable:   true,
	})
}
