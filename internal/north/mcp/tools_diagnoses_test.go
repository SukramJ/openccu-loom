// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp_test

import (
	"context"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/north/mcp"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type fakeDiagnoses struct {
	open      []hmevent.Diagnosis
	gotFilter string
}

func (f *fakeDiagnoses) OpenDiagnoses(_ context.Context, central string) []hmevent.Diagnosis {
	f.gotFilter = central
	var out []hmevent.Diagnosis
	for i := range f.open {
		if central == "" || f.open[i].Scope.CentralName == central {
			out = append(out, f.open[i])
		}
	}
	return out
}

// TestListDiagnosesServesTheOpenSetInWireForm pins that list_diagnoses
// hands the assistant the same wire form REST serves, scoped by
// central_name, with lists that are never null.
func TestListDiagnosesServesTheOpenSetInWireForm(t *testing.T) {
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	reader := &fakeDiagnoses{open: []hmevent.Diagnosis{
		{
			Key: "alpha/ccu-reachability", Code: "ccu-auth-refused", Kind: "ccu-reachability",
			Severity: "error", Responsibility: "user",
			Scope: hmevent.DiagnosisScope{CentralName: "alpha"}, Placeholders: map[string]string{"central": "alpha"},
			State: hmevent.DiagnosisOpen, Since: since,
		},
		{
			Key: "beta/ccu-reachability", Code: "ccu-booting", Kind: "ccu-reachability",
			Scope: hmevent.DiagnosisScope{CentralName: "beta"}, State: hmevent.DiagnosisOpen, Since: since,
		},
	}}
	cs := connect(t, mcp.Deps{
		Centrals:  &fakeCentrals{names: []string{"alpha", "beta"}},
		Devices:   newFakeDevices(),
		Diagnoses: reader,
	})
	defer cs.Close()

	res := callTool(t, cs, "list_diagnoses", map[string]any{"central_name": "alpha"})
	if res.IsError {
		t.Fatalf("list_diagnoses returned error: %v", res.Content)
	}
	var out struct {
		Diagnoses []hmapi.Diagnosis `json:"diagnoses"`
	}
	unmarshalStructured(t, res, &out)
	if reader.gotFilter != "alpha" {
		t.Fatalf("central_name reached the reader as %q", reader.gotFilter)
	}
	if len(out.Diagnoses) != 1 {
		t.Fatalf("got %d diagnoses, want the one of alpha", len(out.Diagnoses))
	}
	d := out.Diagnoses[0]
	if d.Code != "ccu-auth-refused" || d.Responsibility != "user" || d.Scope.Central != "alpha" ||
		d.State != "open" || !d.Since.Equal(since) || d.Placeholders["central"] != "alpha" {
		t.Errorf("wire form %+v", d)
	}
	if d.Parent == nil || d.Shared == nil {
		t.Error("parent/shared must be lists, never null")
	}
}
