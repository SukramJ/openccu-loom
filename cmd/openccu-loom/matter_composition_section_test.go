// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/diagreport"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// fakeHistories is a device history table by central and address.
type fakeHistories map[string]diagnosis.DeviceHistory

func (f fakeHistories) DeviceHistory(central, address string) (diagnosis.DeviceHistory, bool) {
	h, ok := f[central+"/"+address]
	return h, ok
}

func compKey(central, addr string, ch int) string {
	return matterendpoint.SourceKey{CentralName: central, DeviceAddress: addr, ChannelNo: ch, DPKind: matterendpoint.DPKindCustom, DPKey: "switch"}.String()
}

func sectionAttrs(sec *diagreport.Section) map[string]string {
	m := map[string]string{}
	for _, a := range sec.Attrs {
		m[a.Key] = a.Value
	}
	return m
}

// compositionFixture is a report whose endpoint 3 now names a replacement
// device and whose endpoint 4 flapped, with the daemon's history of all
// three devices.
func compositionFixture() (*diagreport.Report, fakeHistories) {
	end := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	oldKey, newKey, flapKey := compKey("ccu-home", "0001OLD000001", 3), compKey("ccu-home", "0001NEW000001", 3), compKey("ccu-home", "0001FLP000001", 1)
	r := &diagreport.Report{
		Kind: diagreport.KindComposition, Variant: diagreport.Full, Start: end.Add(-time.Hour), End: end,
		Salt: []byte("0123456789abcdef"),
		Composition: &diagreport.Composition{
			Endpoints: []diagreport.CompEndpoint{{Endpoint: 3, Key: newKey}, {Endpoint: 4, Key: flapKey}},
			Changes: []diagreport.CompChange{{
				At:       end.Add(-30 * time.Minute),
				Identity: []diagreport.IdentityChange{{Endpoint: 3, Kind: diagreport.IdentityReused, Before: oldKey, After: newKey}},
			}},
			Events: []diagreport.CompEvent{
				{At: end.Add(-10 * time.Minute), Kind: diagreport.CompReachable, Endpoint: 4},
				{At: end.Add(-9 * time.Minute), Kind: diagreport.CompReachable, Endpoint: 4, OK: true},
			},
		},
	}
	h := fakeHistories{
		"ccu-home/0001NEW000001": {
			Address: "0001NEW000001", Name: "Bookshelf lamp", Model: "HmIP-PSM", Present: true,
			Entries: []diagnosis.HistoryEntry{{At: end.Add(-31 * time.Minute), Kind: diagnosis.HistoryReplaced, Other: "0001OLD000001", OtherModel: "HmIP-PS", Replacement: true}},
		},
		"ccu-home/0001OLD000001": {Address: "0001OLD000001", Name: "Old lamp", Model: "HmIP-PS"},
		"ccu-home/0001FLP000001": {
			Address: "0001FLP000001", Name: "Garden pump", Model: "HmIP-FSM", Present: true,
			Entries: []diagnosis.HistoryEntry{
				{At: end.Add(-2 * time.Hour), Kind: diagnosis.HistoryRenamed, Name: "Garden pump", PreviousName: "Pump"},
				{At: end.Add(-3 * time.Hour), Kind: diagnosis.HistoryAvailability, Cause: hmenum.AvailabilityCauseDevice},
				{At: end.Add(-10 * time.Minute), Kind: diagnosis.HistoryAvailability, Cause: hmenum.AvailabilityCauseDevice},
				{At: end.Add(-9 * time.Minute), Kind: diagnosis.HistoryAvailability, Available: true, Cause: hmenum.AvailabilityCauseDeviceData},
			},
		},
	}
	return r, h
}

