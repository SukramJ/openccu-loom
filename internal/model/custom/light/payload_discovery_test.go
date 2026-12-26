// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/payload"
)

// discoveryCtx is a minimal stub for [payload.HADiscoveryTopics] used in
// entity-builder smoke tests. It returns stable, testable topic strings.
type discoveryCtx struct{}

func (discoveryCtx) CustomDPStateTopic() string   { return "test/custom/state" }
func (discoveryCtx) CustomDPCommandTopic() string { return "test/custom/state/set" }

// ServiceMethodCommandTopic is what the render context builds on its own out
// of [discoveryCtx.CustomDPCommandTopic]; it is spelled here so an assertion
// can name a method topic without repeating the join.
func (c discoveryCtx) ServiceMethodCommandTopic(method string) string {
	return c.CustomDPCommandTopic() + "/" + method
}

func (discoveryCtx) WireParameterCommandTopic(channelAddress, parameter string) string {
	if channelAddress == "" {
		return "test/" + parameter + "/set"
	}
	return "test/" + channelAddress + "/" + parameter + "/set"
}

func (discoveryCtx) WireParameterStateTopic(channelAddress, parameter string) string {
	if channelAddress == "" {
		return "test/" + parameter
	}
	return "test/" + channelAddress + "/" + parameter
}

func (discoveryCtx) DeviceAvailabilityTopic() string { return "test/availability" }
func (discoveryCtx) ConnectedTopic() string          { return "test/bridge/status" }

// compile-time check: discoveryCtx satisfies payload.HADiscoveryTopics.
var _ payload.HADiscoveryTopics = discoveryCtx{}

// --- Light ---

func TestLightHADiscoveryPayload_NilReceiverReturnsNil(t *testing.T) {
	t.Parallel()
	var l *Light
	comp, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})
	if comp != "" || body != nil {
		t.Fatalf("nil receiver: want (\"\", nil), got (%q, %v)", comp, body)
	}
}

func TestLightHADiscoveryPayload_Component(t *testing.T) {
	t.Parallel()
	l, _ := newLightRig(t, "HmIP-BDT:4", &stubWriter{}, custom.LightCapabilities{Dimmable: true})
	comp, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})
	if comp != "light" {
		t.Fatalf("component = %q, want %q", comp, "light")
	}
	if body == nil {
		t.Fatal("body must not be nil")
	}
}

// TestLightDimmableHASchemaJSON pins the JSON-Schema mode fields for a
// plain dimmable light: schema, state/command topics, supported_color_modes,
// brightness_scale, optimistic, flash.
func TestLightDimmableHASchemaJSON(t *testing.T) {
	t.Parallel()
	l, _ := newLightRig(t, "HmIP-BDT:4", &stubWriter{}, custom.LightCapabilities{Dimmable: true})
	ctx := discoveryCtx{}
	comp, body := haEntity(t, l.HADiscoveryEntity(), ctx)

	if comp != "light" {
		t.Fatalf("component = %q, want %q", comp, "light")
	}
	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	if v, _ := body["state_topic"].(string); v != ctx.CustomDPStateTopic() {
		t.Errorf("state_topic = %q, want %q", v, ctx.CustomDPStateTopic())
	}
	wantCmd := ctx.ServiceMethodCommandTopic("set_level")
	if v, _ := body["command_topic"].(string); v != wantCmd {
		t.Errorf("command_topic = %q, want %q", v, wantCmd)
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "brightness" {
		t.Errorf("supported_color_modes = %v, want [brightness]", modes)
	}
	if v, _ := body["brightness"].(bool); !v {
		t.Error("brightness must be true for dimmable light")
	}
	if v := haNum(t, body, "brightness_scale"); v != 255 {
		t.Errorf("brightness_scale = %v, want 255", v)
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
	// Old per-attribute topics must not appear in JSON-Schema mode.
	for _, forbidden := range []string{"brightness_state_topic", "brightness_command_topic"} {
		if _, ok := body[forbidden]; ok {
			t.Errorf("JSON-Schema mode must not expose old-style key %q", forbidden)
		}
	}
}

// TestLightDimmableTransitionHASchemaJSON verifies that transition: true
// appears when Capabilities.Transition is set.
func TestLightDimmableTransitionHASchemaJSON(t *testing.T) {
	t.Parallel()
	l, _ := newLightRig(t, "HmIP-BDT:4", &stubWriter{}, custom.LightCapabilities{Dimmable: true, Transition: true})
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})
	if v, _ := body["transition"].(bool); !v {
		t.Error("transition must be true when Capabilities.Transition is set")
	}
}

