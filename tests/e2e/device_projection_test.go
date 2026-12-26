// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

type projectionAnswer struct {
	Address string `json:"address"`
	Central string `json:"central"`
	Planes  []struct {
		Plane   string            `json:"plane"`
		State   string            `json:"state"`
		Reason  string            `json:"reason"`
		Entries []json.RawMessage `json:"entries"`
	} `json:"planes"`
}

func getProjection(t *testing.T, h *harness.Harness, path string) (int, projectionAnswer) {
	t.Helper()
	req, err := h.REST().NewRequest(http.MethodGet, path, nil)
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var out projectionAnswer
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("decode %s: %v (%s)", path, err, body)
		}
	}
	return resp.StatusCode, out
}

// TestDeviceProjectionAnswersThroughTheDaemon boots the built daemon and
// asks for a device's projection over REST. The harness runs without the
// Matter bridge, so the Matter plane must say so instead of listing
// entries: the answer crosses the route, the composition root's projector
// and the plane the Matter wiring hands it.
func TestDeviceProjectionAnswersThroughTheDaemon(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	devices := getJSONArray(t, h, "/api/v1/devices", "items")
	first, _ := devices[0].(map[string]any)
	addr, _ := first["address"].(string)
	if addr == "" {
		t.Fatalf("no device address in %v", devices[0])
	}

	status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection")
	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if out.Address != addr || out.Central == "" {
		t.Errorf("answer names %q on %q; want %q on its central", out.Address, out.Central, addr)
	}
	want := []string{"matter", "measurements", "ha_discovery", "mqtt_raw", "rest"}
	got := make([]string, 0, len(out.Planes))
	for _, p := range out.Planes {
		got = append(got, p.Plane)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("planes = %v; want %v", got, want)
	}
	for _, p := range out.Planes {
		// REST is the daemon itself and always answers; the other planes
		// are off in a harness without MQTT, Matter and forwarding.
		if p.Plane == "rest" {
			if p.State != "active" || len(p.Entries) == 0 {
				t.Errorf("rest plane = %s with %d entries; want active with entries", p.State, len(p.Entries))
			}
			continue
		}
		if p.State != "inactive" || p.Reason != "plane_disabled" || len(p.Entries) != 0 {
			t.Errorf("%s plane = %+v; want inactive, plane_disabled, no entries", p.Plane, p)
		}
	}

	if status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection?plane=nope"); status != http.StatusOK || len(out.Planes) != 0 {
		t.Errorf("plane=nope: status %d, planes %+v; want 200 and none", status, out.Planes)
	}
	if status, _ := getProjection(t, h, "/api/v1/devices/NO-SUCH-DEVICE/projection"); status != http.StatusNotFound {
		t.Errorf("unknown device: status %d; want 404", status)
	}
}

type measurementEntry struct {
	Channel  int               `json:"channel"`
	Kind     string            `json:"kind"`
	Key      string            `json:"key"`
	Verdict  string            `json:"verdict"`
	Reason   string            `json:"reason"`
	Identity map[string]string `json:"identity"`
}

// measurementEntries is the measurements plane of the rig's device,
// narrowed to its measuring channel and keyed by parameter.
func measurementEntries(t *testing.T, rig *forwardingRig) (state, reason string, byParam map[string]measurementEntry) {
	t.Helper()
	addr, _, _ := strings.Cut(rig.channel, ":")
	status, out := getProjection(t, rig.h, "/api/v1/devices/"+addr+"/projection?plane=measurements")
	if status != http.StatusOK || len(out.Planes) != 1 {
		t.Fatalf("projection: status %d, planes %+v", status, out.Planes)
	}
	byParam = map[string]measurementEntry{}
	for _, raw := range out.Planes[0].Entries {
		var e measurementEntry
		if err := json.Unmarshal(raw, &e); err != nil {
			t.Fatalf("decode entry: %v", err)
		}
		if e.Channel == measurementChannelNo {
			byParam[e.Key] = e
		}
	}
	return out.Planes[0].State, out.Planes[0].Reason, byParam
}

