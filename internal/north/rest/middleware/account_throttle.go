// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package middleware

import (
	"crypto/sha256"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// The budgets for wrong passwords of one account.
//
// The account budget is what stops somebody with many addresses: it counts
// over all of them. On its own it would let one forgotten client with an old
// password lock everybody out of the account, so each address may take only a
// small share of it.
const (
	accountBurst        = 30
	accountEvery        = 10 * time.Second
	addressAccountBurst = 10
	addressAccountEvery = 30 * time.Second

	// An IPv6 host picks its address within its /64 freely, so the /64 has a
	// budget of its own. It is wider than that of one address because a whole
	// household shares it.
	networkBurst  = 20
	networkPerSec = 2.0

	// familiarFor is how long an address that logged in stays exempt from the
	// budgets it shares with others.
	familiarFor = 30 * 24 * time.Hour
	familiarCap = 1024
)

// ReserveAccount implements [auth.AccountThrottle]. An address from which the
// account was logged into before keeps its own budget only, so an attack from
// elsewhere does not lock its user out.
//
// A nil limiter allows everything.
func (l *LoginRateLimiter) ReserveAccount(r *http.Request, account string) (attempt auth.AccountAttempt, retryAfter int) {
	account = auth.CanonicalSubject(account)
	if l == nil || account == "" {
		return auth.AccountAttempt{}, 0
	}
	address := loginClientIP(r)
	// Hashed, so a long name costs no more memory than a short one.
	digest := sha256.Sum256([]byte(account))
	accountKey := string(digest[:])
	pairKey := address + "\x00" + accountKey
	succeeded := func() { l.familiar.add(address, pairKey) }
	if l.familiar.has(pairKey) {
		return auth.NewAccountAttempt(succeeded, nil), 0
	}
	pair := l.addressAccounts.get(pairKey)
	refundPair, ok := reserveOne(pair)
	if !ok {
		return auth.AccountAttempt{}, retryAfterSeconds(pair)
	}
	all := l.accounts.get(accountKey)
	refundAll, ok := reserveOne(all)
	if !ok {
		refundPair()
		return auth.AccountAttempt{}, retryAfterSeconds(all)
	}
	return auth.NewAccountAttempt(succeeded, func() { refundAll(); refundPair() }), 0
}

// buckets returns the budgets an attempt from address draws on before the
// account is known: its own, and that of its /64 unless somebody logged in
// from the address before.
func (l *LoginRateLimiter) buckets(address string) []*rate.Limiter {
	own := l.store.get(address)
	network, ok := ipv6Network(address)
	if !ok || l.familiar.has(address) {
		return []*rate.Limiter{own}
	}
	return []*rate.Limiter{own, l.networks.get(network)}
}

// ipv6Network returns the /64 of an IPv6 address.
func ipv6Network(address string) (string, bool) {
	a, err := netip.ParseAddr(address)
	if err != nil || !a.Is6() || a.Is4In6() {
		return "", false
	}
	p, err := a.WithZone("").Prefix(64)
	if err != nil {
		return "", false
	}
	return p.String(), true
}

// reserveOne takes one token from lim if one is there now. refund gives it
// back.
func reserveOne(lim *rate.Limiter) (refund func(), ok bool) {
	now := time.Now()
	res := lim.ReserveN(now, 1)
	// A positive delay means the token only becomes available in the future:
	// the bucket is empty now, so the attempt must not run. Cancelling undoes
	// the reservation, or a refused attempt would push the next one further
	// out.
	if !res.OK() || res.Delay() > 0 {
		res.Cancel()
		return nil, false
	}
	// Cancel at the instant the token was taken, not at the instant of the
	// refund: a reservation whose act time has already passed is treated as
	// consumed and Cancel() then restores nothing, so a valid credential
	// would silently spend the source's budget after all.
	return func() { res.CancelAt(now) }, true
}

// familiarSources remembers from where logins succeeded. Only a success gets
// an entry, so nobody without an account can fill the table.
type familiarSources struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (f *familiarSources) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	at, ok := f.seen[key]
	return ok && time.Since(at) < familiarFor
}

func (f *familiarSources) add(keys ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.seen == nil {
		f.seen = make(map[string]time.Time)
	}
	for _, key := range keys {
		if _, known := f.seen[key]; !known && len(f.seen) >= familiarCap {
			f.dropOldestLocked()
		}
		f.seen[key] = time.Now()
	}
}

func (f *familiarSources) dropOldestLocked() {
	var (
		oldest string
		at     time.Time
	)
	for key, seen := range f.seen {
		if at.IsZero() || seen.Before(at) {
			oldest, at = key, seen
		}
	}
	delete(f.seen, oldest)
}
