// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package patches

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// Patch is one idempotent modification applied to a parameter
// descriptor. The Apply function mutates the data in place and
// returns true when it actually changed something. The shape — an optional
// channel number, a reason, a ticket — is that of the Python reference
// (store/patches/paramset_patches.py).
type Patch struct {
	Model     string // "" = any model
	Parameter hmenum.Parameter
	Paramset  hmenum.ParamsetKey // "" = any paramset
	// ChannelNo restricts the patch to a specific channel number.
	// nil matches all channels (Python: channel_no = None).
	ChannelNo *int
	// Reason is an optional human-readable justification for the patch.
	Reason string
	// Ticket is an optional reference to the issue or pull request that
	// motivated the patch. Documentation only; nothing reads it at runtime.
	Ticket string
	Apply  func(pd *hmproto.ParameterData) bool
}

// Registry stores the list of active patches.
type Registry struct {
	mu      sync.RWMutex
	patches []Patch
}

// NewRegistry returns a registry pre-populated with the built-ins.
func NewRegistry() *Registry {
	r := &Registry{}
	r.patches = append(r.patches, builtIns()...)
	return r
}

// Register appends a patch.
func (r *Registry) Register(p Patch) {
	r.mu.Lock()
	r.patches = append(r.patches, p)
	r.mu.Unlock()
}

// ApplyTo runs the most specific matching patch against pd. It takes no
// channel address, so a patch scoped to a ChannelNo never matches here; use
// [Registry.ApplyParamset] for those. Returns 1 when the patch modified the
// descriptor, 0 otherwise.
func (r *Registry) ApplyTo(model string, paramset hmenum.ParamsetKey, parameter hmenum.Parameter, pd *hmproto.ParameterData) int {
	return r.applyToWithChannel(model, paramset, parameter, pd, -1)
}

// applyToWithChannel is the internal implementation that accepts a channel
// number. channelNo == -1 means "no channel / don't filter by channel".
//
// The patch that names most wins. The tiers, tried in this order:
//
//  1. channel number and paramset both given
//  2. paramset given, any channel
//  3. channel number given, any paramset
//  4. neither given
//
// Within a tier the first match in registration order is used; once a tier
// has a match, no lower tier is consulted. The order is that of the Python
// reference (store/patches/matcher.py).
func (r *Registry) applyToWithChannel(model string, paramset hmenum.ParamsetKey, parameter hmenum.Parameter, pd *hmproto.ParameterData, channelNo int) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if pd == nil {
		return 0
	}

	// Resolve whether channelNo is known (>= 0).
	chKnown := channelNo >= 0

	// Find first matching patch across the four priority tiers.
	// Tier matching: most-specific first (channel+paramset → no-channel+paramset
	// → channel+no-paramset → no-channel+no-paramset).
	// A patch with Model != "" must also match the model.
	type tierKey struct {
		hasChannel  bool
		hasParamset bool
	}
	tiers := []tierKey{
		{true, true},   // exact: channel + paramset
		{false, true},  // any channel, exact paramset
		{true, false},  // exact channel, any paramset
		{false, false}, // any channel, any paramset
	}

	for _, tier := range tiers {
		for _, p := range r.patches {
			// Model filter.
			if p.Model != "" && !strings.EqualFold(p.Model, model) {
				continue
			}
			// Parameter filter.
			if p.Parameter != "" && p.Parameter != parameter {
				continue
			}
			// Tier: channel dimension.
			if tier.hasChannel {
				// This tier requires an exact channel match.
				if !chKnown || p.ChannelNo == nil || *p.ChannelNo != channelNo {
					continue
				}
			} else {
				// This tier requires no channel restriction (nil ChannelNo).
				if p.ChannelNo != nil {
					continue
				}
			}
			// Tier: paramset dimension.
			if tier.hasParamset {
				// This tier requires an exact paramset match.
				if p.Paramset == "" || p.Paramset != paramset {
					continue
				}
			} else {
				// This tier requires no paramset restriction (empty Paramset).
				if p.Paramset != "" {
					continue
				}
			}
			// Found the most-specific match for this parameter: apply and return.
			if p.Apply != nil && p.Apply(pd) {
				if p.Reason != "" {
					slog.Debug(
						"paramset patch applied",
						"model", model,
						"paramset", paramset,
						"parameter", parameter,
						"reason", p.Reason,
					)
				}
				return 1
			}
			// Patch matched but did not change anything — still counts as
			// "found a match", so we do not fall through to less-specific tiers.
			return 0
		}
	}
	return 0
}

