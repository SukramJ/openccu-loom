//go:build e2e

// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

type e2eReportHead struct {
	ID      string `json:"id"`
	Trigger string `json:"trigger"`
	Outcome string `json:"outcome"`
	Code    string `json:"code"`
	Pinned  bool   `json:"pinned"`
	Compact bool   `json:"compact"`
}

// A diagnosis that opens on a running daemon names a report the daemon
// keeps: the recorder of the central the composition root built hands its
// cut to the report service, which keeps it pinned until the diagnosis
// clears and then keeps it compact. The CCU boots not ready, so the cut
// happens before the first registration (trigger `start`).
func TestE2EADiagnosisNamesAKeptReport(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{
		AuthMode:                harness.AuthSession,
		StartCCUNotReady:        true,
		CheckConnectionInterval: 2 * time.Second,
	})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}

	booting := awaitOpen(t, h, 60*time.Second, func(d e2eDiagnosis) bool {
		return d.Scope.InterfaceID == "" && d.Code == "ccu-booting"
	})
	id := reportIDOf(t, h, booting.Key)
	if id == "" {
		t.Fatalf("the open diagnosis %s names no report", booting.Key)
	}

	head := awaitReportHead(t, h, 30*time.Second, id, func(r e2eReportHead) bool { return r.Pinned })
	if head.Trigger != "start" || head.Code != "ccu-booting" || head.Outcome != "failed" {
		t.Fatalf("report head = %+v, want a pinned start report of ccu-booting", head)
	}

	status, full := getReport(t, h, "/api/v1/diagnostic-reports/"+id+"?variant=full")
	if status != http.StatusOK {
		t.Fatalf("GET full report: %d %s", status, full)
	}
	var doc struct {
		Schema    string                   `json:"schema"`
		Scope     struct{ Central string } `json:"scope"`
		Diagnosis struct {
			Code  string            `json:"code"`
			Steps []json.RawMessage `json:"steps"`
		} `json:"diagnosis"`
		Findings []struct{ Probe, Result string } `json:"findings"`
	}
	if err := json.Unmarshal(full, &doc); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if doc.Schema != "openccu-loom.report/v1" || doc.Scope.Central != "ccu-e2e" || doc.Diagnosis.Code != "ccu-booting" ||
		len(doc.Diagnosis.Steps) == 0 || len(doc.Findings) == 0 {
		t.Fatalf("full report = %s", full)
	}

	status, md := getReport(t, h, "/api/v1/diagnostic-reports/"+id+"?format=markdown")
	if status != http.StatusOK || !strings.Contains(string(md), "ccu-booting") || strings.Contains(string(md), "ccu-e2e") {
		t.Fatalf("public Markdown (status %d) must name the code and not the central:\n%s", status, md)
	}

	h.SetCCUReady(true)
	head = awaitReportHead(t, h, 90*time.Second, id, func(r e2eReportHead) bool { return !r.Pinned })
	if !head.Compact || head.Trigger != "recovered" || head.Outcome != "recovered" {
		t.Fatalf("report head after recovery = %+v, want it compact and recovered", head)
	}

	body, _ := json.Marshal(map[string]string{"central": "ccu-e2e"})
	req, err := h.REST().NewRequest(http.MethodPost, "/api/v1/diagnostic-reports", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("POST cut: %d %s", resp.StatusCode, b)
	}
}

// reportIDOf reads the report id of the open diagnosis key.
func reportIDOf(t *testing.T, h *harness.Harness, key string) string {
	t.Helper()
	status, raw := getReport(t, h, "/api/v1/diagnoses")
	if status != http.StatusOK {
		t.Fatalf("GET diagnoses: %d", status)
	}
	var body struct {
		Items []struct {
			Key      string `json:"key"`
			ReportID string `json:"report_id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	for _, d := range body.Items {
		if d.Key == key {
			return d.ReportID
		}
	}
	return ""
}

func awaitReportHead(t *testing.T, h *harness.Harness, within time.Duration, id string, match func(e2eReportHead) bool) e2eReportHead {
	t.Helper()
	deadline := time.Now().Add(within)
	var last []e2eReportHead
	for time.Now().Before(deadline) {
		status, raw := getReport(t, h, "/api/v1/diagnostic-reports?central=ccu-e2e")
		if status != http.StatusOK {
			t.Fatalf("GET report list: %d %s", status, raw)
		}
		var body struct {
			Items []e2eReportHead `json:"items"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		last = body.Items
		for _, r := range last {
			if r.ID == id && match(r) {
				return r
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("report %s did not reach the wanted state within %s; list: %+v", id, within, last)
	return e2eReportHead{}
}

func getReport(t *testing.T, h *harness.Harness, path string) (status int, body []byte) {
	t.Helper()
	req, err := h.REST().NewRequest(http.MethodGet, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := h.REST().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}
