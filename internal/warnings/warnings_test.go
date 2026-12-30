// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package warnings

import (
	"context"
	"errors"
	"maps"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/restapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type fakeHealth struct{ components []health.Component }

func (f fakeHealth) Snapshot() []health.Component { return f.components }

type fakeDiagnoses []hmevent.Diagnosis

func (f fakeDiagnoses) OpenDiagnoses(context.Context, string) []hmevent.Diagnosis { return f }

type fakeHubs struct{ hubs []restapi.NamedHub }

func (f fakeHubs) Hubs() []restapi.NamedHub { return f.hubs }

type memSilences struct {
	rows map[string]map[string]time.Time // user → id → until
}

func newMemSilences() *memSilences { return &memSilences{rows: map[string]map[string]time.Time{}} }

func (m *memSilences) Silences(_ context.Context, user string) (map[string]time.Time, error) {
	out := map[string]time.Time{}
	maps.Copy(out, m.rows[user])
	return out, nil
}

func (m *memSilences) Set(_ context.Context, user, id string, until, _ time.Time) error {
	if m.rows[user] == nil {
		m.rows[user] = map[string]time.Time{}
	}
	m.rows[user][id] = until
	return nil
}

func (m *memSilences) Delete(_ context.Context, user, id string) (bool, error) {
	_, had := m.rows[user][id]
	delete(m.rows[user], id)
	return had, nil
}

func (m *memSilences) DeleteExpired(_ context.Context, now time.Time) error {
	for _, ids := range m.rows {
		for id, until := range ids {
			if !until.After(now) {
				delete(ids, id)
			}
		}
	}
	return nil
}

func (m *memSilences) DeleteOtherThan(_ context.Context, user string, active []string) error {
	keep := map[string]bool{}
	for _, id := range active {
		keep[id] = true
	}
	for id := range m.rows[user] {
		if !keep[id] {
			delete(m.rows[user], id)
		}
	}
	return nil
}

var t0 = time.Date(2026, 9, 28, 12, 0, 0, 0, time.UTC)

// advanceToT0 moves the synctest clock, which starts in 2000, to the
// pinned instant the incident timestamps below are relative to. It must
// be called inside a synctest bubble.
func advanceToT0() { time.Sleep(time.Until(t0)) }

func TestActiveAggregatesAllThreeSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		advanceToT0()
		h := hub.NewHub("c1")
		a := New(
			fakeHealth{[]health.Component{
				{Name: "mqtt", Status: health.StatusUnhealthy},
				{Name: "rest", Status: health.StatusHealthy},
				{Name: "ccu", Status: health.StatusDegraded},
			}},
			fakeDiagnoses{
				{
					Key: "c1/ccu-reachability/c1-HmIP-RF", Code: "ccu-unreachable", Severity: "error",
					Scope: hmevent.DiagnosisScope{CentralName: "c1", InterfaceID: "c1-HmIP-RF"}, ReportID: "r1",
				},
				{
					Key: "c1/ccu-reachability/c1-BidCos-RF", Code: "circuit-open", Severity: "warning",
					Scope: hmevent.DiagnosisScope{CentralName: "c1", InterfaceID: "c1-BidCos-RF"},
				},
			},
			fakeHubs{[]restapi.NamedHub{{Central: "c1", Hub: h}}},
			nil,
		)
		got := a.Active(context.Background())

		byID := map[string]Warning{}
		for _, w := range got {
			byID[w.ID] = w
		}
		if w := byID["health:mqtt"]; w.Severity != SeverityError {
			t.Errorf("health:mqtt = %+v", w)
		}
		if w := byID["health:ccu"]; w.Severity != SeverityWarning {
			t.Errorf("health:ccu = %+v", w)
		}
		if _, ok := byID["health:rest"]; ok {
			t.Error("healthy component produced a warning")
		}
		if w := byID["diagnosis:c1/ccu-reachability/c1-HmIP-RF"]; w.Severity != SeverityError ||
			w.MessageKey != "warnings.diagnosis" || w.Central != "c1" ||
			w.Args["code"] != "ccu-unreachable" || w.Args["central"] != "c1" || w.Args["report_id"] != "r1" {
			t.Errorf("error-grade diagnosis = %+v", w)
		}
		if w := byID["diagnosis:c1/ccu-reachability/c1-BidCos-RF"]; w.Severity != SeverityWarning ||
			w.Args["code"] != "circuit-open" {
			t.Errorf("warning-grade diagnosis = %+v", w)
		} else if _, ok := w.Args["report_id"]; ok {
			t.Errorf("a diagnosis without a report carries report_id: %+v", w)
		}
		// A fresh hub has no service messages, so no servicemsg warning.
		if _, ok := byID["servicemsg:c1"]; ok {
			t.Error("empty service-message list produced a warning")
		}
		// Errors sort before warnings.
		if len(got) > 0 && got[0].Severity != SeverityError {
			t.Errorf("order: first = %+v", got[0])
		}
	})
}

