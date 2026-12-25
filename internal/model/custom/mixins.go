// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package custom

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// Writer is re-exported for ergonomic use by `custom/*` sub-packages
// — they would otherwise have to import generic just for this alias.
type Writer = generic.Writer

// readWriteEvent is the operation triplet most VALUES paramset entries
// expose. Pulled out so the constructor helpers don't repeat the
// bitfield literal four times.
const readWriteEvent = hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent

// ParamsetWriter is re-exported for ergonomic use by `custom/*` sub-packages.
type ParamsetWriter = generic.ParamsetWriter

// PutOrSet writes `values` to `address`. Several parameters go out as one
// PutParamset when the writer supports it; a single parameter, or a writer
// without PutParamset, goes out through SetValue. The SetValue calls are
// issued in the alphabetical order of the parameter names — callers that
// require a specific dispatch order should set the parameters one at a time.
//
// Returns the first error encountered; on PutParamset failure the
// CCU's state is authoritative and no rollback is performed.
func PutOrSet(
	ctx context.Context,
	w Writer,
	address string,
	paramset hmenum.ParamsetKey,
	values map[hmenum.Parameter]any,
	priority hmenum.CommandPriority,
) error {
	if len(values) == 0 {
		return nil
	}
	// Single parameter → SetValue.
	if len(values) == 1 {
		for p, v := range values {
			return w.SetValue(EnsureContext(ctx), address, p, v, priority)
		}
	}
	// Multiple parameters → prefer PutParamset when the writer
	// supports it.
	if pw, ok := w.(ParamsetWriter); ok {
		raw := make(map[string]any, len(values))
		for p, v := range values {
			raw[string(p)] = v
		}
		return pw.PutParamset(EnsureContext(ctx), address, paramset, raw, priority)
	}
	// Fallback: sequential SetValue per parameter, sorted by parameter
	// name so the order is deterministic across runs (Go's map
	// iteration is intentionally randomised).
	keys := make([]string, 0, len(values))
	byName := make(map[string]hmenum.Parameter, len(values))
	for p := range values {
		s := string(p)
		keys = append(keys, s)
		byName[s] = p
	}
	sort.Strings(keys)
	for _, s := range keys {
		p := byName[s]
		if err := w.SetValue(EnsureContext(ctx), address, p, values[p], priority); err != nil {
			return err
		}
	}
	return nil
}

// PutParamsetForce writes `values` through PutParamset whenever the
// writer supports it — even when `len(values) == 1`, where [PutOrSet] would
// use SetValue.
//
// A MASTER parameter needs this: setValue carries no paramset key and
// reaches VALUES only, so a single MASTER parameter sent through it never
// arrives.
//
// On a VALUES paramset the envelope matters for the HmIP parameters that
// belong together. The paramset descriptions carry them as pairs or groups:
// DURATION_UNIT with DURATION_VALUE, RAMP_TIME_UNIT with RAMP_TIME_VALUE, the
// DISPLAY_DATA_* set of an acoustic display receiver, and on an HmIP-ASIR the
// two alarm selections with the duration pair. That the CCU drops a setValue
// of one such parameter alone without reporting an error, and for which
// parameters and channel types, is unverified in this repository: no test or
// capture pins it.
//
// CONTROL_MODE is written through this helper as well; that a bare setValue
// of it works on HEATING_CLIMATECONTROL_TRANSCEIVER is equally unverified.
//
// Falls back to PutOrSet (per-parameter SetValue) when the writer
// does not implement ParamsetWriter.
func PutParamsetForce(
	ctx context.Context,
	w Writer,
	address string,
	paramset hmenum.ParamsetKey,
	values map[hmenum.Parameter]any,
	priority hmenum.CommandPriority,
) error {
	if len(values) == 0 {
		return nil
	}
	if pw, ok := w.(ParamsetWriter); ok {
		raw := make(map[string]any, len(values))
		for p, v := range values {
			raw[string(p)] = v
		}
		return pw.PutParamset(EnsureContext(ctx), address, paramset, raw, priority)
	}
	return PutOrSet(ctx, w, address, paramset, values, priority)
}

// timeUnitThreshold is the largest count [DurationUnits.Encode] puts into
// one unit before it moves to the next coarser one. The threshold is
// deliberately not 60 or 3600: 61 seconds stays in the seconds bucket
// (value=61, unit=S) because 61 < 16343; only a count above 16343 moves on,
// from 10MS to S, from S to M and from M to H.
//
// The number is the device's own: DURATION_VALUE is declared INTEGER with
// MIN 0 / MAX 16343 across the descriptor corpus. Moving on only once the
// value would exceed the declared maximum follows from that range.
//
// DURATION_VALUE / DURATION_UNIT is a different encoding from the
// (DURATION_BASE, DURATION_FACTOR) pair the schedule layer uses: its unit list
// is {S, M, H} — {S, M, H, 10MS} on most devices — not the eight-step factor
// table. The firmware's float_configtime rounding does not govern it; the
// rounding rule is recorded in notes/parity/by_design.md, entry
// BD-Timer-RoundsToNearestStep.
const timeUnitThreshold = 16343

