// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package pairing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/pairingcode"
)

// issuer is a token store that can fail and can be held up.
type issuer struct {
	mintErr, revokeErr error
	mintPanic          bool
	revokePanic        bool
	during             func() // runs inside MintPairedToken

	mu      sync.Mutex
	minted  int
	subject string
	revoked []string
}

func (i *issuer) MintPairedToken(_ context.Context, subject string, _ auth.Role) (token, fingerprint string, err error) {
	if i.during != nil {
		i.during()
	}
	if i.mintPanic {
		panic("token store")
	}
	if i.mintErr != nil {
		return "", "", i.mintErr
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.minted++
	i.subject = subject
	return fmt.Sprintf("token-%d", i.minted), fmt.Sprintf("handle-%d", i.minted), nil
}

func (i *issuer) RevokePairedToken(_ context.Context, _, fingerprint string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.revokePanic {
		panic("token store")
	}
	i.revoked = append(i.revoked, fingerprint)
	return i.revokeErr
}

// rig is a Manager whose notices and log a test can read.
type rig struct {
	*Manager
	t      *testing.T
	tokens *issuer
	log    *bytes.Buffer

	mu     sync.Mutex
	counts []int
}

var testFingerprint = bytes.Repeat([]byte{0xA5}, 32)

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, tokens: &issuer{}, log: &bytes.Buffer{}}
	r.Manager = NewManager(Config{
		Tokens:      r.tokens,
		Fingerprint: func() []byte { return testFingerprint },
		OnChange: func(pending int) {
			// Reading back deadlocks if a lock is held during the call.
			if got := len(r.Pending()); got != pending {
				t.Errorf("OnChange(%d) while the list holds %d", pending, got)
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			r.counts = append(r.counts, pending)
		},
		Log: slog.New(slog.NewTextHandler(r.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
	})
	return r
}

// wantNotices compares the counts told since the last call.
func (r *rig) wantNotices(want ...int) {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Equal(r.counts, want) {
		r.t.Errorf("notices %v, want %v", r.counts, want)
	}
	r.counts = nil
}

func (r *rig) wantRevoked(want ...string) {
	r.t.Helper()
	r.tokens.mu.Lock()
	defer r.tokens.mu.Unlock()
	if !slices.Equal(r.tokens.revoked, want) {
		r.t.Errorf("revoked %v, want %v", r.tokens.revoked, want)
	}
}

const home = "192.168.1.20"

var clientNonce = bytes.Repeat([]byte{0x42}, 32)

func ask(app string) Ask {
	commit := sha256.Sum256(clientNonce)
	return Ask{App: app, Instance: "attic", Role: "operator", Commit: hex.EncodeToString(commit[:])}
}

func (r *rig) open(host, app string) Answer {
	r.t.Helper()
	a, err := r.Open(r.t.Context(), host, ask(app))
	if err != nil {
		r.t.Fatalf("Open(%s, %s): %v", host, app, err)
	}
	return a
}

func (r *rig) poll(a Answer, wait time.Duration) (Result, error) {
	return r.Poll(r.t.Context(), a.ID, a.Poll, "", wait)
}

func (r *rig) reveal(a Answer) string {
	r.t.Helper()
	if _, err := r.Poll(r.t.Context(), a.ID, a.Poll, hex.EncodeToString(clientNonce), 0); err != nil {
		r.t.Fatalf("reveal: %v", err)
	}
	nonce, _ := hex.DecodeString(a.Nonce)
	fp, _ := hex.DecodeString(a.Fingerprint)
	return pairingcode.Code(nonce, clientNonce, fp)
}

// revealed opens a request, reveals it, and forgets the notices so far.
func (r *rig) revealed(host, app string) (a Answer, code string) {
	r.t.Helper()
	a = r.open(host, app)
	code = r.reveal(a)
	r.counts = nil
	return a, code
}

func wrong(code string) string {
	if code == "000000" {
		return "000001"
	}
	return "000000"
}

func (r *rig) wantState(a Answer, want State) {
	r.t.Helper()
	res, err := r.poll(a, time.Second)
	if err != nil || res.State != want {
		r.t.Errorf("poll = %q, %v; want state %q", res.State, err, want)
	}
}

func (r *rig) wantGone(a Answer) {
	r.t.Helper()
	if res, err := r.poll(a, time.Second); !errors.Is(err, ErrNotFound) {
		r.t.Errorf("poll = %+v, %v; want ErrNotFound", res, err)
	}
}

func TestOpenChecksTheAsk(t *testing.T) {
	for name, tc := range map[string]struct {
		host string
		edit func(*Ask)
		want error
	}{
		"valid":              {},
		"viewer":             {edit: func(a *Ask) { a.Role = "viewer" }},
		"longest app":        {edit: func(a *Ask) { a.App = strings.Repeat("a", 48) }},
		"admin":              {edit: func(a *Ask) { a.Role = "admin" }, want: ErrInvalid},
		"role in other case": {edit: func(a *Ask) { a.Role = "Operator" }, want: ErrInvalid},
		"no role":            {edit: func(a *Ask) { a.Role = "" }, want: ErrInvalid},
		"no app":             {edit: func(a *Ask) { a.App = "" }, want: ErrInvalid},
		"long app":           {edit: func(a *Ask) { a.App = strings.Repeat("a", 49) }, want: ErrInvalid},
		"app with a space":   {edit: func(a *Ask) { a.App = "a b" }, want: ErrInvalid},
		"app with an equals": {edit: func(a *Ask) { a.App = "a=b" }, want: ErrInvalid},
		"short commit":       {edit: func(a *Ask) { a.Commit = a.Commit[2:] }, want: ErrInvalid},
		"commit no hex":      {edit: func(a *Ask) { a.Commit = strings.Repeat("z", 64) }, want: ErrInvalid},
		"public address":     {host: "203.0.113.9", want: ErrNotLocal},
		"no address":         {host: "somewhere", want: ErrNotLocal},
		"link-local zone":    {host: "fe80::1%en0"},
		"mapped public":      {host: "::ffff:203.0.113.9", want: ErrNotLocal},
	} {
		t.Run(name, func(t *testing.T) {
			a := ask("client")
			if tc.edit != nil {
				tc.edit(&a)
			}
			host := tc.host
			if host == "" {
				host = home
			}
			ans, err := newRig(t).Open(t.Context(), host, a)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if err == nil && (ans.ExpiresIn != 300 || ans.Interval != 2 || ans.ID == "" || ans.Poll == "" ||
				len(ans.Nonce) != 64 || ans.Fingerprint != hex.EncodeToString(testFingerprint)) {
				t.Errorf("answer %+v", ans)
			}
		})
	}
}

func TestARequestIsListedOnlyOnceItsNonceMatchesTheCommitment(t *testing.T) {
	r := newRig(t)
	a := r.open(home, "client")
	other := bytes.Repeat([]byte{0x43}, 32)
	for _, nonce := range []string{hex.EncodeToString(other), "zz", hex.EncodeToString(clientNonce[:8])} {
		if _, err := r.Poll(t.Context(), a.ID, a.Poll, nonce, time.Second); !errors.Is(err, ErrInvalid) {
			t.Errorf("reveal %q: %v, want ErrInvalid", nonce, err)
		}
	}
	if _, err := r.Approve(t.Context(), a.ID, "000000"); !errors.Is(err, ErrNotRevealed) {
		t.Errorf("approve before the reveal: %v", err)
	}
	if n := r.PendingCount(); n != 0 || len(r.Pending()) != 0 {
		t.Fatalf("listed before the reveal: %d", n)
	}
	r.wantNotices()

	code := r.reveal(a)
	r.wantNotices(1)
	list := r.Pending()
	if len(list) != 1 || list[0].Code != code || list[0].Name != "client (attic)" ||
		list[0].Fingerprint != a.Fingerprint || !list[0].Expires.Equal(list[0].Created.Add(Lifetime)) {
		t.Fatalf("list %+v, code %s", list, code)
	}
}

func TestAnApprovedRequestHandsItsTokenOutOnce(t *testing.T) {
	r := newRig(t)
	a, code := r.revealed(home, "client")
	v, err := r.Approve(t.Context(), a.ID, code)
	if err != nil || v.App != "client" || v.Address != home {
		t.Fatalf("approve: %+v, %v", v, err)
	}
	r.wantNotices(0)
	if _, err := r.Approve(t.Context(), a.ID, code); !errors.Is(err, ErrNotFound) {
		t.Errorf("second approve: %v", err)
	}
	if _, err := r.Reject(t.Context(), a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("reject after approve: %v", err)
	}
	res, err := r.poll(a, time.Second)
	if want := (Result{State: StateApproved, Token: "token-1", Subject: "paired:client@attic", Role: "operator"}); err != nil || res != want {
		t.Fatalf("poll: %+v, %v", res, err)
	}
	r.wantGone(a)
	r.wantRevoked()
}

func TestAWrongCodeRejectsAndMutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		if v, err := r.Approve(t.Context(), a.ID, wrong(code)); !errors.Is(err, ErrWrongCode) || v.ID != a.ID {
			t.Fatalf("approve: %+v, %v", v, err)
		}
		r.wantNotices(0)
		if _, err := r.Approve(t.Context(), a.ID, code); !errors.Is(err, ErrNotFound) {
			t.Errorf("the right code after a wrong one: %v", err)
		}
		r.wantState(a, StateRejected)
		r.wantState(a, StateRejected) // a decision without a token stays readable

		if _, err := r.Open(t.Context(), home, ask("CLIENT")); !errors.Is(err, ErrLimited) {
			t.Errorf("muted pair in another case: %v", err)
		}
		r.open(home, "other")
		r.open("192.168.1.21", "client")
		time.Sleep(MuteTime)
		r.open(home, "client")
	})
}

