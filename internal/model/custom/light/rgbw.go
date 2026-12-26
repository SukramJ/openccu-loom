// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// lscModel is the device model whose RGBW hardware carries no
// DEVICE_OPERATION_MODE and runs hs colour + colour temperature at once.
// The variant is keyed by model rather than by the missing parameter, because
// a channel built without its device's channel 0 misses it too.
const lscModel = "HmIP-LSC"

// RGBWMode enumerates the operating modes an HmIP-RGBW channel can run
// in. The DEVICE_OPERATION_MODE parameter selects which sub-set of
// inputs is honoured.
type RGBWMode int

// RGBWMode values.
const (
	RGBWModeUnknown      RGBWMode = iota
	RGBWModePWM                   // simple LEVEL only
	RGBWModeRGB                   // HUE + SATURATION + LEVEL
	RGBWModeRGBW                  // RGB + COLOR_TEMPERATURE
	RGBWModeTunableWhite          // COLOR_TEMPERATURE + LEVEL
)

// RGBWUsage discriminates how a [RGBWLight] channel should be treated by
// north-bound adapters (MQTT discovery, REST):
//
//   - RGBWUsagePrimary — the channel is active for its current mode and
//     should be exposed as a full device entity.
//   - RGBWUsageSecondary — the mode uses the channel's output for the
//     primary channel's light (channels 2-4 in RGB/RGBW mode, channels
//     3-4 in tunable-white mode), so it is hidden from discovery.
//   - RGBWUsageUnknown — the zero value; [RGBWLight.Usage] never returns
//     it.
type RGBWUsage int

// RGBWUsage values.
const (
	RGBWUsageUnknown   RGBWUsage = iota
	RGBWUsagePrimary             // expose as entity
	RGBWUsageSecondary           // hide from discovery
)

// RGBWLight is an HmIP-RGBW or HmIP-LSC light. It composes [ColorLight]
// (HUE + SATURATION) with a colour temperature and an effect of its own;
// SetColor, SetKelvin and SetEffect refuse what the current Mode does not
// honour.
type RGBWLight struct {
	*ColorLight

	kelvin *generic.Integer

	// direction is DIRECTION — ACTIVITY_STATE on the IPRGBW schema. A
	// read-only index-valued ENUM reporting the channel's current motion
	// (ramping up/down) or steady state; resolved through the schema like
	// every other composed field rather than assumed on the light's own
	// channel.
	direction *generic.Sensor[int32]

	// mode is DEVICE_OPERATION_MODE. It lives on the device's channel 0
	// in the MASTER paramset and is a read+write ENUM, which the resolver
	// builds as a Select — not on this channel, and not as text.
	mode      *generic.Select
	effect    *generic.ActionSelect
	MinKelvin int32
	MaxKelvin int32

	// channelNo is the integer channel number from device.Channel.Number,
	// stored at construction time so Usage() can decide by channel number
	// without holding a live channel reference.
	channelNo int

	muMode  sync.RWMutex
	hasMode bool
	current RGBWMode

	// colorTempCombined marks an RGBW-hardware light that has NO
	// DEVICE_OPERATION_MODE parameter (the HmIP-LSC): it exposes hs colour AND
	// colour temperature at once and the active HA colour mode is derived from
	// which wire value is currently non-empty.
	colorTempCombined bool

	effects []string
}

