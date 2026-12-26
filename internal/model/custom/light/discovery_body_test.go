// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"encoding/json"
	"testing"

	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"

	"github.com/SukramJ/openccu-loom/internal/payload"
)

// haBody flattens a typed discovery component into the object Home Assistant
// receives, and returns it in the shape the assertions below were written
// against.
//
// The tests keep asserting on the flat body on purpose: that is what goes on
// the wire, so a typed field that stops reaching it — a wrong `json` tag, a
// zero value swallowed by omitempty — still fails a test. Asserting on the
// struct fields instead would pass in exactly that case.
func haBody(t *testing.T, comp hadiscovery.Component) (platform string, body map[string]any) {
	t.Helper()
	if comp.Platform == "" {
		return "", nil
	}
	raw, err := json.Marshal(comp)
	if err != nil {
		t.Fatalf("marshal component: %v", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal component: %v", err)
	}
	delete(out, "platform")
	return string(comp.Platform), out
}

// haNum reads a numeric key out of a flattened body.
//
// Numbers come back as float64 because the body is real JSON — the same shape
// Home Assistant receives. Asserting on a Go `int` would be asserting on how
// the body happened to be built, which is exactly what the typed builders
// changed and what the wire never saw: an int 100 and a float64 100 both
// marshal to `100`.
func haNum(t *testing.T, body map[string]any, key string) float64 {
	t.Helper()
	v, ok := body[key]
	if !ok {
		t.Fatalf("body has no %q", key)
	}
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("body[%q] = %v (%T), want a number", key, v, v)
	}
	return n
}

// haStrings reads a string list out of a flattened body.
//
// A JSON array decodes to []any, not []string — the same reason haNum exists.
// Asserting on the Go slice type would be asserting on how the body happened
// to be built rather than on what Home Assistant receives.
func haStrings(t *testing.T, body map[string]any, key string) []string {
	t.Helper()
	raw, ok := body[key]
	if !ok {
		t.Fatalf("body has no %q", key)
	}
	list, ok := raw.([]any)
	if !ok {
		t.Fatalf("body[%q] = %v (%T), want a list", key, raw, raw)
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("body[%q] contains %v (%T), want strings", key, v, v)
		}
		out = append(out, s)
	}
	return out
}

// haTestDevice is the placeholder identity [hadiscovery.RenderComponent]
// insists on. Nothing it carries reaches an assertion: [haComponent] strips
// the frame again.
var haTestDevice = &hamodel.Device{
	Identity: hamodel.Identity{IDs: []hamodel.Identifier{{Value: "test"}}},
}

// haComponent renders a custom data point's entity the way the bridge does,
// with the bridge's frame stripped off again.
//
// A model-side test asserts on what the data point itself contributes — its
// platform, its description and its platform vocabulary. The unique id, the
// availability list, the device block and the entity-id seed are all derived
// by the bridge from the channel event, which this package has none of, and
// they are pinned where they are produced: the golden payloads in
// internal/north/mqtt/testdata.
//
// [hadiscovery.RawEncoding] is not a preference. A custom data point's
// aggregate carries a curated document, not the `{"value": …}` envelope the
// per-parameter plane publishes, so every field names its own template; the
// envelope default would project one onto entities that publish none.
func haComponent(t *testing.T, e hamodel.Entity, topics payload.HADiscoveryTopics) hadiscovery.Component {
	t.Helper()
	if e == nil {
		return hadiscovery.Component{}
	}
	comp, err := hadiscovery.RenderComponent(
		hadiscovery.StdContext{Layout: payload.SlotLayout{Topics: topics}, Enc: hadiscovery.RawEncoding},
		haTestDevice, e, hadiscovery.Origin{},
	)
	if err != nil {
		t.Fatalf("render entity: %v", err)
	}
	comp.Device, comp.UniqueID, comp.DefaultEntityID = nil, "", ""
	comp.Availability, comp.AvailabilityMode = nil, ""
	return comp
}

// haEntity is [haComponent] flattened by [haBody].
func haEntity(t *testing.T, e hamodel.Entity, topics payload.HADiscoveryTopics) (platform string, body map[string]any) {
	t.Helper()
	return haBody(t, haComponent(t, e, topics))
}
