// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// Login brute-force speed-bump defaults: a small burst so an operator who
// fat-fingers the form a few times is unaffected, then a slow sustained
// refill so an automated sweep is throttled to roughly one attempt per
// second per source address.
const (
	loginRateBurst   = 5
	loginRatePerSec  = 1.0
	loginLimiterCap  = 4096             // hard ceiling on live per-IP buckets
	loginLimiterIdle = 10 * time.Minute // reclaim prefers buckets idle longer than this
)

// LoginRateLimiter is a per-client-IP token bucket guarding the pre-auth
// login POST against brute-force sweeps. The per-identity [RateLimit]
// middleware cannot cover this surface: it keys on a resolved auth identity,
// which is absent before login, so every unauthenticated attempt shares one
// "anonymous" bucket — a global throttle, not per-source brute-force
// protection. Keyed by client IP; the backing table is hard-bounded at
// loginLimiterCap buckets, so a source rotating through an address range —
// an IPv6 /64 offers 2^64 of them, all able to complete a handshake — cannot
// grow it.
//
// What an attacker gains by rotating is bounded by two further budgets: one
// per IPv6 /64, and one per account over all addresses, see
// [LoginRateLimiter.ReserveAccount].
type LoginRateLimiter struct {
	store           *keyedLimiterStore
	networks        *keyedLimiterStore
	accounts        *keyedLimiterStore
	addressAccounts *keyedLimiterStore
	familiar        familiarSources
	proxies         []netip.Prefix // reverse proxies whose X-Forwarded-For counts
}

// NewLoginRateLimiter builds a limiter allowing loginRatePerSec sustained
// requests per IP with a small burst. Behind one of proxies the IP is the one
// the proxy names, see [LoginRateLimiter.clientIP].
func NewLoginRateLimiter(proxies ...netip.Prefix) *LoginRateLimiter {
	return &LoginRateLimiter{
		proxies:  proxies,
		store:    newKeyedLimiterStore(rate.Limit(loginRatePerSec), loginRateBurst, loginLimiterCap, loginLimiterIdle),
		networks: newKeyedLimiterStore(rate.Limit(networkPerSec), networkBurst, loginLimiterCap, loginLimiterIdle),
		accounts: newKeyedLimiterStore(rate.Every(accountEvery), accountBurst, loginLimiterCap, loginLimiterIdle),
		addressAccounts: newKeyedLimiterStore(rate.Every(addressAccountEvery), addressAccountBurst,
			loginLimiterCap, loginLimiterIdle),
	}
}

// WithOwnBudget returns a limiter that trusts the same proxies and shares no
// budget with l.
func (l *LoginRateLimiter) WithOwnBudget() *LoginRateLimiter {
	return NewLoginRateLimiter(l.proxies...)
}

// allow reports whether a request from ip may proceed, and — when denied —
// the integer seconds the caller should wait before a token frees up.
func (l *LoginRateLimiter) allow(ip string) (ok bool, retryAfter int) {
	for _, lim := range l.buckets(ip) {
		if !lim.Allow() {
			return false, retryAfterSeconds(lim)
		}
	}
	return true, 0
}

// Middleware wraps next with the per-IP limiter. On overflow it writes an
// RFC 9457 problem+json with `code: rate_limited`, HTTP 429, and a
// Retry-After header — the same contract the per-identity limiter uses, so
// the SPA's login form can surface a consistent "try again later" message.
func (l *LoginRateLimiter) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ok, retry := l.allow(l.clientIP(r))
			if !ok {
				w.Header().Set("Retry-After", strconv.Itoa(retry))
				problem.Write(w, http.StatusTooManyRequests,
					problem.New(problem.TypeRateLimited, r, "Too many login attempts",
						"too many login attempts — wait "+strconv.Itoa(retry)+"s and retry"))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Budget reports whether the source of r has a credential-verification token
// left in its per-IP bucket — WITHOUT consuming one — and the Retry-After
// seconds when it does not. It backs the Basic-auth guard
// ([auth.GuardBasicAuth]), which turns a spent budget into a 429.
func (l *LoginRateLimiter) Budget(r *http.Request) (ok bool, retryAfter int) {
	for _, lim := range l.buckets(l.clientIP(r)) {
		if lim.Tokens() < 1 {
			return false, retryAfterSeconds(lim)
		}
	}
	return true, 0
}

// ReserveBasicAttempt takes one token from the source's bucket for a Basic
// credential verification that is about to run, and returns the refund to
// call when the credential turned out to be valid — a successful
// verification must cost nothing, so the token goes back.
//
// Taking the token BEFORE the verification is the whole point: the bcrypt
// compare behind it is the expensive operation, and accounting for it
// afterwards let any number of concurrent attempts pass the same peek and run
// the KDF in parallel. A reservation is per-attempt, so concurrency cannot
// outrun it. The buckets are shared with the login POST, so a Basic-guessing
// sweep and a login sweep deplete one budget.
func (l *LoginRateLimiter) ReserveBasicAttempt(r *http.Request) (refund func(), ok bool) {
	var refunds []func()
	refund = func() {
		for _, undo := range refunds {
			undo()
		}
	}
	for _, lim := range l.buckets(l.clientIP(r)) {
		undo, ok := reserveOne(lim)
		if !ok {
			refund()
			return nil, false
		}
		refunds = append(refunds, undo)
	}
	return refund, true
}

// Charge records one failed credential verification from the source of r that
// nothing accounted for beforehand. It backs the Basic-auth guard's fallback
// for a resolver with no throttle wired ([auth.GuardBasicAuth]); the wired
// path uses [LoginRateLimiter.ReserveBasicAttempt] instead, which charges
// before the verification rather than after it.
func (l *LoginRateLimiter) Charge(r *http.Request) {
	for _, lim := range l.buckets(l.clientIP(r)) {
		_ = lim.Allow()
	}
}

// clientIP is the address an attempt is counted for: the direct peer, unless
// that is a trusted proxy. Then it is the last address in X-Forwarded-For that
// is no trusted proxy itself. Each proxy appends the peer it saw, so whatever
// a client wrote into the header stands before that address and is not read.
func (l *LoginRateLimiter) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	if len(l.proxies) == 0 {
		return host
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !l.trusts(peer) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for _, hop := range slices.Backward(hops) {
		addr, err := parseHop(strings.TrimSpace(hop))
		if err != nil {
			// Not an address, so nothing before it can be trusted either.
			break
		}
		host = addr.Unmap().WithZone("").String()
		if !l.trusts(addr) {
			break
		}
	}
	return host
}

// parseHop reads one entry of X-Forwarded-For. Some proxies add the port.
func parseHop(hop string) (netip.Addr, error) {
	if withPort, err := netip.ParseAddrPort(hop); err == nil {
		return withPort.Addr(), nil
	}
	return netip.ParseAddr(hop)
}

// trusts reports whether addr belongs to a proxy whose header counts.
func (l *LoginRateLimiter) trusts(addr netip.Addr) bool {
	addr = addr.Unmap().WithZone("")
	return slices.ContainsFunc(l.proxies, func(p netip.Prefix) bool { return p.Contains(addr) })
}