// TestCompositionSectionExplainsEachAffectedEndpoint: the reused endpoint
// names the device now behind it, the one before, and the replacement
// that joins them; the flapping endpoint its availability changes in the
// report's window with what moved each, and its last rename, however
// old. The identity concern comes before the reachability one.
func TestCompositionSectionExplainsEachAffectedEndpoint(t *testing.T) {
	t.Parallel()
	r, hist := compositionFixture()
	secs := (&matterCompositionSection{history: hist}).source(t.Context(), r)
	if len(secs) != 2 {
		t.Fatalf("sections = %d, want one per affected endpoint: %+v", len(secs), secs)
	}
	reused, flap := sectionAttrs(&secs[0]), sectionAttrs(&secs[1])
	for key, want := range map[string]string{
		"endpoint": "3", "kind": "endpoint-reused", "central": "ccu-home", "device": "0001NEW000001", "channel": "3",
		"model": "HmIP-PSM", "name": "Bookshelf lamp", "present": "true",
		"previous.device": "0001OLD000001", "previous.model": "HmIP-PS", "previous.name": "Old lamp", "previous.present": "false",
		"history.0.event": "replaced", "history.0.direction": "from", "history.0.device": "0001OLD000001", "history.0.ago": "31m0s",
		"endpoints_affected": "2", "endpoints_shown": "2",
	} {
		if reused[key] != want {
			t.Errorf("reused endpoint: %s = %q, want %q", key, reused[key], want)
		}
	}
	for key, want := range map[string]string{
		"endpoint": "4", "kind": "reachable", "device": "0001FLP000001", "availability_changes": "2",
		"history.0.event": "renamed", "history.0.name": "Garden pump", "history.0.previous_name": "Pump",
		"history.1.event": "availability", "history.1.state": "unreachable", "history.1.reason": "device",
		"history.2.state": "reachable", "history.2.reason": "device-data", "history.2.ago": "9m0s",
	} {
		if flap[key] != want {
			t.Errorf("flapping endpoint: %s = %q, want %q", key, flap[key], want)
		}
	}
	if _, ok := flap["history.3.event"]; ok {
		t.Errorf("an availability change outside the report's window is listed: %v", flap)
	}
}

// TestCompositionSectionPublicVariantHidesTheInstallation: the public
// rendering hashes the central, the device addresses and the names, and
// keeps what describes the case — the model, the events, the states,
// what moved them and how long ago.
func TestCompositionSectionPublicVariantHidesTheInstallation(t *testing.T) {
	t.Parallel()
	r, hist := compositionFixture()
	r.Sections = (&matterCompositionSection{history: hist}).source(t.Context(), r)
	pub := r.Public()
	raw, err := json.Marshal(pub.Sections)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"ccu-home", "0001NEW000001", "0001OLD000001", "0001FLP000001", "Bookshelf lamp", "Old lamp", "Garden pump", "Pump"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("the public sections carry %q: %s", secret, raw)
		}
	}
	reused, flap := sectionAttrs(&pub.Sections[0]), sectionAttrs(&pub.Sections[1])
	for key, want := range map[string]string{"model": "HmIP-PSM", "previous.model": "HmIP-PS", "history.0.event": "replaced", "history.0.direction": "from", "history.0.ago": "31m0s", "kind": "endpoint-reused"} {
		if reused[key] != want {
			t.Errorf("public reused endpoint: %s = %q, want %q", key, reused[key], want)
		}
	}
	for key, want := range map[string]string{"history.1.state": "unreachable", "history.1.reason": "device", "history.2.reason": "device-data", "endpoint": "4"} {
		if flap[key] != want {
			t.Errorf("public flapping endpoint: %s = %q, want %q", key, flap[key], want)
		}
	}
}

// TestCompositionSectionIsBounded: a report in which every bridged device
// flapped carries maxCompositionSections sections, and the first says how
// many endpoints there were.
func TestCompositionSectionIsBounded(t *testing.T) {
	t.Parallel()
	end := time.Now()
	r := &diagreport.Report{Kind: diagreport.KindComposition, Start: end.Add(-time.Hour), End: end, Composition: &diagreport.Composition{}}
	for i := range maxCompositionSections + 4 {
		ep := uint16(i + 2)
		r.Composition.Endpoints = append(r.Composition.Endpoints, diagreport.CompEndpoint{Endpoint: ep, Key: compKey("ccu-home", "0001DEV"+string(rune('A'+i)), 1)})
		r.Composition.Events = append(r.Composition.Events, diagreport.CompEvent{At: end, Kind: diagreport.CompReachable, Endpoint: ep})
	}
	secs := (&matterCompositionSection{history: fakeHistories{}}).source(t.Context(), r)
	if len(secs) != maxCompositionSections {
		t.Fatalf("sections = %d, want %d", len(secs), maxCompositionSections)
	}
	first := sectionAttrs(&secs[0])
	if first["endpoints_affected"] != strconv.Itoa(maxCompositionSections+4) || first["known"] != "false" {
		t.Errorf("first section = %v, want every endpoint counted and the device unknown to the history", first)
	}
}
