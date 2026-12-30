// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package audit

import (
	"context"
	"strconv"
	"sync"
	"time"
)

// loginWindow is how long failed logins of one account are gathered into one
// entry, and how long an account that shows its credential with every request
// has to stay away before its next request counts as a new login.
const loginWindow = time.Hour

// LoginMethod is the way somebody logged in or tried to.
type LoginMethod string

// The ways to log in. They are part of the key the failures are gathered
// under, so the set is closed and never comes from a request.
const (
	LoginForm  LoginMethod = "form"
	LoginBasic LoginMethod = "basic"
	LoginOIDC  LoginMethod = "oidc"
	// LoginPasswordChange is the current password somebody who is signed in
	// has to enter to choose a new one. It is recorded only when wrong.
	LoginPasswordChange LoginMethod = "password_change"
	// LoginIngress is a visit through the Home Assistant ingress, LoginBox
	// one through the shell of an openccu-lite box.
	LoginIngress LoginMethod = "ingress"
	LoginBox     LoginMethod = "occulite"
)

// LoginLog writes the logins into the change log.
//
// Anybody who reaches the port can fail a login, as often as they like, and
// the per-address throttle does not stop somebody with many addresses. So the
// failures are not written one by one. The first one of an account and method
// is written at once; the ones that follow within [loginWindow] are counted,
// and the count is written as one entry when the window is over and the next
// login of anybody happens or the daemon stops. That makes at most two entries
// per window, method and existing account, plus the same for all unknown accounts together,
// however many attempts, names and addresses there are.
//
// A failure names the account only if it exists. The typed text of any other
// goes nowhere: people type their password into the wrong field.
type LoginLog struct {
	rec   Recorder
	known func(ctx context.Context, name string) (account string, ok bool)
	now   func() time.Time

	mu       sync.Mutex
	failures map[loginKey]*loginFailures
	seen     map[loginKey]time.Time
}

type loginKey struct {
	account string // empty for every account that does not exist
	method  LoginMethod
}

type loginFailures struct {
	since time.Time
	more  int // failures after the one that opened the window
}

// NewLoginLog builds the log. known answers whether an account exists and how
// it is spelled; without it every failure is one of an unknown account.
func NewLoginLog(rec Recorder, known func(ctx context.Context, name string) (string, bool)) *LoginLog {
	return &LoginLog{
		rec: rec, known: known, now: time.Now,
		failures: make(map[loginKey]*loginFailures), seen: make(map[loginKey]time.Time),
	}
}

// Succeeded records a login that opened a session for account.
func (l *LoginLog) Succeeded(ctx context.Context, account string, method LoginMethod) {
	if l == nil {
		return
	}
	entries := l.dueCounts(func(k loginKey) bool { return k.account == account })
	l.write(ctx, append(entries, Entry{User: account, Action: ActionLogin, Note: "method=" + string(method)})...)
}

// Failed records a refused login. typed is the name that came with it, or ""
// when there was none; see [LoginLog] for what becomes of it.
func (l *LoginLog) Failed(ctx context.Context, typed string, method LoginMethod) {
	if l == nil {
		return
	}
	key := loginKey{method: method}
	if l.known != nil && typed != "" {
		if account, ok := l.known(ctx, typed); ok {
			key.account = account
		}
	}
	entries := l.dueCounts(nil)
	l.mu.Lock()
	open, counted := l.failures[key]
	if counted {
		open.more++
	} else {
		l.failures[key] = &loginFailures{since: l.now()}
	}
	l.mu.Unlock()
	if !counted {
		entries = append(entries, failureEntry(key, ""))
	}
	l.write(ctx, entries...)
}

// LoggedOut records the end of account's login.
func (l *LoginLog) LoggedOut(ctx context.Context, account string) {
	if l == nil {
		return
	}
	l.write(ctx, Entry{User: account, Action: ActionLogout})
}

// Seen records a login of an account that has no session here and shows its
// credential with every request: the first request, and the first one after
// the account was away for [loginWindow]. account is an authenticated one, so
// the table of them stays as small as the number of accounts.
func (l *LoginLog) Seen(ctx context.Context, account string, method LoginMethod) {
	if l == nil {
		return
	}
	key, now := loginKey{account: account, method: method}, l.now()
	l.mu.Lock()
	last, known := l.seen[key]
	l.seen[key] = now
	l.mu.Unlock()
	if !known || now.Sub(last) >= loginWindow {
		l.Succeeded(ctx, account, method)
	}
}

// WriteOpenCounts writes the failures counted in the windows still open. The
// daemon calls it when it stops, after the last request and before the
// recorder closes: the counts are kept in memory only.
func (l *LoginLog) WriteOpenCounts(ctx context.Context) {
	if l == nil {
		return
	}
	l.write(ctx, l.dueCounts(func(loginKey) bool { return true })...)
}

// dueCounts closes every window that is over, and those early selects, and
// returns the entries for what was counted in them.
func (l *LoginLog) dueCounts(early func(loginKey) bool) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Entry
	for key, f := range l.failures {
		if l.now().Sub(f.since) < loginWindow && (early == nil || !early(key)) {
			continue
		}
		delete(l.failures, key)
		if f.more > 0 {
			out = append(out, failureEntry(key, " repeated="+strconv.Itoa(f.more)+
				" since="+f.since.UTC().Format(time.RFC3339)))
		}
	}
	return out
}

func failureEntry(key loginKey, more string) Entry {
	note := "method=" + string(key.method)
	if key.account == "" {
		note = "unknown account, " + note
	}
	return Entry{User: key.account, Action: ActionLoginFailed, Note: note + more}
}

// write records the entries without the actor of ctx: whoever the request is
// signed in as already is not the one whose login this is.
func (l *LoginLog) write(ctx context.Context, entries ...Entry) {
	for i := range entries {
		RecordFrom(WithActor(ctx, Actor{}), l.rec, entries[i])
	}
}
