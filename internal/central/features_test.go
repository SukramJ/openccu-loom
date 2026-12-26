// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package central

import (
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

func TestFeaturesZeroValueIsNotReady(t *testing.T) {
	t.Parallel()
	var f Features
	if f.Known() {
		t.Error("zero Features reports Known")
	}
	s := f.State(hmenum.FeatureHubSysvars)
	if s.Available || s.Reason != hmenum.FeatureReasonNotReady {
		t.Errorf("zero Features state = %+v, want unavailable/not_ready", s)
	}
}

func TestFeaturesUnlistedKeyIsNotSupported(t *testing.T) {
	t.Parallel()
	f := NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{
		hmenum.FeatureHubSysvars: {Available: true},
	})
	if !f.Available(hmenum.FeatureHubSysvars) {
		t.Error("listed feature not available")
	}
	if s := f.State(hmenum.FeatureTaxonomyTree); s.Available || s.Reason != hmenum.FeatureReasonNotSupported {
		t.Errorf("unlisted feature state = %+v, want not_supported_by_system", s)
	}
}

func TestFeaturesRequireWrapsTheLegacyError(t *testing.T) {
	t.Parallel()
	legacy := errors.New("unsupported")
	f := NewFeatures(hmenum.SystemTypeOpenCCULite, hmenum.SystemVariantOpenCCULite, map[hmenum.Feature]FeatureState{
		hmenum.FeatureSystemReboot: {Reason: hmenum.FeatureReasonMissingScope, Scope: "power"},
	})
	err := f.Require("lite", hmenum.FeatureSystemReboot, legacy)
	var fe *hmerr.FeatureUnavailableError
	if !errors.As(err, &fe) {
		t.Fatalf("Require = %v, want a FeatureUnavailableError", err)
	}
	if fe.Scope != "power" || fe.Reason != hmenum.FeatureReasonMissingScope || fe.Central != "lite" {
		t.Errorf("refusal = %+v", fe)
	}
	if !errors.Is(err, legacy) {
		t.Error("Require lost the legacy error")
	}
	if err := f.Require("lite", hmenum.FeatureSystemReboot, nil); err == nil {
		t.Error("Require returned nil for an unavailable feature")
	}
	ok := NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{hmenum.FeatureSystemReboot: {Available: true}})
	if err := ok.Require("ccu", hmenum.FeatureSystemReboot, legacy); err != nil {
		t.Errorf("Require for an available feature = %v, want nil", err)
	}
}

func TestSetFeaturesPublishesOnlyOnChange(t *testing.T) {
	t.Parallel()
	u, err := New(Config{Name: "feat"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	var got int
	unsub := u.EventBus.Subscribe(func(e hmevent.CentralFeaturesChangedEvent) {
		if e.CentralName == "feat" {
			got++
		}
	})
	defer unsub()

	set := NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{hmenum.FeatureHubSysvars: {Available: true}})
	u.SetFeatures(set)
	u.SetFeatures(NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{hmenum.FeatureHubSysvars: {Available: true}}))
	if got != 1 {
		t.Fatalf("events after an unchanged re-set = %d, want 1", got)
	}
	u.SetFeatures(NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{hmenum.FeatureHubSysvars: {Reason: hmenum.FeatureReasonNotSupported}}))
	if got != 2 {
		t.Fatalf("events after a change = %d, want 2", got)
	}
	if u.Features().Available(hmenum.FeatureHubSysvars) {
		t.Error("Features() does not return the latest set")
	}
}

// A probe result fills a key the resolved set leaves open, whichever of the
// two arrives first, and never overrides a key the set decided.
func TestRecordFeatureProbeFillsOnlyAnOpenKey(t *testing.T) {
	t.Parallel()
	u, err := New(Config{Name: "probe"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	push := hmenum.FeatureHubSysvarsPush
	// The probe answers before the bring-up resolved the set.
	u.RecordFeatureProbe(push, FeatureState{Available: true})
	if s := u.Features().State(push); s.Available || s.Reason != hmenum.FeatureReasonNotReady {
		t.Errorf("before the first set: %+v, want not_ready", s)
	}
	open := NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{push: {Reason: hmenum.FeatureReasonNotReady}})
	u.SetFeatures(open)
	if !u.Features().Available(push) {
		t.Errorf("open key after the set: %+v, want the probe's result", u.Features().State(push))
	}
	u.RecordFeatureProbe(push, FeatureState{Reason: hmenum.FeatureReasonProbeFailed})
	if s := u.Features().State(push); s.Reason != hmenum.FeatureReasonProbeFailed {
		t.Errorf("after a failed probe: %+v, want probe_failed", s)
	}
	closed := NewFeatures(hmenum.SystemTypeCCU, hmenum.SystemVariantOpenCCU, map[hmenum.Feature]FeatureState{push: {Reason: hmenum.FeatureReasonNotConfigured}})
	u.RecordFeatureProbe(push, FeatureState{Available: true})
	u.SetFeatures(closed)
	if s := u.Features().State(push); s.Available || s.Reason != hmenum.FeatureReasonNotConfigured {
		t.Errorf("decided key: %+v, want the set's not_configured", s)
	}
}

// The report carries the catalog's delivery and, for a missing feature, the
// requirements of the central's own catalog cell.
func TestFeatureReportsCarryDeliveryUnlockAndInterval(t *testing.T) {
	t.Parallel()
	u, err := New(Config{Name: "report"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	u.SetFeatures(NewFeatures(hmenum.SystemTypeOpenCCULite, hmenum.SystemVariantOpenCCULite, map[hmenum.Feature]FeatureState{
		hmenum.FeatureHubSysvars:         {Available: true},
		hmenum.FeatureSystemBackupCreate: {Reason: hmenum.FeatureReasonMissingScope, Scope: "backup"},
	}))
	_, reports := u.FeatureReports()
	if got := reports[hmenum.FeatureSystemBackupCreate]; got.Delivery != hmenum.FeatureDeliveryOnDemand || len(got.Unlock) != 1 ||
		got.Unlock[0].Kind != "scope" || got.Unlock[0].Value != "backup" {
		t.Errorf("backup report = %+v, want on_demand with the backup scope as the unlock", got)
	}
	if got := reports[hmenum.FeatureHubSysvars]; got.Delivery != hmenum.FeatureDeliveryPoll || len(got.Unlock) != 0 {
		t.Errorf("sysvars report = %+v, want poll without an unlock", got)
	}
	if len(reports) != len(hmenum.AllFeatures()) {
		t.Errorf("%d reports for %d features", len(reports), len(hmenum.AllFeatures()))
	}
}
