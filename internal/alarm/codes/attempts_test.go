// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package codes

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// fakeAttempts is an [AttemptStore] in memory. It ignores nothing: what the
// facade saved is what the next facade loads.
type fakeAttempts struct {
	rows    map[string]sqlitestore.AlarmCodeAttemptsRow
	loadErr error
}

func (s *fakeAttempts) LoadAttempts(context.Context) ([]sqlitestore.AlarmCodeAttemptsRow, error) {
	if s.loadErr != nil {
		return nil, s.loadErr
	}
	out := make([]sqlitestore.AlarmCodeAttemptsRow, 0, len(s.rows))
	for _, r := range s.rows {
		out = append(out, r)
	}
	return out, nil
}

func (s *fakeAttempts) SaveAttempts(ctx context.Context, r sqlitestore.AlarmCodeAttemptsRow, _ int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.rows == nil {
		s.rows = map[string]sqlitestore.AlarmCodeAttemptsRow{}
	}
	s.rows[r.Source] = r
	return nil
}

// attemptCodes holds a code for zone A, one for zone B and one for both.
func attemptCodes(t *testing.T) *fakeStore {
	t.Helper()
	return &fakeStore{rows: []sqlitestore.AlarmCodeRow{
		pinRow(t, "a", "Owner", "1234", false, Perms{Disarm: true}, []string{"zone-a"}),
		pinRow(t, "b", "Guest", "5678", false, Perms{Arm: true}, []string{"zone-b"}),
		pinRow(t, "c", "Cleaner", "2468", false, Perms{Disarm: true}, nil),
	}}
}

func disarmA(f *Facade, code string) error {
	_, _, err := f.Validate(context.Background(), "zone-a", engine.CodeVerbDisarm, code, "mqtt")
	return err
}

// TestAValidCodeDoesNotBuyMoreGuesses pins that somebody who holds a valid
// code, of another zone or of the same one, is locked out after as many wrong
// codes as anybody else.
func TestAValidCodeDoesNotBuyMoreGuesses(t *testing.T) {
	for name, own := range map[string]struct{ zone, verb, code string }{
		"of another zone":  {"zone-b", engine.CodeVerbArm, "5678"},
		"of the same zone": {"zone-a", engine.CodeVerbDisarm, "2468"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := New(Deps{Store: attemptCodes(t)})
				for range rateLimitMaxAttempts - 1 {
					_ = disarmA(f, "0000")
				}
				if _, _, err := f.Validate(t.Context(), own.zone, own.verb, own.code, "mqtt"); err != nil {
					t.Fatalf("own code refused before the lockout: %v", err)
				}
				_ = disarmA(f, "0001")
				if err := disarmA(f, "1234"); !errors.Is(err, engine.ErrInvalidCode) {
					t.Fatalf("not locked out after %d wrong codes with a valid one in between: err=%v", rateLimitMaxAttempts, err)
				}
			})
		})
	}
}

// TestARestartKeepsTheLockout pins that a new facade over the same store goes
// on with the attempts, the lockout and its growing length.
func TestARestartKeepsTheLockout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		attempts := &fakeAttempts{}
		boot := func() *Facade { return New(Deps{Store: attemptCodes(t), Attempts: attempts}) }

		f := boot()
		for range rateLimitMaxAttempts - 1 {
			_ = disarmA(f, "0000")
		}
		f = boot()
		_ = disarmA(f, "0001")
		f = boot()
		if err := disarmA(f, "1234"); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("the restart lifted the lockout: err=%v", err)
		}
		time.Sleep(rateLimitBaseLockout)
		f = boot()
		if err := disarmA(f, "1234"); err != nil {
			t.Fatalf("correct code after the lockout: %v", err)
		}
		for range rateLimitMaxAttempts {
			_ = disarmA(f, "0002")
		}
		f = boot()
		time.Sleep(rateLimitBaseLockout)
		if err := disarmA(f, "1234"); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("the second lockout is no longer than the first: err=%v", err)
		}
	})
}

// TestAttemptsThatCannotBeReadRefuseTheCode pins that a code is not checked
// while nobody knows whether its source is locked out, and that the read is
// tried again.
func TestAttemptsThatCannotBeReadRefuseTheCode(t *testing.T) {
	attempts := &fakeAttempts{loadErr: errors.New("disk")}
	f := New(Deps{Store: attemptCodes(t), Attempts: attempts})
	if err := disarmA(f, "1234"); err == nil {
		t.Fatal("code accepted although the attempts could not be read")
	}
	attempts.loadErr = nil
	if err := disarmA(f, "1234"); err != nil {
		t.Fatalf("code refused although the attempts can be read again: %v", err)
	}
}

// TestAWrongClockCannotProlongTheLockout pins that a stored instant far in the
// future locks out for the longest regular time at most.
func TestAWrongClockCannotProlongTheLockout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		future := time.Now().AddDate(10, 0, 0).UnixMilli()
		attempts := &fakeAttempts{rows: map[string]sqlitestore.AlarmCodeAttemptsRow{
			"mqtt": {Source: "mqtt", Lockouts: 1, LockedUntilMS: future, LastFailureMS: future},
		}}
		f := New(Deps{Store: attemptCodes(t), Attempts: attempts})
		if err := disarmA(f, "1234"); err == nil {
			t.Fatal("the stored lockout does not hold")
		}
		time.Sleep(rateLimitMaxLockout)
		if err := disarmA(f, "1234"); err != nil {
			t.Fatalf("still locked out after the longest lockout: %v", err)
		}
	})
}

// TestTheCodeOfAnotherZoneIsNoGuess pins that a client which sends one code to
// every zone in turn does not lock itself out.
func TestTheCodeOfAnotherZoneIsNoGuess(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := New(Deps{Store: attemptCodes(t)})
		for range rateLimitMaxAttempts * 2 {
			if err := disarmA(f, "5678"); !errors.Is(err, engine.ErrInvalidCode) {
				t.Fatalf("the code of zone B in zone A: err=%v want ErrInvalidCode", err)
			}
		}
		if err := disarmA(f, "1234"); err != nil {
			t.Fatalf("correct code refused: %v", err)
		}
	})
}

// TestOldWrongCodesAreForgotten pins that typing errors far apart never add up
// to a lockout.
func TestOldWrongCodesAreForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := New(Deps{Store: attemptCodes(t)})
		for range rateLimitMaxAttempts {
			time.Sleep(rateLimitForgetFails)
			_ = disarmA(f, "0000")
		}
		if err := disarmA(f, "1234"); err != nil {
			t.Fatalf("correct code refused: %v", err)
		}
	})
}
