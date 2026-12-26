// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// SystemCCUReader is the read facade `GET /api/v1/system/ccu` pulls
// from. The adapter walks the daemon's central registry and emits one
// SystemCCUEntry per configured CCU.
type SystemCCUReader interface {
	List(ctx context.Context) []SystemCCUEntry
}

// SystemCCUEntry surfaces the CCU-side metadata HA Repair-Flows and
// the SPA's diagnostics view need: identity (name, central-id,
// hostname, URL), software (model, version), and the configured
// interface list. Empty-string fields mean "not yet discovered" —
// the daemon populates `SystemInformation` after the first connect
// round; until then everything except `name` and `configured_interfaces`
// may be empty.
type SystemCCUEntry struct {
	// Name is the daemon-local central name (config-driven).
	Name string `json:"name"`
	// Host is the configured CCU hostname / IP.
	Host string `json:"host"`
	// Available reports whether the central is operational: its overall health
	// status is neither unknown nor unhealthy.
	Available bool `json:"available"`
	// Model surfaces SystemInfo.Model: the system's product family, not a
	// hardware model. A CCU central reports "CCU" or "OpenCCU", the two
	// values the backend information script (get_backend_info.fn) reduces
	// the firmware's product name to; an openccu-lite central reports
	// "openccu-lite". Empty until the daemon has read it from the system.
	Model string `json:"model,omitempty"`
	// Version surfaces SystemInfo.Version (CCU software version).
	Version string `json:"version,omitempty"`
	// Hostname is the CCU-reported hostname (separate from the
	// configured Host above — they often differ when the CCU is
	// reached via reverse-proxy or alt DNS).
	Hostname string `json:"hostname,omitempty"`
	// Serial is the live serial the system reports.
	Serial string `json:"serial,omitempty"`
	// KeySerial is the central's key anchor (ADR 0096): the serial every
	// key is built from, kept across a move to new hardware.
	KeySerial string `json:"key_serial,omitempty"`
	// URL is the CCU's configuration URL (typically the WebUI root).
	URL string `json:"url,omitempty"`
	// IsHaApp reports whether the CCU runs the openCCU/HA-app firmware
	// variant — useful for HA-Discovery debugging.
	IsHaApp bool `json:"is_ha_app"`
	// ConfiguredInterfaces lists the InterfaceSpec.Name values from
	// the daemon's config (HmIP-RF, BidCos-RF, …) so HA can validate
	// that the daemon manages the same interfaces the operator
	// expects.
	ConfiguredInterfaces []string `json:"configured_interfaces"`
	// AuthEnabled reports whether the CCU requires authentication on its
	// own interfaces. False both when the CCU runs unauthenticated and
	// when its firmware does not answer the query, so treat it as a hint
	// on a status page rather than as a security guarantee.
	AuthEnabled bool `json:"auth_enabled"`
	// HTTPSRedirectEnabled reports whether the CCU redirects plain HTTP
	// to HTTPS. Same caveat as AuthEnabled.
	HTTPSRedirectEnabled bool `json:"https_redirect_enabled"`
	// Longitude and Latitude are the CCU's astro reference position in
	// decimal degrees, Timezone its configured IANA zone. Pointers so an
	// unresolved position (older firmware, or bring-up not finished) is omitted
	// rather than 0/0 - which is a real place in the Atlantic and would read as
	// a plausible answer.
	Longitude *float64 `json:"longitude,omitempty"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Timezone  string   `json:"timezone,omitempty"`
	// RecoveryModeSupported reports whether this CCU offers a recovery
	// system: the OpenCCU firmware and openccu-lite do, a stock CCU3 has no
	// such method. It is the central's recovery feature from its feature
	// catalog, on a CCU decided by the product label rather than probed. False
	// while the product is still unknown, so a client hides the action instead
	// of offering one that cannot work.
	RecoveryModeSupported bool `json:"recovery_mode_supported"`
	// SystemType is the kind of system behind the central (`ccu`,
	// `openccu-lite`). Empty until the central's first bring-up resolved it.
	SystemType string `json:"system_type,omitempty"`
	// Variant is the feature catalog's column the central belongs to
	// (`ccu`, `openccu`, `openccu_ha_app`, `openccu_lite`; see
	// `GET /system/feature-catalog`). Empty until the product is resolved.
	Variant string `json:"variant,omitempty"`
	// Features reports, for every feature key, whether the central offers
	// it right now and — when not — why: the system has no such feature,
	// the daemon's credential lacks the scope, or the central is not ready
	// yet. A client hides what a central cannot do instead of offering an
	// action that fails.
	Features map[string]CentralFeatureState `json:"features"`
	// CCUInterfaces lists the interface adapters the CCU reports for
	// itself — the CCU-side counterpart to ConfiguredInterfaces above.
	// Omitted until the first successful connect round; a difference
	// between the two lists is the interesting signal.
	CCUInterfaces []SystemCCUInterface `json:"ccu_interfaces,omitempty"`
	// Readiness reports where the central is in its readiness-gated
	// southbound bring-up (see CentralReadiness).
	Readiness CentralReadiness `json:"readiness"`
}

// CentralFeatureState is one feature's availability on a central.
type CentralFeatureState struct {
	Available bool `json:"available"`
	// Reason is `not_supported_by_system`, `missing_scope`, `not_ready`,
	// `addon_not_running`, `not_configured` or `probe_failed`; absent when
	// Available.
	Reason string `json:"reason,omitempty"`
	// Scope names the credential scope that would grant the feature, when
	// Reason is `missing_scope`.
	Scope string `json:"scope,omitempty"`
	// Addon names the add-on that would provide the feature, when Reason
	// is `addon_not_running`.
	Addon string `json:"addon,omitempty"`
	// Delivery is how the feature's data reaches the daemon: `push`,
	// `poll`, `hybrid` (pushed changes between scheduled reads) or
	// `on_demand`.
	Delivery string `json:"delivery,omitempty"`
	// PollIntervalS is the period in seconds of the job that reads the
	// feature's data, where one runs.
	PollIntervalS int `json:"poll_interval_s,omitempty"`
	// Unlock lists what the feature catalog's cell of the central's
	// variant requires, for a feature that is not available.
	Unlock []FeatureRequirement `json:"unlock,omitempty"`
}

// FeatureRequirement is one condition of a conditional catalog cell.
type FeatureRequirement struct {
	// Kind is `system`, `capability`, `addon`, `scope`, `backend` or
	// `config`.
	Kind string `json:"kind"`
	// Value names the scope, add-on, capability or setting.
	Value string `json:"value"`
	// Note explains the requirement per language (`en`, `de`).
	Note map[string]string `json:"note,omitempty"`
}

// CentralFeatureStates renders a central's feature reports for the wire,
// one entry per feature key, so a client never has to guess what an
// absent key means.
func CentralFeatureStates(reports map[hmenum.Feature]central.FeatureReport) map[string]CentralFeatureState {
	out := make(map[string]CentralFeatureState, len(reports))
	for k, r := range reports {
		s := CentralFeatureState{
			Available:     r.Available,
			Reason:        string(r.Reason),
			Scope:         r.Scope,
			Addon:         r.Addon,
			Delivery:      string(r.Delivery),
			PollIntervalS: int(r.PollInterval.Seconds()),
		}
		for _, u := range r.Unlock {
			s.Unlock = append(s.Unlock, FeatureRequirement{Kind: u.Kind, Value: u.Value, Note: u.Note})
		}
		out[string(k)] = s
	}
	return out
}

// SystemCCUInterface is one interface adapter as the CCU itself reports
// it, including the XML-RPC port and endpoint URL it listens on.
type SystemCCUInterface struct {
	Type    string `json:"type"`
	Address string `json:"address"`
	Port    int    `json:"port"`
	URL     string `json:"url,omitempty"`
}

// CentralReadiness surfaces where a central is in its readiness-gated southbound
// bring-up so the SPA can distinguish "still initializing" from "offline".
type CentralReadiness struct {
	Phase            string `json:"phase"` // unknown|waiting_for_ccu|loading_hub|loading_devices|ready
	Ready            bool   `json:"ready"` // southbound bring-up latched complete
	InterfacesLoaded int    `json:"interfaces_loaded"`
	InterfacesTotal  int    `json:"interfaces_total"`
}

// SystemCCU serves the multi-central CCU metadata at
// `GET /api/v1/system/ccu`. The endpoint always returns 200 with an
// `entries` array — empty for daemons that have no central
// configured.
func SystemCCU(reader SystemCCUReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var entries []SystemCCUEntry
		if reader != nil {
			entries = reader.List(r.Context())
		}
		if entries == nil {
			entries = []SystemCCUEntry{}
		}
		if hideCCUCoordinates(r.Context()) {
			entries = withoutCCUCoordinates(entries, hideCCUSerial(r.Context()))
		}
		JSON(w, http.StatusOK, map[string]any{"entries": entries})
	}
}

// withoutCCUCoordinates returns a copy of entries with every network
// coordinate blanked, leaving the parts a viewer legitimately needs on a
// status page: the daemon-local name, availability, readiness, the CCU
// model and firmware version, and the astro position the SPA renders. The
// serial is blanked only when hideSerial is set (see [hideCCUSerial]).
//
// The reader hands back its own snapshot, so this copies before blanking —
// mutating in place would strip the coordinates for every later admin read
// as well.
func withoutCCUCoordinates(entries []SystemCCUEntry, hideSerial bool) []SystemCCUEntry {
	out := make([]SystemCCUEntry, len(entries))
	copy(out, entries)
	for i := range out {
		out[i].Host = ""
		out[i].Hostname = ""
		if hideSerial {
			out[i].Serial = ""
			out[i].KeySerial = ""
		}
		out[i].URL = ""
		// The adapter list itself is not sensitive — which radio the CCU
		// carries is already implied by ConfiguredInterfaces — but the port
		// and endpoint URL are the reachable coordinates.
		if len(out[i].CCUInterfaces) > 0 {
			ifaces := make([]SystemCCUInterface, len(out[i].CCUInterfaces))
			copy(ifaces, out[i].CCUInterfaces)
			for j := range ifaces {
				ifaces[j].Port = 0
				ifaces[j].URL = ""
				ifaces[j].Address = ""
			}
			out[i].CCUInterfaces = ifaces
		}
	}
	return out
}