func TestTheSecretIsCheckedBeforeAnythingElse(t *testing.T) {
	r := newRig(t)
	a, _ := r.revealed(home, "client")
	for _, secret := range []string{"", a.ID, a.Poll + "x", a.Poll[1:]} {
		if _, err := r.Poll(t.Context(), a.ID, secret, "", time.Second); !errors.Is(err, ErrSecret) {
			t.Errorf("poll with %q: %v", secret, err)
		}
		if err := r.Withdraw(t.Context(), a.ID, secret); !errors.Is(err, ErrSecret) {
			t.Errorf("withdraw with %q: %v", secret, err)
		}
	}
	if _, err := r.Poll(t.Context(), "nothing", a.Poll, "", time.Second); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	if r.PendingCount() != 1 {
		t.Error("a wrong secret ended the request")
	}
}

func TestSecretsReachNeitherLogNorListNorErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		list, err := json.Marshal(r.Pending())
		if err != nil {
			t.Fatal(err)
		}
		r.tokens.mintErr = errors.New("disk full")
		_, mintErr := r.Approve(t.Context(), a.ID, code)
		r.tokens.mintErr = nil
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatal(err)
		}
		inMemory := fmt.Sprintf("%#v", r.requests[a.ID])
		b, wrongFor := r.revealed(home, "second")
		_, wrongErr := r.Approve(t.Context(), b.ID, wrong(wrongFor))
		time.Sleep(time.Hour) // expiry, revocation
		synctest.Wait()

		out := r.log.String()
		for where, text := range map[string]string{
			"log": out, "list": string(list), "mint error": mintErr.Error(), "code error": wrongErr.Error(),
		} {
			for what, secret := range map[string]string{"poll secret": a.Poll, "second poll secret": b.Poll, "token": "token-1"} {
				if strings.Contains(text, secret) {
					t.Errorf("the %s carries the %s:\n%s", where, what, text)
				}
			}
		}
		if strings.Contains(out, code) {
			t.Error("the log carries the code")
		}
		if strings.Contains(inMemory, a.Poll) {
			t.Error("the request keeps its poll secret in the clear")
		}
	})
}