// TestLightDimmableNoTransitionHASchemaJSON verifies that transition is
// stated false when the light cannot ramp. Left out, Home Assistant's
// JSON-schema light defaults it to true and sends a transition the light
// refuses.
func TestLightDimmableNoTransitionHASchemaJSON(t *testing.T) {
	t.Parallel()
	l, _ := newLightRig(t, "HmIP-BDT:4", &stubWriter{}, custom.LightCapabilities{Dimmable: true})
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})
	if v, ok := body["transition"].(bool); !ok || v {
		t.Errorf("transition = %v, want an explicit false when the light has no ramp", body["transition"])
	}
}

// TestLightNonDimmableHASchemaJSON pins JSON-Schema fields for a non-dimmable light.
func TestLightNonDimmableHASchemaJSON(t *testing.T) {
	t.Parallel()
	l, _ := newLightRig(t, "HM-LC-Sw:1", &stubWriter{}, custom.LightCapabilities{Dimmable: false})
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	for _, key := range []string{"state_topic", "command_topic"} {
		if _, ok := body[key]; !ok {
			t.Errorf("missing required non-dimmable key %q", key)
		}
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "onoff" {
		t.Errorf("supported_color_modes = %v, want [onoff]", modes)
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
	// brightness must not appear for non-dimmable.
	if _, ok := body["brightness"]; ok {
		t.Error("non-dimmable light must not expose brightness")
	}
}

// --- ColorLight ---

func TestColorLightHADiscoveryPayload_NilReceiverReturnsNil(t *testing.T) {
	t.Parallel()
	var l *ColorLight
	comp, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})
	if comp != "" || body != nil {
		t.Fatalf("nil receiver: want (\"\", nil), got (%q, %v)", comp, body)
	}
}

// TestColorLightHASchemaJSON pins JSON-Schema fields for a ColorLight.
func TestColorLightHASchemaJSON(t *testing.T) {
	t.Parallel()
	ch := newColorRig(t, "HmIP-RGBW:3", &colorStubWriter{}, custom.LightCapabilities{SupportsColor: true, Dimmable: true})
	l := NewColorLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{SupportsColor: true, Dimmable: true},
	})
	ctx := discoveryCtx{}
	comp, body := haEntity(t, l.HADiscoveryEntity(), ctx)
	if comp != "light" {
		t.Fatalf("component = %q, want %q", comp, "light")
	}
	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "hs" {
		t.Errorf("supported_color_modes = %v, want [hs]", modes)
	}
	// `hs` is deliberately absent. Home Assistant's json light schema
	// declares no such key: colour support is announced through
	// supported_color_modes alone, and an unknown key is dropped on receipt.
	if _, present := body["hs"]; present {
		t.Error("hs is not a key the json light schema declares")
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
	// Old per-attribute HS topics must not appear.
	for _, forbidden := range []string{"hs_state_topic", "hs_command_topic", "hs_value_template"} {
		if _, ok := body[forbidden]; ok {
			t.Errorf("JSON-Schema mode must not expose old-style key %q", forbidden)
		}
	}
	// Single command_topic must point to set_level (JSON-Schema: all commands go there).
	wantCmd := ctx.ServiceMethodCommandTopic("set_level")
	if v, _ := body["command_topic"].(string); v != wantCmd {
		t.Errorf("command_topic = %q, want %q", v, wantCmd)
	}
}

// --- ColorTempLight ---

// TestColorTempLightHASchemaJSON pins JSON-Schema fields for a ColorTempLight.
func TestColorTempLightHASchemaJSON(t *testing.T) {
	t.Parallel()
	ch := newColorTempRig(t, "HmIP-SCTH230:1", &stubWriter{}, custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true}, 2700, 6500)
	l := NewColorTempLight(Config{
		Channel:      ch,
		Writer:       &stubWriter{},
		Capabilities: custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true},
	}, 2700, 6500)
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "color_temp" {
		t.Errorf("supported_color_modes = %v, want [color_temp]", modes)
	}
	if v, _ := body["color_temp_kelvin"].(bool); !v {
		t.Error("color_temp_kelvin must be true")
	}
	if v := haNum(t, body, "min_kelvin"); v != 2700 {
		t.Errorf("min_kelvin = %v, want 2700", v)
	}
	if v := haNum(t, body, "max_kelvin"); v != 6500 {
		t.Errorf("max_kelvin = %v, want 6500", v)
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
	// Old per-attribute color-temp topics must not appear.
	for _, forbidden := range []string{"color_temp_state_topic", "color_temp_command_topic", "color_temp_value_template"} {
		if _, ok := body[forbidden]; ok {
			t.Errorf("JSON-Schema mode must not expose old-style key %q", forbidden)
		}
	}
}

