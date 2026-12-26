// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// FeatureCatalog serves `GET /api/v1/system/feature-catalog`: the curated
// feature catalog the daemon ships, so a client can set a
// central's own features (`GET /system/ccu`, keyed by the same feature
// keys) beside what the other system variants offer. The document is the
// catalog verbatim; it carries no installation data.
func FeatureCatalog() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cat, err := ccudata.FeatureCatalog()
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Feature catalog unavailable", err)
			return
		}
		JSON(w, http.StatusOK, cat)
	}
}
