// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"strings"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// logicImport is a Logic add-on that imported a CCU: objects from the
// central's own CCU (the box's serial is the anchor of a fresh central),
// one without a source serial, one from another CCU, objects made in
// Logic, a system value and the counters Loom does not repeat.
var logicImport = litefake.LogicOptions{
	Variables: []litefake.LogicVariable{
		{
			Key: "anwesenheit", Name: "Anwesenheit", Type: litefake.LogicBool, Visible: true,
			Origin: &litefake.LogicOrigin{RegaID: 1234, Serial: strings.ToLower(litefake.DefaultSerial)},
		},
		{
			Key: "temperatur", Name: "Temperatur", Type: litefake.LogicNumber, Unit: "°C", Visible: true,
			Origin: &litefake.LogicOrigin{RegaID: 1235},
		},
		{
			Key: "fremd", Name: "Fremd", Type: litefake.LogicBool, Visible: true,
			Origin: &litefake.LogicOrigin{RegaID: 1234, Serial: "OTHERCCU000099"},
		},
		{Key: logicFlagKey, Name: "Flag", Type: litefake.LogicBool, Visible: true},
		{Key: "einbruch", Name: "Einbruch", Type: litefake.LogicAlarm, Visible: true},
		{Key: "sun-azimuth", Name: "Sonnenazimut", Type: litefake.LogicNumber, Unit: "°", ReadOnly: true, Visible: true},
		{Key: "alarm-messages", Name: "Alarmmeldungen", Type: litefake.LogicNumber, ReadOnly: true, Visible: true},
		{Key: "service-messages", Name: "Servicemeldungen", Type: litefake.LogicNumber, ReadOnly: true, Visible: true},
		{Key: "duty-cycle", Name: "Duty Cycle", Type: litefake.LogicNumber, ReadOnly: true, Visible: true},
	},
	Programs: []litefake.LogicProgram{
		{
			Key: "rollo", Name: "Rollo", Active: true, Operable: true, Visible: true,
			Origin: &litefake.LogicOrigin{RegaID: 1500, Serial: litefake.DefaultSerial},
		},
		{Key: "licht", Name: "Licht", Active: true, Operable: true, Visible: true},
	},
}

// hubSysvar returns the central's system variable of that name.
func hubSysvar(unit *central.Unit, name string) *hub.Sysvar {
	sv, _ := unit.HubModel.Sysvar(name)
	return sv
}

// hubProgramNamed returns the central's program of that name.
func hubProgramNamed(unit *central.Unit, name string) *hub.Program {
	for _, p := range unit.HubModel.Programs() {
		if p.LegacyName() == name {
			return p
		}
	}
	return nil
}

// waitLogicHub waits until the central carries the named system variable.
func waitLogicHub(t *testing.T, unit *central.Unit, name string) *hub.Sysvar {
	t.Helper()
	waitFor(t, 20*time.Second, "the Logic variable "+name+" on the hub", func() bool {
		return hubSysvar(unit, name) != nil
	})
	return hubSysvar(unit, name)
}

