// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package hmenum

import (
	"testing"

	openccudata "sukramj.dev/go-openccu-data"
)

// catalogOriginPending are feature keys this daemon reports whose catalog
// entry does not name it as their origin yet. The catalog of the
// data-artifact module v0.5.0 lists both as "catalog" features, written before
// the daemon shipped them; the entry goes once the catalog says "loom".
var catalogOriginPending = map[Feature]bool{
	FeatureHubSysvarsPush:       true,
	FeatureHubSysvarsChangeTime: true,
}

// The feature catalog leads: every key the daemon reports is in it with
// the daemon as its origin, and every key the catalog attributes to the
// daemon is one it reports. A key added on one side only fails here.
func TestFeatureKeysMatchTheCatalog(t *testing.T) {
	t.Parallel()
	cat, err := openccudata.LoadFeatureCatalog()
	if err != nil {
		t.Fatalf("LoadFeatureCatalog: %v", err)
	}
	origin := make(map[string]string, len(cat.Features))
	for _, f := range cat.Features {
		origin[f.Key] = f.Origin
	}
	ours := make(map[Feature]bool, len(AllFeatures()))
	for _, k := range AllFeatures() {
		ours[k] = true
		o, ok := origin[string(k)]
		switch {
		case !ok:
			t.Errorf("%s is not in the feature catalog", k)
		case o == "loom" && catalogOriginPending[k]:
			t.Errorf("%s: the catalog names the daemon as its origin now; drop it from catalogOriginPending", k)
		case o != "loom" && !catalogOriginPending[k]:
			t.Errorf("%s: catalog origin %q, want loom", k, o)
		}
	}
	for key, o := range origin {
		if o == "loom" && !ours[Feature(key)] {
			t.Errorf("the catalog attributes %s to the daemon, which does not report it", key)
		}
	}
	for k := range catalogOriginPending {
		if !ours[k] {
			t.Errorf("catalogOriginPending names %s, which is no feature key", k)
		}
	}
}

// Every delivery word the catalog uses is a FeatureDelivery value.
func TestCatalogDeliveriesAreKnown(t *testing.T) {
	t.Parallel()
	cat, err := openccudata.LoadFeatureCatalog()
	if err != nil {
		t.Fatalf("LoadFeatureCatalog: %v", err)
	}
	known := map[FeatureDelivery]bool{
		FeatureDeliveryPush: true, FeatureDeliveryPoll: true,
		FeatureDeliveryHybrid: true, FeatureDeliveryOnDemand: true,
	}
	for _, f := range cat.Features {
		if !known[FeatureDelivery(f.Delivery)] {
			t.Errorf("%s: delivery %q is no FeatureDelivery", f.Key, f.Delivery)
		}
	}
	for _, v := range []SystemVariant{SystemVariantCCU, SystemVariantOpenCCU, SystemVariantOpenCCUHaApp, SystemVariantOpenCCULite} {
		if _, ok := cat.Variants[string(v)]; !ok {
			t.Errorf("variant %s is not in the catalog", v)
		}
	}
}