// NewRGBWLight constructs an RGBW light. Mode is "unknown" until the
// CCU reports DEVICE_OPERATION_MODE; until then every capability is the RGBW
// mode's (see [RGBWLight.effectiveMode]).
func NewRGBWLight(cfg Config) *RGBWLight {
	cl := NewColorLight(cfg)
	chNo := 0
	if cfg.Channel != nil {
		chNo = cfg.Channel.Number
	}
	// The colour-temperature range is the device's own, read from the
	// COLOR_TEMPERATURE descriptor by the same rule ColorTempLight uses
	// (see [kelvinBoundsFromChannel]); HmIP-RGBW / HmIP-LSC declare
	// 1000-10200 K, so a fixed pair would both misreport the range to
	// Home Assistant and clamp requests the hardware accepts.
	minK, maxK := kelvinBoundsFromChannel(cfg.Channel)
	if minK <= 0 {
		minK = defaultMinKelvin
	}
	if maxK <= 0 {
		maxK = defaultMaxKelvin
	}
	r := &RGBWLight{
		ColorLight: cl,
		kelvin:     custom.IntegerField(custom.ResolveSlotOr(cfg.Channel, cfg.Group, hmenum.FieldColorTemperature, hmenum.ParameterColorTemperature)),
		mode:       deviceOperationModeDP(cfg.Channel),
		effect:     custom.ActionSelectField(custom.ResolveSlotOr(cfg.Channel, cfg.Group, hmenum.FieldEffect, hmenum.ParameterEffect)),
		direction:  custom.EnumSensorField(custom.ResolveSlotOr(cfg.Channel, cfg.Group, hmenum.FieldDirection, hmenum.ParameterDirection)),
		MinKelvin:  minK,
		MaxKelvin:  maxK,
		channelNo:  chNo,
	}
	if cfg.Channel != nil {
		if dp := cfg.Channel.Parameter(hmenum.ParameterEffect); dp != nil {
			r.effects = append([]string(nil), dp.ParameterData().ValueList...)
		}
	}
	if r.Float != nil {
		r.registerRGBWLightServices()
	}
	// The HmIP-LSC runs hs colour and colour temperature simultaneously (no
	// DEVICE_OPERATION_MODE); keyed by model, see [lscModel].
	if cfg.Channel != nil && cfg.Channel.Device() != nil {
		r.colorTempCombined = strings.EqualFold(cfg.Channel.Device().Model, lscModel)
	}
	return r
}

// colorTempKelvinActive reports whether the colour-temperature axis currently
// carries a real value. On a combined light (HmIP-LSC) the inactive axis reports
// an empty wire value, so a present, non-zero KELVIN means colour temperature is
// the active colour mode.
func (r *RGBWLight) colorTempKelvinActive() bool {
	k, ok := r.Kelvin()
	return ok && k != 0
}

// ActivityState returns the channel's current DIRECTION / ACTIVITY_STATE
// label (e.g. "UP", "DOWN", "STABLE") and whether it has been observed.
// nil-safe: reports ("", false) when the schema mapped no such parameter
// onto this channel.
func (r *RGBWLight) ActivityState() (string, bool) {
	return custom.EnumLabelValue(r.direction)
}

// NamePostfix returns the suffix of the light's data-point name: "hs" in
// the RGB and RGBW modes, "color_temp" in the tunable-white mode. In the PWM
// mode, and while the mode is not yet known, it is empty and the base name
// passes through.
func (r *RGBWLight) NamePostfix() string {
	switch r.Mode() {
	case RGBWModeRGB, RGBWModeRGBW:
		return "hs"
	case RGBWModeTunableWhite:
		return "color_temp"
	default:
		return ""
	}
}

// Mode returns the last observed operating mode, or RGBWModeUnknown
// when no DEVICE_OPERATION_MODE update has been seen.
func (r *RGBWLight) Mode() RGBWMode {
	r.muMode.RLock()
	defer r.muMode.RUnlock()
	if !r.hasMode {
		return RGBWModeUnknown
	}
	return r.current
}

// HasMode reports whether the operating mode has been observed.
func (r *RGBWLight) HasMode() bool {
	r.muMode.RLock()
	defer r.muMode.RUnlock()
	return r.hasMode
}

// effectiveMode returns the operating mode used for capability and usage
// decisions, defaulting to RGBW when DEVICE_OPERATION_MODE has not been
// observed yet or carries an unknown label, so the light advertises its
// richest surface from boot rather than collapsing to brightness-only.
func (r *RGBWLight) effectiveMode() RGBWMode {
	if m := r.Mode(); m != RGBWModeUnknown {
		return m
	}
	return RGBWModeRGBW
}

// Usage returns the [RGBWUsage] discriminator that north-bound adapters
// (MQTT discovery, REST) should use to decide whether to expose this
// channel as an entity:
//
//   - RGB / RGBW mode: channels 2, 3, 4 return [RGBWUsageSecondary].
//   - TunableWhite mode: channels 3, 4 return [RGBWUsageSecondary].
//   - All other channels / modes return [RGBWUsagePrimary].
//
// Uses [effectiveMode] (RGBW fallback when unobserved), so secondary
// channels are folded away from boot rather than surfacing until the mode
// is first observed.
func (r *RGBWLight) Usage() RGBWUsage {
	m := r.effectiveMode()
	no := r.channelNo
	if (m == RGBWModeRGB || m == RGBWModeRGBW) && (no == 2 || no == 3 || no == 4) {
		return RGBWUsageSecondary
	}
	if m == RGBWModeTunableWhite && (no == 3 || no == 4) {
		return RGBWUsageSecondary
	}
	return RGBWUsagePrimary
}