// TestColorTempLightMinMaxMireds verifies that HADiscoveryPayload emits
// min_mireds and max_mireds derived from kelvin hardware limits.
func TestColorTempLightMinMaxMireds(t *testing.T) {
	t.Parallel()
	// min_kelvin=2000 → max_mireds=500, max_kelvin=6536 → min_mireds=152
	ch := newColorTempRig(t, "HmIP-SCTH230:1", &stubWriter{}, custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true}, 2000, 6536)
	l := NewColorTempLight(Config{
		Channel:      ch,
		Writer:       &stubWriter{},
		Capabilities: custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true},
	}, 2000, 6536)
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	minMireds := haNum(t, body, "min_mireds")
	maxMireds := haNum(t, body, "max_mireds")
	// min_mireds = 1e6 / max_kelvin (6536K) = 152
	if minMireds != 152 {
		t.Errorf("min_mireds = %v, want 152 (1e6/6536)", minMireds)
	}
	// max_mireds = 1e6 / min_kelvin (2000K) = 500
	if maxMireds != 500 {
		t.Errorf("max_mireds = %v, want 500 (1e6/2000)", maxMireds)
	}
}

// TestColorTempLightMinMaxMireds_FallbackWhenZeroKelvin verifies the
// fallback to 153 and 500 mireds when the kelvin limits are zero. The
// reference has the same two constants (model/custom/light.py).
func TestColorTempLightMinMaxMireds_FallbackWhenZeroKelvin(t *testing.T) {
	t.Parallel()
	l := &ColorTempLight{} // zero MinKelvin/MaxKelvin
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	minMireds := haNum(t, body, "min_mireds")
	maxMireds := haNum(t, body, "max_mireds")
	if minMireds != 153 {
		t.Errorf("min_mireds fallback = %v, want 153", minMireds)
	}
	if maxMireds != 500 {
		t.Errorf("max_mireds fallback = %v, want 500", maxMireds)
	}
}

// --- EffectLight ---

// TestEffectLightHASchemaJSON pins JSON-Schema fields for an EffectLight.
func TestEffectLightHASchemaJSON(t *testing.T) {
	t.Parallel()
	ch := newEffectRig(t, "HmIP-MP3P:2", &colorStubWriter{}, custom.LightCapabilities{SupportsColor: true, SupportsEffects: true, Dimmable: true})
	l := NewEffectLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{SupportsColor: true, SupportsEffects: true, Dimmable: true},
	})
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "hs" {
		t.Errorf("supported_color_modes = %v, want [hs]", modes)
	}
	if v, _ := body["effect"].(bool); !v {
		t.Error("effect must be true for EffectLight")
	}
	if _, ok := body["effect_list"]; !ok {
		t.Error("effect_list must be present for EffectLight")
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
	// Old per-attribute effect topics must not appear.
	for _, forbidden := range []string{"effect_state_topic", "effect_command_topic", "effect_value_template"} {
		if _, ok := body[forbidden]; ok {
			t.Errorf("JSON-Schema mode must not expose old-style key %q", forbidden)
		}
	}
}

// --- DRGDaliLight ---

// TestDRGDaliLightHASchemaJSON pins JSON-Schema fields for a DRGDaliLight.
func TestDRGDaliLightHASchemaJSON(t *testing.T) {
	t.Parallel()
	ch := newColorTempRig(t, "HmIP-DRG-DALI:1", &stubWriter{}, custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true}, 2700, 6500)
	l := NewDRGDaliLight(Config{
		Channel:      ch,
		Writer:       &stubWriter{},
		Capabilities: custom.LightCapabilities{Dimmable: true, SupportsColorTemp: true},
	}, 2700, 6500)
	_, body := haEntity(t, l.HADiscoveryEntity(), discoveryCtx{})

	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "color_temp" {
		t.Errorf("supported_color_modes = %v, want [color_temp]", modes)
	}
	if v, _ := body["color_temp_kelvin"].(bool); !v {
		t.Error("color_temp_kelvin must be true for DRGDaliLight")
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
}