func TestLimits(t *testing.T) {
	limited := func(t *testing.T, r *rig, host, app string) {
		t.Helper()
		if _, err := r.Open(t.Context(), host, ask(app)); !errors.Is(err, ErrLimited) {
			t.Errorf("Open(%s, %s) = %v, want ErrLimited", host, app, err)
		}
	}
	t.Run("five pending, whoever asks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			var first Answer
			for i := range maxPending {
				a := r.open(fmt.Sprintf("192.168.1.%d", i+1), "client")
				if i == 0 {
					first = a
				}
			}
			limited(t, r, home, "client")
			r.wantState(first, StatePending)
			time.Sleep(Lifetime)
			synctest.Wait()
			r.open(home, "client")
		})
	})
	t.Run("ten an hour, however the address is spelled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			for i := range maxPerHour {
				host := home
				if i%2 == 1 {
					host = "::ffff:" + home
				}
				a := r.open(host, "client")
				if err := r.Withdraw(t.Context(), a.ID, a.Poll); err != nil {
					t.Fatal(err)
				}
			}
			limited(t, r, home, "client")
			r.open("192.168.1.21", "client")
			time.Sleep(time.Hour)
			r.open(home, "client")
			if len(r.asked) != 1 {
				t.Errorf("history of %d addresses kept", len(r.asked))
			}
		})
	})
	t.Run("three pending of one address", func(t *testing.T) {
		r := newRig(t)
		r.open(home, "one")
		r.open(home, "two")
		last := r.open(home, "three")
		limited(t, r, home, "four")
		r.open("192.168.1.21", "one")
		if err := r.Withdraw(t.Context(), last.ID, last.Poll); err != nil {
			t.Fatal(err)
		}
		r.open(home, "four")
	})
	t.Run("a second ask of the same app is refused and costs nothing", func(t *testing.T) {
		r := newRig(t)
		first := r.open(home, "client")
		for range maxPerHour {
			limited(t, r, home, "Client")
		}
		r.wantState(first, StatePending)
		if err := r.Withdraw(t.Context(), first.ID, first.Poll); err != nil {
			t.Fatal(err)
		}
		r.open(home, "client")
	})
	t.Run("an IPv6 network shares its caps, an address its mute", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			a, _ := r.revealed("fd00:0:0:1::1", "client")
			limited(t, r, "fd00:0:0:1::1", "client")
			r.open("fd00:0:0:1::2", "client")
			r.open("fd00:0:0:1::3", "client")
			limited(t, r, "fd00:0:0:1::4", "client")
			r.open("fd00:0:0:2::1", "client")
			if v, err := r.Reject(t.Context(), a.ID); err != nil || v.Address != "fd00:0:0:1::1" {
				t.Fatalf("reject: %+v, %v", v, err)
			}
			limited(t, r, "fd00:0:0:1::1", "client") // muted
			for range maxPerHour - 3 {
				b := r.open("fd00:0:0:1::7", "client")
				if err := r.Withdraw(t.Context(), b.ID, b.Poll); err != nil {
					t.Fatal(err)
				}
			}
			limited(t, r, "fd00:0:0:1::8", "client")
		})
	})
	t.Run("the hourly table is bounded", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := newRig(t)
			for i := range maxNetworks {
				a := r.open(fmt.Sprintf("10.0.%d.%d", i/256, i%256), "client")
				if err := r.Withdraw(t.Context(), a.ID, a.Poll); err != nil {
					t.Fatal(err)
				}
			}
			limited(t, r, home, "client")
			r.open("10.0.0.0", "client") // one it knows
			time.Sleep(time.Hour)
			r.open(home, "client")
		})
	})
}

func TestPlainPollsKeepTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, _ := r.revealed(home, "client") // the reveal was a plain poll
		if _, err := r.poll(a, 0); !errors.Is(err, ErrSlowDown) {
			t.Errorf("immediate poll: %v", err)
		}
		r.wantState(a, StatePending) // one that waits is free
		time.Sleep(PollInterval)
		if res, err := r.poll(a, 0); err != nil || res.State != StatePending {
			t.Errorf("poll after the interval: %+v, %v", res, err)
		}
	})
}

// waiting starts a long poll and returns once it blocks.
func (r *rig) waiting(ctx context.Context, a Answer, wait time.Duration) (done func() (Result, time.Duration, error)) {
	var (
		res  Result
		err  error
		took time.Duration
		wg   sync.WaitGroup
	)
	start := time.Now()
	wg.Go(func() {
		res, err = r.Poll(ctx, a.ID, a.Poll, "", wait)
		took = time.Since(start)
	})
	synctest.Wait()
	return func() (Result, time.Duration, error) {
		wg.Wait()
		return res, took, err
	}
}

func TestALongPollEndsWithItsCause(t *testing.T) {
	for name, tc := range map[string]struct {
		wait     time.Duration
		deadline time.Duration
		act      func(r *rig, a Answer, code string, cancel func())
		took     time.Duration
		state    State
		err      error
	}{
		"approved": {wait: MaxWait, state: StateApproved, act: func(r *rig, a Answer, code string, _ func()) {
			_, _ = r.Approve(r.t.Context(), a.ID, code)
		}},
		"rejected": {wait: MaxWait, state: StateRejected, act: func(r *rig, a Answer, _ string, _ func()) {
			_, _ = r.Reject(r.t.Context(), a.ID)
		}},
		"withdrawn": {wait: MaxWait, err: ErrNotFound, act: func(r *rig, a Answer, _ string, _ func()) {
			_ = r.Withdraw(r.t.Context(), a.ID, a.Poll)
		}},
		"client gone": {wait: MaxWait, err: context.Canceled, act: func(_ *rig, _ Answer, _ string, cancel func()) { cancel() }},
		"later poll": {wait: MaxWait, state: StatePending, act: func(r *rig, a Answer, _ string, _ func()) {
			// It waits longer than the test allows the first one to.
			_, _ = r.poll(a, time.Millisecond)
		}},
		"own wait":                 {wait: 7 * time.Second, took: 7 * time.Second, state: StatePending},
		"never past the longest":   {wait: time.Hour, took: MaxWait, state: StatePending},
		"deadline of the request":  {wait: MaxWait, deadline: 9 * time.Second, took: 9 * time.Second, state: StatePending},
		"deadline equal to a wait": {wait: MaxWait, deadline: MaxWait, took: MaxWait, state: StatePending},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				a, code := r.revealed(home, "client")
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.deadline > 0 {
					ctx, cancel = context.WithTimeout(ctx, tc.deadline)
					defer cancel()
				}
				done := r.waiting(ctx, a, tc.wait)
				if tc.act != nil {
					tc.act(r, a, code, cancel)
				}
				synctest.Wait()
				res, took, err := done()
				if !errors.Is(err, tc.err) || res.State != tc.state {
					t.Errorf("poll = %+v, %v; want %q, %v", res, err, tc.state, tc.err)
				}
				if took != tc.took {
					t.Errorf("took %v, want %v", took, tc.took)
				}
			})
		})
	}
}