func TestForUserAnnotatesAndPrunesSilences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		advanceToT0()
		silences := newMemSilences()
		active := fakeHealth{[]health.Component{{Name: "mqtt", Status: health.StatusUnhealthy}}}
		a := New(active, nil, nil, silences)

		if err := a.SilenceWarning(context.Background(), "markus", "health:mqtt", 7); err != nil {
			t.Fatal(err)
		}
		// A silence for a warning that is not active is refused.
		if err := a.SilenceWarning(context.Background(), "markus", "health:gone", 7); !errors.Is(err, ErrUnknownWarning) {
			t.Fatalf("silencing an inactive warning: %v", err)
		}
		if err := a.SilenceWarning(context.Background(), "markus", "health:mqtt", 3); !errors.Is(err, ErrBadPeriod) {
			t.Fatalf("bad period: %v", err)
		}

		got, err := a.ForUser(context.Background(), "markus")
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || !got[0].Silenced || got[0].SilencedUntil == nil {
			t.Fatalf("got %+v", got)
		}
		// Another user sees the warning unsilenced.
		other, err := a.ForUser(context.Background(), "gast")
		if err != nil {
			t.Fatal(err)
		}
		if other[0].Silenced {
			t.Error("silence leaked across users")
		}

		// The condition clears → the silence is pruned, so a re-occurrence
		// alerts again.
		a.health = fakeHealth{}
		if _, err := a.ForUser(context.Background(), "markus"); err != nil {
			t.Fatal(err)
		}
		a.health = active
		back, err := a.ForUser(context.Background(), "markus")
		if err != nil {
			t.Fatal(err)
		}
		if back[0].Silenced {
			t.Error("silence survived its condition clearing")
		}
	})
}

func TestForUserPrunesExpiredSilences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		advanceToT0()
		silences := newMemSilences()
		a := New(fakeHealth{[]health.Component{{Name: "mqtt", Status: health.StatusUnhealthy}}}, nil, nil, silences)
		if err := a.SilenceWarning(context.Background(), "markus", "health:mqtt", 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Hour)
		got, err := a.ForUser(context.Background(), "markus")
		if err != nil {
			t.Fatal(err)
		}
		if got[0].Silenced {
			t.Error("expired silence still annotates")
		}
	})
}

type fakePairing struct{ n int }

func (f fakePairing) PendingCount() int { return f.n }

func TestPairingSourceFeedsAWarning(t *testing.T) {
	a := New(nil, nil, nil, nil).WithPairing(fakePairing{n: 2})
	got := a.Active(context.Background())
	if len(got) != 1 || got[0].ID != "pairing:pending" || got[0].Args["count"] != "2" || got[0].Severity != SeverityWarning {
		t.Fatalf("got %+v", got)
	}
	if got := New(nil, nil, nil, nil).WithPairing(fakePairing{n: 0}).Active(context.Background()); len(got) != 0 {
		t.Fatalf("zero pending produced %+v", got)
	}
}

type fakeLiteMoves []LiteMove

func (f fakeLiteMoves) PendingLiteMoves() []LiteMove { return f }

func TestLiteMoveSourceFeedsOneWarningPerCentral(t *testing.T) {
	a := New(nil, nil, nil, nil).WithLiteMoves(fakeLiteMoves{
		{Central: "kearney", Reason: LiteMoveNoToken},
		{Central: "attic", Reason: LiteMoveAmbiguous},
	})
	got := a.Active(context.Background())
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	// Stable order is by ID: attic before kearney.
	want := []Warning{
		{ID: "lite-move:attic", Central: "attic", MessageKey: "warnings.lite_move_pending.ambiguous"},
		{ID: "lite-move:kearney", Central: "kearney", MessageKey: "warnings.lite_move_pending.no_token"},
	}
	for i, w := range want {
		g := got[i]
		if g.ID != w.ID || g.Central != w.Central || g.MessageKey != w.MessageKey ||
			g.Severity != SeverityWarning || g.Args["central"] != w.Central {
			t.Errorf("warning %d = %+v, want %+v", i, g, w)
		}
	}
	if got := New(nil, nil, nil, nil).WithLiteMoves(fakeLiteMoves{}).Active(context.Background()); len(got) != 0 {
		t.Fatalf("no pending move produced %+v", got)
	}
}

func TestNilSourcesContributeNothing(t *testing.T) {
	a := New(nil, nil, nil, nil)
	if got := a.Active(context.Background()); len(got) != 0 {
		t.Errorf("nil sources produced %+v", got)
	}
	got, err := a.ForUser(context.Background(), "markus")
	if err != nil || len(got) != 0 {
		t.Errorf("ForUser on nil sources: %v %+v", err, got)
	}
}

type fakeFirmware []NewFirmware

func (f fakeFirmware) NewDeviceFirmware(context.Context) []NewFirmware { return f }

func TestFirmwareSourceFeedsOneWarningPerCentral(t *testing.T) {
	got := New(nil, nil, nil, nil).WithFirmware(fakeFirmware{
		{Central: "attic", Firmware: []string{"HmIP-FSM 1.22.8", "HmIP-SAM 1.4.6"}},
	}).Active(context.Background())
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	g := got[0]
	if g.ID != "device-firmware:attic" || g.Central != "attic" || g.MessageKey != "warnings.device_firmware" ||
		g.Severity != SeverityWarning || g.Args["central"] != "attic" || g.Args["count"] != "2" ||
		g.Args["firmware"] != "HmIP-FSM 1.22.8, HmIP-SAM 1.4.6" {
		t.Errorf("warning = %+v", g)
	}
}
