// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package audit

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func newTestLoginLog(accounts ...string) (*LoginLog, *Buffer, *time.Time) {
	buf := NewBuffer(1000)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	l := NewLoginLog(buf, func(_ context.Context, name string) (string, bool) {
		for _, a := range accounts {
			if strings.EqualFold(a, name) {
				return a, true
			}
		}
		return "", false
	})
	l.now = func() time.Time { return now }
	return l, buf, &now
}

// TestFailedLoginsCannotFillTheLog sends a day of failed logins under ever
// new names and under both existing accounts, and wants the number of entries
// to follow the time and the accounts, not the attempts.
func TestFailedLoginsCannotFillTheLog(t *testing.T) {
	t.Parallel()
	l, buf, now := newTestLoginLog("anna", "bert")
	const hours, perHour = 24, 3000
	for i := range hours * perHour {
		*now = now.Add(time.Hour / perHour)
		name := fmt.Sprintf("guess-%d", i)
		switch i % 3 {
		case 1:
			name = "anna"
		case 2:
			name = "bert"
		}
		l.Failed(t.Context(), name, LoginForm)
	}
	const keys = 3 // both accounts and the unknown ones together
	if n := buf.Len(); n > 2*keys*hours || n < keys*hours/2 {
		t.Errorf("%d entries for %d attempts, want at most %d", n, hours*perHour, 2*keys*hours)
	}
	if n := len(l.failures); n > keys {
		t.Errorf("the log holds %d windows in memory, want at most %d", n, keys)
	}
}

// TestFailedLoginNeverCarriesTheTypedText types a password into the name
// field. The control is the account that exists: it is named.
func TestFailedLoginNeverCarriesTheTypedText(t *testing.T) {
	t.Parallel()
	const typed = "my-secret-password"
	l, buf, _ := newTestLoginLog("anna")
	ctx := WithActor(t.Context(), Actor{User: "carl", OnBehalfOf: "dora"})
	l.Failed(ctx, typed, LoginForm)
	l.Failed(ctx, "ANNA", LoginBasic)
	rows := buf.List(10)
	if len(rows) != 2 {
		t.Fatalf("entries = %+v, want 2", rows)
	}
	for _, e := range rows {
		if strings.Contains(fmt.Sprintf("%+v", e), typed) {
			t.Errorf("the entry carries what was typed: %+v", e)
		}
		if e.Action != ActionLoginFailed || e.User == "carl" || e.OnBehalfOf != "" {
			t.Errorf("entry = %+v, want a failure that does not name the caller", e)
		}
	}
	if rows[0].User != "anna" || rows[1].User != "" || !strings.HasPrefix(rows[1].Note, "unknown account") {
		t.Errorf("entries = %+v, want anna's by name and the other as unknown", rows)
	}
}

// TestCountedFailuresAreWritten wants the attempts a window swallowed in the
// log: at the login of the account they were aimed at, and for the others at
// the first login after the window.
func TestCountedFailuresAreWritten(t *testing.T) {
	t.Parallel()
	l, buf, now := newTestLoginLog("anna")
	for range 5 {
		l.Failed(t.Context(), "anna", LoginForm)
		l.Failed(t.Context(), "nobody", LoginForm)
	}
	l.Succeeded(t.Context(), "anna", LoginForm)
	rows := buf.List(10)
	if len(rows) != 4 || rows[0].Action != ActionLogin || rows[0].User != "anna" ||
		rows[1].User != "anna" || !strings.Contains(rows[1].Note, "repeated=4") {
		t.Fatalf("entries = %+v, want anna's count and then her login", rows)
	}
	*now = now.Add(loginWindow)
	l.Succeeded(t.Context(), "bert", LoginForm)
	rows = buf.List(2)
	if rows[1].Action != ActionLoginFailed || rows[1].User != "" || !strings.Contains(rows[1].Note, "repeated=4") {
		t.Errorf("entries = %+v, want the count of the unknown accounts before bert's login", rows)
	}
}

func TestSeenRecordsAVisitNotEveryRequest(t *testing.T) {
	t.Parallel()
	l, buf, now := newTestLoginLog()
	for range 100 {
		*now = now.Add(loginWindow - time.Second)
		l.Seen(t.Context(), "ha-ingress", LoginIngress)
	}
	if n := buf.Len(); n != 1 {
		t.Fatalf("%d entries for one visit, want 1", n)
	}
	*now = now.Add(loginWindow)
	l.Seen(t.Context(), "ha-ingress", LoginIngress)
	l.Seen(t.Context(), "occulite:anna", LoginBox)
	if n := buf.Len(); n != 3 {
		t.Errorf("%d entries, want one more for the return and one for the other account", n)
	}
}

// TestOpenCountsAreWrittenOnce writes what is still counted when the daemon
// stops: the count, and nothing for a window with only its first failure.
func TestOpenCountsAreWrittenOnce(t *testing.T) {
	t.Parallel()
	l, buf, _ := newTestLoginLog("anna", "bert")
	for range 3 {
		l.Failed(t.Context(), "anna", LoginForm)
	}
	l.Failed(t.Context(), "bert", LoginForm)
	l.WriteOpenCounts(t.Context())
	l.WriteOpenCounts(t.Context())
	rows := buf.List(10)
	if len(rows) != 3 || rows[0].User != "anna" || !strings.Contains(rows[0].Note, "repeated=2") {
		t.Errorf("entries = %+v, want the two first failures and one count for anna", rows)
	}
	var none *LoginLog
	none.WriteOpenCounts(t.Context()) // a daemon without a recorder
}
