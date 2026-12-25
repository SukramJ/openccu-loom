// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestSnapshotAnonymiseLeavesNoOperatorText fills every place an operator can
// type into with a marker and checks that none reaches an anonymised body,
// while the addresses and numbers a diagnosis needs do.
func TestSnapshotAnonymiseLeavesNoOperatorText(t *testing.T) {
	t.Parallel()
	const marker = "geheim"
	room := []taxonomy.Assignment{{Ref: taxonomy.Ref{Enum: taxonomy.EnumRoom, Path: marker + "/" + marker + "2"}, Name: marker}}
	own := taxonomy.Assignment{Ref: taxonomy.Ref{Enum: marker, Path: marker}, Name: marker}

	d := device.New(device.Config{
		Address: "0001ABCD", Model: "HmIP-BSM", Interface: hmenum.InterfaceHmIPRF,
		InterfaceID: "HmIP-RF@ccu01", Name: marker,
	})
	d.SetRooms([]string{marker})
	d.SetFunctions([]string{marker})
	d.SetTaxonomy([]taxonomy.Assignment{room[0], own})
	ch := d.AddChannel("0001ABCD:1", 1, "SWITCH", hmenum.ParamsetKeyValues)
	ch.SetName(marker + " channel")
	ch.SetRooms([]string{marker})
	ch.SetFunctions([]string{marker})
	ch.SetTaxonomy(room)
	spec := func(param string, typ hmenum.ParameterType) generic.Spec {
		return generic.Spec{
			Key:        hmtypes.DataPointKey{ChannelAddress: ch.Address, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: param},
			Descriptor: hmproto.ParameterData{Type: typ, Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
		}
	}
	text := generic.NewStringSensor(spec("TEXT", hmenum.ParameterTypeString))
	text.OnEvent(marker)
	ch.Put(text)
	level := generic.NewFloatSensor(spec("LEVEL", hmenum.ParameterTypeFloat))
	level.OnEvent(0.42)
	ch.Put(level)

	h := hub.NewHub("ccu01")
	prog := hub.NewProgram("ccu01", "1234", marker, marker, false, nil)
	prog.SetRuleSummary(marker+" == 1", marker+" := 1")
	h.PutProgram(prog)
	logicProg := hub.NewProgram("ccu01", "logic_"+marker, marker, "", false, nil)
	h.PutProgram(logicProg)
	sv := hub.NewSysvar("ccu01", marker, "", hmenum.HubValueTypeString, nil)
	sv.ApplyMeta(hub.SysvarMeta{
		ValueType: hmenum.HubValueTypeString, Description: marker,
		ValueList: []string{marker}, ValueName0: marker, ValueName1: marker,
	})
	sv.OnValue(hmtypes.StringValue(marker))
	h.PutSysvar(sv)

	for name, accept := range map[string]string{"json": "", "ndjson": "application/x-ndjson"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			get := func(query string) string {
				req := httptest.NewRequest(http.MethodGet, "/api/v1/snapshot?include=data_points"+query, http.NoBody)
				req.Header.Set("Accept", accept)
				w := httptest.NewRecorder()
				Snapshot(SnapshotDeps{
					Devices:    &stubDeviceIndex{devices: map[string]*device.Device{"0001ABCD": d}},
					Hub:        &testHubIndex{h: h},
					Labels:     translatorLabeler{entries: map[string]string{"SWITCH|LEVEL": ""}},
					Interfaces: &testInterfaceIndex{ifaces: []InterfaceState{{ID: "HmIP-RF@ccu01", Host: marker + ".local"}}},
				}).ServeHTTP(w, req)
				return w.Body.String()
			}
			if raw := get(""); strings.Count(strings.ToLower(raw), marker) < 25 {
				t.Fatalf("the plain body does not carry the marker everywhere: %s", raw)
			}
			body := get("&anonymize=1")
			for i, r := 0, strings.ToLower(body); ; {
				at := strings.Index(r[i:], marker)
				if at < 0 {
					break
				}
				i += at + len(marker)
				t.Errorf("operator text survives: …%s…", body[max(0, i-60):min(len(body), i+10)])
			}
			for _, want := range []string{"0001ABCD:1", `"LEVEL"`, "HmIP-RF@ccu01", "HmIP-BSM"} {
				if !strings.Contains(body, want) {
					t.Errorf("anonymised body lost %s", want)
				}
			}
		})
	}
	if got := sv.Meta().ValueList[0]; got != marker {
		t.Errorf("the model's value list became %q: the anonymiser wrote through", got)
	}
	if got := ch.Rooms()[0]; got != marker {
		t.Errorf("the model's channel room became %q: the anonymiser wrote through", got)
	}
}

// TestSnapshotReleasedOnlyCoversChannels pins that released_only withholds an
// unreleased device's channels together with the device.
func TestSnapshotReleasedOnlyCoversChannels(t *testing.T) {
	t.Parallel()
	idx := &stubDeviceIndex{
		devices:    map[string]*device.Device{"A1": newTestDevice("A1", "M1"), "A2": newTestDevice("A2", "M2")},
		unreleased: map[string]bool{"A2": true},
	}
	for query, want := range map[string]int{"": 2, "&released_only=true": 1} {
		w := httptest.NewRecorder()
		Snapshot(SnapshotDeps{Devices: idx}).ServeHTTP(w,
			httptest.NewRequest(http.MethodGet, "/api/v1/snapshot?include=channels"+query, http.NoBody))
		var env SnapshotEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(env.Devices) != want || len(env.DeviceChannels) != want {
			t.Errorf("%q: %d devices with the channels of %d, want %d each", query, len(env.Devices), len(env.DeviceChannels), want)
		}
	}
}
