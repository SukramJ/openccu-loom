// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/internal/model/naming"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// --- DTOs ---

// CalculatedDPSummary is one entry in GET .../calc-dps.
type CalculatedDPSummary struct {
	Name string `json:"name"`
	// UniqueID is the canonical loom-namespaced routing key for this calculated
	// data point: [routingkey.CalculatedUniqueID] over its channel address +
	// parameter, which is the key shape of a generic data point plus the
	// `calculated` family marker. Lets a client seed its entity registry from
	// the summary without recomputing the algorithm. "" when the central's
	// serial suffix cannot be resolved — see [DataPointSummary.UniqueID].
	UniqueID string `json:"unique_id"`
	Category string `json:"category,omitempty"`
	Value    any    `json:"value"`
	// DisplayValue is Value expressed in the data point's reported unit
	// (Value × multiplier), present only when that projection is
	// non-trivial. Same contract as [DataPointSummary.DisplayValue]; every
	// shipping calculated data point currently reports a trivial
	// multiplier (1.0), so this stays absent today and starts populating
	// automatically for any future one that does not.
	DisplayValue any  `json:"display_value,omitempty"`
	Observed     bool `json:"observed"`
	// Available reports whether the value is a confirmed reading, using the
	// same rule as the generic data-point state payload: observed AND valid.
	// For a calculated data point validity folds in the validity of every
	// source it derives from — a derived value is only as good as its inputs,
	// so a source the CCU flagged (bad paired STATUS, reading outside the
	// declared bounds) takes the calculated data point down with it even
	// though the derived number itself keeps updating. Clients that restore a
	// previous state for unavailable entities need this flag; `observed`
	// alone stays true across a source fault.
	Available bool `json:"available"`
	// TranslatedName is the locale-aware per-entity name, resolved
	// through the same chain as generic data points (channel-typed
	// OCCU translation → bare-parameter translation → title-cased
	// parameter). The reference stack consults the identical
	// translation catalogue for calculated and combined data points
	// and falls back to `parameter.title().replace("_", " ")`, so a
	// client rendering this field spawns identically-named entities.
	TranslatedName string `json:"translated_name,omitempty"`
	ModifiedAt     string `json:"modified_at,omitempty"`
}

// CalculatedDPDetail extends [CalculatedDPSummary] with the dependency list.
type CalculatedDPDetail struct {
	CalculatedDPSummary
	DependsOn []string `json:"depends_on,omitempty"`
}

// toCalculatedDPSummary renders an AttachableDataPoint as a CalculatedDPSummary.
// ch and labels feed the translated-name resolution; both are
// nil-tolerant (the field is simply omitted then).
func toCalculatedDPSummary(dp device.AttachableDataPoint, ch *device.Channel, labels ParameterLabeler, serialSuffix string) CalculatedDPSummary {
	key := dp.DataPointKey()
	s := CalculatedDPSummary{
		Name:     key.Parameter,
		UniqueID: cdpUniqueID(dp, serialSuffix),
	}
	s.TranslatedName = CalculatedDPTranslatedName(ch, key.Parameter, labels)
	if cdp, ok := dp.(device.CategorisedDataPoint); ok {
		s.Category = string(cdp.Category())
	}
	// Read the value through the RawValue accessor that the
	// *generic.Sensor-backed types expose.
	type floatValuer interface {
		RawValue() (any, bool)
		ModifiedAt() time.Time
	}
	if fv, ok := dp.(floatValuer); ok {
		raw, observed := fv.RawValue()
		s.Value = raw
		s.Observed = observed
		if observed {
			if m, mOK := dp.(interface{ Multiplier() float64 }); mOK {
				if dv, dvOK := generic.DisplayValue(raw, m.Multiplier()); dvOK {
					s.DisplayValue = dv
				}
			}
		}
		if t := fv.ModifiedAt(); !t.IsZero() {
			s.ModifiedAt = t.UTC().Format("2006-01-02T15:04:05.000Z")
		}
	}
	s.Available = CalculatedDPAvailable(dp, s.Observed)
	return s
}

// CalculatedDPAvailable mirrors the `available` flag the generic data-point
// state payload computes (observed AND IsValid). A data point that does not
// expose IsValid falls back to plain observation, matching the north-bound
// convention that an unclassifiable data point is treated as available.
//
// Exported so the WebSocket calc-dp renderer emits the identical flag —
// REST and WS consumers must not disagree about a data point's availability.
func CalculatedDPAvailable(dp device.AttachableDataPoint, observed bool) bool {
	v, ok := dp.(interface{ IsValid() bool })
	if !ok {
		// Unclassifiable: no validity gate to apply, so observation alone
		// decides. Stated rather than folded into the rule below, because it
		// is this layer's convention and not the model's.
		return observed
	}
	return generic.ReadingAvailable(observed, v.IsValid())
}

// CalculatedDPInternal reports whether the model marked dp as not to be
// created ([hmenum.DataPointUsageNoCreate]): a blind's level pair and a
// light's hue and saturation pair feed their custom data point and are no
// entity of their own. Neither REST nor WebSocket serves them — a client
// builds an entity per record, and their name (`COMBINED/…`) is no path
// segment the by-name route could take.
func CalculatedDPInternal(dp device.AttachableDataPoint) bool {
	f, ok := dp.(interface {
		ForcedUsage() (hmenum.DataPointUsage, bool)
	})
	if !ok {
		return false
	}
	usage, forced := f.ForcedUsage()
	return forced && usage == hmenum.DataPointUsageNoCreate
}