func TestAPollNobodyReadsLeavesTheToken(t *testing.T) {
	r := newRig(t)
	a, code := r.revealed(home, "client")
	if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if res, err := r.Poll(ctx, a.ID, a.Poll, "", time.Second); !errors.Is(err, context.Canceled) || res.Token != "" {
		t.Fatalf("poll of a client that hung up: %+v, %v", res, err)
	}
	r.wantState(a, StateApproved)
}

func TestExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		time.Sleep(Lifetime - time.Nanosecond)
		synctest.Wait()
		r.wantNotices()
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r.wantNotices(0)
		if _, err := r.Approve(t.Context(), a.ID, code); !errors.Is(err, ErrNotFound) {
			t.Errorf("approve after expiry: %v", err)
		}
		r.wantState(a, StateExpired)
		time.Sleep(settledFor)
		synctest.Wait()
		r.wantGone(a)
		if len(r.requests) != 0 {
			t.Errorf("%d requests kept", len(r.requests))
		}
	})
}

func TestAnUnrevealedRequestEndsEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		hidden := r.open(home, "hidden")
		late := r.open(home, "late")
		expires := time.Now().Add(Lifetime)
		time.Sleep(RevealTime - time.Nanosecond)
		synctest.Wait()
		r.reveal(late)
		r.wantNotices(1)
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r.wantNotices() // the hidden one never was on the list
		r.wantState(hidden, StateExpired)
		r.wantState(late, StatePending)
		r.open(home, "hidden") // its place is free

		// The reveal extends to the lifetime counted from the ask.
		time.Sleep(time.Until(expires) - time.Nanosecond)
		synctest.Wait()
		r.wantNotices()
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r.wantNotices(0)
		r.wantState(late, StateExpired)
	})
}

