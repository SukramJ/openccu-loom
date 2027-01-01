// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package siren

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"thingfabric.dev/go-fabric/datatype"

	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"

	"thingfabric.dev/go-fabric/cluster/onoff"
	"thingfabric.dev/go-fabric/cluster/spec"
	levelcontroldef "thingfabric.dev/go-fabric/cluster/spec/levelcontrol"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// newSpeakerRig builds a SoundPlayer whose DIRECTION and LEVEL are real data
// points, so the Speaker projection reads observed wire values rather than
// zero values.
func newSpeakerRig(t *testing.T) (*SoundPlayer, *generic.Sensor[int32], *generic.Float, *stubWriter) {
	t.Helper()
	w := &stubWriter{}
	d := device.New(device.Config{InterfaceID: "HmIP-RF", Address: "MP3PSPK"})
	ch := d.AddChannel("MP3PSPK:2", 2, "SOUND_PLAYER", hmenum.ParamsetKeyValues)
	direction := attachEnumSensor(ch, hmenum.ParameterDirection, []string{"NONE", "UP", "DOWN"})
	level := generic.NewFloat(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: ch.Address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterLevel),
		},
		Writer: w,
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeFloat,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent | hmenum.OperationsWrite,
			Min:        json.RawMessage("0.0"),
			Max:        json.RawMessage("1.0"),
		},
	})
	ch.Put(level)
	sp := NewSoundPlayer(SoundPlayerConfig{Channel: ch, Writer: w})
	return sp, direction, level, w
}

func speakerServers(t *testing.T, sp *SoundPlayer) (onOff *onoff.Server, level interfaces.MatterClusterServer) {
	t.Helper()
	servers := matterServers(t, sp)
	if len(servers) != 2 {
		t.Fatalf("the device carries %d servers, want 2 (OnOff + LevelControl)", len(servers))
	}
	var on *onoff.Server
	var lvl interfaces.MatterClusterServer
	for _, s := range servers {
		switch s.MatterDescribe().ID {
		case onoffdef.ClusterID:
			srv, ok := s.(*onoff.Server)
			if !ok {
				t.Fatalf("Speaker OnOff server is %T, want go-fabric's *onoff.Server", s)
			}
			on = srv
		case levelcontroldef.ClusterID:
			lvl = s
		default:
			t.Fatalf("unexpected cluster 0x%04X on the Speaker endpoint", s.MatterDescribe().ID)
		}
	}
	if on == nil || lvl == nil {
		t.Fatal("Speaker endpoint is missing one of its two mandatory clusters")
	}
	return on, lvl
}

// TestSoundPlayerProjectsSpeakerDeviceType pins the device type and its exact
// cluster set: matter.js speaker.element.ts:18-19 mandates OnOff and
// LevelControl and requires neither Groups nor ScenesManagement.
func TestSoundPlayerProjectsSpeakerDeviceType(t *testing.T) {
	t.Parallel()

	sp, _, _, _ := newSpeakerRig(t)
	if got := sp.MatterDeviceType(); got != 0x0022 {
		t.Errorf("MatterDeviceType() = 0x%04X, want 0x0022 (Speaker)", got)
	}
	speakerServers(t, sp)
}

// TestSoundPlayerOnOffReadsDirection verifies the OnOff attribute is backed by
// a real wire value: DIRECTION UP/DOWN means sound is coming out.
func TestSoundPlayerOnOffReadsDirection(t *testing.T) {
	t.Parallel()

	sp, direction, _, _ := newSpeakerRig(t)
	on, _ := speakerServers(t, sp)

	v, ok := on.MatterRead(context.Background(), onoffdef.AttrOnOff)
	if !ok || v != false {
		t.Fatalf("unobserved OnOff read = (%v, %v), want (false, true)", v, ok)
	}
	fireDirection(t, direction, "UP")
	if v, ok = on.MatterRead(context.Background(), onoffdef.AttrOnOff); !ok || v != true {
		t.Fatalf("OnOff read after DIRECTION=UP = (%v, %v), want (true, true)", v, ok)
	}
	fireDirection(t, direction, "NONE")
	if v, ok = on.MatterRead(context.Background(), onoffdef.AttrOnOff); !ok || v != false {
		t.Fatalf("OnOff read after DIRECTION=NONE = (%v, %v), want (false, true)", v, ok)
	}
}