// ApplyParamset applies the most specific matching patch to each parameter in
// ps for the given channel address. This is the ingestion-time entry point
// called by ParamsetRegistry.Add. Returns the number of parameters a patch
// changed. A model no patch names is answered without walking the paramset.
func (r *Registry) ApplyParamset(model, channelAddress string, paramset hmenum.ParamsetKey, ps hmproto.Paramset) int {
	if len(ps) == 0 {
		return 0
	}
	// Pre-check: does this model have any patches at all?
	r.mu.RLock()
	hasAny := false
	for _, p := range r.patches {
		if p.Model == "" || strings.EqualFold(p.Model, model) {
			hasAny = true
			break
		}
	}
	r.mu.RUnlock()
	if !hasAny {
		return 0
	}

	_, channelNo, _ := hmtypes.SplitChannelAddress(channelAddress)
	total := 0
	for param := range ps {
		pd := ps[param]
		n := r.applyToWithChannel(model, paramset, hmenum.Parameter(param), &pd, channelNo)
		if n > 0 {
			ps[param] = pd
			total += n
		}
	}
	return total
}

// Len reports the patch count.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.patches)
}

// HasPatches reports whether any patches are registered.
func (r *Registry) HasPatches() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.patches) > 0
}

// powerMeterSwitchModels lists every device id that shares one
// ENERGY_COUNTER declaration. They are the nine ids
// ../OpenCCU-Base/src/devicetypes/rftypes/rf_es_pmsw.xml covers (:8-46); the
// file declares the counter once for all of them (:194-203), so a patch keyed
// on one id would repair one device out of nine.
var powerMeterSwitchModels = []string{
	"HM-ES-PMSw1-Pl",
	"HM-ES-PMSw1-Pl-DN-R1",
	"HM-ES-PMSw1-Pl-DN-R2",
	"HM-ES-PMSw1-Pl-DN-R3",
	"HM-ES-PMSw1-Pl-DN-R4",
	"HM-ES-PMSw1-Pl-DN-R5",
	"HM-ES-PMSw1-DR",
	"HM-ES-PMSw1-SM",
	"HM-ES-PMSwX",
}

// Virtual-heating-group setpoint bounds, used only when the descriptor
// carries no usable range of its own.
//
// 4.5 to 30.5 °C is what the group definition declares for channel 1 of
// HM-CC-VG-1 since OpenCCU 3.89.12
// (../OpenCCU-Base/opt/HMServer/groups/groupdefinitions.xml:504-505), and the
// range of the member device HM-CC-RT-DN
// (../OpenCCU-Base/src/devicetypes/rftypes/rf_cc_rt_dn.xml:2395). Up to 3.89.11
// the definition declared 5 to 30 °C, which the recorded description of the
// model carries; a CCU that sends that range keeps it.
var (
	heatingGroupSetpointMin = json.RawMessage(`4.5`)
	heatingGroupSetpointMax = json.RawMessage(`30.5`)
)

// codeIDWireCeiling is the MAX the CODE_ID patch installs. A device has been
// reported with CODE_ID 31 while no code was active, above the MAX of 21 its
// description declares; that 31 is also the highest value the field can take
// is unverified.
const codeIDWireCeiling = 31