// TestTheRevealWinsOverItsTimer drives the timer that fired while the reveal
// held the lock.
func TestTheRevealWinsOverItsTimer(t *testing.T) {
	r := newRig(t)
	a, _ := r.revealed(home, "client")
	r.expire(r.requests[a.ID], false)
	r.wantState(a, StatePending)
}

func TestADecisionNearTheEndStaysReadable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		time.Sleep(Lifetime - time.Second)
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatal(err)
		}
		time.Sleep(MaxWait + PollInterval)
		r.wantState(a, StateApproved)
	})
}

func TestATokenNobodyFetchesIsRevoked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatal(err)
		}
		time.Sleep(Lifetime - time.Nanosecond)
		synctest.Wait()
		r.wantRevoked()
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r.wantRevoked("handle-1")
		r.wantGone(a)
		if !strings.Contains(r.log.String(), "token_not_fetched") {
			t.Error("the revocation is not in the log")
		}

		b, code := r.revealed(home, "client")
		if _, err := r.Approve(t.Context(), b.ID, code); err != nil {
			t.Fatal(err)
		}
		if err := r.Withdraw(t.Context(), b.ID, b.Poll); err != nil {
			t.Fatal(err)
		}
		r.wantRevoked("handle-1", "handle-2")
	})
}

func TestAFailedMintLeavesTheRequestPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		broken := errors.New("disk full")
		r.tokens.mintErr = broken
		if _, err := r.Approve(t.Context(), a.ID, code); !errors.Is(err, broken) {
			t.Fatalf("approve: %v", err)
		}
		r.wantNotices()
		if r.PendingCount() != 1 {
			t.Fatal("no longer pending")
		}
		r.tokens.mintErr = nil
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatalf("second try: %v", err)
		}

		// One that fails after the expiry has nothing left to try.
		b, code := r.revealed(home, "client")
		r.tokens.mintErr = broken
		r.tokens.during = func() { time.Sleep(Lifetime) }
		if _, err := r.Approve(t.Context(), b.ID, code); !errors.Is(err, broken) {
			t.Fatalf("approve: %v", err)
		}
		r.wantState(b, StateExpired)
		if n := r.PendingCount(); n != 0 {
			t.Errorf("%d pending", n)
		}
	})
}

func TestARevocationThatPanicsIsLogged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		r.tokens.revokePanic = true
		a, code := r.revealed(home, "client")
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatal(err)
		}
		time.Sleep(Lifetime) // the timer's goroutine revokes
		synctest.Wait()
		r.wantGone(a)
		if out := r.log.String(); !strings.Contains(out, "stray_token") || !strings.Contains(out, "handle-1") {
			t.Errorf("the log does not name the token: %s", out)
		}
	})
}

func TestAPanickingTokenStoreLeavesNoRequestBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		r.tokens.mintPanic = true
		if _, err := r.Approve(t.Context(), a.ID, code); err == nil {
			t.Fatal("approved without a token")
		}
		r.wantState(a, StatePending)
		time.Sleep(Lifetime)
		synctest.Wait()
		r.wantState(a, StateExpired)
	})
}

// TestWhatHappensWhileTheTokenIsMinted also proves that no lock is held
// meanwhile: every action below would block on it.
func TestWhatHappensWhileTheTokenIsMinted(t *testing.T) {
	for name, tc := range map[string]struct {
		during    func(r *rig, a Answer, code string)
		revokeErr error
		want      error
		revoked   []string
	}{
		"withdrawn": {
			during:  func(r *rig, a Answer, _ string) { _ = r.Withdraw(r.t.Context(), a.ID, a.Poll) },
			want:    ErrNotFound,
			revoked: []string{"handle-1"},
		},
		"withdrawn, and the store fails": {
			during:    func(r *rig, a Answer, _ string) { _ = r.Withdraw(r.t.Context(), a.ID, a.Poll) },
			revokeErr: errors.New("disk full"),
			want:      ErrStrayToken,
			revoked:   []string{"handle-1"},
		},
		"expiry passes": {
			during: func(*rig, Answer, string) { time.Sleep(Lifetime + time.Second) },
		},
		"a second administrator": {
			during: func(r *rig, a Answer, code string) {
				for _, c := range []string{code, wrong(code)} {
					if _, err := r.Approve(r.t.Context(), a.ID, c); !errors.Is(err, ErrNotFound) {
						r.t.Errorf("second approve: %v", err)
					}
				}
				if _, err := r.Reject(r.t.Context(), a.ID); !errors.Is(err, ErrNotFound) {
					r.t.Errorf("reject: %v", err)
				}
			},
		},
		"the program asks again": {
			during: func(r *rig, _ Answer, _ string) {
				if _, err := r.Open(r.t.Context(), home, ask("client")); !errors.Is(err, ErrLimited) {
					r.t.Errorf("second ask: %v", err)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRig(t)
				a, code := r.revealed(home, "client")
				r.tokens.revokeErr = tc.revokeErr
				r.tokens.during = func() { tc.during(r, a, code); synctest.Wait() }
				if _, err := r.Approve(t.Context(), a.ID, code); !errors.Is(err, tc.want) {
					t.Fatalf("approve: %v, want %v", err, tc.want)
				}
				r.wantNotices(0)
				r.wantRevoked(tc.revoked...)
				if tc.want == nil {
					r.wantState(a, StateApproved)
				} else {
					r.wantGone(a)
				}
			})
		})
	}
}