// TimerNotUsed is the sentinel duration, in seconds, that marks a timer
// parameter of the ON_TIME / RAMP_TIME / DURATION family as "not used".
// 111600 s is 31 h: a bare seconds parameter (ON_TIME) carries it as is, and
// a value/unit pair carries it as (31, H), the CCU's own "permanently on"
// (see [DurationUnits.Encode]).
//
// It is deliberately out of band rather than a range maximum: the parameters
// of the device corpus whose descriptor names it declare a MAX below it
// (108000.0 on most, 65535.0 and 900.0 on the rest), so 111600.0 is
// unreachable there as a real duration. (The identical number also appears as
// an inclusive range end in the CCU's own easymode profiles — a different
// surface, and not the reason this constant exists.)
//
// It is not a universal CCU constant: the authoritative per-parameter source
// is the parameter descriptor's SPECIAL entry with ID NOT_USED, and other
// parameters carry other values there. The wired HMW-* and HBW-* devices
// declare 16383000.0 for SHORT_/LONG_ON_TIME and SHORT_/LONG_OFF_TIME on the
// LINK paramset, and HBW-LC4-IN4-DR and HBW-LC-RGBWW-IN6-DR declare it for
// ON_TIME on VALUES too, with a MAX of 982980.0. A writer that has to be right
// for those must read SPECIAL.NOT_USED instead of reusing this constant. It is
// declared once so the encoder and the combined-timer write path cannot drift
// apart.
const TimerNotUsed = 111600.0

// RepetitionsNone and RepetitionsInfinite are the two boundary labels of the
// REPETITIONS parameter's VALUE_LIST, and MaxRepetitions is the highest count
// that list has a slot for.
//
// All three come from the firmware's paramset descriptions, not from a
// convention. Every REPETITIONS VALUE_LIST puts NO_REPETITION at index 0,
// INFINITE_REPETITIONS at the last index and REPETITIONS_NNN in between —
// the zero-padded three-digit grammar RepetitionsLabel formats. On the
// VALUES paramset the list has sixteen slots, so the numbered run stops at
// REPETITIONS_014 (every occurrence in the descriptor corpus; see
// w2Cst_repetitions_ceiling_test.go).
//
// Sixteen, not more, is what every writer in this repo faces: all of them
// stage REPETITIONS into the VALUES paramset. The 256-slot list ending at
// REPETITIONS_254 belongs to the MASTER /
// LINK profile-repetition config parameters (POWERUP_/SHORT_/LONG_
// PROFILE_REPETITIONS), which no path here writes.
const (
	RepetitionsNone     = "NO_REPETITION"
	RepetitionsInfinite = "INFINITE_REPETITIONS"
	MaxRepetitions      = 14
)

// RepetitionsLabel maps a repetition count onto the REPETITIONS VALUE_LIST
// label the CCU expects:
//
//   - 0     → "NO_REPETITION"
//   - -1    → "INFINITE_REPETITIONS"
//   - 1..14 → "REPETITIONS_001" .. "REPETITIONS_014"
//
// Any other count returns an error, because the VALUES-paramset list has no
// slot for it — see [MaxRepetitions] for where the sixteen slots come from.
// Declared once so the profiles that write REPETITIONS from a numeric count
// — the sound-player LED and the text display — cannot drift apart on the
// label a given count maps to.
//
// A caller holding the concrete device's VALUE_LIST should still check
// membership before writing, because a device may in principle advertise a
// shorter list than the sixteen slots above. TextDisplay.WriteWithSound does
// exactly that; the sound-player LED does not, which is why the ceiling here
// has to match the firmware's rather than sit above it.
func RepetitionsLabel(n int) (string, error) {
	switch {
	case n == 0:
		return RepetitionsNone, nil
	case n == -1:
		return RepetitionsInfinite, nil
	case n >= 1 && n <= MaxRepetitions:
		return fmt.Sprintf("REPETITIONS_%03d", n), nil
	default:
		return "", fmt.Errorf("repetitions must be -1 (infinite), 0 (none), or 1-%d, got %d", MaxRepetitions, n)
	}
}