// TestLiteLogicObjectsBecomeHubEntitiesKeyedOnTheAnchor pins ADR 0097,
// points 3 to 7, through WireCentrals: the Logic add-on's objects become
// the hub's system variables and programs, keyed on the ReGa id where the
// source serial is absent or is the central's anchor and on the Logic key
// otherwise; the counters are not repeated; the raw devices never reach
// the device model; the hub features follow the running interface.
func TestLiteLogicObjectsBecomeHubEntitiesKeyedOnTheAnchor(t *testing.T) {
	fake := startFake(t, litefake.Options{Logic: &logicImport})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	waitLogicHub(t, unit, "Anwesenheit")
	suffix := routingkey.SerialSuffix(unit.SystemInformation().KeySerial)

	sysvarKeys := map[string]string{
		"Anwesenheit":  "loom_" + suffix + "_sysvar_1234",
		"Temperatur":   "loom_" + suffix + "_sysvar_1235",
		"Fremd":        "loom_" + suffix + "_sysvar_logic_fremd",
		"Flag":         "loom_" + suffix + "_sysvar_logic_flag",
		"Einbruch":     "loom_" + suffix + "_sysvar_logic_einbruch",
		"Sonnenazimut": "loom_" + suffix + "_sysvar_logic_sun-azimuth",
	}
	for name, want := range sysvarKeys {
		sv := waitLogicHub(t, unit, name)
		if got := sv.CanonicalUniqueID(suffix); got != want {
			t.Errorf("sysvar %s keys as %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"Alarmmeldungen", "Servicemeldungen", "Duty Cycle"} {
		if hubSysvar(unit, name) != nil {
			t.Errorf("the counter %s became a system variable; Loom carries it already", name)
		}
	}
	if sv := hubSysvar(unit, "Sonnenazimut"); sv.Writable() {
		t.Error("the system value sun-azimuth is writable")
	}
	if sv := hubSysvar(unit, "Einbruch"); sv.Meta().ValueType != hmenum.HubValueTypeAlarm {
		t.Errorf("Einbruch has type %s, want ALARM", sv.Meta().ValueType)
	}
	if sv := hubSysvar(unit, "Temperatur"); sv.Meta().Unit != "°C" {
		t.Errorf("Temperatur has unit %q, want °C", sv.Meta().Unit)
	}

	programKeys := map[string]string{
		"Rollo": "loom_" + suffix + "_program_1500",
		"Licht": "loom_" + suffix + "_program_logic_licht",
	}
	for name, want := range programKeys {
		var p *hub.Program
		waitFor(t, 10*time.Second, "the Logic program "+name, func() bool {
			p = hubProgramNamed(unit, name)
			return p != nil
		})
		if got := p.CanonicalUniqueID(suffix); got != want {
			t.Errorf("program %s keys as %q, want %q", name, got, want)
		}
	}

	for _, d := range unit.ModelRegistry.List() {
		if strings.HasPrefix(d.Address, "var-") || strings.HasPrefix(d.Address, "prg-") {
			t.Errorf("the Logic device %s reached the device model", d.Address)
		}
	}
	for _, k := range []hmenum.Feature{hmenum.FeatureHubSysvars, hmenum.FeatureHubPrograms} {
		if !unit.Features().Available(k) {
			t.Errorf("%s not available with the Logic add-on running", k)
		}
	}
}

// TestLiteLogicHubReadsAndWritesThroughTheAddon pins ADR 0097, point 8,
// through WireCentrals: values the add-on pushes reach the hub, the hub's
// writes reach the add-on (VALUE, ACKNOWLEDGE for an alarm written false,
// RUN_THEN for a program start, RUN for a start with conditions, ACTIVE),
// names follow the box's metadata, a deleted object leaves the hub, and
// the hub features go with the interface while its objects stay.
func TestLiteLogicHubReadsAndWritesThroughTheAddon(t *testing.T) {
	fake := startFake(t, litefake.Options{Logic: &logicImport})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	flag := waitLogicHub(t, unit, "Flag")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := fake.SetLogicValue(logicFlagKey, true); err != nil {
		t.Fatalf("SetLogicValue: %v", err)
	}
	waitFor(t, 10*time.Second, "the pushed value on the hub", func() bool {
		v, ok := flag.Value()
		return ok && v.Kind == hmtypes.ValueKindBool && v.Bool
	})

	if err := flag.Set(ctx, hmtypes.BoolValue(false)); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if v, err := fake.LogicValue(logicFlagKey); err != nil || v != false {
		t.Errorf("the add-on holds %v (%v) after the hub wrote false", v, err)
	}

	if err := fake.SetLogicValue("einbruch", true); err != nil {
		t.Fatalf("SetLogicValue einbruch: %v", err)
	}
	if err := unit.Hub.SetSystemVariable(ctx, "Einbruch", false); err != nil {
		t.Fatalf("acknowledge Einbruch: %v", err)
	}
	if v, err := fake.LogicValue("einbruch"); err != nil || v != false {
		t.Errorf("the alarm holds %v (%v) after the hub acknowledged it", v, err)
	}

	rollo := hubProgramNamed(unit, "Rollo")
	if rollo == nil {
		t.Fatal("no program Rollo")
	}
	if err := unit.Hub.ExecuteProgram(ctx, rollo.ID); err != nil {
		t.Fatalf("ExecuteProgram: %v", err)
	}
	if _, err := rollo.ExecuteWithConditionCheck(ctx); err != nil {
		t.Fatalf("ExecuteWithConditionCheck: %v", err)
	}
	runs := fake.LogicRuns()
	if len(runs) != 2 || runs[0] != (litefake.LogicRun{Key: "rollo", Then: true}) || runs[1] != (litefake.LogicRun{Key: "rollo"}) {
		t.Errorf("runs = %+v, want RUN_THEN then RUN of rollo", runs)
	}
	if err := rollo.SetEnabled(ctx, false); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if active, err := fake.LogicActive("rollo"); err != nil || active {
		t.Errorf("rollo is active=%v (%v) after the hub disabled it", active, err)
	}
	if err := fake.SetLogicActive("rollo", true); err != nil {
		t.Fatalf("SetLogicActive: %v", err)
	}
	waitFor(t, 10*time.Second, "the pushed active flag on the hub", func() bool {
		active, observed := rollo.Active()
		return observed && active
	})

	if err := fake.Meta().Rename("Logic.var-"+logicFlagKey, "Fahne"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	waitFor(t, 10*time.Second, "the variable renamed from the box's metadata", func() bool {
		return hubSysvar(unit, "Fahne") == flag && hubSysvar(unit, "Flag") == nil
	})

	if err := fake.DeleteLogicObject("var-temperatur"); err != nil {
		t.Fatalf("DeleteLogicObject: %v", err)
	}
	// The add-on drops the object's name from the metadata store with it,
	// so the variable is looked for by its key, not by a name that
	// vanishes on its own.
	waitFor(t, 10*time.Second, "the deleted variable to leave the hub", func() bool {
		for _, sv := range unit.HubModel.Sysvars() {
			if sv.KeySegment() == "1235" {
				return false
			}
		}
		return true
	})

	if err := fake.DetachLogic(ctx); err != nil {
		t.Fatalf("DetachLogic: %v", err)
	}
	// The interface stays attached and goes down: the features say the
	// add-on does not run, rather than that the box has no such thing.
	waitFor(t, 20*time.Second, "the hub features to report the add-on not running", func() bool {
		for _, k := range []hmenum.Feature{hmenum.FeatureHubSysvars, hmenum.FeatureHubPrograms} {
			st := unit.Features().State(k)
			if st.Available || st.Reason != hmenum.FeatureReasonAddonNotRunning || st.Addon != "Logic" {
				return false
			}
		}
		return true
	})
	if hubSysvar(unit, "Anwesenheit") == nil {
		t.Error("the variables left the hub with the interface; their keys must survive an add-on update")
	}
}

// TestLiteLogicVariableLinksToADeviceAlreadyLoaded pins through
// WireCentrals that a Logic variable read after the radio interfaces loaded
// is linked to its channel: no device ingest follows that would link it.
// The fake box serves no LOGIC_CHANNEL, so the name carries the address.
func TestLiteLogicVariableLinksToADeviceAlreadyLoaded(t *testing.T) {
	fake := startFake(t, litefake.Options{Logic: &logicImport})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	waitLogicHub(t, unit, "Flag")

	channel := ""
	for _, d := range unit.ModelRegistry.List() {
		for _, ch := range d.Channels() {
			if ch.Address > channel {
				channel = ch.Address
			}
		}
	}
	if channel == "" {
		t.Fatal("the lite central loaded no channel")
	}
	name := "svEnergyCounter_102561_" + channel
	if err := fake.PutLogicVariable(litefake.LogicVariable{Key: "counter", Name: name, Type: litefake.LogicNumber, Visible: true, Internal: true}); err != nil {
		t.Fatalf("PutLogicVariable: %v", err)
	}
	waitFor(t, 10*time.Second, "the variable linked to "+channel, func() bool {
		sv := hubSysvar(unit, name)
		return sv != nil && sv.Channel() == channel
	})
}
