// SPDX-FileCopyrightText: 2026 Zygmunt Krynicki
//
// SPDX-License-Identifier: Apache-2.0

// Package offline implements pkgproxy's offline modes. A Switch is in one
// of three Modes:
//
//   - ModeNever: nothing special; every request that needs it goes
//     upstream. The default.
//   - ModeOffline: nothing goes upstream, whatever a client asks for.
//     Cached content keeps being served — every freshness window is frozen
//     (see Frozen), so nothing is revalidated — and what the cache cannot
//     answer fails fast with a 503 (see Middleware), instead of hanging on
//     a connection that is never made.
//   - ModeStoreOverloaded: online, until an upstream shows trouble (errors,
//     timeouts, 429, 5xx). Then, for that upstream only, it behaves as
//     ModeOffline for a while — a circuit breaker — and then lets one
//     request probe whether the upstream is back.
//
// The guarantee is made at the two places upstream traffic leaves
// pkgproxy: Transport wraps the http.RoundTripper every side fetches
// with, and Dial wraps the dialer a CONNECT tunnel or passthrough uses.
// Both refuse with ErrOffline before any DNS lookup or connection, and
// both are where the breaker watches what the upstreams answer. A new code
// path that bypasses them is caught by the offline test harness
// (internal/gateway), which fails on any use of http.DefaultTransport.
package offline

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"gitlab.com/zygoon/go-i18n"

	"gitlab.com/zygoon/pkgproxy/internal/httpheader"
	"gitlab.com/zygoon/pkgproxy/internal/l10n"
	"gitlab.com/zygoon/pkgproxy/internal/logkey"
	"gitlab.com/zygoon/pkgproxy/internal/logmsg"
)

// Frozen is the freshness window of a cache entry while offline: long
// enough that no entry ever expires.
const Frozen = time.Duration(math.MaxInt64)

// ErrOffline is what a refused upstream request fails with.
var ErrOffline = l10n.D.Errorf("pkgproxy is offline")

// Mode is what a Switch does. The zero value is ModeNever.
type Mode int32

const (
	ModeNever Mode = iota
	ModeStoreOverloaded
	ModeOffline
)

// Mode names, as flags and the admin API spell them.
const (
	nameNever           = "never"
	nameStoreOverloaded = "store-overloaded"
	nameOffline         = "offline"
)

func (m Mode) String() string {
	switch m {
	case ModeStoreOverloaded:
		return nameStoreOverloaded
	case ModeOffline:
		return nameOffline
	default:
		return nameNever
	}
}

// ParseMode is the inverse of Mode.String.
func ParseMode(s string) (Mode, error) {
	switch s {
	case nameNever:
		return ModeNever, nil
	case nameStoreOverloaded:
		return ModeStoreOverloaded, nil
	case nameOffline:
		return ModeOffline, nil
	default:
		return ModeNever, l10n.D.Errorf("unknown offline mode %q (want %q, %q or %q)", s, nameNever, nameStoreOverloaded, nameOffline)
	}
}

// Defaults of the circuit breaker; see Switch. DefaultOpenAfterCount is a
// number of failures, not a duration; the other two are durations.
const (
	DefaultOpenAfterCount = 3
	DefaultMinOpen        = 30 * time.Second
	DefaultMaxOpen        = 10 * time.Minute
)

// Switch is the offline mode of a pkgproxy. The zero value, and a nil
// *Switch, are ModeNever, so a Handler that has no Switch set behaves as
// it always has.
//
// In ModeStoreOverloaded each upstream host has a circuit breaker. It
// opens after OpenAfter consecutive failures, or at once when the upstream
// says how long to wait (429 or 503 with Retry-After), for MinOpen, doubled
// every time it opens again without the upstream having answered in
// between, up to MaxOpen. Once the time is up, one request is let through
// as a probe: if the upstream answers, the breaker closes; if it fails, the
// breaker opens again for twice as long.
type Switch struct {
	mode  atomic.Int32
	epoch atomic.Uint64

	// Logger receives the breaker's transitions. Nil logs nothing.
	Logger *slog.Logger
	// OpenAfter is the consecutive failures that open a breaker. Zero
	// means DefaultOpenAfterCount.
	OpenAfter int
	// MinOpen and MaxOpen bound how long a breaker stays open. Zero
	// means DefaultMinOpen and DefaultMaxOpen.
	MinOpen, MaxOpen time.Duration

	mu       sync.Mutex
	hosts    map[string]*breaker
	probeSeq uint64 // last probe token handed out
	// configured is the mode SetMode chose, which mode is unless an
	// automatic override (automatic, see SetAutomatic) has it offline.
	configured Mode
	automatic  string
}