// TestSoundPlayerOnOffFeatureMapIsEmpty guards the conformance pair: Speaker
// mandates no OnOff feature (speaker.element.ts), so the cluster carries
// OnOff, Off, On and Toggle only — no LT-gated attribute or command beside a
// FeatureMap that does not carry LT.
func TestSoundPlayerOnOffFeatureMapIsEmpty(t *testing.T) {
	t.Parallel()

	sp, _, _, _ := newSpeakerRig(t)
	on, _ := speakerServers(t, sp)

	if fm, ok := on.MatterRead(context.Background(), 0xFFFC); !ok || fm != uint32(0) {
		t.Fatalf("OnOff FeatureMap = (%v, %v), want (0, true)", fm, ok)
	}
	if v, ok := on.MatterRead(context.Background(), 0xFFFD); !ok || v != onoffdef.Definition(interfaces.MatterProfile()).Revision {
		t.Errorf("ClusterRevision = (%v, %v), want (%v, true)", v, ok, onoffdef.Definition(interfaces.MatterProfile()).Revision)
	}
	if got := on.MatterDescribe().Attributes; !slices.Equal(got, []datatype.AttributeID{onoffdef.AttrOnOff}) {
		t.Errorf("MatterAttributes() = %#x, want [0x0000] only", got)
	}
	want := []datatype.CommandID{onoffdef.CmdOff, onoffdef.CmdOn, onoffdef.CmdToggle}
	if got := on.MatterDescribe().AcceptedCommands; !slices.Equal(got, want) {
		t.Errorf("MatterAcceptedCommands() = %#x, want %#x", got, want)
	}
	if _, err := on.MatterInvoke(context.Background(), onoffdef.CmdOnWithTimedOff, nil); err == nil {
		t.Error("OnWithTimedOff succeeded on the Speaker; it is LT-gated and must be rejected")
	}
}

// TestSoundPlayerOnOffServerIsBuiltOnce pins that the projection hands out
// the same two servers on every call, and that both share the player's data
// version tracker.
func TestSoundPlayerOnOffServerIsBuiltOnce(t *testing.T) {
	t.Parallel()

	sp, direction, _, _ := newSpeakerRig(t)
	on, lvl := speakerServers(t, sp)
	again, againLvl := speakerServers(t, sp)
	if again != on || againLvl != lvl {
		t.Fatal("a second MatterDevice call returned different servers; the bridge keeps the ones it serves")
	}
	before := on.MatterDataVersion()
	fireDirection(t, direction, "UP")
	if after := on.MatterDataVersion(); after <= before {
		t.Errorf("OnOff server data version did not advance on a confirmed DIRECTION: before=%d after=%d", before, after)
	}
}

// TestSoundPlayerOnOffConfirmedDirectionReachesTheServerWithoutAWrite pins
// the CCU→Matter direction: a DIRECTION confirmation is stored on the server
// and advances its data version, without a CCU write.
func TestSoundPlayerOnOffConfirmedDirectionReachesTheServerWithoutAWrite(t *testing.T) {
	t.Parallel()

	sp, direction, _, w := newSpeakerRig(t)
	on, _ := speakerServers(t, sp)
	before := on.MatterDataVersion()
	fireDirection(t, direction, "DOWN")
	if v, _ := on.MatterRead(context.Background(), onoffdef.AttrOnOff); v != true {
		t.Fatalf("OnOff after DIRECTION=DOWN = %v, want true", v)
	}
	if after := on.MatterDataVersion(); after == before {
		t.Errorf("data version did not advance on a confirmed change (%d)", after)
	}
	w.mu.Lock()
	n := len(w.calls)
	w.mu.Unlock()
	if n != 0 {
		t.Fatalf("a confirmed CCU update must not write back: %d write(s)", n)
	}
}

// TestSoundPlayerOnOffCommandsReachTheWire proves the OnOff surface is not a
// stand-in: On starts playback and Off silences it, both through the profile's
// own write paths.
func TestSoundPlayerOnOffCommandsReachTheWire(t *testing.T) {
	t.Parallel()

	sp, _, level, w := newSpeakerRig(t)
	on, _ := speakerServers(t, sp)
	ctx := context.Background()

	level.OnEvent(0.75)
	if _, err := on.MatterInvoke(ctx, onoffdef.CmdOn, nil); err != nil {
		t.Fatalf("On: %v", err)
	}
	v, ok := w.has(hmenum.ParameterLevel)
	if !ok {
		t.Fatal("On wrote no LEVEL")
	}
	if got, isFloat := v.(float64); !isFloat || got != 0.75 {
		t.Errorf("On wrote LEVEL=%v, want the observed volume 0.75", v)
	}

	w2 := &stubWriter{}
	sp.writer = w2
	if _, err := on.MatterInvoke(ctx, onoffdef.CmdOff, nil); err != nil {
		t.Fatalf("Off: %v", err)
	}
	if v, ok = w2.has(hmenum.ParameterLevel); !ok || v != float64(0) {
		t.Errorf("Off wrote LEVEL=%v (present=%v), want 0", v, ok)
	}
	if _, ok = w2.has(hmenum.ParameterDurationValue); !ok {
		t.Error("Off wrote no DURATION_VALUE; StopSound must clear the timer with the level")
	}
}