// NewLevelFloat returns the standard `*generic.Float` backing a
// position / brightness data point: VALUES paramset, parameter LEVEL,
// read+write+event. Cover, ModulatingValve, Light and every Color*
// light variant share this shape.
//
// centralName must be the owning Unit's name (from
// [device.Channel.CentralName]) so that the data point's
// [generic.Spec.CentralName] is correctly set and
// [datapoint.BaseDataPointFields.UniqueID] does not collide across
// multi-CCU deployments. Pass an empty string only in test fixtures
// that have no real CCU context.
func NewLevelFloat(address, centralName string, w Writer) *generic.Float {
	return generic.NewFloat(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterLevel),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeFloat,
			Operations: readWriteEvent,
		},
		CentralName: centralName,
		Writer:      w,
	})
}

// NewStateSwitch returns the standard `*generic.Switch` backing an
// on/off data point: VALUES paramset, parameter STATE,
// read+write+event. Switch and IrrigationValve share this shape.
//
// centralName must be the owning Unit's name (from
// [device.Channel.CentralName]) so that the data point's
// [generic.Spec.CentralName] is correctly set and
// [datapoint.BaseDataPointFields.UniqueID] does not collide across
// multi-CCU deployments. Pass an empty string only in test fixtures
// that have no real CCU context.
func NewStateSwitch(address, centralName string, w Writer) *generic.Switch {
	return generic.NewSwitch(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterState),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeBool,
			Operations: readWriteEvent,
		},
		CentralName: centralName,
		Writer:      w,
	})
}

// StateChangeTimer is a light-weight debouncer for a custom data point
// that emits a burst of transient state changes (e.g. a dimmer while
// ramping): Schedule registers a pending transition and cancels the
// previously scheduled one if it has not fired yet. No profile uses it;
// it is listed in notes/parity/dead-code-production-only.json.
type StateChangeTimer struct {
	mu    sync.Mutex
	timer *time.Timer
	delay time.Duration
}

// NewStateChangeTimer returns a timer with the given debounce delay.
func NewStateChangeTimer(delay time.Duration) *StateChangeTimer {
	return &StateChangeTimer{delay: delay}
}

// Schedule (re-)arms the timer. fn will run exactly once after delay
// elapses, unless Schedule is called again first, in which case fn
// replaces the pending callback.
func (t *StateChangeTimer) Schedule(fn func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
	}
	t.timer = time.AfterFunc(t.delay, fn)
}

// Cancel stops the pending callback if any.
func (t *StateChangeTimer) Cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timer != nil {
		t.timer.Stop()
		t.timer = nil
	}
}

// IsTimerStateChange reports whether the timer is currently scheduled:
// a callback was registered via [Schedule] and has neither fired nor been
// cancelled. While it is, the device's state is about to change, so a command
// counts as a state change even when the current value already matches.
func (t *StateChangeTimer) IsTimerStateChange() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.timer != nil
}

// IsStateChangeForOnOff reports whether a turn-on / turn-off command should
// be considered a state change, taking the debounce timer into account.
// Returns true when
//   - the timer is currently scheduled ([IsTimerStateChange]), or
//   - turnOn is true and the current value is not already true, or
//   - turnOff is true and the current value is not already false.
//
// currentValue is a pointer so callers can pass nil when the current value
// has never been observed; a nil pointer is treated as "neither on nor off"
// so both turn-on and turn-off are considered state changes.
func (t *StateChangeTimer) IsStateChangeForOnOff(turnOn, turnOff bool, currentValue *bool) bool {
	if t.IsTimerStateChange() {
		return true
	}
	if turnOn && (currentValue == nil || !*currentValue) {
		return true
	}
	if turnOff && (currentValue == nil || *currentValue) {
		return true
	}
	return false
}

// ---------- GroupState ----------

// GroupState aggregates per-member boolean states into a group verdict
// ("all on", "any on", "none on"). The switch and the irrigation valve each
// hold one.
type GroupState struct {
	mu      sync.RWMutex
	members map[string]bool
}

// ---------- GroupState — GroupValue ----------------------------------------

// GroupValue returns true when every member in the group is on, and false
// otherwise (including the empty-group case): [AllOn] under the name of the
// single-bool view. Callers that need another view use AnyOn or AllOn
// directly. It is not the state the CCU reports for a group; that is a data
// point of its own (see [ResolveGroupFieldSlot]).
func (g *GroupState) GroupValue() bool {
	return g.AllOn()
}

// ---------- Position ----------

// Position wraps a 0.0–1.0 level value with a CCU-level OpenFraction
// helper. Common to covers and valves.
type Position struct{ level float64 }

