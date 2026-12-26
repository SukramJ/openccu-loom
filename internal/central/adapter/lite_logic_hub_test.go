// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// TestLogicIdentityKeysOnTheAnchor pins the key decision of ADR 0097,
// points 3 and 4: a ReGa id counts only when the source serial is absent
// or is the central's anchor (compared in canonical form, case-insensitive);
// every other object keys on its Logic key.
func TestLogicIdentityKeysOnTheAnchor(t *testing.T) {
	t.Parallel()
	const anchor = "3014F711A0001234"
	desc := func(address string, extra map[string]string) hmproto.DeviceDescription {
		d := hmproto.DeviceDescription{Address: address}
		if extra != nil {
			d.Extra = make(map[string]json.RawMessage, len(extra))
			for k, v := range extra {
				d.Extra[k] = json.RawMessage(v)
			}
		}
		return d
	}
	cases := []struct {
		name    string
		desc    hmproto.DeviceDescription
		wantID  int
		wantKey string
	}{
		{"id with the anchor's serial", desc("var-flag", map[string]string{logicFieldRegaID: "1234", logicFieldRegaSerial: `"3014f711a0001234"`}), 1234, ""},
		{"id with the anchor's serial in full", desc("var-flag", map[string]string{logicFieldRegaID: "1234", logicFieldRegaSerial: `"XX3014F711A0001234"`}), 1234, ""},
		{"id without a serial", desc("prg-run", map[string]string{logicFieldRegaID: "77"}), 77, ""},
		{"id with a foreign serial", desc("var-flag", map[string]string{logicFieldRegaID: "1234", logicFieldRegaSerial: `"OTHERCCU000099"`}), 0, "flag"},
		{"no id", desc("var-made-here", nil), 0, "made-here"},
		{"an id that is not a number", desc("var-flag", map[string]string{logicFieldRegaID: `"x"`}), 0, "flag"},
	}
	for _, tc := range cases {
		id, key := logicIdentity(tc.desc, anchor)
		if id != tc.wantID || key != tc.wantKey {
			t.Errorf("%s: identity = (%d, %q), want (%d, %q)", tc.name, id, key, tc.wantID, tc.wantKey)
		}
	}
}

// TestLogicValueTypeFollowsTheValueDescription pins the type mapping of
// VALUE: a BOOL is an alarm only with ACKNOWLEDGE beside it, an ENUM is a
// list by index.
func TestLogicValueTypeFollowsTheValueDescription(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ   hmenum.ParameterType
		alarm bool
		want  hmenum.HubValueType
	}{
		{"BOOL", false, hmenum.HubValueTypeLogic},
		{"BOOL", true, hmenum.HubValueTypeAlarm},
		{"FLOAT", false, hmenum.HubValueTypeFloat},
		{"ENUM", false, hmenum.HubValueTypeList},
		{"STRING", false, hmenum.HubValueTypeString},
	}
	for _, tc := range cases {
		if got := logicValueType(tc.typ, tc.alarm); got != tc.want {
			t.Errorf("logicValueType(%s, alarm=%v) = %s, want %s", tc.typ, tc.alarm, got, tc.want)
		}
	}
}

// logicWriteRecorder records the writes a logic hub sends to the add-on.
type logicWriteRecorder struct {
	fakeOperations
	writes []string
}

func (r *logicWriteRecorder) SetValue(_ context.Context, address string, parameter hmenum.Parameter, value any, _ hmenum.CommandPriority, _ hmenum.CommandRxMode) error {
	r.writes = append(r.writes, fmt.Sprintf("%s %s %v", address, parameter, value))
	return nil
}

// TestLogicHubAcknowledgesAnAlarmWrittenFalse pins that writing false to
// an alarm variable sends ACKNOWLEDGE, which is what writing false does to
// an alarm on the CCU, and that every other write sends VALUE. The fake box
// folds both into the same state, so only the wire shows the difference.
func TestLogicHubAcknowledgesAnAlarmWrittenFalse(t *testing.T) {
	t.Parallel()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	unit.SetFeatures(liteFeatures(occulited.ExpandScopes([]string{"*"}), logicRunning))
	rec := &logicWriteRecorder{}
	set := &liteBackendSet{}
	set.put(logicInterface, rec)
	l := newLogicHub(unit, "box", set, hubScanOptions{}, slog.New(slog.DiscardHandler), nil)
	l.objects["var-einbruch"] = &logicObject{
		address: "var-einbruch", key: "einbruch", alarm: true,
		sysvar: hub.NewSysvar("box", "Einbruch", "", hmenum.HubValueTypeAlarm, l),
	}
	l.objects["var-flag"] = &logicObject{
		address: "var-flag", key: "flag",
		sysvar: hub.NewSysvar("box", "Flag", "", hmenum.HubValueTypeLogic, l),
	}

	ctx := context.Background()
	for _, w := range []struct {
		name  string
		value bool
	}{{"Einbruch", false}, {"Einbruch", true}, {"Flag", false}} {
		if err := l.SetSysvar(ctx, w.name, w.value); err != nil {
			t.Fatalf("SetSysvar(%s, %v): %v", w.name, w.value, err)
		}
	}
	want := []string{"var-einbruch:1 ACKNOWLEDGE true", "var-einbruch:1 VALUE true", "var-flag:1 VALUE false"}
	if !slices.Equal(rec.writes, want) {
		t.Errorf("writes = %q, want %q", rec.writes, want)
	}
}

// TestSysvarSpecKeysALogicVariableOnItsLogicKey pins that MQTT discovery
// keys a Logic variable without a ReGa id as the model does —
// loom_<serial10>_sysvar_logic_<key> — and not on its name: the spec
// carries the Logic key to the discovery builder.
func TestSysvarSpecKeysALogicVariableOnItsLogicKey(t *testing.T) {
	t.Parallel()
	const serial = "3014F711A0001234"
	b := mqtt.NewDefaultDiscoveryBuilder(mqtt.NewTopicBuilder("openccu-loom"), "box")
	b.SetHubInfoFor("box", mqtt.HubInfo{Serial: serial})
	sv := hub.NewSysvar("box", "Fahne", "", hmenum.HubValueTypeLogic, nil)
	sv.ApplyMeta(hub.SysvarMeta{ValueType: hmenum.HubValueTypeLogic, LogicKey: "flag"})

	item := b.BuildSysvarDiscovery("box", sysvarSpecFor(sv))
	var payload struct {
		UniqueID string `json:"unique_id"`
	}
	if err := json.Unmarshal(item.Payload, &payload); err != nil {
		t.Fatalf("decode discovery payload: %v", err)
	}
	want := sv.CanonicalUniqueID(routingkey.SerialSuffix(serial))
	if payload.UniqueID != want || !strings.HasSuffix(want, "_sysvar_logic_flag") {
		t.Errorf("discovery unique_id = %q, model key = %q; want both loom_<serial10>_sysvar_logic_flag", payload.UniqueID, want)
	}
}
