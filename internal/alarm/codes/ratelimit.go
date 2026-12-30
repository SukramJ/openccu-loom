// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package codes

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// Rate-limit parameters (notes/concepts/alarm-concept.md §11):
// the fifth wrong attempt for a zone locks a source out of that zone; the
// lockout duration starts at rateLimitBaseLockout and doubles on every
// further violation, capped at rateLimitMaxLockout.
//
// Time clears a count, a correct code does not: whoever holds one valid code,
// a guest for example, could otherwise enter it after every fourth guess and
// never be locked out.
const (
	rateLimitMaxAttempts  = 5
	rateLimitBaseLockout  = 60 * time.Second
	rateLimitMaxLockout   = 15 * time.Minute
	rateLimitMaxDoublings = 8 // 60s * 2^8 already exceeds the 15 min cap

	// rateLimitForgetFails is how long a source has to stay without a wrong
	// code until the earlier ones no longer count towards a lockout, and
	// rateLimitForgetLockouts until its next lockout is a short one again.
	rateLimitForgetFails    = time.Hour
	rateLimitForgetLockouts = 24 * time.Hour

	// attemptSaveTimeout bounds the write of one wrong code.
	attemptSaveTimeout = 2 * time.Second
)

// attemptKey is what wrong codes are counted for: the source string of the
// verb, e.g. "mqtt", and the zone the code was entered for. A source such as
// MQTT stands for every client of the broker, so counting it alone would let
// wrong codes for one zone shut the residents out of all the others.
type attemptKey struct{ source, zone string }

// attemptKeySeparator joins the two halves in the store. No source contains
// it.
const attemptKeySeparator = "/"

// stored is the form of the key in the source column of the store.
func (k attemptKey) stored() string { return k.source + attemptKeySeparator + k.zone }

// parseAttemptKey reads a stored key. A row of a version that counted per
// source alone has no zone, and stands for every zone of its source.
func parseAttemptKey(stored string) attemptKey {
	source, zone, _ := strings.Cut(stored, attemptKeySeparator)
	return attemptKey{source: source, zone: zone}
}

// rateLimiter tracks wrong-code attempts per source and zone. It is safe
// for concurrent use.
type rateLimiter struct {
	mu    sync.Mutex
	state map[attemptKey]*rateLimitEntry
	// store keeps the state across a restart. Nil keeps it in memory only.
	store  AttemptStore
	loaded bool
}

// AttemptStore persists the wrong codes per source and zone. Satisfied by
// *sqlitestore.AlarmCodeAttemptStore.
type AttemptStore interface {
	LoadAttempts(ctx context.Context) ([]sqlitestore.AlarmCodeAttemptsRow, error)
	SaveAttempts(ctx context.Context, row sqlitestore.AlarmCodeAttemptsRow, forgetBeforeMS int64) error
}

// rateLimitEntry is one key's failure/lockout bookkeeping.
type rateLimitEntry struct {
	fails       int
	lockouts    int
	lockedUntil time.Time
	lastFailure time.Time
}

// newRateLimiter returns an empty limiter over store, which may be nil.
func newRateLimiter(store AttemptStore) *rateLimiter {
	return &rateLimiter{state: map[attemptKey]*rateLimitEntry{}, store: store}
}

// restore reads the stored state before the first use. It is tried again
// after a failure, and the caller must not check a code until it worked.
//
// The stored instants are wall-clock times, and the clock may have been wrong
// then or be wrong now, as on a CCU without a clock battery. So a lockout
// never lasts longer than the longest one, and no failure lies in the future.
func (l *rateLimiter) restore(ctx context.Context, now time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.store == nil || l.loaded {
		return nil
	}
	rows, err := l.store.LoadAttempts(ctx)
	if err != nil {
		return fmt.Errorf("load wrong-code attempts: %w", err)
	}
	for _, r := range rows {
		// Offsets from now, so the entries follow the monotonic clock.
		locked := min(time.UnixMilli(r.LockedUntilMS).Sub(now), rateLimitMaxLockout)
		since := max(now.Sub(time.UnixMilli(r.LastFailureMS)), 0)
		l.state[parseAttemptKey(r.Source)] = &rateLimitEntry{
			fails: r.Fails, lockouts: r.Lockouts,
			lockedUntil: now.Add(locked), lastFailure: now.Add(-since),
		}
	}
	l.loaded = true
	return nil
}

// entry returns what is known about key: its own entry, or else the one its
// source brought along from a version that did not tell the zones apart. The
// caller holds the lock.
func (l *rateLimiter) entry(key attemptKey) *rateLimitEntry {
	if e := l.state[key]; e != nil {
		return e
	}
	return l.state[attemptKey{source: key.source}]
}

// allow reports whether key may attempt a code check right now. When
// locked out it also returns the remaining lockout duration.
func (l *rateLimiter) allow(key attemptKey, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.entry(key)
	if e == nil || !now.Before(e.lockedUntil) {
		return true, 0
	}
	return false, e.lockedUntil.Sub(now)
}

// recordFailure registers a wrong attempt for key. It returns the
// lockout duration just engaged, or 0 if the key is still under the
// attempt threshold. err reports that the attempt counts in memory but could
// not be stored.
func (l *rateLimiter) recordFailure(ctx context.Context, key attemptKey, now time.Time) (lockout time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.state[key]
	if e == nil {
		e = &rateLimitEntry{}
		if known := l.entry(key); known != nil {
			*e = *known
		}
		l.state[key] = e
	}
	quiet := now.Sub(e.lastFailure)
	if quiet >= rateLimitForgetFails {
		e.fails = 0
	}
	if quiet >= rateLimitForgetLockouts {
		e.lockouts = 0
	}
	e.lastFailure = now
	e.fails++
	if e.fails >= rateLimitMaxAttempts {
		lockout = lockoutDuration(e.lockouts)
		e.lockouts++
		e.fails = 0
		e.lockedUntil = now.Add(lockout)
	}
	if l.store == nil {
		return lockout, nil
	}
	// The write outlives the request: hanging up must not undo the count.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), attemptSaveTimeout)
	defer cancel()
	return lockout, l.store.SaveAttempts(ctx, sqlitestore.AlarmCodeAttemptsRow{
		Source: key.stored(), Fails: e.fails, Lockouts: e.lockouts,
		LockedUntilMS: e.lockedUntil.UnixMilli(), LastFailureMS: now.UnixMilli(),
	}, now.Add(-rateLimitForgetLockouts).UnixMilli())
}

// clear drops what is known about key. Only the duress probes use it.
func (l *rateLimiter) clear(key attemptKey) {
	l.mu.Lock()
	delete(l.state, key)
	l.mu.Unlock()
}

// lockoutDuration computes the exponentially growing lockout for the
// step-th lockout of a key (0-based), capped at rateLimitMaxLockout.
func lockoutDuration(step int) time.Duration {
	if step > rateLimitMaxDoublings {
		step = rateLimitMaxDoublings
	}
	d := min(
		//nolint:gosec // G115: step is bounded above
		rateLimitBaseLockout<<uint(step), rateLimitMaxLockout,
	)
	return d
}