// VentLevel is the intermediate ventilation position a garage door
// reports between fully closed and fully open.
const VentLevel = 0.5

// NewPosition clamps level into [0, 1] and returns a Position.
func NewPosition(level float64) Position {
	if level < 0 {
		level = 0
	}
	if level > 1 {
		level = 1
	}
	return Position{level: level}
}

// Level returns the underlying 0–1 value.
func (p Position) Level() float64 { return p.level }

// levelToPercent converts a 0–1 level to a 0–100 integer percentage,
// rounding half up. Half-up is load-bearing rather than cosmetic: the CCU
// reports LEVEL on a 0.01 grid, and 0.29, 0.57 and 0.58 land just under
// their exact hundredth in binary64 (0.29*100 is 28.999999999999996), so
// truncation reports those three one percent low.
func levelToPercent(level float64) int { return int(level*100 + 0.5) }

// OpenFraction returns the position as a 0–100 percentage.
func (p Position) OpenFraction() int { return levelToPercent(p.level) }

// Closed reports whether the position is exactly 0.
func (p Position) Closed() bool { return p.level == 0 }

// Open reports whether the position is fully open (level == 1).
func (p Position) Open() bool { return p.level == 1 }

// Vent reports whether the position matches the garage door's
// intermediate ventilation step ([VentLevel]). Used by Garage's
// IsStateChangeArgs / Vent service path; covers without an
// intermediate position never see this true.
func (p Position) Vent() bool { return p.level == VentLevel }

// ---------- Brightness ----------

// Brightness wraps a 0.0–1.0 light level with an 8-bit "byte"
// projection useful for MQTT and REST consumers.
type Brightness struct{ level float64 }

// NewBrightness clamps level into [0, 1]. The bound is the one
// [NewPosition] defines — the same rule, stated once.
func NewBrightness(level float64) Brightness {
	return Brightness{level: NewPosition(level).Level()}
}

// Level returns the 0–1 value.
func (b Brightness) Level() float64 { return b.level }

// Byte returns the value as 0–255.
func (b Brightness) Byte() uint8 { return uint8(b.level * 255) }

// Pct returns the brightness as a 0–100 integer percentage, by the same
// rule [Position.OpenFraction] applies.
//
// Unlike [Byte], whose ceiling is 255, Pct counts to 100, so a percentage
// consumer gets its integer without a detour over the byte value.
func (b Brightness) Pct() int { return levelToPercent(b.level) }

// IsOn reports whether brightness is above zero.
func (b Brightness) IsOn() bool { return b.level > 0 }

// NewGroupState returns an empty group.
func NewGroupState() *GroupState {
	return &GroupState{members: make(map[string]bool)}
}

// Set stores the member's state.
func (g *GroupState) Set(name string, on bool) {
	g.mu.Lock()
	g.members[name] = on
	g.mu.Unlock()
}

// Remove drops a member.
func (g *GroupState) Remove(name string) {
	g.mu.Lock()
	delete(g.members, name)
	g.mu.Unlock()
}

// AllOn reports whether every member is on. Empty groups return false.
func (g *GroupState) AllOn() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	if len(g.members) == 0 {
		return false
	}
	for _, v := range g.members {
		if !v {
			return false
		}
	}
	return true
}

// AnyOn reports whether at least one member is on.
func (g *GroupState) AnyOn() bool {
	g.mu.RLock()
	defer g.mu.RUnlock()
	for _, v := range g.members {
		if v {
			return true
		}
	}
	return false
}

// ---------- Capability markers ----------