// builtIns returns the factory-shipped patches.
//
// There is deliberately no patch for HmIP-RGBW SATURATION. Every recorded
// description that declares the parameter (HmIP-RGBW, HmIP-LSC,
// HmIP-DRG-DALI) carries it with read, write and event, so there is no
// missing EVENT bit to restore. Whether a CCU ever serves it without that bit
// is unverified; a patch would hide such a case rather than show it.
func builtIns() []Patch {
	ch0 := 0
	ch1 := 1
	out := make([]Patch, 0, len(powerMeterSwitchModels)+2)

	// The shipped device XML declares ENERGY_COUNTER in watt-hours
	// (../OpenCCU-Base/src/devicetypes/rftypes/rf_es_pmsw.xml:194-203) and
	// scales the raw value by ten in the conversion, so what arrives over
	// XML-RPC is already in Wh. The unit belongs to the parameter, not to
	// the device: the neighbouring measurements of the same channel are in
	// W, mA, V and Hz, and HM-ES-TX-WM has counters in Wh, kWh and m3.
	//
	// The trigger condition is a defensive guard, and its premise is
	// unverified for the shipped stack: rfd fills the unit into every
	// parameter description it builds
	// (../OpenCCU-Base/src/libhsscomm/HSSLogicalType.cpp:56), so a current
	// rfd does not serve this parameter without one. The guard remains for
	// systems that present the device by other means than rfd; it is a
	// no-op whenever a UNIT arrives.
	for _, model := range powerMeterSwitchModels {
		out = append(out, Patch{
			Model:     model,
			Parameter: hmenum.Parameter("ENERGY_COUNTER"),
			Paramset:  hmenum.ParamsetKeyValues,
			Reason:    "ENERGY_COUNTER is declared unit=Wh; supply it when the descriptor carries none",
			Apply: func(pd *hmproto.ParameterData) bool {
				if pd.Unit == "" {
					pd.Unit = "Wh"
					return true
				}
				return false
			},
		})
	}

	// HM-CC-VG-1 virtual heating group, channel 1 SET_TEMPERATURE.
	//
	// What this patch repairs is the *type*, not the range. The recorded
	// description of the virtual group carries MIN and MAX as strings
	// ("5.0") rather than doubles, and every consumer that expects a JSON
	// number sees a string. The Python reference patches the same parameter
	// by setting 4.5 and 30.5 outright; this one keeps what the CCU sent and
	// uses those two only when the CCU sent no usable range.
	//
	// Three rules, in order:
	//
	//   - a bound that already arrives as a JSON number stays untouched.
	//     The CCU is the authority on its own bounds; widening or
	//     narrowing them here would substitute our opinion for its answer.
	//   - a bound that arrives as a quoted number is coerced to that same
	//     number. The value the CCU sent is preserved.
	//   - a missing or unusable range falls back to the group bounds
	//     above. "Unusable" covers the 0/0 range the reference's patch was
	//     written for: a setpoint whose MIN equals its MAX constrains
	//     nothing. That 0/0 observation is itself unverified; the recorded
	//     description does not show it.
	//nolint:gocritic // appendCombine: each patch carries its own multi-paragraph
	// derivation above it; folding the two calls into one argument list would
	// put those blocks inside an expression and separate each from its patch.
	out = append(out, Patch{
		Model:     "HM-CC-VG-1",
		Parameter: hmenum.ParameterSetTemperature,
		Paramset:  hmenum.ParamsetKeyValues,
		ChannelNo: &ch1,
		Reason:    "CCU serves virtual-group SET_TEMPERATURE bounds as strings",
		Apply: func(pd *hmproto.ParameterData) bool {
			minValue, minRewrite, minOK := numericBound(pd.Min)
			maxValue, maxRewrite, maxOK := numericBound(pd.Max)
			if !minOK || !maxOK || minValue == maxValue {
				pd.Min = heatingGroupSetpointMin
				pd.Max = heatingGroupSetpointMax
				return true
			}
			changed := false
			if minRewrite {
				pd.Min = formatBound(minValue)
				changed = true
			}
			if maxRewrite {
				pd.Max = formatBound(maxValue)
				changed = true
			}
			return changed
		},
	})

	// HmIP-FWI fingerprint reader, MAINTENANCE channel CODE_ID.
	//
	// The declared range is per device: the recorded description of HmIP-FWI
	// says 1..21, that of the keypad HmIP-WKP 1..8. On the FWI the CCU's own
	// maintenance control shows CODE_ID 21 as the bell button
	// (../OpenCCU-Base/src/webui/rega/www/esp/controls/maintenanceFWI.fn:80-84),
	// which leaves 1..20 for the finger codes.
	//
	// What justifies raising MAX anyway is an observation, not the
	// descriptor: the referenced issue reports a device that delivers
	// CODE_ID 31 while idle. Our read-path validity gate compares the
	// observed value against MIN/MAX and suppresses the entity when it
	// falls outside, which is how such a value makes the sensor go
	// unavailable.
	//
	// What 31 *means* is unverified. The CCU's control takes the idle state
	// from a different parameter, CODE_STATE = 0, and evaluates CODE_ID only
	// while CODE_STATE is 1. Reading "31 = no active code" is our
	// convention, not the CCU's rule.
	//
	// The cost of the raise is that MIN/MAX also gates writes, so values
	// 22..codeIDWireCeiling now pass our check; what a CCU does with such a
	// write is unverified. Driving the entity off CODE_STATE — what the
	// CCU's own surface does — would settle both halves; that lives with
	// the data point, not here.
	//
	// The raise never lowers a declared MAX and never writes one where the
	// CCU declared none.
	out = append(out, Patch{
		Model:     "HmIP-FWI",
		Parameter: hmenum.ParameterCodeID,
		Paramset:  hmenum.ParamsetKeyValues,
		ChannelNo: &ch0,
		Reason:    "CODE_ID is a 5-bit wire field; raw values above the declared MAX are observable",
		Ticket:    "#3238",
		Apply: func(pd *hmproto.ParameterData) bool {
			declared, _, ok := numericBound(pd.Max)
			if !ok || declared >= codeIDWireCeiling {
				return false
			}
			pd.Max = json.RawMessage(strconv.Itoa(codeIDWireCeiling))
			return true
		},
	})

	return out
}

// numericBound decodes a MIN / MAX descriptor field.
//
// ok reports whether the field carries a number at all. rewrite reports
// whether the wire form was a JSON string holding that number, which is the
// shape a caller has to replace to hand downstream consumers a real number.
func numericBound(raw json.RawMessage) (value float64, rewrite, ok bool) {
	if len(raw) == 0 {
		return 0, false, false
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false, false
	}
	f, err := n.Float64()
	if err != nil {
		return 0, false, false
	}
	return f, raw[0] == '"', true
}

// formatBound renders a coerced bound as a JSON number literal.
func formatBound(v float64) json.RawMessage {
	return json.RawMessage(strconv.FormatFloat(v, 'f', -1, 64))
}
