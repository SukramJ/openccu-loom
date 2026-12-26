// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"net/http"

	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// DiagnosesReader reads the open diagnoses of the centrals a request may
// see; a non-empty central narrows them to that central.
// `*central.Registry` satisfies it.
type DiagnosesReader interface {
	OpenDiagnoses(ctx context.Context, central string) []hmevent.Diagnosis
}

// ListDiagnoses serves GET /diagnoses: the open set (ADR 0098). It is the
// snapshot a consumer reconciles against; the `diagnosis.changed`
// broadcast only says that something changed. A central the request may
// not see, or that is not registered, contributes nothing.
//
//	?central=<name>   only the named central's diagnoses
func ListDiagnoses(reader DiagnosesReader) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		open := reader.OpenDiagnoses(r.Context(), r.URL.Query().Get("central"))
		resp := hmapi.DiagnosisList{Items: make([]hmapi.Diagnosis, 0, len(open))}
		for i := range open {
			resp.Items = append(resp.Items, diagnosis.ToAPI(&open[i]))
		}
		JSON(w, http.StatusOK, resp)
	}
}
