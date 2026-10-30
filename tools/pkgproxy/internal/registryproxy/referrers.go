// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"io"
	"net/http"
	"net/url"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
	"gitlab.com/zygoon/pkgproxy/internal/reqlog"
)

// artifactTypeParam is the one query parameter of the referrers API.
const artifactTypeParam = "artifactType"

// ociFiltersAppliedHeader tells the client the upstream registry honoured
// its artifactType filter.
const ociFiltersAppliedHeader = "OCI-Filters-Applied"

// serveReferrers relays GET/HEAD /v2/<name>/referrers/<digest> to the
// upstream registry without caching it: unlike the manifests it lists,
// the set of referrers of a digest grows as signatures and attestations
// are pushed. The upstream status is relayed as is, so a registry
// without the API still answers 404 and the client falls back to the
// referrers tag schema.
func (h *Handler) serveReferrers(w http.ResponseWriter, r *http.Request, req request) {
	apiPath := v2Prefix + req.name + referrersMarker + req.reference

	if t := r.URL.Query().Get(artifactTypeParam); t != "" {
		apiPath += "?" + url.Values{artifactTypeParam: {t}}.Encode()
	}

	header := http.Header{}
	if accept := r.Header.Values(acceptHeader); len(accept) > 0 {
		header[acceptHeader] = accept
	}

	resp, err := h.upstreamDo(r.Context(), r.Method, req.name, apiPath, header)
	if err != nil {
		h.writeUnavailable(w, i18n.MarkForTranslation(logmsg.CannotFetchFromUpstream), req.name+referrersMarker+req.reference, err)

		return
	}

	defer func() { _ = resp.Body.Close() }()

	reqlog.SetOutcome(r, reqlog.OutcomePassthrough)

	for _, k := range []string{httpheader.ContentType, httpheader.ContentLength, ociFiltersAppliedHeader} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}

	w.Header().Set(apiVersionHeader, apiVersion)
	w.WriteHeader(resp.StatusCode)

	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, resp.Body)
	}
}
