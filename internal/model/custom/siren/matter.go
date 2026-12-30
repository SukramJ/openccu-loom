// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package siren

import (
	"context"
	"slices"

	"thingfabric.dev/go-fabric/cluster/alarm"
	onoffdef "thingfabric.dev/go-fabric/cluster/spec/onoff"
	smokecoalarmdef "thingfabric.dev/go-fabric/cluster/spec/smokecoalarm"
	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// matterDispatchPriority is the southbound urgency every Matter-driven
// write and invoke carries. The bridge is a controller-facing
// foreground path — a tap in a Matter app must not queue behind a
// background refresh — so it dispatches at High, and the cluster
// contract no longer negotiates it per call.
//
// Spelled out as a constant rather than left to a variable: the zero
// value of [hmenum.CommandPriority] is Critical, so anything that
// reached these calls defaulted would silently escalate every bridged
// command.
const matterDispatchPriority = hmenum.CommandPriorityHigh

// Compile-time assertions: Siren and SmokeSiren participate in the
// Matter source surface (ADR 0012). Siren projects onto an
// OnOffPlugInUnit (0x010A) endpoint with the OnOff cluster (BooleanState
// is not conformant there) — Matter has no Siren cluster covering
// tone/optical configuration, so those features remain MQTT-only per
// ADR 0012 §"Out of Matter scope". SmokeSiren projects onto a
// SmokeCOAlarm (0x0076) endpoint with the SmokeCOAlarm cluster (0x005C).
// SoundPlayer projects onto a Speaker (0x0022) endpoint — see sound_matter.go.
var (
	_ interfaces.MatterDeviceSource   = (*Siren)(nil)
	_ interfaces.MatterObservedSource = (*SmokeSiren)(nil)
	_ interfaces.MatterChangeNotifier = (*Siren)(nil)
	_ interfaces.MatterChangeNotifier = (*SmokeSiren)(nil)
)

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier] for Siren.
// The Matter surface is OnOff, driven by the acoustic and optical
// active-state DPs; fan both into the callback so a siren that starts
// or stops outside Apple (triggered by a CCU program or the device itself)
// dirty-marks the endpoint and reaches Apple's Subscribe. Tone/light
// selection stays MQTT-only (no Matter cluster), so those DPs are not wired.
func (s *Siren) OnMatterValueChanged(cb func(context.Context)) func() {
	if s == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		s.acousticActive.OnMatterValueChanged(cb),
		s.opticalActive.OnMatterValueChanged(cb),
	)
}

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier] for
// SmokeSiren. The SmokeCOAlarm cluster's ExpressedState/alarm attributes are
// driven by the status DP; wiring it means a smoke/CO alarm raised at the
// device reaches Apple's Subscribe rather than only surfacing after a manual
// re-read.
func (s *SmokeSiren) OnMatterValueChanged(cb func(context.Context)) func() {
	if s == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		s.status.OnMatterValueChanged(cb),
	)
}

// MatterDeviceType implements [interfaces.MatterDeviceSource].
func (s *Siren) MatterDeviceType() datatype.DeviceTypeID { return fabricdevice.OnOffPlugInUnitID }

// MatterEligibility marks Siren as partially mappable: OnOff covers the
// alarm on/off command surface; BooleanState is not mounted because it
// is non-conformant on OnOffPlugInUnit.
// Tone / optical selection has no Matter cluster equivalent and stays
// MQTT-only.
func (s *Siren) MatterEligibility() interfaces.MatterEligibilityVerdict {
	return interfaces.MatterEligibilityVerdict{
		State:      interfaces.MatterEligibilityPartial,
		DeviceType: fabricdevice.OnOffPlugInUnitID,
		Clusters:   []datatype.ClusterID{onoffdef.ClusterID},
		Reason:     "Siren tone / optical selection is MQTT-only — OnOff covers alarm on/off; BooleanState omitted (non-conformant on OnOffPlugInUnit 0x010A per matter.js).",
	}
}

// MatterDevice implements [interfaces.MatterDeviceSource]: an
// OnOffPlugInUnit with the OnOff cluster declared, held per siren and
// rebuilt only when the host's facts change.
// OnOffPlugInUnit (0x010A) mandates the LT (Lighting) feature on OnOff
// (on-off-plug-in-unit.element.ts:27-30), so the declaration selects it;
// the LT attributes, the timed commands and the scene paths are the kit
// server's. The Groups and ScenesManagement clusters the device type
// mandates are stack state the endpoint assembler mounts.
//
// The Sink collapses every switch-on onto [Siren.TurnOn] with the empty
// [OnConfig] — the device-defined defaults pick the tone and the light —
// and every switch-off onto [Siren.TurnOff], at [matterDispatchPriority].
// An OnWithTimedOff ends the alarm after OnTime through the server's
// countdown (OnOffServer.ts:216-224 at db91886c), whose off reaches the same
// Sink. The ACOUSTIC_ALARM_ACTIVE / OPTICAL_ALARM_ACTIVE
// confirmations feed the CCU's state back through
// [generic.SetMatterOnOff], so a CCU program raising the alarm reaches a
// subscribed controller.
//
// The server starts from the observed activity, false while nothing was
// observed: OnOff is a non-nullable bool (Matter §1.5.6.2; chip-tool
// answers CHIP_ERROR_WRONG_TLV_TYPE to TLV null there).
func (s *Siren) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return s.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			active, _ := s.IsActive()
			return generic.NewMatterDevice(ctx, s, fabricdevice.OnOffPlugInUnitID, req.Options,
				append(host, generic.MatterOnOffDeclaration(true, active, func(ctx context.Context, on bool) error {
					if on {
						return s.TurnOn(ctx, OnConfig{}, matterDispatchPriority)
					}
					return s.TurnOff(ctx, matterDispatchPriority)
				}))...)
		},
		Bind: func() { //nolint:contextcheck // the hooks run on CCU events after the build, not under its ctx (generic.CCUEventContext)
			syncActive := func(_, _ bool) {
				active, _ := s.IsActive()
				generic.SetMatterOnOff(generic.CCUEventContext(), s.matterDevice.Current(), active)
			}
			if s.acousticActive != nil {
				_ = s.acousticActive.OnConfirmedUpdate(syncActive)
			}
			if s.opticalActive != nil {
				_ = s.opticalActive.OnConfirmedUpdate(syncActive)
			}
		},
		Settle: func(ctx context.Context, d *fabricdevice.Device) {
			if active, observed := s.IsActive(); observed {
				generic.SetMatterOnOff(ctx, d, active)
			}
		},
	})
}