// TestMeasurementProjectionIsWhatTheTargetReceives is the round trip of
// the measurements plane: for the parameters the simulated CCU reports,
// the projection calls published exactly those that arrive at the target,
// names them by the tags they arrive under, and gives the rule for the
// one that does not arrive.
func TestMeasurementProjectionIsWhatTheTargetReceives(t *testing.T) {
	t.Parallel()
	rig := bootForwardingRig(t, &harness.Measurements{Enabled: true, Exclude: []string{paramCurrent}})
	first := rig.emitFor(t, measurementWindow, paramPower, paramCurrent)
	arrived := rig.seen(t, first)

	state, _, entries := measurementEntries(t, rig)
	if state != "active" {
		t.Fatalf("plane state %q; want active", state)
	}
	var shown []string
	for _, p := range []string{paramPower, paramCurrent} {
		e, ok := entries[p]
		if !ok {
			t.Fatalf("the projection has no entry for %s on channel %d", p, measurementChannelNo)
		}
		if e.Verdict == "published" {
			shown = append(shown, p)
		}
	}
	slices.Sort(shown)
	if !slices.Equal(shown, arrived) {
		t.Fatalf("projection publishes %v, the target received %v", shown, arrived)
	}
	if len(arrived) == 0 {
		t.Fatal("nothing arrived at the target; the comparison would hold vacuously")
	}
	if e := entries[paramCurrent]; e.Verdict != "withheld" || e.Reason != "pattern_excludes" {
		t.Errorf("%s: %s / %q; want withheld / pattern_excludes", paramCurrent, e.Verdict, e.Reason)
	}

	// The identity is the tag set of the line the target received.
	id := entries[paramPower].Identity
	matched := false
	for _, s := range rig.target.samples(t) {
		if s.channel != rig.channel || s.parameter != paramPower {
			continue
		}
		matched = true
		if id["central"] != s.central || id["interface_id"] != s.iface || id["channel"] != s.channel || id["parameter"] != s.parameter {
			t.Errorf("identity %v does not name the received line (central=%s interface_id=%s channel=%s parameter=%s)",
				id, s.central, s.iface, s.channel, s.parameter)
		}
		break
	}
	if !matched {
		t.Fatalf("no %s line at the target to compare the identity with", paramPower)
	}
}

// With forwarding off, the plane says so.
func TestMeasurementProjectionOfADaemonThatForwardsNothingIsInactive(t *testing.T) {
	t.Parallel()
	rig := bootForwardingRig(t, nil)
	state, reason, entries := measurementEntries(t, rig)
	if state != "inactive" || reason != "plane_disabled" || len(entries) != 0 {
		t.Fatalf("plane = %s / %q with %d entries; want inactive / plane_disabled / none", state, reason, len(entries))
	}
}

// discoveryTopicSet collects the Home Assistant config topics the broker
// holds, following retractions: an empty payload removes the topic.
type discoveryTopicSet struct {
	mu     sync.Mutex
	topics map[string]bool
	last   time.Time
}