// HiddenByOperationMode reports whether this channel is a secondary channel in
// the current operating mode and must not surface as a standalone light entity.
// Channels 2-4 (RGB/RGBW) and 3-4 (TUNABLE_WHITE) are folded into the primary
// channel's aggregate, so north-bound adapters skip them.
func (r *RGBWLight) HiddenByOperationMode() bool {
	return r.Usage() == RGBWUsageSecondary
}

// Subscribe wires the channel's DEVICE_OPERATION_MODE parameter so
// Mode reflects the CCU's reported state. Replays the wire DP's
// currently observed value through the same handler so the
// hot-path-cached `r.current` mode lands in sync with the CCU at
// boot, not only on the next push. Implements
// [device.SubscribingDataPoint].
func (r *RGBWLight) Subscribe(ch *device.Channel) func() {
	subs := []func(){r.Light.Subscribe(ch)}
	if ch != nil {
		// DEVICE_OPERATION_MODE lives in the MASTER paramset of the
		// device's channel 0 for the HmIP-RGBW family, so the lookup has
		// to leave this channel to find it.
		dp := custom.ParamFromChannelOrDevice(ch, hmenum.ParameterDeviceOperationMode)
		applyMode := func(next any) {
			// A read+write ENUM is a Select, whose wire value is the
			// 0-based index; asserting it to a string silently matched
			// nothing and left the mode unobserved forever.
			if label, ok := custom.EnumWireLabel(dp, next); ok {
				r.recordMode(label)
			}
		}
		if dp != nil {
			subs = append(subs, dp.OnAnyUpdate(func(_, next any) {
				applyMode(next)
			}))
			custom.ReplayCurrentValue(dp, applyMode)
		}
	}
	return func() {
		for _, u := range subs {
			if u != nil {
				u()
			}
		}
	}
}

func (r *RGBWLight) recordMode(s string) {
	r.setMode(s)
	// The Matter colour mode follows the operating mode; the server
	// learns of the switch here because no colour event carries it.
	r.matterColorSync()
}

// setMode records the wire label s as the current operating mode.
func (r *RGBWLight) setMode(s string) {
	r.muMode.Lock()
	defer r.muMode.Unlock()
	r.hasMode = true
	// The labels are the VALUE_LIST of DEVICE_OPERATION_MODE (HmIP-RGBW,
	// channel 0, MASTER): "4_PWM" and "2_TUNABLE_WHITE" carry a
	// channel-count prefix, "RGB" and "RGBW" carry none.
	switch s {
	case "4_PWM":
		r.current = RGBWModePWM
	case "RGB":
		r.current = RGBWModeRGB
	case "RGBW":
		r.current = RGBWModeRGBW
	case "2_TUNABLE_WHITE":
		r.current = RGBWModeTunableWhite
	default:
		r.current = RGBWModeUnknown
	}
}

// HasColor reports whether the current mode honours HUE / SATURATION.
func (r *RGBWLight) HasColor() bool {
	if r.colorTempCombined {
		return true
	}
	m := r.effectiveMode()
	return m == RGBWModeRGB || m == RGBWModeRGBW
}

// HasHsColor reports whether the current mode provides HS (hue-saturation)
// colour — identical to [HasColor].
func (r *RGBWLight) HasHsColor() bool { return r.HasColor() }

// CurrentHsColor returns the last observed (hue, saturation) pair from the
// channel's HUE and SATURATION wire data points, and whether both have been
// observed. Returns (0, 0, false) when the current mode does not support HS
// colour ([HasHsColor] == false) or when either DP has not been observed yet.
func (r *RGBWLight) CurrentHsColor() (hue int32, sat float64, ok bool) {
	if !r.HasHsColor() {
		return 0, 0, false
	}
	return r.Color()
}