// TestSoundPlayerOnOffAttributeIsReadOnly pins access "R V"
// (matter.js on-off.element.ts:29) — the state moves through commands.
func TestSoundPlayerOnOffAttributeIsReadOnly(t *testing.T) {
	t.Parallel()

	sp, _, _, _ := newSpeakerRig(t)
	on, _ := speakerServers(t, sp)
	if _, err := on.MatterWrite(context.Background(), onoffdef.AttrOnOff, true); err == nil {
		t.Error("write to the OnOff attribute succeeded, want a rejection")
	}
}

// TestSoundPlayerLevelReadsVolume verifies CurrentLevel is the LEVEL knob,
// reported as TLV null until the CCU has confirmed one (quality X).
func TestSoundPlayerLevelReadsVolume(t *testing.T) {
	t.Parallel()

	sp, _, level, _ := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)

	if v, ok := lvl.MatterRead(context.Background(), levelcontroldef.AttrCurrentLevel); !ok || v != nil {
		t.Fatalf("unobserved CurrentLevel = (%v, %v), want (nil, true)", v, ok)
	}
	level.OnEvent(1.0)
	if v, ok := lvl.MatterRead(context.Background(), levelcontroldef.AttrCurrentLevel); !ok || v != levelcontroldef.LevelMax {
		t.Fatalf("CurrentLevel at LEVEL=1.0 = (%v, %v), want (%d, true)", v, ok, levelcontroldef.LevelMax)
	}
}

// TestSoundPlayerMoveToLevelIsGatedWhileSilent pins the ExecuteIfOff gate: a
// plain MoveToLevel must not touch a silent player, while the WithOnOff
// variant drives it.
func TestSoundPlayerMoveToLevelIsGatedWhileSilent(t *testing.T) {
	t.Parallel()

	sp, direction, _, w := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)
	ctx := context.Background()

	if _, err := lvl.MatterInvoke(ctx, levelcontroldef.CmdMoveToLevel, levelcontroldef.MoveToLevelRequest{Level: 127, TransitionTime: spec.Nullable[uint16]{Null: true}}); err != nil {
		t.Fatalf("MoveToLevel while silent: %v", err)
	}
	if _, ok := w.has(hmenum.ParameterLevel); ok {
		t.Error("plain MoveToLevel wrote LEVEL while the player was silent")
	}

	fireDirection(t, direction, "UP")
	if _, err := lvl.MatterInvoke(ctx, levelcontroldef.CmdMoveToLevel, levelcontroldef.MoveToLevelRequest{Level: levelcontroldef.LevelMax, TransitionTime: spec.Nullable[uint16]{Null: true}}); err != nil {
		t.Fatalf("MoveToLevel while playing: %v", err)
	}
	if v, ok := w.has(hmenum.ParameterLevel); !ok || v != 1.0 {
		t.Errorf("MoveToLevel while playing wrote LEVEL=%v (present=%v), want 1.0", v, ok)
	}
}

// TestSoundPlayerMoveToLevelWithOnOffCouplesSilence pins the coupling: the
// minimum level is silence, so the coupled variant stops the player.
func TestSoundPlayerMoveToLevelWithOnOffCouplesSilence(t *testing.T) {
	t.Parallel()

	sp, _, _, w := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)
	ctx := context.Background()

	if _, err := lvl.MatterInvoke(ctx, levelcontroldef.CmdMoveToLevelWithOnOff, levelcontroldef.MoveToLevelWithOnOffRequest{Level: levelcontroldef.LevelMin, TransitionTime: spec.Nullable[uint16]{Null: true}}); err != nil {
		t.Fatalf("MoveToLevelWithOnOff(0): %v", err)
	}
	if v, ok := w.has(hmenum.ParameterLevel); !ok || v != float64(0) {
		t.Errorf("MoveToLevelWithOnOff(0) wrote LEVEL=%v (present=%v), want 0", v, ok)
	}
	if _, ok := w.has(hmenum.ParameterDurationValue); !ok {
		t.Error("MoveToLevelWithOnOff(0) must stop the player, not only lower the volume")
	}
}