// breaker is the state of one upstream host.
type breaker struct {
	failures  int       // consecutive, while closed
	level     int       // times opened since the upstream last answered
	openUntil time.Time // zero when closed
	probing   bool      // a probe is in flight
	probeID   uint64    // token of that probe
}

// probeToken identifies the request that was let through as the probe of
// a half-open breaker. Zero means the request is not a probe: only the
// probe's outcome moves a breaker that is open, so a request that was
// already in flight when the breaker opened cannot close it, or count as
// the probe, when it finally finishes.
type probeToken uint64

// Mode returns the mode of the switch.
func (s *Switch) Mode() Mode {
	if s == nil {
		return ModeNever
	}

	return Mode(s.mode.Load())
}

// SetMode sets the mode of the switch, and ends an automatic override
// (see SetAutomatic): an explicit choice wins over the host's network
// until the host next goes offline. Requests in flight finish normally.
// Changing the mode in effect forgets what the breakers knew, and starts
// a new Epoch.
func (s *Switch) SetMode(m Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.configured = m
	s.automatic = ""
	s.applyLocked()
}

// SetConfiguredMode sets the mode of the switch as SetMode does, but keeps
// an automatic override in place: the mode is what applies once it ends.
// It is for re-applying a setting that did not change, such as the snap's
// configure hook does, without undoing what the host's network decided.
func (s *Switch) SetConfiguredMode(m Mode) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.configured = m
	s.applyLocked()
}

// Reasons for an automatic override, as SetAutomatic takes them and the
// admin and stats APIs spell them.
const (
	// AutomaticNoNetwork: the host has no usable default route.
	AutomaticNoNetwork = "no-network"
	// AutomaticAirplaneMode: the host's radios are all blocked.
	AutomaticAirplaneMode = "airplane-mode"
)

// SetAutomatic puts the switch in ModeOffline, whatever its configured
// mode, for reason (AutomaticNoNetwork or AutomaticAirplaneMode), or, with
// reason "", ends that override, so the configured mode applies again. The
// override is never persisted: it is not a choice anybody made. SetMode
// ends it too.
func (s *Switch) SetAutomatic(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.automatic = reason
	s.applyLocked()
}

// UpdateAutomatic changes the reason of an automatic override in place,
// and does nothing when there is none: SetMode may have ended it, and a
// new reason for being offline is not a new edge to go offline on.
func (s *Switch) UpdateAutomatic(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.automatic != "" && reason != "" {
		s.automatic = reason
	}
}