func TestAnAdministratorWhoHangsUpHasDecided(t *testing.T) {
	r := newRig(t)
	a, code := r.revealed(home, "client")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := r.Approve(ctx, a.ID, code); err != nil {
		t.Fatal(err)
	}
	r.wantState(a, StateApproved)
}

func TestWithdrawIsAnnounced(t *testing.T) {
	r := newRig(t)
	a, _ := r.revealed(home, "client")
	if err := r.Withdraw(t.Context(), a.ID, a.Poll); err != nil {
		t.Fatal(err)
	}
	r.wantNotices(0)
	r.wantGone(a)
}

func TestAWatcherThatPanicsIsToldTheNextChange(t *testing.T) {
	r := newRig(t)
	tell := r.cfg.OnChange
	r.cfg.OnChange = func(pending int) {
		tell(pending)
		panic("watcher")
	}
	a, code := r.revealed(home, "client")
	if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
		t.Fatal(err)
	}
	r.wantNotices(0)
	if !strings.Contains(r.log.String(), "watcher_panicked") {
		t.Error("the panic is not in the log")
	}
}

func TestNoticesDoNotOverlapAndEndWithTheLatestCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var m *Manager
		var inside, last, calls int
		r := newRig(t)
		m = NewManager(Config{Tokens: r.tokens, Log: slog.New(slog.DiscardHandler), OnChange: func(pending int) {
			inside++
			if inside != 1 {
				t.Error("two calls at once")
			}
			time.Sleep(time.Second)
			inside--
			calls++
			last = pending
		}})
		r.Manager = m
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() { r.reveal(r.open(fmt.Sprintf("192.168.1.%d", i+1), "client")) })
		}
		wg.Wait()
		if last != 4 || calls < 2 {
			t.Errorf("last call told %d after %d calls, want 4", last, calls)
		}
	})
}

func TestPendingMarksLookAlikes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		reveal := func(host, app string) {
			a := r.open(host, app)
			r.reveal(a)
			time.Sleep(time.Second)
		}
		look := func() string {
			list := r.Pending()
			out := make([]string, 0, len(list))
			for _, v := range list {
				s := v.App
				if v.LookAlike {
					s += "!"
				}
				out = append(out, s)
			}
			return strings.Join(out, " ")
		}
		reveal("192.168.1.1", "alpha")
		reveal("192.168.1.2", "beta")
		if got := look(); got != "alpha beta" {
			t.Errorf("list %q", got)
		}
		reveal("192.168.1.3", "Alpha") // same app and instance
		reveal("192.168.1.2", "gamma") // same address
		if got := look(); got != "alpha! beta! Alpha! gamma!" {
			t.Errorf("list %q", got)
		}
	})
}

