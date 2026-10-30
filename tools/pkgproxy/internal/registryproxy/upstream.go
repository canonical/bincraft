// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

package registryproxy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"gitlab.com/zygoon/pkgproxy/internal/l10n"
)

const (
	authorizationHeader   = "Authorization"
	wwwAuthenticateHeader = "WWW-Authenticate"
	bearerScheme          = "Bearer"
	// defaultTokenLifetime is how long a token is cached when the token
	// service does not say, per the token authentication spec.
	defaultTokenLifetime = 60 * time.Second
	// tokenExpiryMargin is shaved off a token's lifetime so one is not
	// used right as it expires.
	tokenExpiryMargin = 10 * time.Second
	// Bearer challenge parameter names, which are also the token
	// service's query parameter names.
	paramRealm   = "realm"
	paramService = "service"
	paramScope   = "scope"
	// maxTokenResponse bounds how much of a token service's reply is read.
	maxTokenResponse = 1 << 20
)

const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

// maxRedirects bounds a redirect chain, as net/http's default policy does.
const maxRedirects = 10

var errTooManyRedirects = l10n.D.Errorf("the upstream registry redirected too many times")

var errTokenService = l10n.D.Errorf("cannot get a token from the registry's token service")

// tokenServiceErrFmt wraps a token service failure detail.
const tokenServiceErrFmt = "%w: %v"

// cachedToken is an anonymous pull token and the time it stops being
// usable.
type cachedToken struct {
	token   string
	expires time.Time
}

// tokenCache holds anonymous pull tokens by repository name.
type tokenCache struct {
	mu     sync.Mutex
	tokens map[string]cachedToken
}

func (c *tokenCache) get(name string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	t, ok := c.tokens[name]
	if !ok || !now.Before(t.expires) {
		return "", false
	}

	return t.token, true
}

func (c *tokenCache) put(name string, t cachedToken) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.tokens == nil {
		c.tokens = make(map[string]cachedToken)
	}

	c.tokens[name] = t
}

func (h *Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}

	return time.Now()
}

func (h *Handler) httpClient() *http.Client {
	rt := h.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}

	return &http.Client{Transport: rt, CheckRedirect: dropAuthOnForeignRedirect}
}

// dropAuthOnForeignRedirect keeps the registry token from being sent to
// another host (the CDN a blob download is redirected to), whatever the
// client's own rules about related domains.
func dropAuthOnForeignRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errTooManyRedirects
	}

	if req.URL.Host != via[0].URL.Host {
		req.Header.Del(authorizationHeader)
	}

	return nil
}

func (h *Handler) upstream() *url.URL {
	if h.Upstream != nil {
		return h.Upstream
	}

	u, _ := url.Parse(DefaultUpstream)

	return u
}

// upstreamURL returns the URL of the registry API path (starting with
// "/v2/") on the upstream registry.
func (h *Handler) upstreamURL(apiPath string) string {
	return strings.TrimSuffix(h.upstream().String(), "/") + apiPath
}

// upstreamDo sends one request for apiPath (a "/v2/<name>/..." path) to
// the upstream registry on behalf of a pull of repository name,
// answering a Bearer authentication challenge with an anonymous pull
// token. The returned response's body is the caller's to close.
//
// Redirects (blobs are normally served from a CDN) are followed by the
// http.Client, which drops the Authorization header when the redirect
// leaves the registry's host, so the token never reaches the CDN.
func (h *Handler) upstreamDo(ctx context.Context, method, name, apiPath string, header http.Header) (*http.Response, error) {
	send := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, h.upstreamURL(apiPath), nil)
		if err != nil {
			return nil, err
		}

		for k, v := range header {
			req.Header[k] = v
		}

		if token != "" {
			req.Header.Set(authorizationHeader, bearerScheme+" "+token)
		}

		return h.httpClient().Do(req)
	}

	token, _ := h.tokens.get(name, h.now())

	resp, err := send(token)
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		return resp, err
	}

	challenge, ok := parseBearerChallenge(resp.Header.Values(wwwAuthenticateHeader))
	if !ok {
		return resp, nil
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	if challenge.scope == "" {
		challenge.scope = "repository:" + name + ":pull"
	}

	fresh, err := h.fetchToken(ctx, challenge)
	if err != nil {
		return nil, err
	}

	h.tokens.put(name, fresh)

	return send(fresh.token)
}

// bearerChallenge is a parsed "WWW-Authenticate: Bearer ..." challenge.
type bearerChallenge struct {
	realm, service, scope string
}

// parseBearerChallenge extracts the Bearer challenge from the values of
// a response's WWW-Authenticate headers, reporting ok=false if there is
// none or it names no realm.
func parseBearerChallenge(values []string) (bearerChallenge, bool) {
	for _, v := range values {
		rest, found := strings.CutPrefix(v, bearerScheme+" ")
		if !found {
			continue
		}

		var c bearerChallenge

		for k, val := range parseAuthParams(rest) {
			switch k {
			case paramRealm:
				c.realm = val
			case paramService:
				c.service = val
			case paramScope:
				c.scope = val
			}
		}

		return c, c.realm != ""
	}

	return bearerChallenge{}, false
}

// parseAuthParams parses the comma-separated key="value" (or key=value)
// parameters of an authentication challenge. Quoted values may contain
// commas, as a "scope" listing several actions does.
func parseAuthParams(s string) map[string]string {
	params := make(map[string]string)

	for s = strings.TrimSpace(s); s != ""; s = strings.TrimLeft(s, ", ") {
		key, rest, found := strings.Cut(s, "=")
		if !found {
			break
		}

		key = strings.ToLower(strings.TrimSpace(key))

		var val string

		if strings.HasPrefix(rest, `"`) {
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				break
			}

			val, s = rest[1:1+end], rest[end+2:]
		} else {
			val, s, _ = strings.Cut(rest, ",")
		}

		params[key] = strings.TrimSpace(val)
	}

	return params
}

// fetchToken asks the challenge's token service for an anonymous token.
func (h *Handler) fetchToken(ctx context.Context, c bearerChallenge) (cachedToken, error) {
	u, err := url.Parse(c.realm)
	if err != nil || (u.Scheme != schemeHTTPS && u.Scheme != schemeHTTP) {
		return cachedToken{}, l10n.D.Errorf("%w: bad realm %q", errTokenService, c.realm)
	}

	q := u.Query()
	if c.service != "" {
		q.Set(paramService, c.service)
	}

	q.Set(paramScope, c.scope)
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return cachedToken{}, err
	}

	resp, err := h.httpClient().Do(req)
	if err != nil {
		return cachedToken{}, err
	}

	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return cachedToken{}, l10n.D.Errorf("%w: status %d from %s", errTokenService, resp.StatusCode, u.Host)
	}

	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, maxTokenResponse)).Decode(&body); err != nil {
		return cachedToken{}, l10n.D.Errorf(tokenServiceErrFmt, errTokenService, err)
	}

	token := body.Token
	if token == "" {
		token = body.AccessToken
	}

	if token == "" {
		return cachedToken{}, l10n.D.Errorf("%w: no token in reply", errTokenService)
	}

	lifetime := defaultTokenLifetime
	if body.ExpiresIn > 0 {
		lifetime = time.Duration(body.ExpiresIn) * time.Second
	}

	if lifetime > 2*tokenExpiryMargin {
		lifetime -= tokenExpiryMargin
	}

	return cachedToken{token: token, expires: h.now().Add(lifetime)}, nil
}