// HasColorTemperature reports whether the current mode honours the KELVIN
// wire field — TUNABLE_WHITE or RGBW. This is the wire/Matter capability:
// the RGBW mode's relevant data points include COLOR_TEMPERATURE, so a
// Matter MoveToColorTemperature and the colour-temp state both apply there.
// For the mutually-exclusive HA colour-mode capability use
// [HasColorTempColorMode] instead.
func (r *RGBWLight) HasColorTemperature() bool {
	if r.colorTempCombined {
		return true
	}
	m := r.effectiveMode()
	return m == RGBWModeTunableWhite || m == RGBWModeRGBW
}

// HasColorTempColorMode reports whether the light advertises colour
// temperature as its HA colour mode: only in TUNABLE_WHITE. HA colour modes
// are mutually exclusive, so RGBW mode advertises hs colour even though the
// channel also carries a COLOR_TEMPERATURE.
func (r *RGBWLight) HasColorTempColorMode() bool {
	if r.colorTempCombined {
		// HmIP-LSC: hs and colour temperature are both wired; the active HA
		// colour mode follows whichever axis currently carries a value.
		return r.colorTempKelvinActive()
	}
	return r.effectiveMode() == RGBWModeTunableWhite
}

// HasEffects reports whether the current mode honours EFFECT.
func (r *RGBWLight) HasEffects() bool {
	return r.effectiveMode() != RGBWModePWM && len(r.effects) > 0
}

// Kelvin returns the last observed colour temperature.
func (r *RGBWLight) Kelvin() (int32, bool) {
	if r.kelvin == nil {
		return 0, false
	}
	return r.kelvin.Value()
}

// SetKelvin commands a new colour temperature. Returns an error when
// the current mode does not support colour-temperature input.
func (r *RGBWLight) SetKelvin(ctx context.Context, v int32, priority hmenum.CommandPriority) error {
	if !r.HasColorTemperature() {
		return errors.New("rgbw: current mode does not support colour temperature")
	}
	if r.kelvin == nil {
		return errors.New("rgbw: channel missing COLOR_TEMPERATURE")
	}
	if v < r.MinKelvin {
		v = r.MinKelvin
	}
	if v > r.MaxKelvin {
		v = r.MaxKelvin
	}
	if err := r.kelvin.Set(custom.EnsureContext(ctx), v, priority); err != nil {
		return fmt.Errorf("rgbw: SET KELVIN: %w", err)
	}
	return nil
}

// Effects returns the labels of all effects this light supports.
func (r *RGBWLight) Effects() []string {
	if !r.HasEffects() {
		return nil
	}
	return append([]string(nil), r.effects...)
}

// SetEffect selects an effect by its string label, one of [Effects] (e.g.
// "NO_EFFECT"). The label itself is what goes to the CCU.
// Returns an error when the current mode does not support effects or the
// label is not in the available effects list.
func (r *RGBWLight) SetEffect(ctx context.Context, label string, priority hmenum.CommandPriority) error {
	if !r.HasEffects() {
		return errors.New("rgbw: current mode does not support effects")
	}
	if r.effect == nil {
		return errors.New("rgbw: channel missing EFFECT")
	}
	if err := r.effect.TriggerLabel(custom.EnsureContext(ctx), label, priority); err != nil {
		return fmt.Errorf("rgbw: SET EFFECT: %w", err)
	}
	return nil
}

// SetColor commands a new HSV colour, dispatching to the embedded
// [ColorLight] only when the current mode honours colour input.
func (r *RGBWLight) SetColor(ctx context.Context, hue int32, saturation float64, priority hmenum.CommandPriority) error {
	if !r.HasColor() {
		return errors.New("rgbw: current mode does not support HSV colour")
	}
	return r.ColorLight.SetColor(ctx, hue, saturation, priority)
}

// deviceOperationModeDP resolves DEVICE_OPERATION_MODE for an RGBW
// channel. The parameter describes the whole device and the CCU reports
// it on channel 0 only, in the MASTER paramset, as a read+write ENUM —
// so it resolves to a [generic.Select] on a channel this light does not
// sit on.
func deviceOperationModeDP(ch *device.Channel) *generic.Select {
	dp, _ := custom.ParamFromChannelOrDevice(ch, hmenum.ParameterDeviceOperationMode).(*generic.Select)
	return dp
}
