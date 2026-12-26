// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

func TestCCUValueSeederDecodesKeysAndISOStrings(t *testing.T) {
	t.Parallel()
	raw := map[string]json.RawMessage{
		"HmIP-RF.VCU1%3A1.STATE":        json.RawMessage(`true`),
		"HmIP-RF.VCU1%3A1.LEVEL":        json.RawMessage(`0.5`),
		"HmIP-RF.VCU1%3A0.IP_ADDRESS":   json.RawMessage(`"192%2E0%2E2%2E40"`),
		"HmIP-RF.VCU1%3A0.LABEL":        json.RawMessage(`"Sp%FCle"`),
		"HmIP-RF.VCU1%3A1":              json.RawMessage(`1`),       // two parts: dropped
		"HmIP-RF.VCU1%ZZ1.STATE":        json.RawMessage(`1`),       // bad escape: dropped
		"HmIP-RF.VCU1%3A1.NOT_JSON_VAL": json.RawMessage(`{broken`), // not JSON: dropped
		"HmIP-RF.VCU2%3A1.PRESS_SHORT":  json.RawMessage(`true`),    // kept; the pipeline filters edge triggers
		"HmIP-RF.VCU2%3A1.SUB.PARAM":    json.RawMessage(`"x%2Ey"`), // third part keeps its dots
	}
	got := decodeFetchAllDeviceData(raw)

	want := map[string]map[string]any{
		"VCU1:1": {"STATE": true, "LEVEL": 0.5},
		"VCU1:0": {"IP_ADDRESS": "192.0.2.40", "LABEL": "Spüle"},
		"VCU2:1": {"PRESS_SHORT": true, "SUB.PARAM": "x.y"},
	}
	if len(got) != len(want) {
		t.Fatalf("channels = %v, want %v", got, want)
	}
	for ch, params := range want {
		for k, v := range params {
			if got[ch][k] != v {
				t.Errorf("%s/%s = %#v, want %#v", ch, k, got[ch][k], v)
			}
		}
		if len(got[ch]) != len(params) {
			t.Errorf("%s carries %v, want exactly %v", ch, got[ch], params)
		}
	}
}

// fixedSeeder serves one interface's values from memory.
type fixedSeeder struct {
	values map[string]map[string]any
	depths []SeedDepth
}

func (s *fixedSeeder) SeedValues(_ context.Context, _ hmenum.Interface, depth SeedDepth) (map[string]map[string]any, error) {
	s.depths = append(s.depths, depth)
	return s.values, nil
}

func TestCCUHubSessionWithoutRunnerOffersNoSeederOrRestorer(t *testing.T) {
	t.Parallel()
	unit, err := central.New(central.Config{Name: "no-runner"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	cc := config.CentralConfig{Name: "no-runner", Host: "ccu.example"}
	s := newCCUHubSession(cc, unit, nil, HubData{}, nil, nil)
	if s.ValueSeeder() != nil {
		t.Error("ValueSeeder must be a nil interface without a runner, or the pipeline would call through it")
	}
	if s.Restorer() != nil {
		t.Error("Restorer must be nil without a JSON-RPC session")
	}
	if s.Transports().JSONCaller() != nil {
		t.Error("JSONCaller must be a nil interface without a runner")
	}
	if err := s.RefreshMetadata(context.Background()); err != nil {
		t.Errorf("RefreshMetadata without a runner = %v, want nil", err)
	}
}

// TestReseedAppliesAnySeederAndFiltersEdgeTriggers pins that the apply side
// belongs to the pipeline, not to the CCU seeder: a seeder that is not the
// ReGa script feeds the model the same way, edge-trigger values are dropped
// whoever delivers them, and the depth reaches the seeder.
func TestReseedAppliesAnySeederAndFiltersEdgeTriggers(t *testing.T) {
	t.Parallel()
	f := buildDeviceFixture(t)
	p := NewDevicePipeline(f.unit)
	ch := f.dev.Channel("DEV002:0")
	if ch == nil {
		t.Fatal("fixture channel DEV002:0 missing")
	}
	press := generic.NewDataPoint[bool](generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID: "HmIP-RF", ChannelAddress: "DEV002:0",
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "PRESS_SHORT",
		},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeAction, Operations: hmenum.OperationsWrite | hmenum.OperationsEvent},
	})
	ch.Put(press)
	state := generic.NewDataPoint[bool](generic.Spec{
		Key: hmtypes.DataPointKey{
			InterfaceID: "HmIP-RF", ChannelAddress: "DEV002:0",
			ParamsetKey: hmenum.ParamsetKeyValues, Parameter: "STATE",
		},
		Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeBool, Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
	})
	ch.Put(state)

	seeder := &fixedSeeder{values: map[string]map[string]any{
		"DEV002:0": {"PRESS_SHORT": true, "STATE": true},
		"GONE:1":   {"STATE": true}, // not in the model: ignored
	}}
	if err := p.Reseed(context.Background(), "HmIP-RF", seeder, SeedCheap, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("Reseed: %v", err)
	}
	if _, observed := press.Value(); observed {
		t.Error("PRESS_SHORT was seeded — edge triggers must be dropped by the pipeline for every seeder")
	}
	if v, observed := state.Value(); !observed || !v {
		t.Errorf("STATE = %v (observed %v), want true from the seeder", v, observed)
	}
	if len(seeder.depths) != 1 || seeder.depths[0] != SeedCheap {
		t.Errorf("seeder saw depths %v, want [SeedCheap]", seeder.depths)
	}
}