// ClimateCapabilities, CoverCapabilities, LightCapabilities,
// LockCapabilities, and SirenCapabilities are plain flag structs that the
// concrete custom types carry in a Capabilities field. They give the
// north-bound adapters one place to read what a device supports.
type (
	// ClimateCapabilities signals the device exposes a climate
	// interface with set-temperature, modes and profiles.
	ClimateCapabilities struct {
		SupportsBoost   bool
		SupportsProfile bool
		SupportsAuto    bool
		SupportsHeat    bool
		SupportsCool    bool
		SupportsOff     bool
		SupportsAway    bool
		// SupportsComfort advertises the COMFORT preset profile (typical RF
		// thermostats: HM-CC-RT-DN, HmIP-eTRV).
		SupportsComfort bool
		// SupportsEco advertises the ECO preset profile (typical RF
		// thermostats — co-listed with COMFORT).
		SupportsEco    bool
		MinTemperature float64
		MaxTemperature float64
		// TemperatureStep is the smallest setpoint adjustment the device accepts
		// (typically 0.5 °C).
		TemperatureStep float64
		// TemperatureUnit is the wire/UI unit, defaulting to "°C" when
		// empty.
		TemperatureUnit string
	}

	// CoverCapabilities signals a position-based cover.
	CoverCapabilities struct {
		SupportsTilt bool
		SupportsStop bool
		// SupportsPosition reports that the channel carries a writable LEVEL,
		// i.e. the drive accepts an absolute position rather than only
		// open/stop/close. The discovery builder in cover/payload.go turns
		// this into the position topic pair.
		SupportsPosition bool
		// SupportsVent advertises the garage "vent" intermediate position the
		// IP-Garage drive supports.
		SupportsVent    bool
		InvertedControl bool
	}

	// LightCapabilities signals a light.
	LightCapabilities struct {
		Dimmable          bool
		SupportsColor     bool
		SupportsColorTemp bool
		SupportsEffects   bool
		// Transition reports that the channel carries a writable RAMP_TIME,
		// i.e. the light can be commanded to fade over a given time. The
		// light's constructor sets it from the channel's own parameters,
		// whatever the profile passed, and the services accept a
		// `transition` exactly when it is set. The discovery builder in
		// light/payload.go turns this into the transition field.
		Transition bool
	}

	// LockCapabilities signals a lock.
	LockCapabilities struct {
		SupportsOpen      bool
		SupportsChildSafe bool
		// ButtonLock reports that the "lock" is a device's operating lock
		// (GLOBAL_BUTTON_LOCK on the MASTER paramset): it locks the
		// device's own buttons, not a door. The SPA shows no lock card for
		// it — the same switch sits in the device's parameters — while
		// REST, MQTT and Matter keep it, named as the operating lock.
		ButtonLock bool
	}

	// SirenCapabilities signals an acoustic/optical siren.
	SirenCapabilities struct {
		SupportsAcoustic bool
		SupportsOptical  bool
		SupportsDuration bool
		// SupportsSoundfiles reports that the device carries a SOUNDFILE
		// list, so a recorded sound file can be selected rather than only an
		// alarm tone. The list itself is [siren.SoundPlayer.AvailableSoundfiles].
		SupportsSoundfiles bool
		// SupportsVolumeSet reports that the siren has a settable volume. The
		// discovery builder in siren/payload.go turns this into the
		// volume-set support flag.
		SupportsVolumeSet bool
	}
)

// ---------- Context helper ----------

// EnsureContext returns ctx or context.Background() when ctx is nil.
// Tiny helper used by custom data-points that accept an optional
// context in set/send paths.
func EnsureContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// ---------- BaseDP — observability fields ----------

// BaseDP carries three observability fields of a custom data point:
//
//   - modifiedAt — wall time of the last local write (command sent to CCU).
//   - refreshedAt — wall time of the last confirmed value received from CCU.
//   - unconfirmedLastValuesSend — number of in-flight writes that have
//     not yet been confirmed by a CCU event. A non-zero value means the
//     device may still be in transition.
//
// They move only through [BaseDP.MarkModified] and [BaseDP.MarkRefreshed].
type BaseDP struct {
	mu                        sync.Mutex
	modifiedAt                time.Time
	refreshedAt               time.Time
	unconfirmedLastValuesSend int
}

// MarkModified records the wall time of the most recent outbound command.
// Call this immediately before issuing a SetValue / PutOrSet so that
// observers can detect in-flight transitions. Thread-safe.
func (b *BaseDP) MarkModified() {
	b.mu.Lock()
	b.modifiedAt = time.Now()
	b.unconfirmedLastValuesSend++
	b.mu.Unlock()
}

// MarkRefreshed records the wall time of the most recent inbound CCU event
// and decrements the in-flight counter (clamped at zero). Call this when
// a CCU callback delivers a new value for this data point. Thread-safe.
func (b *BaseDP) MarkRefreshed() {
	b.mu.Lock()
	b.refreshedAt = time.Now()
	if b.unconfirmedLastValuesSend > 0 {
		b.unconfirmedLastValuesSend--
	}
	b.mu.Unlock()
}

// ModifiedAt returns the time of the last outbound command and whether it
// has ever been set.
func (b *BaseDP) ModifiedAt() (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.modifiedAt, !b.modifiedAt.IsZero()
}

// RefreshedAt returns the time of the last CCU confirmation and whether
// it has ever been set.
func (b *BaseDP) RefreshedAt() (time.Time, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.refreshedAt, !b.refreshedAt.IsZero()
}

// UnconfirmedLastValuesSend returns the number of in-flight writes that have
// not yet been confirmed by a CCU event.
func (b *BaseDP) UnconfirmedLastValuesSend() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.unconfirmedLastValuesSend
}