// Automatic returns the reason of the automatic override in effect, or
// "" when there is none.
func (s *Switch) Automatic() string {
	if s == nil {
		return ""
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return s.automatic
}

// ConfiguredMode returns the mode SetMode chose: the mode in effect,
// unless an automatic override has the switch offline.
func (s *Switch) ConfiguredMode() Mode {
	if s == nil {
		return ModeNever
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	return s.configured
}

// applyLocked sets the mode in effect from the configured mode and the
// automatic override, and forgets the breakers when it changes. s.mu must
// be held.
func (s *Switch) applyLocked() {
	m := s.configured
	if s.automatic != "" {
		m = ModeOffline
	}

	if s.mode.Swap(int32(m)) != int32(m) {
		s.hosts = nil
		s.epoch.Add(1)
	}
}

// Epoch counts the changes of the mode in effect: it is different after
// each one. What a side remembers of an upstream's failures (see
// revalidate.Policy.Epoch) is forgotten when it changes, as the breakers
// are: a failure from before is not news of the upstream after an
// explicit choice, or after the host's network came back.
func (s *Switch) Epoch() uint64 {
	if s == nil {
		return 0
	}

	return s.epoch.Load()
}

// On reports whether the switch is in ModeOffline: the mode that freezes
// every freshness window.
func (s *Switch) On() bool {
	return s.Mode() == ModeOffline
}

// Set turns ModeOffline on or, off, ModeNever. Off is ModeNever whatever
// the mode was: turning offline off while in ModeStoreOverloaded leaves
// that mode too, and forgets the breakers. Use SetMode to choose.
func (s *Switch) Set(on bool) {
	if on {
		s.SetMode(ModeOffline)
	} else {
		s.SetMode(ModeNever)
	}
}

// TTL returns Frozen while offline and ttl otherwise: what a handler's
// freshness window is. An open breaker does not freeze it: a revalidation
// the breaker refuses fails, and what fails to revalidate is served stale.
func (s *Switch) TTL(ttl time.Duration) time.Duration {
	if s.On() {
		return Frozen
	}

	return ttl
}

func (s *Switch) openAfter() int {
	if s.OpenAfter > 0 {
		return s.OpenAfter
	}

	return DefaultOpenAfterCount
}

func (s *Switch) minOpen() time.Duration {
	if s.MinOpen > 0 {
		return s.MinOpen
	}

	return DefaultMinOpen
}

func (s *Switch) maxOpen() time.Duration {
	if s.MaxOpen > 0 {
		return s.MaxOpen
	}

	return DefaultMaxOpen
}

// breakerFor returns host's breaker. s.mu must be held.
func (s *Switch) breakerFor(host string) *breaker {
	if s.hosts == nil {
		s.hosts = make(map[string]*breaker)
	}

	b, ok := s.hosts[host]
	if !ok {
		b = new(breaker)
		s.hosts[host] = b
	}

	return b
}

// Refusing reports whether requests to host are being refused right now:
// the switch is in ModeOffline, or host's breaker is open and has not yet
// reached the time it lets a probe through. A caller that has a way to
// answer without the upstream uses it to skip a request that would be
// refused; a half-open breaker is not Refusing, so that a request goes
// out and is the probe.
func (s *Switch) Refusing(host string) bool {
	switch s.Mode() {
	case ModeOffline:
		return true
	case ModeNever:
		return false
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	b := s.hosts[hostOf(host)]

	return b != nil && !b.openUntil.IsZero() && time.Now().Before(b.openUntil)
}

// allow reports whether a request to host may go upstream. When it is
// refused, retryIn is how long until the host may be probed (zero if it
// is not known, or the probe is in flight). When the request is the probe
// of a breaker that is half open, the probe is reserved and its token
// returned, for report and release.
func (s *Switch) allow(host string) (ok bool, token probeToken, retryIn time.Duration) {
	switch s.Mode() {
	case ModeOffline:
		return false, 0, 0
	case ModeNever:
		return true, 0, 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	b := s.hosts[host]
	if b == nil || b.openUntil.IsZero() {
		return true, 0, 0
	}

	if now := time.Now(); now.Before(b.openUntil) {
		return false, 0, b.openUntil.Sub(now)
	}

	if b.probing {
		return false, 0, 0
	}

	s.probeSeq++
	b.probing, b.probeID = true, s.probeSeq

	return true, probeToken(s.probeSeq), 0
}

// release gives up the probe of host, whose request was cancelled by the
// client before the upstream answered: it says nothing about the upstream.
// A token that is not the current probe's changes nothing.
func (s *Switch) release(host string, token probeToken) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if b := s.hosts[host]; b != nil && token != 0 && b.probing && b.probeID == uint64(token) {
		b.probing, b.probeID = false, 0
	}
}

// report records what host answered: failed is a transport error, a
// timeout, a 429 or a 5xx, and retryAfter how long the upstream asked to
// be left alone, if it did.
func (s *Switch) report(host string, token probeToken, failed bool, retryAfter time.Duration, why error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Decided with the lock held, as SetMode forgets the breakers under it.
	// Mode is an atomic load and does not take s.mu, so this cannot deadlock.
	if s.Mode() != ModeStoreOverloaded {
		return
	}

	b := s.breakerFor(host)

	probe := token != 0 && b.probing && b.probeID == uint64(token)

	if !failed {
		if !b.openUntil.IsZero() {
			if !probe { // a request from before the breaker opened: not news
				return
			}

			s.log(slog.LevelInfo, i18n.MarkForTranslation("upstream is answering again"), host, 0, 0, nil)
		}

		*b = breaker{}

		return
	}

	b.failures++

	if probe {
		b.probing, b.probeID = false, 0
	}

	if !probe && (!b.openUntil.IsZero() || (b.failures < s.openAfter() && retryAfter <= 0)) {
		return
	}

	d := s.openFor(b.level)
	if retryAfter > d {
		d = min(retryAfter, s.maxOpen())
	}

	b.level++
	b.failures = 0
	b.openUntil = time.Now().Add(d)
	s.log(slog.LevelWarn, i18n.MarkForTranslation("upstream looks overloaded: not contacting it for a while"), host, d, b.level, why)
}

// openFor is how long a breaker that has been opened level times before
// stays open: MinOpen doubled level times, up to MaxOpen. The doubling
// stops at the cap, so a long outage cannot overflow it.
func (s *Switch) openFor(level int) time.Duration {
	d, limit := s.minOpen(), s.maxOpen()

	for range level {
		if d >= limit/2 {
			return limit
		}

		d *= 2
	}

	return min(d, limit)
}

func (s *Switch) log(lvl slog.Level, msg, host string, d time.Duration, level int, why error) {
	if s.Logger == nil {
		return
	}

	attrs := []any{logkey.Host, host}
	if d > 0 {
		attrs = append(attrs, logkey.Duration, d, logkey.Level, level)
	}

	if why != nil {
		attrs = append(attrs, logkey.Error, why)
	}

	s.Logger.Log(context.Background(), lvl, msg, attrs...)
}

// UpstreamState is what the admin and stats APIs say of one upstream
// host's breaker.
type UpstreamState struct {
	Host string `json:"host"`
	// State is "open" (no requests) or "half-open" (waiting for the
	// probe's answer, or about to let it through). A closed breaker is
	// not listed.
	State string `json:"state"`
	// RetryInSeconds is how long until the probe, rounded up, while open.
	RetryInSeconds int `json:"retry_in_seconds,omitempty"`
}

// Upstream breaker states, as UpstreamState.State spells them.
const (
	UpstreamOpen     = "open"
	UpstreamHalfOpen = "half-open"
)

// State is a snapshot of a Switch: its mode and the upstreams it is
// leaving alone, read together. The stats API serves it as is, so a
// field added here (say, why a mode is in effect) reaches its clients.
type State struct {
	// Mode is the mode in effect, as Mode.String spells it.
	Mode string `json:"mode"`
	// Automatic says why the switch is offline by itself (-auto-offline):
	// AutomaticNoNetwork or AutomaticAirplaneMode; "" when it is not.
	Automatic string `json:"automatic,omitempty"`
	// ConfiguredMode is, while Automatic is set, the mode that applies
	// again once the machine is back online.
	ConfiguredMode string `json:"configured_mode,omitempty"`
	// Upstreams lists the hosts whose breaker is not closed, sorted by
	// host. It is empty, never nil, outside ModeStoreOverloaded.
	Upstreams []UpstreamState `json:"upstreams"`
}

// Refusing reports whether the state has pkgproxy refuse any upstream
// request: the mode is ModeOffline, or some breaker is not closed.
func (st State) Refusing() bool {
	return st.Mode == ModeOffline.String() || len(st.Upstreams) > 0
}

// State returns the mode and the hosts whose breaker is not closed, read
// under one hold of s.mu, so that the two agree.
func (s *Switch) State() State {
	if s == nil {
		return State{Mode: ModeNever.String(), Upstreams: []UpstreamState{}}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// Mode is an atomic load and SetMode forgets the breakers under s.mu,
	// so reading it here pairs it with the breakers it left.
	mode := s.Mode()
	out := []UpstreamState{}

	if mode == ModeStoreOverloaded {
		now := time.Now()

		for host, b := range s.hosts {
			switch {
			case b.openUntil.IsZero():
			case now.Before(b.openUntil):
				out = append(out, UpstreamState{Host: host, State: UpstreamOpen, RetryInSeconds: int((b.openUntil.Sub(now) + time.Second - 1) / time.Second)})
			default:
				out = append(out, UpstreamState{Host: host, State: UpstreamHalfOpen})
			}
		}

		slices.SortFunc(out, func(a, b UpstreamState) int { return cmp.Compare(a.Host, b.Host) })
	}

	st := State{Mode: mode.String(), Automatic: s.automatic, Upstreams: out}
	if s.automatic != "" {
		st.ConfiguredMode = s.configured.String()
	}

	return st
}

// Upstreams lists the hosts whose breaker is not closed, sorted by host;
// nil when there are none.
func (s *Switch) Upstreams() []UpstreamState {
	if up := s.State().Upstreams; len(up) > 0 {
		return up
	}

	return nil
}

// hostOf returns the host of an "host:port" address or URL host, port
// removed: a breaker is per upstream host, not per port.
func hostOf(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}

	return hostport
}

// Transport wraps base (nil means http.DefaultTransport) so that it
// refuses requests with ErrOffline while the switch is in ModeOffline or
// the host's breaker is open, and watches what the host answers.
func (s *Switch) Transport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}

	return roundTripper{s: s, base: base}
}

type roundTripper struct {
	s    *Switch
	base http.RoundTripper
}

func (t roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	host := hostOf(req.URL.Host)

	ok, token, retryIn := t.s.allow(host)
	if !ok {
		noteRefusal(req.Context(), retryIn)

		if req.Body != nil {
			_ = req.Body.Close()
		}

		return nil, ErrOffline
	}

	resp, err := t.base.RoundTrip(req)
	t.s.observe(host, token, resp, err)

	return resp, err
}

// observe reports to the breaker of host the outcome of one request.
func (s *Switch) observe(host string, token probeToken, resp *http.Response, err error) {
	switch {
	case errors.Is(err, context.Canceled):
		s.release(host, token)
	case err != nil:
		s.report(host, token, true, 0, err)
	case resp != nil && overloaded(resp.StatusCode):
		s.report(host, token, true, retryAfter(resp.Header.Get(httpheader.RetryAfter), time.Now()), l10n.D.Errorf("the upstream answered %d", resp.StatusCode))
	default:
		s.report(host, token, false, 0, nil)
	}
}

// overloaded reports whether an upstream's status says it cannot cope: it
// rate-limits us, or it or something in front of it is unavailable. A 500
// or a 501 says something is wrong with that request, which a request to
// something else on the same host would not share, and must not stop the
// others.
func overloaded(status int) bool {
	switch status {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

// retryAfter parses a Retry-After header: seconds, or a date. Zero means
// there is none, or none that is in the future.
func retryAfter(value string, now time.Time) time.Duration {
	if value == "" {
		return 0
	}

	if seconds, err := strconv.Atoi(value); err == nil {
		return time.Duration(max(seconds, 0)) * time.Second
	}

	if t, err := http.ParseTime(value); err == nil {
		return max(t.Sub(now), 0)
	}

	return 0
}

// Dial wraps base (nil means a plain net.Dialer) so that it refuses to
// dial with ErrOffline while the switch is in ModeOffline or the host's
// breaker is open, and counts a host that cannot be reached as failing.
func (s *Switch) Dial(base func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	if base == nil {
		base = (&net.Dialer{}).DialContext
	}

	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host := hostOf(addr)

		ok, token, retryIn := s.allow(host)
		if !ok {
			noteRefusal(ctx, retryIn)

			return nil, ErrOffline
		}

		conn, err := base(ctx, network, addr)

		switch {
		case err != nil && !errors.Is(err, context.Canceled):
			s.report(host, token, true, 0, err)
		default:
			// That a host can be connected to does not say it answers
			// what the requests that opened its breaker asked: only a
			// failure counts, and a probe is given up for a request to
			// decide.
			s.release(host, token)
		}

		return conn, err
	}
}

// refusals collects what the switch refused of one client request, so
// that Middleware can tell a 502 that is the upstream's failure from one
// that is the switch's doing.
type refusals struct {
	mu      sync.Mutex
	refused bool
	retryIn time.Duration // the shortest wait among the refusals
}

type refusalsKey struct{}

// noteRefusal records, for the client request ctx belongs to, that an
// upstream request was refused with ErrOffline, and that the upstream may
// be probed again in retryIn. A context that does not come from
// Middleware records nothing.
func noteRefusal(ctx context.Context, retryIn time.Duration) {
	r, ok := ctx.Value(refusalsKey{}).(*refusals)
	if !ok {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if retryIn > 0 && (r.retryIn == 0 || retryIn < r.retryIn) {
		r.retryIn = retryIn
	}

	r.refused = true
}

// NoteRefused records, if ctx is the context of a request that went through
// Middleware, that what it needed from an upstream was refused. The
// Transport and Dial wrappers do it themselves; a caller whose fetch was
// shared with another request's, and so made with that one's context, uses it
// when the error it got is ErrOffline.
func NoteRefused(ctx context.Context) {
	noteRefusal(ctx, 0)
}

// Middleware answers 503 for any request next could not serve because the
// switch refused to contact the upstream — the 502 every side gives for a
// failed upstream fetch. The 503, with a plain-text explanation, tells
// the client that this is not a failure of the upstream but a state of the
// proxy, and, unlike a 502, that nothing was attempted.
//
// Only ModeStoreOverloaded sends a Retry-After, the time until the
// breaker lets a probe through: asking again then can succeed. In
// ModeOffline it cannot until someone switches pkgproxy back online, and
// apt 3 honours a Retry-After on a 503 by waiting up to 30 s, three times,
// at every miss (gitlab.com/zygoon/pkgproxy#72).
//
// In ModeOffline every 502 is that: nothing is fetched, so a side's 502 can
// only mean "the upstream could not be reached" (a refused fetch, or the
// one an entry superseded by the index gets, see docs/design/offline.md §21). In
// ModeStoreOverloaded only a request whose upstream fetch was refused
// is: a 502 for a host whose breaker is closed stays a 502, and its
// Retry-After is that host's. The refusal is carried by the request's
// context (the sides keep it through context.WithoutCancel); a request
// that waited for another's shared fetch, which was the one refused, notes
// it itself (see NoteRefused). The body is English, like every HTTP error
// body (docs/design/l10n.md §22). Middleware answers with PlainAnswer; see
// MiddlewareAnswer for another.
func Middleware(s *Switch, next http.Handler) http.Handler {
	return MiddlewareAnswer(s, next, PlainAnswer)
}

// Answer is what Middleware answers a refused request with: the status, the
// Content-Type and the body, for the Retry-After the client may ask again
// after (zero when there is none, as in ModeOffline), and the mode.
type Answer func(r *http.Request, retryAfter time.Duration, mode Mode) (status int, contentType, body string)

// PlainAnswer is the Answer of Middleware: 503 and a plain-text explanation,
// a whole sentence in English: HTTP clients carry no locale (docs/design/l10n.md
// section 22).
func PlainAnswer(_ *http.Request, _ time.Duration, mode Mode) (int, string, string) {
	message := "pkgproxy is offline: the content is not in the cache\n"
	if mode != ModeOffline {
		message = "pkgproxy is not contacting the upstream for a while, as it looked overloaded: the content is not in the cache\n"
	}

	return http.StatusServiceUnavailable, httpheader.PlainText, message
}

// MiddlewareAnswer is Middleware with an Answer of its own, for a side
// whose clients must not be answered with a 503: snapd, for one, retries
// every 5xx for half a minute before it gives up.
func MiddlewareAnswer(s *Switch, next http.Handler, answer Answer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.Mode() == ModeNever {
			next.ServeHTTP(w, r)

			return
		}

		ref := new(refusals)
		r = r.WithContext(context.WithValue(r.Context(), refusalsKey{}, ref))

		next.ServeHTTP(&rewriter{ResponseWriter: w, s: s, refusals: ref, answer: answer, req: r}, r)
	})
}

// rewriter replaces a 502 and its body with the 503, when the switch
// refused the upstream request that failed.
type rewriter struct {
	http.ResponseWriter

	s        *Switch
	refusals *refusals
	answer   Answer
	req      *http.Request
	replaced bool
}

// The 503 bodies are in English, whatever the daemon's locale: they are
// for the HTTP client of whatever tool is behind it (apt, snap, docker,
// go), which has no language negotiation with pkgproxy.
func (w *rewriter) WriteHeader(status int) {
	if status != http.StatusBadGateway {
		w.ResponseWriter.WriteHeader(status)

		return
	}

	w.refusals.mu.Lock()
	refused, retryIn := w.refusals.refused, w.refusals.retryIn
	w.refusals.mu.Unlock()

	switch w.s.Mode() {
	case ModeOffline:
		// Retrying cannot help until the mode changes: no Retry-After.
		retryIn = 0
	case ModeStoreOverloaded:
		if refused {
			retryIn = max(cmp.Or(retryIn, w.s.minOpen()), time.Second)

			break
		}

		fallthrough
	default:
		w.ResponseWriter.WriteHeader(status)

		return
	}

	w.replaced = true

	status, contentType, body := w.answer(w.req, retryIn, w.s.Mode())

	h := w.Header()
	h.Del(httpheader.ContentLength)
	h.Set(httpheader.ContentType, contentType)
	h.Set("X-Content-Type-Options", "nosniff")

	if retryIn > 0 {
		h.Set(httpheader.RetryAfter, strconv.Itoa(int(retryIn/time.Second)))
	}

	w.ResponseWriter.WriteHeader(status)

	_, _ = w.ResponseWriter.Write([]byte(body))
}

func (w *rewriter) Write(p []byte) (int, error) {
	if w.replaced {
		// The handler's own body for the 502 is dropped.
		return len(p), nil
	}

	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the wrapped writer, which is
// how the CONNECT tunnel hijacks the connection and the streaming blob
// paths flush, through this wrapper.
func (w *rewriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// Flush and Hijack keep the wrapper from hiding what the wrapped writer
// supports.
func (w *rewriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *rewriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, l10n.D.Errorf(logmsg.CannotTakeOverConnection)
	}

	return h.Hijack()
}
