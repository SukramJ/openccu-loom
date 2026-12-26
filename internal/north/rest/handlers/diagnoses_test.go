// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type diagnosesStub struct {
	open    []hmevent.Diagnosis
	central string
}

func (s *diagnosesStub) OpenDiagnoses(_ context.Context, central string) []hmevent.Diagnosis {
	s.central = central
	return s.open
}

// TestListDiagnosesAnswersAnItemsListNeverNull pins the response shape:
// an `items` list, empty rather than null when nothing is open, and the
// central filter handed to the reader.
func TestListDiagnosesAnswersAnItemsListNeverNull(t *testing.T) {
	t.Parallel()
	stub := &diagnosesStub{}
	rec := httptest.NewRecorder()
	ListDiagnoses(stub)(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnoses?central=ccu-a", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if got := rec.Body.String(); got != "{\"items\":[]}\n" && got != `{"items":[]}` {
		t.Fatalf("body %q, want an empty items list", got)
	}
	if stub.central != "ccu-a" {
		t.Errorf("central filter reached the reader as %q", stub.central)
	}

	stub.open = []hmevent.Diagnosis{{
		Key: "ccu-a/ccu-reachability", Code: "ccu-booting", Kind: "ccu-reachability",
		Scope: hmevent.DiagnosisScope{CentralName: "ccu-a"}, State: hmevent.DiagnosisOpen,
	}}
	rec = httptest.NewRecorder()
	ListDiagnoses(stub)(rec, httptest.NewRequest(http.MethodGet, "/api/v1/diagnoses", http.NoBody))
	var body struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 1 || body.Items[0]["code"] != "ccu-booting" || body.Items[0]["state"] != "open" {
		t.Fatalf("items %v", body.Items)
	}
	for _, k := range []string{"parent", "shared", "placeholders"} {
		if body.Items[0][k] == nil {
			t.Errorf("%s is null on the wire", k)
		}
	}
}
