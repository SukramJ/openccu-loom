// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package codes

import (
	"context"
	"fmt"
	"sync"
	"time"

	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// Rate-limit parameters (notes/concepts/alarm-concept.md §11):
// the fifth wrong attempt locks a source out; the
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

// rateLimiter tracks wrong-code attempts per source key — the source
// string of the verb, e.g. "mqtt". It is safe
// for concurrent use.
type rateLimiter struct {
	mu    sync.Mutex
	state map[string]*rateLimitEntry
	// store keeps the state across a restart. Nil keeps it in memory only.
	store  AttemptStore
	loaded bool
}

// AttemptStore persists the wrong codes per source. Satisfied by
// *sqlitestore.AlarmCodeAttemptStore.
type AttemptStore interface {
	LoadAttempts(ctx context.Context) ([]sqlitestore.AlarmCodeAttemptsRow, error)
	SaveAttempts(ctx context.Context, row sqlitestore.AlarmCodeAttemptsRow, forgetBeforeMS int64) error
}

// rateLimitEntry is one source's failure/lockout bookkeeping.
type rateLimitEntry struct {
	fails       int
	lockouts    int
	lockedUntil time.Time
	lastFailure time.Time
}

// newRateLimiter returns an empty limiter over store, which may be nil.
func newRateLimiter(store AttemptStore) *rateLimiter {
	return &rateLimiter{state: map[string]*rateLimitEntry{}, store: store}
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
		l.state[r.Source] = &rateLimitEntry{
			fails: r.Fails, lockouts: r.Lockouts,
			lockedUntil: now.Add(locked), lastFailure: now.Add(-since),
		}
	}
	l.loaded = true
	return nil
}

// allow reports whether source may attempt a code check right now. When
// locked out it also returns the remaining lockout duration.
func (l *rateLimiter) allow(source string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.state[source]
	if e == nil || !now.Before(e.lockedUntil) {
		return true, 0
	}
	return false, e.lockedUntil.Sub(now)
}

// recordFailure registers a wrong attempt for source. It returns the
// lockout duration just engaged, or 0 if the source is still under the
// attempt threshold. err reports that the attempt counts in memory but could
// not be stored.
func (l *rateLimiter) recordFailure(ctx context.Context, source string, now time.Time) (lockout time.Duration, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.state[source]
	if e == nil {
		e = &rateLimitEntry{}
		l.state[source] = e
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
		Source: source, Fails: e.fails, Lockouts: e.lockouts,
		LockedUntilMS: e.lockedUntil.UnixMilli(), LastFailureMS: now.UnixMilli(),
	}, now.Add(-rateLimitForgetLockouts).UnixMilli())
}

// clear drops what is known about source. Only the duress probes use it.
func (l *rateLimiter) clear(source string) {
	l.mu.Lock()
	delete(l.state, source)
	l.mu.Unlock()
}

// lockoutDuration computes the exponentially growing lockout for the
// step-th lockout of a source (0-based), capped at rateLimitMaxLockout.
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