// TestReseedDoesNotMoveTheRefreshedTimestamp pins that a reseed — the boot
// seed and the periodic reconciliation sweep alike — is not an observation of
// the device: it reads the CCU's value store, so a data point that already
// has a RefreshedAt keeps it (and with it the device's "last refreshed"
// time), while the value and ModifiedAt still follow the seed. A data point
// the seed is the first to fill does get a RefreshedAt, or it would never
// count as valid.
func TestReseedDoesNotMoveTheRefreshedTimestamp(t *testing.T) {
	t.Parallel()
	f := buildDeviceFixture(t)
	p := NewDevicePipeline(f.unit)
	ch := f.dev.Channel("DEV002:0")
	if ch == nil {
		t.Fatal("fixture channel DEV002:0 missing")
	}
	newBool := func(param string) *generic.DataPoint[bool] {
		dp := generic.NewDataPoint[bool](generic.Spec{
			Key: hmtypes.DataPointKey{
				InterfaceID: "HmIP-RF", ChannelAddress: "DEV002:0",
				ParamsetKey: hmenum.ParamsetKeyValues, Parameter: param,
			},
			Descriptor: hmproto.ParameterData{Type: hmenum.ParameterTypeBool, Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
		})
		ch.Put(dp)
		return dp
	}
	pushed := newBool("STATE")
	unseen := newBool("WORKING")

	pushedAt := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	pushed.OnEventAt(false, pushedAt)

	reseed := func(values map[string]any) {
		t.Helper()
		seeder := &fixedSeeder{values: map[string]map[string]any{"DEV002:0": values}}
		if err := p.Reseed(context.Background(), "HmIP-RF", seeder, SeedCheap, slog.New(slog.DiscardHandler)); err != nil {
			t.Fatalf("Reseed: %v", err)
		}
	}
	reseed(map[string]any{"STATE": true})

	if got := pushed.RefreshedAt(); !got.Equal(pushedAt) {
		t.Errorf("STATE RefreshedAt = %v after the reseed, want the push time %v — a reseed is not a device observation", got, pushedAt)
	}
	if got := f.dev.LastRefreshed(); !got.Equal(pushedAt) {
		t.Errorf("device LastRefreshed = %v, want the push time %v", got, pushedAt)
	}
	if v, _ := pushed.Value(); !v {
		t.Error("STATE = false, want the seeded true — the reseed must still reconcile the value")
	}
	if !pushed.ModifiedAt().After(pushedAt) {
		t.Errorf("STATE ModifiedAt = %v, want it moved by the seeded value change", pushed.ModifiedAt())
	}
	reseed(map[string]any{"WORKING": true})
	if unseen.RefreshedAt().IsZero() || !unseen.IsValid() {
		t.Errorf("WORKING RefreshedAt = %v valid=%v, want a first-observation stamp so the data point counts as valid", unseen.RefreshedAt(), unseen.IsValid())
	}
}

func TestFeatureTablesCoverEveryKey(t *testing.T) {
	t.Parallel()
	for _, model := range []string{"", "CCU", "OpenCCU"} {
		for _, in := range []ccuFeatureInput{{Model: model}, {Model: model, IsHaApp: true, SysvarPush: true, SysvarHistory: true}} {
			f := ccuFeatures(in)
			for _, k := range hmenum.AllFeatures() {
				s := f.State(k)
				if !s.Available && s.Reason == "" {
					t.Errorf("CCU(%+v) table: %s unavailable without a reason", in, k)
				}
			}
		}
	}
}

func TestCCUFeatureSetIsAllAvailableExceptTaxonomyTree(t *testing.T) {
	t.Parallel()
	f := ccuFeatures(ccuFeatureInput{Model: "OpenCCU", SysvarHistory: true})
	if f.SystemType() != hmenum.SystemTypeCCU {
		t.Errorf("SystemType = %q, want ccu", f.SystemType())
	}
	if f.Variant() != hmenum.SystemVariantOpenCCU {
		t.Errorf("Variant = %q, want openccu", f.Variant())
	}
	for _, k := range hmenum.AllFeatures() {
		// The push is opt-in; the input leaves it off.
		want := k != hmenum.FeatureTaxonomyTree && k != hmenum.FeatureHubSysvarsPush
		if got := f.Available(k); got != want {
			t.Errorf("%s available = %v, want %v", k, got, want)
		}
	}
	// Recovery mode keeps today's product rule.
	if ccuFeatures(ccuFeatureInput{Model: "CCU"}).Available(hmenum.FeatureSystemRecoveryMode) {
		t.Error("a stock CCU3 must not offer recovery mode")
	}
	if s := ccuFeatures(ccuFeatureInput{}).State(hmenum.FeatureSystemRecoveryMode); s.Available || s.Reason != hmenum.FeatureReasonNotReady {
		t.Errorf("unknown product: recovery = %+v, want not offered (not_ready)", s)
	}
}

// The update check and install run checkFirmwareUpdate.sh, which only
// OpenCCU ships; on the Home Assistant app the Supervisor installs updates.
func TestOnlyOpenCCUOffersTheSystemUpdate(t *testing.T) {
	t.Parallel()
	for _, k := range []hmenum.Feature{hmenum.FeatureHubSystemUpdate, hmenum.FeatureHubSystemUpdateInstall} {
		if !ccuFeatures(ccuFeatureInput{Model: "OpenCCU"}).Available(k) {
			t.Errorf("OpenCCU: %s must be offered", k)
		}
		if s := ccuFeatures(ccuFeatureInput{Model: "CCU"}).State(k); s.Available || s.Reason != hmenum.FeatureReasonNotSupported {
			t.Errorf("stock CCU: %s = %+v, want not_supported_by_system", k, s)
		}
		if s := ccuFeatures(ccuFeatureInput{}).State(k); s.Available || s.Reason != hmenum.FeatureReasonNotReady {
			t.Errorf("unknown product: %s = %+v, want not_ready", k, s)
		}
	}
	app := ccuFeatures(ccuFeatureInput{Model: "OpenCCU", IsHaApp: true})
	if app.Variant() != hmenum.SystemVariantOpenCCUHaApp {
		t.Errorf("HA app variant = %q, want openccu_ha_app", app.Variant())
	}
	if !app.Available(hmenum.FeatureHubSystemUpdate) {
		t.Error("HA app: the update check must be offered")
	}
	if s := app.State(hmenum.FeatureHubSystemUpdateInstall); s.Available || s.Reason != hmenum.FeatureReasonNotSupported {
		t.Errorf("HA app: install = %+v, want not_supported_by_system", s)
	}
}

// The push is decided by the listener's probe: the table leaves it open
// where the listener runs, and closed where it does not.
func TestCCUSysvarPushFollowsTheConfigurationAndTheProduct(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   ccuFeatureInput
		want hmenum.FeatureReason
	}{
		{ccuFeatureInput{Model: "OpenCCU", SysvarPush: true}, hmenum.FeatureReasonNotReady},
		{ccuFeatureInput{Model: "OpenCCU"}, hmenum.FeatureReasonNotConfigured},
		{ccuFeatureInput{Model: "CCU", SysvarPush: true}, hmenum.FeatureReasonNotSupported},
		{ccuFeatureInput{SysvarPush: true}, hmenum.FeatureReasonNotReady},
	}
	for _, c := range cases {
		if s := ccuFeatures(c.in).State(hmenum.FeatureHubSysvarsPush); s.Available || s.Reason != c.want {
			t.Errorf("%+v: push = %+v, want %s", c.in, s, c.want)
		}
	}
	if s := ccuFeatures(ccuFeatureInput{Model: "CCU"}).State(hmenum.FeatureHubSysvarsChangeTime); s.Available || s.Reason != hmenum.FeatureReasonNotConfigured {
		t.Errorf("without the history: change_time = %+v, want not_configured", s)
	}
	if !ccuFeatures(ccuFeatureInput{Model: "CCU", SysvarHistory: true}).Available(hmenum.FeatureHubSysvarsChangeTime) {
		t.Error("with the history: change_time must be offered")
	}
}

func TestOnlyOpenCCUOffersSystemBackup(t *testing.T) {
	t.Parallel()
	backup := []hmenum.Feature{hmenum.FeatureSystemBackupCreate, hmenum.FeatureSystemBackupRestore}
	for _, k := range backup {
		if !ccuFeatures(ccuFeatureInput{Model: "OpenCCU"}).Available(k) {
			t.Errorf("OpenCCU: %s must be offered", k)
		}
		if s := ccuFeatures(ccuFeatureInput{Model: "CCU"}).State(k); s.Available || s.Reason != hmenum.FeatureReasonNotSupported {
			t.Errorf("stock CCU: %s = %+v, want not offered (not_supported_by_system)", k, s)
		}
		if s := ccuFeatures(ccuFeatureInput{}).State(k); s.Available || s.Reason != hmenum.FeatureReasonNotReady {
			t.Errorf("unknown product: %s = %+v, want not offered (not_ready)", k, s)
		}
	}
}
