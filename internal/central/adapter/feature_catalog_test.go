// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"slices"
	"testing"

	openccudata "sukramj.dev/go-openccu-data"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// catalogCellFromState is the catalog cell a CCU feature table's state
// stands for: offered is "supported", a system without it "unsupported",
// and a key the table leaves open for a probe "conditional" on a capability
// of the system. Configuration switches are on here, so not_configured
// does not occur.
func catalogCellFromState(s central.FeatureState) (status string, kinds []string) {
	switch {
	case s.Available:
		return "supported", nil
	case s.Reason == hmenum.FeatureReasonNotReady:
		return "conditional", []string{"capability"}
	default:
		return "unsupported", nil
	}
}

// catalogCellFromLiteRequirement is the catalog cell a row of the
// openccu-lite table stands for.
func catalogCellFromLiteRequirement(r liteRequirement) (status string, reqs []string) {
	if r.never {
		return "unsupported", nil
	}
	if r.logic {
		reqs = append(reqs, "addon="+string(logicInterface))
	}
	if r.scope != "" {
		reqs = append(reqs, "scope="+r.scope)
	}
	if len(reqs) == 0 {
		return "supported", nil
	}
	return "conditional", reqs
}

// The feature tables state what each variant offers through the daemon;
// the catalog's loom cells say the same, so a surface comparing variants
// never contradicts what a central of that variant reports.
func TestFeatureTablesMatchTheCatalog(t *testing.T) {
	t.Parallel()
	cat, err := ccudata.FeatureCatalog()
	if err != nil {
		t.Fatalf("FeatureCatalog: %v", err)
	}
	ccuSets := map[hmenum.SystemVariant]central.Features{
		hmenum.SystemVariantCCU:          ccuFeatures(ccuFeatureInput{Model: "CCU", SysvarPush: true, SysvarHistory: true}),
		hmenum.SystemVariantOpenCCU:      ccuFeatures(ccuFeatureInput{Model: "OpenCCU", SysvarPush: true, SysvarHistory: true}),
		hmenum.SystemVariantOpenCCUHaApp: ccuFeatures(ccuFeatureInput{Model: "OpenCCU", IsHaApp: true, SysvarPush: true, SysvarHistory: true}),
	}
	for variant, f := range ccuSets {
		if f.Variant() != variant {
			t.Errorf("table for %s reports variant %q", variant, f.Variant())
		}
	}
	for _, k := range hmenum.AllFeatures() {
		for variant, f := range ccuSets {
			_, cell, ok := ccudata.FeatureCatalogCell(cat, string(k), string(variant))
			if !ok {
				t.Errorf("%s: the catalog has no %s/loom cell", k, variant)
				continue
			}
			status, kinds := catalogCellFromState(f.State(k))
			if cell.Status != status || !slices.Equal(requirementKinds(cell), kinds) {
				t.Errorf("%s on %s: table says %s %v, catalog says %s %v", k, variant, status, kinds, cell.Status, requirementKinds(cell))
			}
		}
		_, cell, ok := ccudata.FeatureCatalogCell(cat, string(k), string(hmenum.SystemVariantOpenCCULite))
		if !ok {
			t.Errorf("%s: the catalog has no openccu_lite/loom cell", k)
			continue
		}
		status, reqs := catalogCellFromLiteRequirement(liteFeatureTable[k])
		if cell.Status != status || !slices.Equal(requirementPairs(cell), reqs) {
			t.Errorf("%s on openccu_lite: table says %s %v, catalog says %s %v", k, status, reqs, cell.Status, requirementPairs(cell))
		}
	}
}

func requirementKinds(c openccudata.CatalogCell) []string {
	out := make([]string, 0, len(c.Requires))
	for _, r := range c.Requires {
		out = append(out, r.Kind)
	}
	return out
}

func requirementPairs(c openccudata.CatalogCell) []string {
	out := make([]string, 0, len(c.Requires))
	for _, r := range c.Requires {
		out = append(out, r.Kind+"="+r.Value)
	}
	return out
}
