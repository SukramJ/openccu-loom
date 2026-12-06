// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package main

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// systemCCUAdapter walks the central registry to produce the
// per-central CCU metadata `GET /api/v1/system/ccu` returns. The
// configured-interface list is sourced from resolve, the live
// central-config lookup (see [adapter.CentralConfigResolver]), so a
// central adopted at runtime appears without a daemon restart; the
// registry only knows interfaces after the first connect round, and
// HA-side Repair-Flows want the configured set regardless of the
// runtime connectivity state.
type systemCCUAdapter struct {
	reg     *central.Registry
	resolve adapter.CentralConfigResolver
}

func newSystemCCUAdapter(reg *central.Registry, resolve adapter.CentralConfigResolver) *systemCCUAdapter {
	return &systemCCUAdapter{reg: reg, resolve: resolve}
}

// List returns one SystemCCUEntry per registered central, sorted by
// name (the order [central.Registry.List] already returns). A central
// whose config cannot be resolved (no store entry, disabled, or no
// resolver) still emits an entry — built from whatever the registry
// unit knows — with an empty Host and ConfiguredInterfaces rather than
// being dropped from the list.
func (a *systemCCUAdapter) List(ctx context.Context) []handlers.SystemCCUEntry {
	if a.reg == nil {
		return nil
	}
	units := a.reg.List()
	out := make([]handlers.SystemCCUEntry, 0, len(units))
	for _, c := range units {
		if c == nil {
			continue
		}
		entry := handlers.SystemCCUEntry{Name: c.Name()}
		if a.resolve != nil {
			if cc, ok := a.resolve(ctx, c.Name()); ok {
				entry.Host = cc.Host
				entry.ConfiguredInterfaces = interfaceNames(cc)
			}
		}
		si := c.SystemInformation()
		entry.Available = c.Available()
		entry.Model = si.Model
		entry.Version = si.Version
		entry.Hostname = si.Hostname
		entry.Serial = si.Serial
		entry.KeySerial = si.KeySerial
		entry.URL = si.URL
		entry.IsHaApp = si.IsHaApp
		entry.AuthEnabled = si.AuthEnabled
		entry.HTTPSRedirectEnabled = si.HTTPSRedirectEnabled
		entry.Timezone = si.Timezone
		// Recovery mode is one feature among the rest; the central's
		// profile decides it (on a CCU from the product label).
		feats := c.Features()
		entry.RecoveryModeSupported = feats.Available(hmenum.FeatureSystemRecoveryMode)
		entry.SystemType = string(feats.SystemType())
		entry.Features = featureStates(feats)
		// Only report a position the CCU actually resolved. Exact 0/0 is
		// the zero value of an unresolved read, and reporting it as a
		// coordinate would tell the operator their CCU sits off the coast
		// of Africa instead of "not known yet".
		if si.Longitude != 0 || si.Latitude != 0 {
			lon, lat := si.Longitude, si.Latitude
			entry.Longitude = &lon
			entry.Latitude = &lat
		}
		if ifaces := c.CCUInterfaces(); len(ifaces) > 0 {
			entry.CCUInterfaces = make([]handlers.SystemCCUInterface, 0, len(ifaces))
			for _, ifc := range ifaces {
				entry.CCUInterfaces = append(entry.CCUInterfaces, handlers.SystemCCUInterface{
					Type:    ifc.Type,
					Address: ifc.Address,
					Port:    ifc.Port,
					URL:     ifc.URL,
				})
			}
		}
		r := c.Readiness()
		entry.Readiness = handlers.CentralReadiness{
			Phase:            string(r.Phase),
			Ready:            c.IsSouthboundReady(),
			InterfacesLoaded: r.InterfacesLoaded,
			InterfacesTotal:  r.InterfacesTotal,
		}
		out = append(out, entry)
	}
	return out
}

func interfaceNames(cc config.CentralConfig) []string {
	names := make([]string, 0, len(cc.Interfaces))
	for _, ifc := range cc.Interfaces {
		names = append(names, ifc.Name)
	}
	return names
}

// featureStates renders every feature key of f, so a client never has to
// guess what an absent key means.
func featureStates(f central.Features) map[string]handlers.CentralFeatureState {
	keys := hmenum.AllFeatures()
	out := make(map[string]handlers.CentralFeatureState, len(keys))
	for _, k := range keys {
		s := f.State(k)
		out[string(k)] = handlers.CentralFeatureState{
			Available: s.Available,
			Reason:    string(s.Reason),
			Scope:     s.Scope,
			Addon:     s.Addon,
		}
	}
	return out
}