// CalculatedDPTranslatedName resolves the locale-aware entity name for
// a calculated/combined data point (device.TranslatedDataPointLabel →
// naming.EntityDisplayName) for REST and WS. MQTT discovery names it with
// the translation alone, without the channel's part. The custom translation catalogue
// carries entries for the synthetic calculated parameters (lowercase
// keys: dew_point → "Taupunkt", duration → "Zeitdauer", …) — the same
// catalogue the reference stack consults — so the usual outcome is the
// localised label; the title-cased fallback only covers parameters
// without an entry.
func CalculatedDPTranslatedName(ch *device.Channel, parameter string, labels ParameterLabeler) string {
	if ch == nil {
		return ""
	}
	t, ok := labels.(device.ParameterTranslator)
	if !ok {
		return naming.TitleCaseParameter(parameter)
	}
	label, labelOmitted := device.TranslatedDataPointLabel(ch, parameter, ch.Type, t)
	name, _ := naming.EntityDisplayName(label, labelOmitted, parameter)
	return name
}

// sourceParameterProvider is implemented by every calculated sensor that
// embeds the model's sourceSink (internal/model/calculated/state_uncertain.go)
// — every shipping calculated data point. dependsOn reads the actual
// resolved source set instead of re-deriving it from the parameter name, so
// the REST projection tracks whatever a sensor's Subscribe hook wires up
// (including a fallback like OPERATING_VOLTAGE_LEVEL's OPERATING_VOLTAGE /
// BATTERY_STATE choice) without needing its own copy of that logic.
type sourceParameterProvider interface {
	SourceParameters() []string
}

// dependsOn returns the wire parameters dp actually depends on, as resolved
// by the model's Subscribe wiring. A calculated data point that has not been
// subscribed yet (no channel to resolve sources from) or that does not
// implement [sourceParameterProvider] reports no dependencies rather than a
// guessed one.
func dependsOn(dp device.AttachableDataPoint) []string {
	if sp, ok := dp.(sourceParameterProvider); ok {
		return sp.SourceParameters()
	}
	return nil
}

// lookupCalculatedDPByChannelAndName finds the calculated DP by channel number
// and name.
// Returns the hosting channel alongside so callers can resolve the
// channel-typed translated name.
func lookupCalculatedDPByChannelAndName(d *device.Device, channelNo int, name string) (device.AttachableDataPoint, *device.Channel, bool) {
	// Find the channel by number.
	for _, ch := range d.Channels() {
		if ch.Number != channelNo {
			continue
		}
		for _, dp := range ch.CalculatedDataPoints() {
			if dp.DataPointKey().Parameter == name && !CalculatedDPInternal(dp) {
				return dp, ch, true
			}
		}
	}
	return nil, nil, false
}

// --- handlers ---

// ListCalculatedDataPoints returns all calculated DPs on a channel.
//
//	GET /api/v1/devices/{addr}/channels/{no}/calc-dps
func ListCalculatedDataPoints(idx DeviceIndex, labels ParameterLabeler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		addr := chi.URLParam(r, "addr")
		d, ok := idx.Device(r.Context(), addr)
		if !ok {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "Device not found", addr))
			return
		}
		noStr := chi.URLParam(r, "no")
		chNo, err := strconv.Atoi(noStr)
		if err != nil {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeBadRequest, r, "Invalid channel number", noStr))
			return
		}
		// Find the channel.
		chAddr := addr + ":" + noStr
		ch := d.Channel(chAddr)
		if ch == nil {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "Channel not found", chAddr))
			return
		}
		_ = chNo
		dps := ch.CalculatedDataPoints()
		serial := serialSuffixForChannel(r.Context(), idx, ch)
		out := make([]CalculatedDPSummary, 0, len(dps))
		for _, dp := range dps {
			if CalculatedDPInternal(dp) {
				continue
			}
			out = append(out, toCalculatedDPSummary(dp, ch, labels, serial))
		}
		JSON(w, http.StatusOK, out)
	}
}

// GetCalculatedDataPoint returns a single calculated DP by name.
//
//	GET /api/v1/devices/{addr}/channels/{no}/calc-dps/{name}
func GetCalculatedDataPoint(idx DeviceIndex, labels ParameterLabeler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		addr := chi.URLParam(r, "addr")
		d, ok := idx.Device(r.Context(), addr)
		if !ok {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "Device not found", addr))
			return
		}
		noStr := chi.URLParam(r, "no")
		chNo, err := strconv.Atoi(noStr)
		if err != nil {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeBadRequest, r, "Invalid channel number", noStr))
			return
		}
		name := chi.URLParam(r, "name")
		dp, ch, found := lookupCalculatedDPByChannelAndName(d, chNo, name)
		if !found {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "Calculated data point not found", name))
			return
		}
		summary := toCalculatedDPSummary(dp, ch, labels, serialSuffixForChannel(r.Context(), idx, ch))
		detail := CalculatedDPDetail{
			CalculatedDPSummary: summary,
			DependsOn:           dependsOn(dp),
		}
		JSON(w, http.StatusOK, detail)
	}
}