// TestSoundPlayerMoveToLevelWithOnOffStartsAtVolume pins the switch-on half
// of the coupling: a silent player is started at the target volume by the
// profile's play path (LEVEL written, playback started), not switched on
// first and turned to the volume second.
func TestSoundPlayerMoveToLevelWithOnOffStartsAtVolume(t *testing.T) {
	t.Parallel()

	sp, _, level, w := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)
	level.OnEvent(0.2)

	if _, err := lvl.MatterInvoke(context.Background(), levelcontroldef.CmdMoveToLevelWithOnOff,
		levelcontroldef.MoveToLevelWithOnOffRequest{Level: levelcontroldef.LevelMax, TransitionTime: spec.Nullable[uint16]{Null: true}}); err != nil {
		t.Fatalf("MoveToLevelWithOnOff(max): %v", err)
	}
	w.mu.Lock()
	calls := slices.Clone(w.calls)
	w.mu.Unlock()
	if len(calls) != 1 || calls[0].param != hmenum.ParameterLevel || calls[0].value != 1.0 {
		t.Fatalf("MoveToLevelWithOnOff(max) wrote %v, want one LEVEL=1.0 play write", calls)
	}
}

// TestSoundPlayerStepOnUnknownVolumeFails pins that a relative step needs a
// reported volume: matter.js stepLogic reads currentLevel
// (LevelControlServer.ts:478), whose getter throws on null (:103-111), so
// the command answers Failure and nothing reaches the wire.
func TestSoundPlayerStepOnUnknownVolumeFails(t *testing.T) {
	t.Parallel()

	sp, direction, _, w := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)
	fireDirection(t, direction, "UP")

	if _, err := lvl.MatterInvoke(context.Background(), levelcontroldef.CmdStepWithOnOff,
		levelcontroldef.StepRequest{StepMode: levelcontroldef.StepModeUp, StepSize: 10, TransitionTime: spec.Nullable[uint16]{Null: true}}); err == nil {
		t.Fatal("StepWithOnOff on an unreported volume succeeded, want Failure")
	}
	if _, ok := w.has(hmenum.ParameterLevel); ok {
		t.Error("StepWithOnOff on an unreported volume reached the wire")
	}
}

// TestSoundPlayerSilenceOnSilentUnknownPlayerSendsNoStop documents an edge
// of the coupling rather than a wish: with DIRECTION never observed the
// OnOff attribute reads false, and with LEVEL already reporting 0 a
// MoveToLevelWithOnOff(0) finds the endpoint off and at its target, so the
// source has nothing to do and no StopSound is sent. A player that is in
// fact playing at volume 0 is inaudible, so nothing a listener hears is
// left running.
func TestSoundPlayerSilenceOnSilentUnknownPlayerSendsNoStop(t *testing.T) {
	t.Parallel()

	sp, _, level, w := newSpeakerRig(t)
	_, lvl := speakerServers(t, sp)
	level.OnEvent(0.0)

	if _, err := lvl.MatterInvoke(context.Background(), levelcontroldef.CmdMoveToLevelWithOnOff,
		levelcontroldef.MoveToLevelWithOnOffRequest{Level: levelcontroldef.LevelMin, TransitionTime: spec.Nullable[uint16]{Null: true}}); err != nil {
		t.Fatalf("MoveToLevelWithOnOff(0): %v", err)
	}
	w.mu.Lock()
	n := len(w.calls)
	w.mu.Unlock()
	if n != 0 {
		t.Fatalf("MoveToLevelWithOnOff(0) on an unknown player at volume 0 wrote %d values, want none", n)
	}
}

// TestSoundPlayerEligibilityIsPartial records why the Speaker projection is
// not complete: the sound file and repetition count have no Matter cluster.
func TestSoundPlayerEligibilityIsPartial(t *testing.T) {
	t.Parallel()

	sp, _, _, _ := newSpeakerRig(t)
	v := sp.MatterEligibility()
	if v.State != interfaces.MatterEligibilityPartial {
		t.Errorf("MatterEligibility().State = %v, want partial", v.State)
	}
	if v.DeviceType != 0x0022 {
		t.Errorf("MatterEligibility().DeviceType = 0x%04X, want 0x0022", v.DeviceType)
	}
	if len(v.Clusters) != 2 {
		t.Errorf("MatterEligibility().Clusters = %v, want the two mandatory Speaker clusters", v.Clusters)
	}
}
