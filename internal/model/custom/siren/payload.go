// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package siren

import (
	"context"
	"fmt"
	"strings"
	"time"

	hacatalog "sukramj.dev/go-ha-catalog"
	hadiscovery "sukramj.dev/go-hamqtt/discovery"
	hamodel "sukramj.dev/go-hamqtt/model"

	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Compile-time guarantees that the siren-domain custom data points
// satisfy the universal Source contract and the HA-Discovery payload
// builder contract (ADR 0010).
var (
	_ payload.Source                   = (*Siren)(nil)
	_ payload.Source                   = (*SmokeSiren)(nil)
	_ payload.Source                   = (*SoundPlayer)(nil)
	_ payload.HADiscoveryEntityBuilder = (*Siren)(nil)
	_ payload.HADiscoveryEntityBuilder = (*SmokeSiren)(nil)
	_ payload.HADiscoveryEntityBuilder = (*SoundPlayer)(nil)
)

// --- Siren ---

// Info returns identity-level fields for a Siren.
func (s *Siren) Info() payload.InfoPayload {
	if s == nil {
		return nil
	}
	return &payload.SirenInfo{
		Address:  s.Address,
		Key:      s.key.String(),
		Category: "siren",
	}
}

// Config returns the siren capability configuration.
func (s *Siren) Config() payload.ConfigPayload {
	if s == nil {
		return nil
	}
	out := &payload.SirenConfig{
		SupportsAcoustic: s.Capabilities.SupportsAcoustic,
		SupportsOptical:  s.Capabilities.SupportsOptical,
		SupportsDuration: s.Capabilities.SupportsDuration,
	}
	if tones := s.AvailableTones(); len(tones) > 0 {
		out.AvailableTones = tones
	}
	if lights := s.AvailableLights(); len(lights) > 0 {
		out.AvailableLights = lights
	}
	return out
}

// State returns the siren's state object with one key, `state`
// ("on" / "off").
//
// The discovery entity reads it through its state_value_template, which
// renders `state` alone, so further keys would not reach Home Assistant's
// siren. Per-wire acoustic/optical state is visible through the individual
// Generic DPs on their own slot topics.
//
// `state` is always present so the value_template never logs a
// missing-key warning. Defaults to "off" until the first wire event.
func (s *Siren) State() payload.StatePayload {
	if s == nil {
		return nil
	}
	state := "off"
	if active, observed := s.IsActive(); observed && active {
		state = "on"
	}
	return &payload.SirenState{State: state}
}

// commandsOff reports whether a turn_on call carries the off direction.
//
// The discovery entities of [Siren] and [SoundPlayer] point Home Assistant's
// one command_topic at the turn_on method, because the channel has no wire
// STATE parameter both directions could be written to. So both arrive here:
//
//   - under `state` as Home Assistant's MQTT siren publishes them,
//     `{"state": "off"}` and `{"state": "on", "tone": …}`
//     (homeassistant/components/mqtt/siren.py, MqttSiren._async_publish,
//     without a command template);
//   - under `value`, the key a bare `off` payload arrives under.
//
// The words are matched case-insensitively, as the light's set_level matches
// its `state`. A `state` that is neither word is
// [payload.ErrServiceInvalidParam] and not an "on": the caller named a
// direction, and guessing it wrong sounds an alarm. A call without either key
// is a plain turn_on.
func commandsOff(params map[string]any) (bool, error) {
	if raw, ok := params["state"]; ok {
		state, _ := raw.(string)
		switch strings.ToLower(state) {
		case "off":
			return true, nil
		case "on":
			return false, nil
		default:
			return false, fmt.Errorf("%w: \"state\" must be \"on\" or \"off\", got %v",
				payload.ErrServiceInvalidParam, raw)
		}
	}
	value, _ := params["value"].(string)
	return strings.EqualFold(value, "off"), nil
}

// registerSirenServices wires the siren operations (turn_on, turn_off) onto
// the embedded ServiceRegistry. The turn_on handler also serves the off
// direction, see [commandsOff].
func (s *Siren) registerSirenServices() {
	s.RegisterService("turn_on", func(ctx context.Context, params map[string]any, priority hmenum.CommandPriority) error {
		off, err := commandsOff(params)
		if err != nil {
			return err
		}
		if off {
			return s.TurnOff(ctx, priority)
		}
		cfg := OnConfig{}
		// One reader for both planes — see [ParseOnDuration]. It used to
		// disagree with the invoke plane on the unit of a bare number, and
		// to drop a value it could not parse.
		dur, ok, err := ParseOnDuration(params)
		if err != nil {
			return err
		}
		if ok {
			cfg.Duration = dur
		}
		// `tone` is what Home Assistant's MQTT siren sends back for the
		// entry the operator picked out of `available_tones`. The
		// handler read only the domain name, so every tone chosen in HA
		// was dropped and the siren fired with its default — which, on
		// an HmIP-ASIR, is the label that silences it. The domain name
		// keeps precedence: it is what the REST and WebSocket surfaces
		// send, and an automation written against it must not change
		// meaning.
		if v, err := payload.ParamString(params, "acoustic_selection"); err == nil {
			cfg.AcousticSelection = &v
		} else if v, err := payload.ParamString(params, "tone"); err == nil {
			cfg.AcousticSelection = &v
		}
		if v, err := payload.ParamString(params, "optical_selection"); err == nil {
			cfg.OpticalSelection = &v
		}
		return s.TurnOn(ctx, cfg, priority)
	})
	s.RegisterService("turn_off", func(ctx context.Context, _ map[string]any, priority hmenum.CommandPriority) error {
		return s.TurnOff(ctx, priority)
	})
}

// --- SmokeSiren ---

// Info returns identity-level fields for a SmokeSiren.
func (s *SmokeSiren) Info() payload.InfoPayload {
	if s == nil {
		return nil
	}
	return &payload.SmokeSirenInfo{
		Address:  s.Address,
		Key:      s.key.String(),
		Category: "siren",
		Kind:     "smoke",
	}
}

// Config returns the smoke siren static configuration.
func (s *SmokeSiren) Config() payload.ConfigPayload {
	if s == nil {
		return nil
	}
	return &payload.SmokeSirenConfig{
		Kind: "smoke",
	}
}

// State returns the smoke siren's state object with one key, `state`
// ("on" / "off") — see [Siren.State] for why there are no others. The
// distinction between a local, a relayed and a commanded alarm stays
// available on the per-wire-parameter Generic DP
// (SMOKE_DETECTOR_ALARM_STATUS publishes on its own slot topic).
//
// `state` defaults to "off" until the first wire event arrives so
// HA's value_template doesn't log warnings on retained-state
// rebroadcasts before the CCU has reported the actual state.
func (s *SmokeSiren) State() payload.StatePayload {
	if s == nil {
		return nil
	}
	state := "off"
	if st, ok := s.Status(); ok && st != SmokeStatusIdleOff && st != "" {
		state = "on"
	}
	return &payload.SmokeSirenState{State: state}
}

// sirenEntity is a siren on the shared model plus the one command shape the
// model cannot express: HA's siren platform sends payload_on and payload_off
// to one command_topic, and the sirens whose write is a named action declare
// more than one method — so the render pipeline cannot pick it on its own.
type sirenEntity struct {
	payload.CustomEntity

	// method is the named action the command topic points at, empty for a
	// siren whose command is a wire-parameter binding.
	method string
}

// BuildDiscovery implements [hadiscovery.Builder].
func (e *sirenEntity) BuildDiscovery(ctx hadiscovery.Context, comp *hadiscovery.Component) error {
	if err := e.CustomEntity.BuildDiscovery(ctx, comp); err != nil {
		return err
	}
	if e.method != "" {
		comp.CommandTopic = e.MethodTopic(ctx, e.method)
	}
	return nil
}

// sirenDescription is what every siren on this plane says about itself: it
// confirms from the aggregate rather than assuming a command took effect.
//
// The state itself is read through the platform's own state_value_template
// (see [hadiscovery.SirenFields]), not through the description's — HA's siren
// schema declares both keys and reads the platform one.
func sirenDescription() hamodel.Description {
	return hamodel.Description{Optimistic: new(false)}
}

// HADiscoveryEntity describes the siren on the shared model. HA's siren
// platform uses a single command_topic for both directions, and the entity
// points it at the turn_on method, whose handler reads the direction out of
// the JSON object the platform publishes (see [commandsOff]). That avoids a
// write to a STATE wire parameter the channel does not have. The entity names
// no command template: the object is what carries the chosen tone and the
// duration.
//
// Per ADR 0010: capabilities come from ConfigPayload.
func (s *Siren) HADiscoveryEntity() hamodel.Entity {
	if s == nil {
		return nil
	}
	// Capabilities from ConfigPayload.
	cfg, _ := s.Config().(*payload.SirenConfig)
	supportDuration := false
	if cfg != nil {
		supportDuration = cfg.SupportsDuration
	}
	fields := hadiscovery.SirenFields{
		// One command_topic for both directions.
		PayloadOn:  "on",
		PayloadOff: "off",
		// State from the channel's aggregate — the StatePayload publishes
		// `{"state": "on"|"off"}` and the template renders the value.
		StateValueTemplate: "{{ value_json.val.state }}",
		StateOn:            "on",
		StateOff:           "off",
		SupportDuration:    new(supportDuration),
		// SupportsVolumeSet from the capability struct, not a constant.
		SupportVolumeSet: new(s.Capabilities.SupportsVolumeSet),
	}
	if cfg != nil && len(cfg.AvailableTones) > 0 {
		fields.AvailableTones = cfg.AvailableTones
	}
	return &sirenEntity{
		EntityKey:      s.TopicSlot().Parameter,
		EntityPlatform: hacatalog.PlatformSiren,
		Description:    sirenDescription(),
		Binds: []hamodel.Binding{{
			Role: hamodel.RoleState, Mode: hamodel.Read,
			Slot: payload.CustomSlot(s.TopicSlot()),
		}},
		Fields: fields,
		method: "turn_on",
	}
}

// HADiscoveryEntity describes a SmokeSiren on the shared model. HmIP-SWSD is
// *not* a passive sensor — it can be triggered by writing the
// SMOKE_DETECTOR_COMMAND parameter. HA logs `required key not provided @
// data['command_topic']` when no command topic is emitted, so the command
// binds to SMOKE_DETECTOR_COMMAND and the two payloads are the device's own
// wire enum values:
//
//	payload_on  = INTRUSION_ALARM       (raises the alarm sound)
//	payload_off = INTRUSION_ALARM_OFF   (silences it)
//
// The command topic is a wire parameter's, which takes the enum value and no
// JSON object. The command template therefore reduces Home Assistant's
// publish to the payload itself: `value` is payload_on or payload_off, and
// the platform renders command_template for the off direction as well when no
// command_off_template is named (homeassistant/components/mqtt/siren.py,
// MqttSiren._setup_from_config).
//
// The state template translates the StatePayload back into HA's own tokens so
// the two-way binding works without a separate state DP.
func (s *SmokeSiren) HADiscoveryEntity() hamodel.Entity {
	if s == nil {
		return nil
	}
	desc := sirenDescription()
	desc.CommandTemplate = "{{ value }}"
	return &payload.CustomEntity{
		EntityKey:      s.TopicSlot().Parameter,
		EntityPlatform: hacatalog.PlatformSiren,
		Description:    desc,
		Binds: []hamodel.Binding{
			{
				Role: hamodel.RoleState, Mode: hamodel.Read,
				Slot: payload.CustomSlot(s.TopicSlot()),
			},
			{
				Role: hamodel.RoleCommand, Mode: hamodel.Write,
				Slot: payload.WireSlot("SMOKE_DETECTOR_COMMAND"),
			},
		},
		Fields: hadiscovery.SirenFields{
			PayloadOn:          "INTRUSION_ALARM",
			PayloadOff:         "INTRUSION_ALARM_OFF",
			StateValueTemplate: "{{ value_json.val.state }}",
			StateOn:            "on",
			StateOff:           "off",
			SupportDuration:    new(false),
			SupportVolumeSet:   new(false),
		},
	}
}

// HADiscoveryEntity describes a SoundPlayer on the shared model. Same
// single command topic as [Siren.HADiscoveryEntity]: it is the turn_on
// method's, whose handler reads the direction (see [commandsOff]), avoiding a
// write to a STATE wire parameter the channel does not have.
func (sp *SoundPlayer) HADiscoveryEntity() hamodel.Entity {
	if sp == nil {
		return nil
	}
	fields := hadiscovery.SirenFields{
		// One command_topic for both directions.
		PayloadOn:  "on",
		PayloadOff: "off",
		// State from the aggregate, as on [Siren.HADiscoveryEntity].
		StateValueTemplate: "{{ value_json.val.state }}",
		StateOn:            "on",
		StateOff:           "off",
		SupportDuration:    new(true),
		SupportVolumeSet:   new(false),
	}
	// Available soundfiles as tones when present.
	if cfg, _ := sp.Config().(*payload.SoundPlayerConfig); cfg != nil && len(cfg.AvailableSoundfiles) > 0 {
		fields.AvailableTones = cfg.AvailableSoundfiles
	}
	return &sirenEntity{
		EntityKey:      sp.TopicSlot().Parameter,
		EntityPlatform: hacatalog.PlatformSiren,
		Description:    sirenDescription(),
		Binds: []hamodel.Binding{{
			Role: hamodel.RoleState, Mode: hamodel.Read,
			Slot: payload.CustomSlot(sp.TopicSlot()),
		}},
		Fields: fields,
		method: "turn_on",
	}
}

// registerSmokeSirenServices wires the smoke siren operations onto the
// embedded ServiceRegistry.
func (s *SmokeSiren) registerSmokeSirenServices() {
	s.RegisterService("turn_on", func(ctx context.Context, _ map[string]any, priority hmenum.CommandPriority) error {
		return s.TurnOn(ctx, priority)
	})
	s.RegisterService("turn_off", func(ctx context.Context, _ map[string]any, priority hmenum.CommandPriority) error {
		return s.TurnOff(ctx, priority)
	})
}

// --- SoundPlayer ---

// Info returns identity-level fields for a SoundPlayer.
func (sp *SoundPlayer) Info() payload.InfoPayload {
	if sp == nil {
		return nil
	}
	return &payload.SoundPlayerInfo{
		Address:  sp.Address,
		Key:      sp.key.String(),
		Category: "siren",
		Kind:     "sound_player",
	}
}

// Config returns the sound player capability configuration.
func (sp *SoundPlayer) Config() payload.ConfigPayload {
	if sp == nil {
		return nil
	}
	out := &payload.SoundPlayerConfig{
		SupportsAcoustic: sp.Capabilities.SupportsAcoustic,
		SupportsOptical:  sp.Capabilities.SupportsOptical,
		SupportsDuration: sp.Capabilities.SupportsDuration,
	}
	if sf := sp.AvailableSoundfiles(); len(sf) > 0 {
		out.AvailableSoundfiles = sf
	}
	if rep := sp.AvailableRepetitions(); len(rep) > 0 {
		out.AvailableRepetitions = rep
	}
	return out
}

// State returns the sound player's state object with one key, `state`
// ("on" / "off") — see [Siren.State] for why there are no others. The
// selected sound file and the activity are available via the
// per-wire-parameter Generic DPs.
//
// Defaults to "off" until the first wire event arrives.
func (sp *SoundPlayer) State() payload.StatePayload {
	if sp == nil {
		return nil
	}
	state := "off"
	if playing, observed := sp.IsPlaying(); observed && playing {
		state = "on"
	}
	return &payload.SoundPlayerState{State: state}
}

// registerSoundPlayerServices wires the sound player operations onto the
// embedded ServiceRegistry.
//
// The turn_on handler also serves the off direction, as on
// [Siren.registerSirenServices].
func (sp *SoundPlayer) registerSoundPlayerServices() {
	sp.RegisterService("turn_on", func(ctx context.Context, params map[string]any, priority hmenum.CommandPriority) error {
		off, err := commandsOff(params)
		if err != nil {
			return err
		}
		if off {
			return sp.TurnOff(ctx, priority)
		}
		cfg := PlayConfig{RepetitionsIndex: RepetitionsIndexNotSet}
		if idx, err := payload.ParamInt32(params, "soundfile_index"); err == nil {
			cfg.SoundfileIndex = int(idx)
		} else if label, err := payload.ParamString(params, "tone"); err == nil {
			// The player advertises its soundfiles as `available_tones`,
			// so HA returns the chosen one by label while the handler
			// expected an index — the choice never reached the device.
			// The label travels verbatim: it is the only form the
			// device's non-numbered entries (INTERNAL_SOUNDFILE,
			// RANDOM_SOUNDFILE) have, and PlaySound rejects a label the
			// device does not offer rather than dropping the parameter
			// and playing whatever was selected before.
			cfg.SoundfileLabel = label
		}
		if v, err := payload.ParamFloat64(params, "volume"); err == nil {
			cfg.Volume = v
		} else if v, err := payload.ParamFloat64(params, "volume_level"); err == nil {
			// The name Home Assistant's MQTT siren uses for the same thing.
			// The discovery entity does not advertise it
			// (support_volume_set is false).
			cfg.Volume = v
		}
		if d, err := payload.ParamFloat64(params, "duration"); err == nil {
			cfg.Duration = time.Duration(d * float64(time.Second))
		}
		// The fade-in takes the key every custom data point takes a
		// transition under; a value the player could not run is refused.
		transition, err := payload.ParamTransition(params)
		if err != nil {
			return err
		}
		if transition != nil {
			cfg.RampTime = *transition
		}
		if idx, err := payload.ParamInt32(params, "repetitions_index"); err == nil {
			cfg.RepetitionsIndex = int(idx)
		}
		return sp.PlaySound(ctx, cfg, priority)
	})
	sp.RegisterService("turn_off", func(ctx context.Context, _ map[string]any, priority hmenum.CommandPriority) error {
		return sp.TurnOff(ctx, priority)
	})
}

// LocalisableSelections implements [payload.LocalisableSelections]: the
// tone list a siren advertises is the VALUE_LIST of its acoustic-alarm
// selection, and Home Assistant returns the operator's pick as `tone`.
func (s *Siren) LocalisableSelections() []payload.LocalisableSelection {
	if s == nil || len(s.AvailableTones()) == 0 {
		return nil
	}
	return []payload.LocalisableSelection{{
		BodyKey:   "available_tones",
		ArgKey:    "tone",
		Parameter: string(hmenum.ParameterAcousticAlarmSelection),
	}}
}

// LocalisableSelections implements [payload.LocalisableSelections]. The
// player advertises its soundfiles as tones, so the same field carries a
// different parameter's VALUE_LIST.
func (sp *SoundPlayer) LocalisableSelections() []payload.LocalisableSelection {
	if sp == nil || len(sp.AvailableSoundfiles()) == 0 {
		return nil
	}
	return []payload.LocalisableSelection{{
		BodyKey:   "available_tones",
		ArgKey:    "tone",
		Parameter: string(hmenum.ParameterSoundfile),
	}}
}
