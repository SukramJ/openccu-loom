// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import openccudata "sukramj.dev/go-openccu-data"

// FeatureCatalogPathLoom is the catalog's access path for a system reached
// through this daemon; the other path ("direct") is a client that talks to
// the system itself.
const FeatureCatalogPathLoom = "loom"

// FeatureCatalog returns the curated feature catalog of the data-artifact
// module: per feature key its group, its default delivery, its names and,
// per system variant and access path, whether the variant offers it and
// what a conditional offer requires. The module decodes it once; the error
// reports a broken or schema-incompatible document.
func FeatureCatalog() (openccudata.FeatureCatalog, error) {
	return openccudata.LoadFeatureCatalog()
}

// FeatureCatalogCell returns the cell of feature key for variant on the
// loom path, and whether the catalog has one.
func FeatureCatalogCell(cat openccudata.FeatureCatalog, key, variant string) (openccudata.CatalogFeature, openccudata.CatalogCell, bool) {
	for _, f := range cat.Features {
		if f.Key != key {
			continue
		}
		c, ok := f.Support[variant+"/"+FeatureCatalogPathLoom]
		return f, c, ok
	}
	return openccudata.CatalogFeature{}, openccudata.CatalogCell{}, false
}
