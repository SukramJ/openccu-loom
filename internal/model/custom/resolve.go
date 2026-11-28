// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package custom

import (
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// VALUES→MASTER fallback rationale -------------------------------- Custom-DP
// wrappers (e.g. Climate) reference parameters that may live in either the
// VALUES paramset (live state — ACTUAL_TEMPERATURE, SET_POINT_TEMPERATURE,
// HEATING_COOLING) or the MASTER paramset (configuration —
// TEMPERATURE_MINIMUM, TEMPERATURE_MAXIMUM, TEMPERATURE_OFFSET,
// OPTIMUM_START_STOP).
//
// We mirror that contract here so MASTER-only parameters are not silently
// dropped during custom-DP construction. Without the fallback, fields like
// `temperatureMinimum` on a thermostat would stay nil even when
// seedMasterValues populated the underlying DP.

// resolveDP returns the channel's data point for parameter p, trying
// VALUES first and falling back to MASTER. Returns nil for a nil
// channel or when neither paramset carries p.
func resolveDP(ch *device.Channel, p hmenum.Parameter) device.ParameterDataPoint {
	if ch == nil {
		return nil
	}
	if dp := ch.Parameter(p); dp != nil {
		return dp
	}
	return ch.MasterParameter(p)
}

// FloatField returns the channel's *generic.Float for parameter p, trying
// VALUES first then MASTER, or nil when the channel does not carry a
// Float-typed DP for p. DataPointType.FLOAT)` helper.
func FloatField(ch *device.Channel, p hmenum.Parameter) *generic.Float {
	dp, _ := resolveDP(ch, p).(*generic.Float)
	return dp
}

// IntegerField returns the channel's *generic.Integer for parameter p
// (VALUES-then-MASTER), or nil when absent / wrong type.
func IntegerField(ch *device.Channel, p hmenum.Parameter) *generic.Integer {
	dp, _ := resolveDP(ch, p).(*generic.Integer)
	return dp
}

// SwitchField returns the channel's *generic.Switch for parameter p
// (VALUES-then-MASTER), or nil when absent / wrong type.
func SwitchField(ch *device.Channel, p hmenum.Parameter) *generic.Switch {
	dp, _ := resolveDP(ch, p).(*generic.Switch)
	return dp
}

// BinarySensorField returns the channel's *generic.BinarySensor for
// parameter p (VALUES-then-MASTER), or nil when absent / wrong type.
func BinarySensorField(ch *device.Channel, p hmenum.Parameter) *generic.BinarySensor {
	dp, _ := resolveDP(ch, p).(*generic.BinarySensor)
	return dp
}

// FloatSensorField returns the channel's *generic.Sensor[float64] for
// parameter p (VALUES-then-MASTER), or nil when absent / wrong type.
func FloatSensorField(ch *device.Channel, p hmenum.Parameter) *generic.Sensor[float64] {
	dp, _ := resolveDP(ch, p).(*generic.Sensor[float64])
	return dp
}

// IntegerSensorField returns the channel's *generic.Sensor[int32] for
// parameter p (VALUES-then-MASTER), or nil when absent / wrong type.
func IntegerSensorField(ch *device.Channel, p hmenum.Parameter) *generic.Sensor[int32] {
	dp, _ := resolveDP(ch, p).(*generic.Sensor[int32])
	return dp
}

// StringSensorField returns the channel's *generic.Sensor[string] for
// parameter p (VALUES-then-MASTER), or nil when absent / wrong type.
//
// Only genuine STRING-typed parameters resolve to a *generic.Sensor[string].
// A read-only ENUM parameter resolves to *generic.Sensor[int32] (raw 0-based
// index) and a writable ENUM to *generic.Select, so StringSensorField returns
// nil for either — a custom DP that needs an ENUM's string label must read the
// index sensor via [EnumSensorField] + [EnumLabelValue] instead, not this.
func StringSensorField(ch *device.Channel, p hmenum.Parameter) *generic.Sensor[string] {
	dp, _ := resolveDP(ch, p).(*generic.Sensor[string])
	return dp
}

// EnumSensorField returns the channel's *generic.Sensor[int32] for a read-only
// ENUM (or INTEGER) parameter p (VALUES-then-MASTER), or nil when absent /
// wrong type. It is the correct field accessor for read-only ENUM status
// parameters (LOCK_STATE, SMOKE_DETECTOR_ALARM_STATUS, DOOR_STATE, DIRECTION,
// …): the resolver projects those onto Sensor[int32] carrying the raw index,
// and the string label is resolved on demand via [EnumLabelValue]. Custom DPs
// previously read these through [StringSensorField], whose *Sensor[string] cast
// never matched an int32 sensor and silently resolved to nil — the projected
// value stayed absent and the Matter attribute reported TLV-null forever.
func EnumSensorField(ch *device.Channel, p hmenum.Parameter) *generic.Sensor[int32] {
	return IntegerSensorField(ch, p)
}

// EnumLabelValue resolves an index-valued ENUM sensor's current value to its
// VALUE_LIST label, mirroring [generic.Select.Label]. Returns ("", false) for a
// nil sensor, an unobserved value, or an index outside the VALUE_LIST.
func EnumLabelValue(dp *generic.Sensor[int32]) (string, bool) {
	if dp == nil {
		return "", false
	}
	v, ok := dp.Value()
	if !ok {
		return "", false
	}
	vl := dp.ParameterData().ValueList
	if int(v) < 0 || int(v) >= len(vl) {
		return "", false
	}
	return vl[v], true
}

// EnumLabelIndex is the inverse of [EnumLabelValue]: it resolves a VALUE_LIST
// label back to its 0-based index for an optimistic-echo write onto an
// index-valued ENUM sensor. Returns (-1, false) when the label is not in the
// sensor's VALUE_LIST.
func EnumLabelIndex(dp *generic.Sensor[int32], label string) (int32, bool) {
	if dp == nil {
		return -1, false
	}
	for i, v := range dp.ParameterData().ValueList {
		if v == label {
			return int32(i), true //nolint:gosec // VALUE_LIST length is small; index fits int32
		}
	}
	return -1, false
}

// SelectField returns the channel's *generic.Select for parameter p
// (VALUES-then-MASTER), or nil when absent / wrong type.
func SelectField(ch *device.Channel, p hmenum.Parameter) *generic.Select {
	dp, _ := resolveDP(ch, p).(*generic.Select)
	return dp
}

// ActionSelectField returns the channel's *generic.ActionSelect for parameter
// p (VALUES-then-MASTER), or nil when absent / wrong type.
func ActionSelectField(ch *device.Channel, p hmenum.Parameter) *generic.ActionSelect {
	dp, _ := resolveDP(ch, p).(*generic.ActionSelect)
	return dp
}

// GroupLevelDataPoint is the read side of a group-channel level slot.
//
// The two wire parameters that fill it have different shapes: HmIP
// dimmers and covers report the group level as LEVEL on the group's
// state channel, which is read+write and resolves to a [generic.Float],
// while the RF families report LEVEL_REAL on the action channel itself,
// which is read-only and resolves to a [generic.Sensor]. Naming the
// capability instead of a shape is what keeps both reachable: casting to
// either concrete type left the slot nil for every device of the other
// kind — and for both, since the read-only one was never even tried.
//
// loom:reachable:reason="the field type of Light.groupLevel and Cover.groupLevel and the return type of GroupLevelField, which the light and cover constructors call on every hydration; an interface reached through its implementations, which the analyzer's type heuristic (reachable only via its own methods) cannot see used"
type GroupLevelDataPoint interface {
	Value() (float64, bool)
	Parameter() hmenum.Parameter
	ModifiedAt() time.Time
	// RefreshedAt is the time of the last report, changed value or not.
	RefreshedAt() time.Time
	DataPointKey() hmtypes.DataPointKey
}

var (
	_ GroupLevelDataPoint = (*generic.Float)(nil)
	_ GroupLevelDataPoint = (*generic.Sensor[float64])(nil)
)

// GroupLevelField returns the channel's group-level data point for
// parameter p in whichever shape the resolver produced, or nil when the
// channel does not carry p. The nil is a true nil interface, not a typed
// nil, so a caller's `!= nil` check means what it says.
func GroupLevelField(ch *device.Channel, p hmenum.Parameter) GroupLevelDataPoint {
	switch dp := resolveDP(ch, p).(type) {
	case *generic.Float:
		return dp
	case *generic.Sensor[float64]:
		return dp
	default:
		return nil
	}
}

// ResolveGroupFieldSlot resolves a group-scoped profile field to the wire
// parameter it names and the channel that carries it.
//
// It reads the group-wide block first and the per-channel blocks second,
// because the two device families declare the same field differently: the RF
// ones map it group-wide onto a parameter of the calling channel, the HmIP
// ones per channel onto the group's own state channel. Four device profiles
// resolved this by hand and only one of them read the group-wide block, so a
// profile that declared such a field group-wide would have been found by the
// light profile and missed by cover, valve and switch — behaviour-equivalent
// today only because no profile does.
//
// Returns ok=false when the field is not declared, when it names no parameter,
// or when the named channel is absent from the device.
func ResolveGroupFieldSlot(
	ch *device.Channel, rebased RebasedChannelGroupConfig, field hmenum.Field,
) (param hmenum.Parameter, groupCh *device.Channel, ok bool) {
	if ch == nil || ch.Device() == nil {
		return "", nil, false
	}
	if fv, declared := rebased.Fields[field]; declared {
		if p, _ := ResolveFieldValue(fv); p != "" {
			return p, ch, true
		}
	}
	for chNo, fields := range rebased.ChannelFields {
		fv, declared := fields[field]
		if !declared {
			continue
		}
		p, _ := ResolveFieldValue(fv)
		if p == "" {
			continue
		}
		for _, sibling := range ch.Device().Channels() {
			if sibling.Number == chNo {
				return p, sibling, true
			}
		}
	}
	return "", nil, false
}