func watchDiscoveryTopics(t *testing.T, h *harness.Harness) *discoveryTopicSet {
	t.Helper()
	s := &discoveryTopicSet{topics: map[string]bool{}, last: time.Now()}
	if err := h.MQTT().Subscribe("homeassistant/+/+/+/config", func(topic string, payload []byte, _ bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if len(payload) == 0 {
			delete(s.topics, topic)
		} else {
			s.topics[topic] = true
		}
		s.last = time.Now()
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	return s
}

// settled waits until no config topic has moved for quiet, and returns
// the set held then.
func (s *discoveryTopicSet) settled(t *testing.T, quiet, deadline time.Duration) map[string]bool {
	t.Helper()
	end := time.Now().Add(deadline)
	for {
		s.mu.Lock()
		idle, n := time.Since(s.last), len(s.topics)
		s.mu.Unlock()
		if n > 0 && idle >= quiet {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the discovery plane did not settle within %s (%d topics, idle %s)", deadline, n, idle)
		}
		time.Sleep(250 * time.Millisecond)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]bool, len(s.topics))
	for k := range s.topics {
		out[k] = true
	}
	return out
}

// nodeIDOf is the node id segment of a config topic
// (homeassistant/<component>/<node_id>/<object_id>/config).
func nodeIDOf(topic string) string {
	parts := strings.Split(topic, "/")
	if len(parts) != 5 {
		return ""
	}
	return parts[2]
}

// TestDiscoveryProjectionIsWhatTheBrokerHolds is the round trip of the
// Home Assistant discovery plane. The daemon boots with the CCU not
// ready, the CCU is flipped, and once the broker's config topics have
// settled the projections of all devices are compared with them:
//
//   - every entity a projection calls published is a config topic the
//     broker holds, under the topic the projection names;
//   - every config topic the broker holds under a device's node id is an
//     entity some projection calls published.
//
// Topics under a node id no projection names (the hub, the bridge's own
// entities) are not device entities and are left out of the second
// comparison.
func TestDiscoveryProjectionIsWhatTheBrokerHolds(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{EnableMQTT: true, StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	held := watchDiscoveryTopics(t, h)
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)
	onBroker := held.settled(t, 5*time.Second, 90*time.Second)

	shown := map[string]bool{}
	nodeIDs := map[string]bool{}
	withheld := 0
	for _, raw := range getJSONArray(t, h, "/api/v1/devices", "items") {
		dev, _ := raw.(map[string]any)
		addr, _ := dev["address"].(string)
		status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection?plane=ha_discovery")
		if status != http.StatusOK || len(out.Planes) != 1 {
			t.Fatalf("%s: status %d, planes %+v", addr, status, out.Planes)
		}
		if out.Planes[0].State != "active" {
			t.Fatalf("%s: plane %s / %q; want active", addr, out.Planes[0].State, out.Planes[0].Reason)
		}
		for _, rawEntry := range out.Planes[0].Entries {
			var e measurementEntry
			if err := json.Unmarshal(rawEntry, &e); err != nil {
				t.Fatalf("decode entry: %v", err)
			}
			switch e.Verdict {
			case "published":
				topic := e.Identity["discovery_topic"]
				if topic == "" {
					t.Fatalf("%s: published entry %d/%s without a discovery topic: %v", addr, e.Channel, e.Key, e.Identity)
				}
				shown[topic] = true
				nodeIDs[nodeIDOf(topic)] = true
			case "withheld":
				withheld++
				if e.Reason == "" {
					t.Errorf("%s: entry %d/%s is withheld without a reason", addr, e.Channel, e.Key)
				}
			}
		}
	}
	if len(shown) == 0 {
		t.Fatal("no projection calls anything published; the comparison would hold vacuously")
	}
	if withheld == 0 {
		t.Error("no projection withholds anything; the fleet does not exercise a single reason")
	}

	var missing, unexplained []string
	for topic := range shown {
		if !onBroker[topic] {
			missing = append(missing, topic)
		}
	}
	for topic := range onBroker {
		if nodeIDs[nodeIDOf(topic)] && !shown[topic] {
			unexplained = append(unexplained, topic)
		}
	}
	slices.Sort(missing)
	slices.Sort(unexplained)
	if len(missing) > 0 {
		t.Errorf("%d entities are called published and are not on the broker:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
	if len(unexplained) > 0 {
		t.Errorf("%d config topics of projected devices are on the broker and in no projection:\n  %s",
			len(unexplained), strings.Join(unexplained, "\n  "))
	}
	other := map[string]int{}
	for topic := range onBroker {
		if !nodeIDs[nodeIDOf(topic)] {
			other[nodeIDOf(topic)]++
		}
	}
	t.Logf("%d entities shown, %d config topics on the broker, %d withheld entries; node ids outside the projections: %v",
		len(shown), len(onBroker), withheld, other)
}

// TestRawProjectionIsWhatTheBrokerHolds is the round trip of the raw MQTT
// plane, in the shape of the discovery one: the status topics the broker
// holds for each device are compared with what the device's projection
// calls published, in both directions.
func TestRawProjectionIsWhatTheBrokerHolds(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{EnableMQTT: true, StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	held := &discoveryTopicSet{topics: map[string]bool{}, last: time.Now()}
	if err := h.MQTT().Subscribe("openccu-loom/status/"+harness.CentralName+"/#", func(topic string, payload []byte, _ bool) {
		held.mu.Lock()
		defer held.mu.Unlock()
		if len(payload) == 0 {
			delete(held.topics, topic)
		} else {
			held.topics[topic] = true
		}
		held.last = time.Now()
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)
	onBroker := held.settled(t, 5*time.Second, 90*time.Second)

	shown := map[string]bool{}
	devices := getJSONArray(t, h, "/api/v1/devices", "items")
	addrs := make([]string, 0, len(devices))
	withheld := 0
	for _, raw := range devices {
		dev, _ := raw.(map[string]any)
		addr, _ := dev["address"].(string)
		addrs = append(addrs, addr)
		status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection?plane=mqtt_raw")
		if status != http.StatusOK || len(out.Planes) != 1 || out.Planes[0].State != "active" {
			t.Fatalf("%s: status %d, planes %+v", addr, status, out.Planes)
		}
		for _, rawEntry := range out.Planes[0].Entries {
			var e measurementEntry
			if err := json.Unmarshal(rawEntry, &e); err != nil {
				t.Fatalf("decode entry: %v", err)
			}
			switch e.Verdict {
			case "published":
				if e.Identity["topic"] == "" {
					t.Fatalf("%s: published entry %d/%s without a topic", addr, e.Channel, e.Key)
				}
				shown[e.Identity["topic"]] = true
			case "withheld":
				withheld++
				if e.Reason == "" {
					t.Errorf("%s: entry %d/%s is withheld without a reason", addr, e.Channel, e.Key)
				}
			}
		}
	}
	if len(shown) == 0 || withheld == 0 {
		t.Fatalf("%d shown, %d withheld; the comparison needs both", len(shown), withheld)
	}
	ofADevice := func(topic string) bool {
		for _, a := range addrs {
			if strings.Contains(topic, "/"+a+"/") {
				return true
			}
		}
		return false
	}
	var missing, unexplained []string
	for topic := range shown {
		if !onBroker[topic] {
			missing = append(missing, topic)
		}
	}
	for topic := range onBroker {
		if ofADevice(topic) && !shown[topic] {
			unexplained = append(unexplained, topic)
		}
	}
	slices.Sort(missing)
	slices.Sort(unexplained)
	if len(missing) > 0 {
		t.Errorf("%d topics are called published and are not on the broker:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
	if len(unexplained) > 0 {
		t.Errorf("%d status topics of the devices are on the broker and in no projection:\n  %s",
			len(unexplained), strings.Join(unexplained, "\n  "))
	}
	t.Logf("%d topics shown, %d status topics on the broker, %d withheld entries", len(shown), len(onBroker), withheld)
}

// TestRESTProjectionIsWhatTheListCarries is the round trip of the REST
// plane: for every channel of every device, the data points the default
// list returns are exactly the ones the projection calls published, and a
// subject of the device itself names a member the device resource carries.
func TestRESTProjectionIsWhatTheListCarries(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)

	var missing, unexplained []string
	shownTotal, withheld := 0, 0
	for _, raw := range getJSONArray(t, h, "/api/v1/devices", "items") {
		dev, _ := raw.(map[string]any)
		addr, _ := dev["address"].(string)
		status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection?plane=rest")
		if status != http.StatusOK || len(out.Planes) != 1 || out.Planes[0].State != "active" {
			t.Fatalf("%s: status %d, planes %+v", addr, status, out.Planes)
		}
		shown := map[string]bool{} // "<channel>/<parameter>"
		channels := map[int]bool{}
		for _, rawEntry := range out.Planes[0].Entries {
			var e measurementEntry
			if err := json.Unmarshal(rawEntry, &e); err != nil {
				t.Fatalf("decode entry: %v", err)
			}
			if e.Kind == "device" {
				checkRESTDeviceEntry(t, h, addr, e)
				continue
			}
			channels[e.Channel] = true
			switch e.Verdict {
			case "published":
				want := fmt.Sprintf("/api/v1/devices/%s/channels/%d/data-points/%s", addr, e.Channel, e.Key)
				if e.Identity["path"] != want {
					t.Errorf("%s: entry %d/%s names path %q; want %q", addr, e.Channel, e.Key, e.Identity["path"], want)
				}
				shown[fmt.Sprintf("%d/%s", e.Channel, e.Key)] = true
				shownTotal++
			case "withheld":
				withheld++
				if e.Reason == "" {
					t.Errorf("%s: entry %d/%s is withheld without a reason", addr, e.Channel, e.Key)
				}
			}
		}
		listed := map[string]bool{}
		for no := range channels {
			items, err := fetchJSONArray(h, fmt.Sprintf("/api/v1/devices/%s/channels/%d/data-points", addr, no), "")
			if err != nil {
				t.Fatalf("%s channel %d: %v", addr, no, err)
			}
			for _, it := range items {
				dp, _ := it.(map[string]any)
				param, _ := dp["parameter"].(string)
				listed[fmt.Sprintf("%d/%s", no, param)] = true
			}
		}
		for k := range shown {
			if !listed[k] {
				missing = append(missing, addr+" "+k)
			}
		}
		for k := range listed {
			if !shown[k] {
				unexplained = append(unexplained, addr+" "+k)
			}
		}
	}
	if shownTotal == 0 || withheld == 0 {
		t.Fatalf("%d shown, %d withheld; the comparison needs both", shownTotal, withheld)
	}
	slices.Sort(missing)
	slices.Sort(unexplained)
	if len(missing) > 0 {
		t.Errorf("%d data points are called published and are not in the list:\n  %s", len(missing), strings.Join(missing, "\n  "))
	}
	if len(unexplained) > 0 {
		t.Errorf("%d data points are in the list and in no projection:\n  %s", len(unexplained), strings.Join(unexplained, "\n  "))
	}
	t.Logf("%d data points shown, %d withheld", shownTotal, withheld)
}

// TestMatterProjectionIsWhatTheBridgeHolds is the round trip of the Matter
// plane: the endpoints the running bridge holds (GET /api/v1/node/endpoints,
// each with the source key it was built from) are compared, in both
// directions, with what each device's projection calls published, and each
// published entry's endpoint number with the bridge's.
//
// It runs twice, on the two paths that bring a source onto the bridge. First
// the CCU boots not ready, turns ready, and the exposures are switched on:
// the apply reassembles the bridge. Then the daemon restarts on the same data
// directory with the CCU not ready again: the exposures are now persisted, the
// bridge starts empty, and only the reassembly on the central's ready event
// brings them back.
func TestMatterProjectionIsWhatTheBridgeHolds(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{EnableMatter: true, StartCCUNotReady: true, AuthMode: harness.AuthSession})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)
	if n := h.EnableAllExposures(t); n == 0 {
		t.Fatal("the node offers no source to expose; the comparison would hold vacuously")
	}
	first := matterRoundTrip(t, h, "exposures applied")

	h.CCU().V().SetReady(false)
	h.Restart(t)
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login after restart: %v", err)
	}
	if held := h.NodeEndpoints(t); len(held) != 0 {
		t.Fatalf("the bridge holds %d endpoints before the CCU is ready; the restart would not measure "+
			"the reassembly on the ready event", len(held))
	}
	h.CCU().V().SetReady(true)
	awaitCentralReady(t, h, harness.CentralName)
	second := matterRoundTrip(t, h, "after a restart with persisted exposures")

	for key, ep := range first {
		if second[key] != ep {
			t.Errorf("%s: endpoint %s before the restart, %q after", key, ep, second[key])
		}
	}
	for key := range second {
		if _, ok := first[key]; !ok {
			t.Errorf("%s: on the bridge only after the restart", key)
		}
	}
}

// matterRoundTrip waits until the bridge's endpoint set has settled, then
// compares it with the devices' Matter projections in both directions. It
// returns the bridge's endpoint numbers by source key.
func matterRoundTrip(t *testing.T, h *harness.Harness, phase string) map[string]string {
	t.Helper()
	onBridge := settledBridgeEndpoints(t, h, 5*time.Second, 90*time.Second)

	shown := map[string]string{}
	withheld, folded := 0, 0
	for _, raw := range getJSONArray(t, h, "/api/v1/devices", "items") {
		dev, _ := raw.(map[string]any)
		addr, _ := dev["address"].(string)
		status, out := getProjection(t, h, "/api/v1/devices/"+addr+"/projection?plane=matter")
		if status != http.StatusOK || len(out.Planes) != 1 {
			t.Fatalf("%s: %s: status %d, planes %+v", phase, addr, status, out.Planes)
		}
		if out.Planes[0].State != "active" {
			t.Fatalf("%s: %s: plane %s / %q; want active", phase, addr, out.Planes[0].State, out.Planes[0].Reason)
		}
		for _, rawEntry := range out.Planes[0].Entries {
			var e measurementEntry
			if err := json.Unmarshal(rawEntry, &e); err != nil {
				t.Fatalf("decode entry: %v", err)
			}
			switch e.Verdict {
			case "published":
				key := e.Identity["source_key"]
				if key == "" {
					t.Fatalf("%s: %s: published entry %d/%s without a source key: %v", phase, addr, e.Channel, e.Key, e.Identity)
				}
				shown[key] = e.Identity["endpoint_id"]
			case "folded":
				folded++
			case "withheld":
				withheld++
				if e.Reason == "" {
					t.Errorf("%s: %s: entry %d/%s is withheld without a reason", phase, addr, e.Channel, e.Key)
				}
			}
		}
	}
	if len(shown) == 0 {
		t.Fatalf("%s: no projection calls anything published; the comparison would hold vacuously", phase)
	}
	if withheld == 0 {
		t.Errorf("%s: no projection withholds anything; the fleet does not exercise a single reason", phase)
	}

	var missing, unexplained, renumbered []string
	for key, ep := range shown {
		held, ok := onBridge[key]
		switch {
		case !ok:
			missing = append(missing, key)
		case ep != held:
			renumbered = append(renumbered, fmt.Sprintf("%s: projection says endpoint %q, bridge holds %s", key, ep, held))
		}
	}
	for key := range onBridge {
		if _, ok := shown[key]; !ok {
			unexplained = append(unexplained, key)
		}
	}
	slices.Sort(missing)
	slices.Sort(unexplained)
	slices.Sort(renumbered)
	if len(missing) > 0 {
		t.Errorf("%s: %d sources are called published and are not on the bridge:\n  %s", phase, len(missing), strings.Join(missing, "\n  "))
	}
	if len(unexplained) > 0 {
		t.Errorf("%s: %d endpoints are on the bridge and in no projection:\n  %s", phase, len(unexplained), strings.Join(unexplained, "\n  "))
	}
	if len(renumbered) > 0 {
		t.Errorf("%s: %d published entries name another endpoint than the bridge:\n  %s", phase, len(renumbered), strings.Join(renumbered, "\n  "))
	}
	t.Logf("%s: %d sources published, %d endpoints on the bridge, %d folded, %d withheld entries",
		phase, len(shown), len(onBridge), folded, withheld)
	return onBridge
}

// settledBridgeEndpoints polls the bridge's endpoints until the set has been
// non-empty and unchanged for quiet, and fails after limit. An endpoint no
// source stands behind fails the test: every bridged endpoint of this host
// is built from a source.
func settledBridgeEndpoints(t *testing.T, h *harness.Harness, quiet, limit time.Duration) map[string]string {
	t.Helper()
	deadline := time.Now().Add(limit)
	var last map[string]string
	stableSince := time.Now()
	for {
		cur := map[string]string{}
		for _, ep := range h.NodeEndpoints(t) {
			key := ep.SourceKey()
			if key == "" {
				t.Fatalf("bridged endpoint %d (%s) carries no source key", ep.EndpointID, ep.DeviceTypeName)
			}
			cur[key] = strconv.FormatUint(uint64(ep.EndpointID), 10)
		}
		if len(cur) == 0 || !maps.Equal(cur, last) {
			last, stableSince = cur, time.Now()
		} else if time.Since(stableSince) >= quiet {
			return cur
		}
		if time.Now().After(deadline) {
			t.Fatalf("the bridge's endpoints did not settle within %s (last %d endpoints)", limit, len(last))
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// checkRESTDeviceEntry asserts that a device-level entry of the REST plane
// is published under the device's own path and that the member it names
// is on the device resource.
func checkRESTDeviceEntry(t *testing.T, h *harness.Harness, addr string, e measurementEntry) {
	t.Helper()
	if want := "/api/v1/devices/" + addr; e.Verdict != "published" || e.Identity["path"] != want {
		t.Errorf("%s: device entry %s = %s at %q; want published at %q", addr, e.Key, e.Verdict, e.Identity["path"], want)
		return
	}
	var doc map[string]any
	getJSON(t, h, e.Identity["path"], &doc)
	var cur any = doc
	for seg := range strings.SplitSeq(e.Identity["field"], ".") {
		obj, ok := cur.(map[string]any)
		if !ok {
			cur = nil
			break
		}
		cur, ok = obj[seg]
		if !ok {
			cur = nil
			break
		}
	}
	if cur == nil {
		t.Errorf("%s: device entry %s names field %q, which %s does not carry", addr, e.Key, e.Identity["field"], e.Identity["path"])
	}
}