// --- RGBWLight ---

// TestRGBWLightHASchemaJSON_RGBMode pins JSON-Schema fields when RGBWLight
// is in RGB mode.
func TestRGBWLightHASchemaJSON_RGBMode(t *testing.T) {
	t.Parallel()
	ch := newRGBWRig(t, "HmIP-RGBW:1", &colorStubWriter{}, custom.LightCapabilities{SupportsColor: true, Dimmable: true})
	r := NewRGBWLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{SupportsColor: true, Dimmable: true},
	})
	r.recordMode("RGB")
	_, body := haEntity(t, r.HADiscoveryEntity(), discoveryCtx{})

	if v, _ := body["schema"].(string); v != "json" {
		t.Errorf("schema = %q, want %q", v, "json")
	}
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "hs" {
		t.Errorf("RGB mode: supported_color_modes = %v, want [hs]", modes)
	}
	if v, _ := body["optimistic"].(bool); v {
		t.Error("optimistic must be false")
	}
	if v, _ := body["flash"].(bool); v {
		t.Error("flash must be false")
	}
}

// TestRGBWLightHASchemaJSON_RGBWMode pins supported_color_modes for RGBW mode.
func TestRGBWLightHASchemaJSON_RGBWMode(t *testing.T) {
	t.Parallel()
	ch := newRGBWRig(t, "HmIP-RGBW:1", &colorStubWriter{}, custom.LightCapabilities{SupportsColor: true, SupportsColorTemp: true, Dimmable: true})
	r := NewRGBWLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{SupportsColor: true, SupportsColorTemp: true, Dimmable: true},
	})
	r.recordMode("RGBW")
	_, body := haEntity(t, r.HADiscoveryEntity(), discoveryCtx{})

	// RGBW mode advertises hs colour only — HA colour modes are mutually
	// exclusive and the reference has_color_temperature is TUNABLE_WHITE-only,
	// so colour temperature is not offered in RGBW mode even though the wire
	// profile carries a KELVIN field.
	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "hs" {
		t.Fatalf("RGBW mode: supported_color_modes = %v, want [hs]", modes)
	}
	if _, ok := body["color_temp_kelvin"]; ok {
		t.Error("color_temp_kelvin must not be present in RGBW mode")
	}
}

// TestRGBWLightHASchemaJSON_TunableWhiteMode pins supported_color_modes for
// tunable white mode.
func TestRGBWLightHASchemaJSON_TunableWhiteMode(t *testing.T) {
	t.Parallel()
	ch := newRGBWRig(t, "HmIP-RGBW:1", &colorStubWriter{}, custom.LightCapabilities{SupportsColorTemp: true, Dimmable: true})
	r := NewRGBWLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{SupportsColorTemp: true, Dimmable: true},
	})
	r.recordMode("2_TUNABLE_WHITE")
	_, body := haEntity(t, r.HADiscoveryEntity(), discoveryCtx{})

	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "color_temp" {
		t.Errorf("tunable white: supported_color_modes = %v, want [color_temp]", modes)
	}
	// `hs` is absent here as it is everywhere: the json light schema has
	// no such key.
	if _, ok := body["hs"]; ok {
		t.Error("hs flag must not be present")
	}
}

// TestRGBWLightHASchemaJSON_PWMMode pins supported_color_modes for PWM mode.
func TestRGBWLightHASchemaJSON_PWMMode(t *testing.T) {
	t.Parallel()
	ch := newRGBWRig(t, "HmIP-RGBW:1", &colorStubWriter{}, custom.LightCapabilities{Dimmable: true})
	r := NewRGBWLight(Config{
		Channel:      ch,
		Writer:       &colorStubWriter{},
		Capabilities: custom.LightCapabilities{Dimmable: true},
	})
	r.recordMode("4_PWM")
	_, body := haEntity(t, r.HADiscoveryEntity(), discoveryCtx{})

	modes := haStrings(t, body, "supported_color_modes")
	if len(modes) != 1 || modes[0] != "brightness" {
		t.Errorf("PWM mode: supported_color_modes = %v, want [brightness]", modes)
	}
}