func TestCleanText(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		"  Home \t\r\n Assistant ":       "Home Assista",
		"a\x00b\x1b[31mc\x7f":            "ab[31mc",
		"abc\u202edef\u200bghi\u2028jkl": "abcdefghi jk",
		"bad\xffutf8":                    "badutf8",
		"Küche":                          "Küche",
		"1234567890123456":               "123456789012",
		"üüüüüüüüüüü ü":                  "üüüüüüüüüüü",
	} {
		if got := cleanText(in, 12); got != want {
			t.Errorf("cleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTokenSubject(t *testing.T) {
	for _, tc := range []struct{ app, instance, want string }{
		{"Loom-Client", "HA Attic", "paired:loom-client@ha-attic"},
		{"client", "", "paired:client"},
		{"client", " ?= ", "paired:client"},
		{"admin", "", "paired:admin"},
		{"client", "a role=admin", "paired:client@a-role-admin"},
		{"client", "Küche", "paired:client@küche"},
	} {
		got := tokenSubject(tc.app, tc.instance)
		if got != tc.want || got != auth.CanonicalSubject(got) {
			t.Errorf("tokenSubject(%q, %q) = %q, want %q", tc.app, tc.instance, got, tc.want)
		}
	}
}

// confirming brings a request that announced its confirmation to approval.
func (r *rig) confirming() Answer {
	r.t.Helper()
	q := ask("client")
	q.Confirm = true
	a, err := r.Open(r.t.Context(), home, q)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := r.Confirm(r.t.Context(), a.ID, a.Poll); !errors.Is(err, ErrNotDelivered) {
		r.t.Errorf("confirm before the approval: %v", err)
	}
	if _, err := r.Approve(r.t.Context(), a.ID, r.reveal(a)); err != nil {
		r.t.Fatal(err)
	}
	if err := r.Confirm(r.t.Context(), a.ID, a.Poll); !errors.Is(err, ErrNotDelivered) {
		r.t.Errorf("confirm before the token was fetched: %v", err)
	}
	return a
}

func TestAConfirmedTokenStays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a := r.confirming()
		for range 2 { // the first answer got lost
			if res, err := r.poll(a, time.Second); err != nil || res.Token != "token-1" {
				t.Fatalf("poll = %+v, %v; want the token", res, err)
			}
		}
		if err := r.Confirm(t.Context(), a.ID, "wrong"); !errors.Is(err, ErrSecret) {
			t.Errorf("confirm with a wrong secret: %v", err)
		}
		for range 2 { // so did the first answer to the confirmation
			if err := r.Confirm(t.Context(), a.ID, a.Poll); err != nil {
				t.Fatalf("confirm: %v", err)
			}
		}
		r.wantGone(a)
		time.Sleep(2 * Lifetime)
		synctest.Wait()
		r.wantRevoked()
		if err := r.Confirm(t.Context(), a.ID, a.Poll); !errors.Is(err, ErrNotFound) {
			t.Errorf("confirm after the end: %v", err)
		}
		if len(r.requests) != 0 {
			t.Errorf("%d requests kept", len(r.requests))
		}
	})
}

func TestATokenNotConfirmedIsRevoked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a := r.confirming()
		time.Sleep(Lifetime - time.Second)
		r.wantState(a, StateApproved) // fetched in the last second
		time.Sleep(settledFor - time.Nanosecond)
		synctest.Wait()
		r.wantRevoked()
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		r.wantRevoked("handle-1")
		if err := r.Confirm(t.Context(), a.ID, a.Poll); !errors.Is(err, ErrNotFound) {
			t.Errorf("confirm after the revocation: %v", err)
		}
		if !strings.Contains(r.log.String(), "token_not_confirmed") {
			t.Error("the revocation is not in the log")
		}
	})
}

// TestAProgramThatAnnouncesNothingKeepsItsToken pins the rule for clients
// from before the confirmation.
func TestAProgramThatAnnouncesNothingKeepsItsToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRig(t)
		a, code := r.revealed(home, "client")
		if _, err := r.Approve(t.Context(), a.ID, code); err != nil {
			t.Fatal(err)
		}
		r.wantState(a, StateApproved)
		r.wantGone(a)
		time.Sleep(2 * Lifetime)
		synctest.Wait()
		r.wantRevoked()
	})
}

func TestWithdrawingInsteadOfConfirmingRevokes(t *testing.T) {
	r := newRig(t)
	a := r.confirming()
	r.wantState(a, StateApproved)
	if err := r.Withdraw(t.Context(), a.ID, a.Poll); err != nil {
		t.Fatal(err)
	}
	r.wantRevoked("handle-1")
}
