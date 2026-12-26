// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestCommandCutNamesTheNewestFailingWrite cuts a command report over two
// writes to one device and checks its frame: the kind, the scope, the
// target, both writes, and the diagnosis of the newest write that raised a
// code, with its placeholders and evidence.
func TestCommandCutNamesTheNewestFailingWrite(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	h.flags[tBidCos+"/"+tDev] = DeviceFlags{Model: "HM-LC-Sw1-FM", RxMode: int(hmenum.RxModeAlways)}
	h.rec.ObserveTopology(Topology{Host: "ccu.example", Interfaces: []InterfaceTopology{{ID: tBidCos, ListenerBound: true}}})
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true)
	h.write(hmenum.InterfaceBidCosRF, "setValue", fault(-5, "Unknown Parameter value for value key: STATX"), tChannel, "STATX", true)

	c, ok := h.rec.CutCommand(tChannel, 0)
	if !ok {
		t.Fatal("no cut")
	}
	r := Assemble(&c, &Env{Phase: "ready"}, mustCatalog(t), []byte("0123456789abcdef"))
	if r.Kind != KindCommand || r.Scope.Device != tChannel || r.Outcome != hmapi.ReportOutcomeFailed {
		t.Fatalf("frame: kind %q device %q outcome %q", r.Kind, r.Scope.Device, r.Outcome)
	}
	if r.Target == nil || !r.Target.Known || r.Target.Model != "HM-LC-Sw1-FM" || r.Target.Phase != "ready" || r.Target.InterfaceID != tBidCos {
		t.Fatalf("target = %+v", r.Target)
	}
	if len(r.Commands) != 2 || r.Commands[0].Code != "" || r.Commands[1].Code != CodeCommandParameterUnknown ||
		r.Commands[1].Surface != "matter" || r.Commands[0].Confirmation != "pending" {
		t.Fatalf("commands = %+v", r.Commands)
	}
	d := r.Diagnosis
	if d == nil || d.Code != CodeCommandParameterUnknown || d.Placeholders["address"] != tChannel || d.Placeholders["parameter"] != "STATX" {
		t.Fatalf("diagnosis = %+v", d)
	}
	if !strings.Contains(strings.Join(d.Evidence, "\n"), "fault_code=-5") || d.Summary == "" {
		t.Fatalf("evidence %v summary %q", d.Evidence, d.Summary)
	}
	md := Markdown(&r)
	for _, want := range []string{"### Writes", CodeCommandParameterUnknown, "### Device"} {
		if !strings.Contains(md, want) {
			t.Errorf("Markdown lacks %q:\n%s", want, md)
		}
	}
}

// TestCommandCutWithoutAFailingWriteSucceeds pins that a window whose
// writes raised no code is a report without a diagnosis.
func TestCommandCutWithoutAFailingWriteSucceeds(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", true)
	c, _ := h.rec.CutCommand(tDev, time.Minute)
	r := Assemble(&c, &Env{}, mustCatalog(t), nil)
	if r.Diagnosis != nil || r.Outcome != hmapi.ReportOutcomeSucceeded || len(r.Commands) != 1 || r.Target.Known {
		t.Fatalf("report = outcome %q diagnosis %+v commands %d target %+v", r.Outcome, r.Diagnosis, len(r.Commands), r.Target)
	}
}

// TestCommandReportPublicVariantLeaksNoAddress pins the public variant of a
// command report: no device address, central or link partner survives,
// and the model and parameter names follow the shared rule list.
func TestCommandReportPublicVariantLeaksNoAddress(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	const peer = "KEQ0000099:3"
	h.flags[tBidCos+"/"+tDev] = DeviceFlags{Model: "HM-LC-Sw1-FM"}
	h.rec.ObserveTopology(Topology{Host: "ccu.example", Interfaces: []InterfaceTopology{{ID: tBidCos, ListenerBound: true}}})
	h.write(hmenum.InterfaceBidCosRF, "setValue", fault(-2, "Unknown instance "+tChannel), tChannel, "STATE", true)
	h.write(hmenum.InterfaceBidCosRF, "putParamset", nil, tChannel, peer, map[string]any{"SHORT_ON_TIME": 1.0})

	c, _ := h.rec.CutCommand(tChannel, 0)
	full := Assemble(&c, &Env{}, mustCatalog(t), mustRules(t).NewSalt())
	pub := Public(&full, mustRules(t))
	b, err := json.Marshal(pub)
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	// The central is checked as a value and as the prefix of an interface
	// id: a report id is "ccu-" and random hex, which may begin with it.
	for _, leak := range []string{tDev, "KEQ0000099", `"` + tCentral + `"`, tCentral + "-BidCos", "HM-LC-Sw1-FM"} {
		if strings.Contains(body, leak) {
			t.Errorf("public variant leaks %q:\n%s", leak, body)
		}
	}
	if pub.Commands[0].Code != CodeCommandTargetUnknown || pub.Commands[0].Outcome != "fault" || pub.Commands[1].Paramset != "link" {
		t.Errorf("public commands lost their verdicts: %+v", pub.Commands)
	}
	if !strings.Contains(pub.Commands[0].InterfaceID, "BidCos-RF") {
		t.Errorf("public interface id %q lost its interface name", pub.Commands[0].InterfaceID)
	}
}

// TestCommandCutSpanIsBoundedByTheSpanAndNow cuts a command report over
// an explicit span: a write before the span is left out, an end past now
// is cut at now, a start after the end collapses onto it, and the cut
// carries the trigger it was asked for.
func TestCommandCutSpanIsBoundedByTheSpanAndNow(t *testing.T) {
	t.Parallel()
	h := newCommandHarness(t)
	h.rec.ObserveWrite(Write{
		InterfaceID: tBidCos, Interface: hmenum.InterfaceBidCosRF, Method: "setValue",
		Params: []any{tChannel, "STATE", true}, Started: time.Now().Add(-time.Minute), Duration: time.Millisecond,
	})
	h.write(hmenum.InterfaceBidCosRF, "setValue", nil, tChannel, "STATE", false)

	before := time.Now()
	c, ok := h.rec.CutCommandSpan(tDev, before.Add(-10*time.Second), before.Add(time.Hour), hmapi.ReportTriggerMatter)
	if !ok {
		t.Fatal("no cut")
	}
	if c.Trigger != hmapi.ReportTriggerMatter {
		t.Errorf("trigger = %q, want %q", c.Trigger, hmapi.ReportTriggerMatter)
	}
	if c.End.After(time.Now()) {
		t.Errorf("end %v lies past now: the cut claims a time the ring has not seen", c.End)
	}
	if n := len(c.Command.Writes); n != 1 {
		t.Errorf("span holds %d writes, want 1: the write a minute before the span is outside it", n)
	}

	c, ok = h.rec.CutCommandSpan(tDev, before.Add(time.Hour), before.Add(-time.Hour), hmapi.ReportTriggerMatter)
	if !ok || !c.Start.Equal(c.End) {
		t.Fatalf("inverted span: ok %v start %v end %v, want start moved onto end", ok, c.Start, c.End)
	}
}