// MatterDeviceType implements [interfaces.MatterDeviceSource].
func (s *SmokeSiren) MatterDeviceType() datatype.DeviceTypeID {
	return fabricdevice.SmokeCoAlarmID
}

// MatterDevice implements [interfaces.MatterDeviceSource]: a SmokeCoAlarm
// with the SmokeCOAlarm cluster declared over this siren's status, held
// so the server's event baseline survives reassembly and rebuilt only
// when the host's facts change. HmIP-SWSD carries a smoke sensor only, so
// the CO feature and every CO-conformance attribute stay off the wire.
func (s *SmokeSiren) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return s.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			return generic.NewMatterDevice(ctx, s, fabricdevice.SmokeCoAlarmID, req.Options,
				append(host, smokecoalarmdef.Declare{
					StateSource: smokeAlarmSource{s: s},
					Features:    smokecoalarmdef.FeatureSmokeAlarm,
				})...)
		},
	})
}

// MatterStateObserved implements [interfaces.MatterObservedSource]: a
// detector whose status nobody has read must not be shown as "no smoke", so
// the host serves it as unreachable until the status arrives.
func (s *SmokeSiren) MatterStateObserved() bool {
	_, ok := s.Status()
	return ok
}

// alarmRefresher is the part of the SmokeCOAlarm server the siren drives
// itself: re-reading its source and emitting the events the change calls
// for.
type alarmRefresher interface{ Refresh(ctx context.Context) }

// The server is reached through a type assertion on d.Server, which a
// changed method signature turns false without a compile error: the
// SmokeAlarm events would stop in silence. This assertion fails the build
// instead.
var _ alarmRefresher = (*alarm.Server)(nil)

// refreshMatterAlarm lets the alarm server diff the status it now reads
// against the previous one and emit the SmokeAlarm / AllClear events the
// change calls for. Before the first assembly there is no device and
// nothing to tell. The status arrives as a CCU event, so the refresh
// carries [generic.CCUEventContext].
func (s *SmokeSiren) refreshMatterAlarm() {
	d := s.matterDevice.Current()
	if d == nil {
		return
	}
	if srv, ok := d.Server(smokecoalarmdef.ClusterID).(alarmRefresher); ok {
		srv.Refresh(generic.CCUEventContext())
	}
}

// smokeAlarmSource is the alarm server's host port over a SmokeSiren.
// Only SmokeState is the device's to report; ExpressedState is derived by
// the server from it, and every other attribute keeps the matter.js initial
// state (no CO sensor, no battery or fault report on this channel). An
// unread status reads Normal, because every SmokeCoAlarm attribute is
// non-nullable; the device is unreachable for as long
// ([SmokeSiren.MatterStateObserved]).
type smokeAlarmSource struct{ s *SmokeSiren }

// SmokeCOState implements [smokecoalarmdef.StateSource].
func (src smokeAlarmSource) SmokeCOState(context.Context) smokecoalarmdef.State {
	var st smokecoalarmdef.State
	if status, ok := src.s.Status(); ok {
		st.SmokeState = smokeStatusToAlarmState(status)
	}
	return st
}

// smokeStatusToAlarmState maps the HM status onto AlarmStateEnum.
//
// Which labels mean smoke is not decided here: it is read from
// [hmenum.SmokeDetectorAlarmStatusSmokeLabels], the one place the domain
// answers that question, so this plane cannot drift from the safety
// classifier and the derived SMOKE_ALARM sensor. It did: INTRUSION_ALARM was
// reported as Critical, i.e. as a fire, although it means the installation
// drove this smoke detector as a *siren* for a burglar alarm — a command the
// domain sent, not a detection the device made. Matter's SmokeState reports
// what the smoke sensor itself detects (Matter §2.11.6.2), so an
// intrusion belongs at Normal however loud the sounder is.
//
// Only the severity of a genuine smoke label is decided locally.
func smokeStatusToAlarmState(st SmokeAlarmStatus) smokecoalarmdef.AlarmStateEnum {
	if !slices.Contains(hmenum.SmokeDetectorAlarmStatusSmokeLabels(), string(st)) {
		return smokecoalarmdef.AlarmStateNormal
	}
	if st == SmokeStatusSecondaryAlarm {
		return smokecoalarmdef.AlarmStateWarning
	}
	return smokecoalarmdef.AlarmStateCritical
}
