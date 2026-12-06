// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package wiring_pins

import (
	"context"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// logicFlag is the Logic variable the add-on pins work with; the add-on
// serves it as the device var-<key>, which the central carries as the
// hub's system variable of its name, never as a device.
const (
	logicFlagKey     = "flag"
	logicFlagAddress = "var-" + logicFlagKey
	logicFlagName    = "Flag"
)

var logicWithFlag = litefake.LogicOptions{Variables: []litefake.LogicVariable{{
	Key: logicFlagKey, Name: logicFlagName, Type: litefake.LogicBool, Visible: true,
}}}

// logicClient returns the central's Logic interface client, nil while it
// has none.
func logicClient(unit *central.Unit) *client.InterfaceClient {
	entry, ok := unit.Clients.Get(adapter.WireInterfaceID("box", hmenum.Interface(litefake.LogicInterface)))
	if !ok {
		return nil
	}
	return entry.Client
}

// TestLiteAddonInstalledAtRuntimeIsAttached pins ADR 0097 point 1 at
// runtime through WireCentrals: an add-on installed on a running box is
// attached by the running generation, without a restart. Its interface
// gets a client, joins the readiness tally, and its objects are loaded —
// as hub entities, the Logic add-on's devices never reach the device model.
// A removed add-on stays attached: its interface goes down and its objects
// stay. Installed again, it comes back on the same interface.
func TestLiteAddonInstalledAtRuntimeIsAttached(t *testing.T) {
	fake := startFake(t, litefake.Options{})
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	if logicClient(unit) != nil {
		t.Fatal("a Logic client exists before the add-on was installed")
	}
	totalBefore := unit.Readiness().InterfacesTotal

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := fake.AttachLogic(ctx, logicWithFlag); err != nil {
		t.Fatalf("AttachLogic: %v", err)
	}
	waitFor(t, 20*time.Second, "the Logic interface to connect", func() bool {
		ic := logicClient(unit)
		return ic != nil && ic.ClientState() == hmenum.ClientStateConnected
	})
	waitFor(t, 20*time.Second, "the Logic variable to be loaded", func() bool {
		return hubSysvar(unit, logicFlagName) != nil
	})
	if _, ok := unit.ModelRegistry.Get(logicFlagAddress); ok {
		t.Error("the Logic device reached the device model")
	}
	if !unit.IsAddonInterface(hmenum.Interface(litefake.LogicInterface)) {
		t.Error("the unit does not mark Logic as an add-on interface")
	}
	waitFor(t, 10*time.Second, "the readiness tally to count the add-on", func() bool {
		r := unit.Readiness()
		return r.InterfacesTotal == totalBefore+1 && r.InterfacesLoaded == totalBefore+1
	})

	if err := fake.DetachLogic(ctx); err != nil {
		t.Fatalf("DetachLogic: %v", err)
	}
	waitFor(t, 20*time.Second, "the Logic interface to go down", func() bool {
		ic := logicClient(unit)
		return ic != nil && ic.ClientState() != hmenum.ClientStateConnected
	})
	if hubSysvar(unit, logicFlagName) == nil {
		t.Error("the removed add-on's variable was dropped; its keys must survive an add-on update")
	}

	if err := fake.AttachLogic(ctx, logicWithFlag); err != nil {
		t.Fatalf("AttachLogic again: %v", err)
	}
	waitFor(t, 30*time.Second, "the Logic interface to connect again", func() bool {
		ic := logicClient(unit)
		return ic != nil && ic.ClientState() == hmenum.ClientStateConnected
	})
}

// TestLiteAddonListedDownAtBootLetsTheCentralSettle pins that an add-on
// the box lists but does not run when the central comes up does not hold
// the central's readiness: the central reports ready with the add-on not
// loaded, its features say it does not run, and the add-on loads once the
// box reports it up.
func TestLiteAddonListedDownAtBootLetsTheCentralSettle(t *testing.T) {
	fake := startFake(t, litefake.Options{Logic: &logicWithFlag})
	if err := fake.SetInterfaceDown(litefake.LogicInterface, true); err != nil {
		t.Fatalf("SetInterfaceDown: %v", err)
	}
	unit := startLiteCentral(t, fake, litefake.DefaultToken)
	waitLiteReady(t, unit)
	if logicClient(unit) == nil {
		t.Fatal("the add-on the box lists down was not attached")
	}
	if hubSysvar(unit, logicFlagName) != nil {
		t.Fatal("the Logic variable was loaded while its interface was down")
	}
	waitFor(t, 20*time.Second, "the sysvar feature to report the add-on not running", func() bool {
		st := unit.Features().State(hmenum.FeatureHubSysvars)
		return st.Reason == hmenum.FeatureReasonAddonNotRunning && st.Addon == litefake.LogicInterface
	})
	if err := fake.SetInterfaceDown(litefake.LogicInterface, false); err != nil {
		t.Fatalf("SetInterfaceDown: %v", err)
	}
	waitFor(t, 30*time.Second, "the Logic variable to be loaded", func() bool {
		return hubSysvar(unit, logicFlagName) != nil
	})
}
