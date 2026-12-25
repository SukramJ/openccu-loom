// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import (
	"time"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// FeatureRequirement is one condition the feature catalog names for a
// feature a variant offers only conditionally: a credential scope, an
// add-on, a capability of the system, a configuration switch.
type FeatureRequirement struct {
	// Kind is the catalog's requirement kind (system, capability, addon,
	// scope, backend, config).
	Kind string
	// Value names the scope, add-on, capability or setting.
	Value string
	// Note is the catalog's explanation per language; may be empty.
	Note map[string]string
}

// FeatureReport is one feature's state as a surface reports it: the
// availability, how the data reaches the daemon, how often it is read and,
// for a feature that is missing, what would unlock it.
type FeatureReport struct {
	FeatureState
	// Delivery is the catalog's delivery of the feature, narrowed by what
	// runs right now; empty for a key the catalog does not carry.
	Delivery hmenum.FeatureDelivery
	// PollInterval is the period of the job that reads the feature's data;
	// zero when no such job runs on this central.
	PollInterval time.Duration
	// Unlock is what the catalog's cell of the central's variant requires,
	// for a feature that is not available; empty otherwise.
	Unlock []FeatureRequirement
}

// featurePollJob names the scheduler job that reads a polled feature's
// data (the job names RegisterStandardJobs registers); empty for a feature
// no job reads.
func featurePollJob(k hmenum.Feature) string {
	switch k { //nolint:exhaustive // only the polled features have a job
	case hmenum.FeatureHubSysvars:
		return "hub.sysvar_refresh"
	case hmenum.FeatureHubPrograms:
		return "hub.program_refresh"
	case hmenum.FeatureHubInbox:
		return "hub.inbox_refresh"
	case hmenum.FeatureHubServiceMessages:
		return "hub.service_messages_refresh"
	case hmenum.FeatureHubAlarmMessages:
		return "hub.alarm_messages_refresh"
	case hmenum.FeatureHubSystemUpdate:
		return "hub.system_update_refresh"
	case hmenum.FeatureConnectivity:
		return "hub.connectivity_refresh"
	case hmenum.FeatureRadioDutyCycle:
		return "hub.bidcos_interfaces_refresh"
	default:
		return ""
	}
}

// FeatureReports returns the central's feature set together with one
// report per feature key. The catalog supplies the delivery and the unlock
// hints; a catalog that does not load leaves both empty and the
// availability as it is.
func (u *Unit) FeatureReports() (f Features, reports map[hmenum.Feature]FeatureReport) {
	f = u.Features()
	cat, catErr := ccudata.FeatureCatalog()
	intervals := u.jobIntervals()
	keys := hmenum.AllFeatures()
	out := make(map[hmenum.Feature]FeatureReport, len(keys))
	for _, k := range keys {
		r := FeatureReport{FeatureState: f.State(k)}
		if catErr == nil {
			entry, cell, ok := ccudata.FeatureCatalogCell(cat, string(k), string(f.Variant()))
			if entry.Key != "" {
				r.Delivery = hmenum.FeatureDelivery(entry.Delivery)
			}
			if ok && !r.Available {
				for _, req := range cell.Requires {
					r.Unlock = append(r.Unlock, FeatureRequirement{Kind: req.Kind, Value: req.Value, Note: req.Note})
				}
			}
		}
		out[k] = r
	}
	// Pushed system variable values arrive between the scheduled reads,
	// which keep running for the structure (ADR 0095).
	if s := out[hmenum.FeatureHubSysvars]; s.Delivery == hmenum.FeatureDeliveryPoll && f.Available(hmenum.FeatureHubSysvarsPush) {
		s.Delivery = hmenum.FeatureDeliveryHybrid
		out[hmenum.FeatureHubSysvars] = s
	}
	for k, s := range out {
		job := featurePollJob(k)
		if job == "" || (s.Delivery != hmenum.FeatureDeliveryPoll && s.Delivery != hmenum.FeatureDeliveryHybrid) {
			continue
		}
		s.PollInterval = intervals[job]
		out[k] = s
	}
	return f, out
}

// jobIntervals maps each registered scheduler job to its period.
func (u *Unit) jobIntervals() map[string]time.Duration {
	if u.Scheduler == nil {
		return nil
	}
	jobs := u.Scheduler.Jobs()
	out := make(map[string]time.Duration, len(jobs))
	for _, j := range jobs {
		out[j.Name] = j.Interval
	}
	return out
}
