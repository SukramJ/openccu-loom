// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package measurements

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"

	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

func newOverlay(t *testing.T, include, exclude []string) (*RecordingOverrides, *sqlite.RecordingOverrideStore) {
	t.Helper()
	db := openMainDB(t)
	os := sqlite.NewRecordingOverrideStore(db)
	return NewRecordingOverrides(os, include, exclude), os
}

// decide returns the recording verdict for one data point: its override when
// one exists, the given policy verdict otherwise.
func decide(o *RecordingOverrides, central, iface, channel, parameter string, policyAllow bool) bool {
	if record, ok := o.lookup(central, iface, channel, parameter); ok {
		return record
	}
	return policyAllow
}

func TestOverrides_LookupNilSafe(t *testing.T) {
	t.Parallel()
	var o *RecordingOverrides
	if _, ok := o.lookup("c", "i", "ch", "p"); ok {
		t.Error("a nil overlay must hold no override")
	}
}

func TestOverrides_EffectiveAndPrecedence(t *testing.T) {
	t.Parallel()
	o, _ := newOverlay(t, nil, nil)
	ctx := context.Background()

	// No override yet → policy decides.
	if rec, src := o.Effective("c", "i", "ch", "TEMPERATURE"); !rec || src != "policy" {
		t.Errorf("no override: got (%v,%q), want (true,policy)", rec, src)
	}
	// Force off.
	if err := o.Set(ctx, "c", "i", "ch", "TEMPERATURE", false, "u"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if rec, src := o.Effective("c", "i", "ch", "TEMPERATURE"); rec || src != "override" {
		t.Errorf("after force-off: got (%v,%q), want (false,override)", rec, src)
	}
	// The override wins over the policy.
	if decide(o, "c", "i", "ch", "TEMPERATURE", true) {
		t.Error("decide must return the override (false) over the policy (true)")
	}
	// Clear → back to policy.
	if err := o.Clear(ctx, "c", "i", "ch", "TEMPERATURE"); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if rec, src := o.Effective("c", "i", "ch", "TEMPERATURE"); !rec || src != "policy" {
		t.Errorf("after clear: got (%v,%q), want (true,policy)", rec, src)
	}
}

func TestOverrides_LoadPopulatesFromStore(t *testing.T) {
	t.Parallel()
	o, store := newOverlay(t, nil, nil)
	ctx := context.Background()
	if err := store.Set(ctx, "c", "i", "ch", "P", false, "u"); err != nil {
		t.Fatalf("store.Set: %v", err)
	}
	if err := o.Load(ctx); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if decide(o, "c", "i", "ch", "P", true) {
		t.Error("Load must surface the persisted force-off override")
	}
}

// TestOverrides_DeleteCentralNilSafe pins the nil-receiver contract every
// other mutator on RecordingOverrides shares.
func TestOverrides_DeleteCentralNilSafe(t *testing.T) {
	t.Parallel()
	var o *RecordingOverrides
	if n := o.DeleteCentral("c"); n != 0 {
		t.Errorf("nil overlay DeleteCentral = %d, want 0", n)
	}
}

// TestOverrides_DeleteCentralDropsOnlyThatCentralsOverrides pins the fix for
// a removed-and-re-adopted central serving stale overrides: DeleteCentral
// must clear every key for the given central from the in-memory overlay —
// which the forwarder and Effective consult on the hot path — while leaving every
// other central's overrides untouched.
func TestOverrides_DeleteCentralDropsOnlyThatCentralsOverrides(t *testing.T) {
	t.Parallel()
	o, _ := newOverlay(t, nil, nil)
	ctx := context.Background()

	if err := o.Set(ctx, "haus", "i", "ch", "TEMPERATURE", false, "u"); err != nil {
		t.Fatalf("Set(haus): %v", err)
	}
	if err := o.Set(ctx, "haus", "i", "ch2", "STATE", true, "u"); err != nil {
		t.Fatalf("Set(haus/ch2): %v", err)
	}
	if err := o.Set(ctx, "other", "i", "ch", "TEMPERATURE", false, "u"); err != nil {
		t.Fatalf("Set(other): %v", err)
	}

	if n := o.DeleteCentral("haus"); n != 2 {
		t.Errorf("DeleteCentral(haus) removed %d keys, want 2", n)
	}

	// The removed central's overrides are gone: the decision falls back to the
	// policy argument instead of returning the stale forced verdict.
	if !decide(o, "haus", "i", "ch", "TEMPERATURE", true) {
		t.Error("haus override survived DeleteCentral: the decision is still the forced false")
	}
	if decide(o, "haus", "i", "ch2", "STATE", false) {
		t.Error("haus override survived DeleteCentral: the decision is still the forced true")
	}

	// A different central's override must be untouched.
	if decide(o, "other", "i", "ch", "TEMPERATURE", true) {
		t.Error("DeleteCentral(haus) must not remove an unrelated central's override")
	}

	// Idempotent: a second call finds nothing left to remove.
	if n := o.DeleteCentral("haus"); n != 0 {
		t.Errorf("second DeleteCentral(haus) removed %d keys, want 0", n)
	}
}

// TestForwarder_OverrideForceOffDropsIncludedDP: a DP the glob policy would
// forward is dropped when an explicit force-off override is present.
func TestForwarder_OverrideForceOffDropsIncludedDP(t *testing.T) {
	t.Parallel()
	exp := &fakeExporter{}
	db := openMainDB(t)
	ctx := context.Background()
	reg, u, _, ch := centralWithDevice(t, "ccu-01", "DEV001", "DEV001:1")

	dp := floatDP("DEV001:1", "TEMPERATURE")
	ch.Put(dp)
	dp.OnEvent(21.5)

	overlay := NewRecordingOverrides(sqlite.NewRecordingOverrideStore(db), nil, nil)
	if err := overlay.Set(ctx, "ccu-01", "HmIP-RF", "DEV001:1", "TEMPERATURE", false, "u"); err != nil {
		t.Fatalf("Set override: %v", err)
	}
	r := New(exp, Options{Overrides: overlay})
	stop := r.Wire(reg)
	publishValueEvent(u, "DEV001:1", "TEMPERATURE", hmenum.ParamsetKeyValues, hmtypes.FloatValue(21.5))
	stop()

	if got := exp.got(); len(got) != 0 {
		t.Errorf("samples = %d, want 0 (force-off override must drop an otherwise-forwarded DP)", len(got))
	}
}

// TestForwarder_OverrideForceOnRecordsExcludedDP: a DP the glob policy would
// drop (matched by Exclude) is forwarded when force-on is set.
func TestForwarder_OverrideForceOnRecordsExcludedDP(t *testing.T) {
	t.Parallel()
	exp := &fakeExporter{}
	db := openMainDB(t)
	ctx := context.Background()
	reg, u, _, ch := centralWithDevice(t, "ccu-01", "DEV002", "DEV002:1")

	dp := floatDP("DEV002:1", "TEMPERATURE")
	ch.Put(dp)
	dp.OnEvent(21.5)

	// Exclude TEMPERATURE so the glob policy would deny it.
	overlay := NewRecordingOverrides(sqlite.NewRecordingOverrideStore(db), nil, []string{"TEMPERATURE"})
	if err := overlay.Set(ctx, "ccu-01", "HmIP-RF", "DEV002:1", "TEMPERATURE", true, "u"); err != nil {
		t.Fatalf("Set override: %v", err)
	}
	r := New(exp, Options{Overrides: overlay, Exclude: []string{"TEMPERATURE"}})
	stop := r.Wire(reg)
	publishValueEvent(u, "DEV002:1", "TEMPERATURE", hmenum.ParamsetKeyValues, hmtypes.FloatValue(21.5))
	stop()

	if got := exp.got(); len(got) != 1 {
		t.Errorf("samples = %d, want 1 (force-on override must forward an otherwise-excluded DP)", len(got))
	}
}

// TestForwarder_OverrideCannotBeatProvenanceGuard: a force-on override does
// NOT override the numeric / live-provenance vetoes — a bool value is still
// not a measurement.
func TestForwarder_OverrideCannotBeatProvenanceGuard(t *testing.T) {
	t.Parallel()
	exp := &fakeExporter{}
	db := openMainDB(t)
	ctx := context.Background()
	reg, u, _, ch := centralWithDevice(t, "ccu-01", "DEV003", "DEV003:1")

	dp := floatDP("DEV003:1", "STATE")
	ch.Put(dp)
	dp.OnEvent(1.0)

	overlay := NewRecordingOverrides(sqlite.NewRecordingOverrideStore(db), nil, nil)
	_ = overlay.Set(ctx, "ccu-01", "HmIP-RF", "DEV003:1", "STATE", true, "u")
	r := New(exp, Options{Overrides: overlay})
	stop := r.Wire(reg)
	// A boolean value is never a measurement, override notwithstanding.
	publishValueEvent(u, "DEV003:1", "STATE", hmenum.ParamsetKeyValues, hmtypes.BoolValue(true))
	stop()

	if got := exp.got(); len(got) != 0 {
		t.Errorf("samples = %d, want 0 (a force-on override must not defeat the numeric guard)", len(got))
	}
}

// TestOverrides_DeleteDeviceDropsStoreAndOverlay pins that a device removal
// reaches both halves: the overlay is loaded once, so a key left in the map
// would keep deciding for a device re-paired at the same address.
func TestOverrides_DeleteDeviceDropsStoreAndOverlay(t *testing.T) {
	t.Parallel()
	o, store := newOverlay(t, nil, nil)
	ctx := context.Background()

	type key struct{ iface, channel string }
	removed := []key{{"HmIP-RF", "DEV:1"}, {"HmIP-RF", "DEV:2"}}
	kept := []key{{"HmIP-RF", "DEV2:1"}, {"BidCos-RF", "DEV:1"}}
	for _, k := range append(append([]key(nil), removed...), kept...) {
		if err := o.Set(ctx, "ccu1", k.iface, k.channel, "POWER", false, "u"); err != nil {
			t.Fatalf("Set(%s %s): %v", k.iface, k.channel, err)
		}
	}

	if err := o.DeleteDevice(ctx, "ccu1", "HmIP-RF", "DEV"); err != nil {
		t.Fatalf("DeleteDevice: %v", err)
	}

	for _, k := range removed {
		if _, src := o.Effective("ccu1", k.iface, k.channel, "POWER"); src != "policy" {
			t.Errorf("overlay still holds an override for %s %s after DeleteDevice", k.iface, k.channel)
		}
	}
	for _, k := range kept {
		if rec, src := o.Effective("ccu1", k.iface, k.channel, "POWER"); src != "override" || rec {
			t.Errorf("overlay lost the override for %s %s: (%v,%q), want (false,override)", k.iface, k.channel, rec, src)
		}
	}

	rows, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	left := map[key]bool{}
	for _, r := range rows {
		left[key{r.InterfaceID, r.ChannelAddress}] = true
	}
	for _, k := range removed {
		if left[k] {
			t.Errorf("store still holds an override for %s %s after DeleteDevice", k.iface, k.channel)
		}
	}
	for _, k := range kept {
		if !left[k] {
			t.Errorf("store lost the override for %s %s", k.iface, k.channel)
		}
	}
}

// TestOverrides_DeleteDeviceAgreesWithTheStoreOnATrailingColon pins that the
// overlay and the store draw the same line for an address written with its
// channel separator. The store trims it; an overlay that did not would keep
// deciding from rows the store has already deleted.
func TestOverrides_DeleteDeviceAgreesWithTheStoreOnATrailingColon(t *testing.T) {
	t.Parallel()
	o, store := newOverlay(t, nil, nil)
	ctx := context.Background()

	if err := o.Set(ctx, "ccu1", "HmIP-RF", "DEV:1", "POWER", false, "u"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if err := o.DeleteDevice(ctx, "ccu1", "HmIP-RF", "DEV:"); err != nil {
		t.Fatalf("DeleteDevice: %v", err)
	}
	rows, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("store still holds %d row(s); the premise of this test is that the store deletes them", len(rows))
	}
	if _, src := o.Effective("ccu1", "HmIP-RF", "DEV:1", "POWER"); src != "policy" {
		t.Error("overlay still holds the override the store has deleted")
	}
}

// TestOverrides_DeleteDeviceNilSafe pins the nil-receiver contract.
func TestOverrides_DeleteDeviceNilSafe(t *testing.T) {
	t.Parallel()
	var o *RecordingOverrides
	if err := o.DeleteDevice(context.Background(), "c", "i", "DEV"); err != nil {
		t.Errorf("nil overlay DeleteDevice = %v, want nil", err)
	}
}
