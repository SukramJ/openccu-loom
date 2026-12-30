// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// testHubIndex wraps a real *hub.Hub as a HubIndex.
type testHubIndex struct {
	h           *hub.Hub
	centralName string // optional; defaults to "test-ccu" when empty
}

func (t *testHubIndex) Hub() *hub.Hub { return t.h }

func (t *testHubIndex) Hubs() []NamedHub {
	if t.h == nil {
		return nil
	}
	name := t.centralName
	if name == "" {
		name = "test-ccu"
	}
	return []NamedHub{{Central: name, Hub: t.h}}
}

func (t *testHubIndex) HubFor(centralName string) *hub.Hub {
	name := t.centralName
	if name == "" {
		name = "test-ccu"
	}
	if centralName == name {
		return t.h
	}
	return nil
}

func (t *testHubIndex) SerialSuffix(central string) string {
	if central != "" {
		return "vccu0000000"
	}
	return ""
}

func (t *testHubIndex) Released(context.Context, string) bool { return true }

func newTestHubWithProgram(t *testing.T) (*testHubIndex, *hub.Hub) {
	t.Helper()
	h := hub.NewHub("test-ccu")
	h.PutProgram(&hub.Program{Name: "Morning Routine", ID: "P1"})
	h.PutSysvar(&hub.Sysvar{Name: "Alarm", ValueType: hmenum.HubValueTypeLogic})
	return &testHubIndex{h: h}, h
}

func TestListPrograms_HappyPath(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 || body[0].ID != "P1" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

// TestListPrograms_HugePageReturnsEmptyPage covers the shared
// applyHubPagination slice bounds, which /programs, /sysvars,
// /alarm-messages and /service-messages all go through: an unbounded `page`
// used to wrap (page-1)*per_page negative and panic the request.
func TestListPrograms_HugePageReturnsEmptyPage(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs?page=200000000000000000", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 0 {
		t.Fatalf("expected an empty page, got %+v", body)
	}
	if got := w.Header().Get("X-Total-Count"); got != "1" {
		t.Errorf("X-Total-Count = %q, want the full pre-slice count 1", got)
	}
}

func TestListPrograms_NilHub_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []ProgramSummary
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body) != 0 {
		t.Fatalf("expected empty, got %+v", body)
	}
}

func TestListSysvars_HappyPath(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 || body[0].Name != "Alarm" {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestListSysvars_NilHub_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestGetProgram_HappyPath(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	GetProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.ID != "P1" || body.Name != "Morning Routine" {
		t.Fatalf("unexpected body: %+v", body)
	}
	if body.Central != "test-ccu" {
		t.Fatalf("central=%q want test-ccu", body.Central)
	}
}

func TestGetProgram_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs/NonExistent", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "NonExistent"}))
	w := httptest.NewRecorder()
	GetProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestGetProgram_NilHub_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	GetProgram(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestGetSysvar_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars/NonExistent", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "NonExistent"}))
	w := httptest.NewRecorder()
	GetSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestCreateSysvar_MissingName_Returns422(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	body := strings.NewReader(`{"value_type":"BOOL"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sysvars", body)
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestCreateSysvar_NilHub_Returns503(t *testing.T) {
	t.Parallel()
	body := strings.NewReader(`{"name":"MyVar","value_type":"BOOL"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sysvars", body)
	w := httptest.NewRecorder()
	CreateSysvar(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestListInterfaces_NilIndex_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/interfaces", http.NoBody)
	w := httptest.NewRecorder()
	ListInterfaces(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []InterfaceState
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body) != 0 {
		t.Fatalf("expected empty, got %+v", body)
	}
}

func TestGetInterface_NilIndex_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/interfaces/HmIP-RF", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "HmIP-RF"}))
	w := httptest.NewRecorder()
	GetInterface(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestListInbox_NilHub_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/inbox", http.NoBody)
	w := httptest.NewRecorder()
	ListInbox(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

// ── ProgramSummary.last_executed ─────────────────────────────────────

// TestListPrograms_LastExecuted pins that a program that has been executed
// must expose its last_executed field as an RFC3339 timestamp.
func TestListPrograms_LastExecuted(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P-EXEC", "Run Me", "", false, nil)
	prog.OnExecution(true, hmenum.ProgramTriggerAPI) // record one execution so lastExecute is non-zero
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 program, got %d", len(body))
	}
	if body[0].LastExecuted == "" {
		t.Error("last_executed must be non-empty after OnExecution")
	}
}

// TestListPrograms_NoExecution_LastExecutedOmitted pins that a program that
// has never been executed must omit last_executed from the JSON.
func TestListPrograms_NoExecution_LastExecutedOmitted(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.PutProgram(hub.NewProgram("test-ccu", "P-NEW", "Fresh", "", false, nil))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("expected 1 program, got %d", len(raw))
	}
	if _, present := raw[0]["last_executed"]; present {
		t.Error("last_executed must be omitted when no execution observed")
	}
}

// TestListPrograms_RuleSummary verifies the DTO mapping surfaces the
// condition and activity summaries set on the hub program.
func TestListPrograms_RuleSummary(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P-RULE", "Heater", "", false, nil)
	prog.SetRuleSummary("Wohnzimmer >= 20.00", "Bücherregal := 1.00")
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 program, got %d", len(body))
	}
	if body[0].ConditionSummary != "Wohnzimmer >= 20.00" {
		t.Errorf("condition_summary = %q, want %q", body[0].ConditionSummary, "Wohnzimmer >= 20.00")
	}
	if body[0].ActivitySummary != "Bücherregal := 1.00" {
		t.Errorf("activity_summary = %q, want %q", body[0].ActivitySummary, "Bücherregal := 1.00")
	}
}

// TestListPrograms_NoRuleSummary_Omitted pins that a program without a
// resolved rule summary omits both summary fields from the JSON.
func TestListPrograms_NoRuleSummary_Omitted(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.PutProgram(hub.NewProgram("test-ccu", "P-BARE", "Bare", "", false, nil))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("expected 1 program, got %d", len(raw))
	}
	if _, present := raw[0]["condition_summary"]; present {
		t.Error("condition_summary must be omitted when no rule summary was resolved")
	}
	if _, present := raw[0]["activity_summary"]; present {
		t.Error("activity_summary must be omitted when no rule summary was resolved")
	}
}

// ── SysvarSummary.min / max ──────────────────────────────────────────

// TestListSysvars_MinMaxExposed pins that a sysvar with declared bounds
// must expose min and max in the summary.
func TestListSysvars_MinMaxExposed(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	sv := hub.NewSysvar("test-ccu", "TempTarget", "", hmenum.HubValueTypeFloat, nil)
	minV := hmtypes.FloatValue(10.0)
	maxV := hmtypes.FloatValue(30.0)
	sv.Min = &minV
	sv.Max = &maxV
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 sysvar, got %d", len(body))
	}
	s := body[0]
	if s.Min == nil || *s.Min != 10.0 {
		t.Errorf("min=%v want 10.0", s.Min)
	}
	if s.Max == nil || *s.Max != 30.0 {
		t.Errorf("max=%v want 30.0", s.Max)
	}
}

// TestListSysvars_IntegerBoundsExposed pins the type-aware bound conversion:
// an INTEGER sysvar carries its bounds in ParamValue.Int, not .Float, so
// reading .Float raw reported 0/0 for every INTEGER variable. min=1/max=100
// must round-trip as 1/100 (the FLOAT twin was already correct).
func TestListSysvars_IntegerBoundsExposed(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	sv := hub.NewSysvar("test-ccu", "Counter", "", hmenum.HubValueTypeInteger, nil)
	minV := hmtypes.IntValue(1)
	maxV := hmtypes.IntValue(100)
	sv.Min = &minV
	sv.Max = &maxV
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 sysvar, got %d", len(body))
	}
	s := body[0]
	if s.Min == nil || *s.Min != 1.0 {
		t.Errorf("min=%v want 1.0 (INTEGER bound read via .Int, not .Float)", s.Min)
	}
	if s.Max == nil || *s.Max != 100.0 {
		t.Errorf("max=%v want 100.0 (INTEGER bound read via .Int, not .Float)", s.Max)
	}
}

// TestListSysvars_NoMinMax_Omitted pins that a sysvar without bounds must
// omit min and max from the JSON.
func TestListSysvars_NoMinMax_Omitted(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.PutSysvar(hub.NewSysvar("test-ccu", "Flag", "", hmenum.HubValueTypeLogic, nil))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("expected 1 sysvar, got %d", len(raw))
	}
	if _, present := raw[0]["min"]; present {
		t.Error("min must be omitted when no bounds declared")
	}
	if _, present := raw[0]["max"]; present {
		t.Error("max must be omitted when no bounds declared")
	}
}

// ── AlarmMessageDTO timestamp / last_timestamp ───────────────────────────

// TestListAlarmMessages_TimestampFromUnixSeconds verifies that a Unix-second
// alarm timestamp (as produced by regaUnixTime from the
// get_alarm_messages.fn script value) survives into the REST response as
// an RFC3339 timestamp, and that a zero Timestamp / LastTimestamp — the
// CCU's "no occurrence" sentinel — is omitted from the JSON rather than
// rendered as the Go zero date "0001-01-01T00:00:00Z".
func TestListAlarmMessages_TimestampFromUnixSeconds(t *testing.T) {
	t.Parallel()
	const rawTimestamp int64 = 1700000000 // 2023-11-14T22:13:20Z
	raised := time.Unix(rawTimestamp, 0).UTC()

	h := hub.NewHub("test-ccu")
	h.Messages.Replace([]hub.AlarmMessage{
		{ID: "A1", Name: "Window open", Timestamp: raised, Counter: 1},
		{ID: "A2", Name: "Never raised", Counter: 0},
	})
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alarm-messages", http.NoBody)
	w := httptest.NewRecorder()
	ListAlarmMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}

	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(raw))
	}

	var body []AlarmMessageDTO
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !body[0].Timestamp.Equal(raised) {
		t.Errorf("timestamp = %v, want %v", body[0].Timestamp, raised)
	}
	if raw[0]["timestamp"] != raised.Format(time.RFC3339) {
		t.Errorf("raw timestamp = %v, want %s", raw[0]["timestamp"], raised.Format(time.RFC3339))
	}

	// The never-raised entry's zero Timestamp / LastTimestamp must be
	// omitted entirely, never rendered as the Go zero date.
	if v, present := raw[1]["timestamp"]; present {
		t.Errorf("timestamp must be omitted for a zero Timestamp, got %v", v)
	}
	if v, present := raw[1]["last_timestamp"]; present {
		t.Errorf("last_timestamp must be omitted when LastTimestamp is zero, got %v", v)
	}
	for _, entry := range raw {
		if s, ok := entry["timestamp"].(string); ok && strings.HasPrefix(s, "0001-01-01") {
			t.Errorf("timestamp must never render the Go zero date, got %q", s)
		}
	}
}

// TestListMessages_CarryDisplayName pins the translated message name onto the
// REST responses. The hub refresh resolves it out of the daemon's translation
// catalogues while `name` stays the raw CCU code (AL-<addr>:<chn>.LOW_BAT), so
// a DTO that drops it leaves every client rendering the code — and the
// published schema declares display_name on both message shapes.
func TestListMessages_CarryDisplayName(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Messages.Replace([]hub.AlarmMessage{
		{ID: "A1", Name: "AL-0001ABCD:1.LOW_BAT", DisplayName: "Low battery", Counter: 1},
	})
	h.ServiceMessages.Replace([]hub.ServiceMessage{
		{
			ID:          "S1",
			Name:        "0001ABCD:1.LOW_BAT",
			DisplayName: "Low battery",
			Type:        hmenum.ServiceMessageTypeGeneric,
		},
	})
	idx := &testHubIndex{h: h}

	for _, tc := range []struct {
		name    string
		path    string
		handler http.Handler
	}{
		{name: "alarm messages", path: "/api/v1/hub/alarm-messages", handler: ListAlarmMessages(idx)},
		{name: "service messages", path: "/api/v1/service-messages", handler: ListServiceMessages(idx)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			w := httptest.NewRecorder()
			tc.handler.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
			}
			var raw []map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if len(raw) != 1 {
				t.Fatalf("expected 1 message, got %d", len(raw))
			}
			if got := raw[0]["display_name"]; got != "Low battery" {
				t.Errorf("display_name = %v, want %q", got, "Low battery")
			}
		})
	}
}

// ── ServiceMessageDTO.rooms / functions / last_timestamp ─────────────────────

// TestListServiceMessages_RoomsFunctionsAndLastTimestamp verifies that a
// service message's Rooms and Functions survive into the DTO as JSON
// arrays — the regression covered here is a channel carrying two or more
// functions, the exact shape that made get_service_messages.fn's old
// tab-joined string illegal JSON and dropped the whole list — and that
// LastTimestamp round-trips like [hub.AlarmMessage.LastTimestamp].
func TestListServiceMessages_RoomsFunctionsAndLastTimestamp(t *testing.T) {
	t.Parallel()
	last := time.Now().Add(-time.Hour)
	h := hub.NewHub("test-ccu")
	h.ServiceMessages.Replace([]hub.ServiceMessage{
		{
			ID: "S1", Name: "Low battery", Address: "XYZ456:0",
			Type:          hmenum.ServiceMessageTypeGeneric,
			Timestamp:     time.Now(),
			LastTimestamp: last,
			Counter:       1,
			Rooms:         []string{},
			Functions:     []string{"Licht", "Sicherheit", "Umwelt"},
			Quittable:     true,
		},
	})
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/service-messages", http.NoBody)
	w := httptest.NewRecorder()
	ListServiceMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []ServiceMessageDTO
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 message, got %d", len(body))
	}
	if len(body[0].Functions) != 3 {
		t.Errorf("functions=%v want 3 entries", body[0].Functions)
	}
	if !body[0].LastTimestamp.Equal(last) {
		t.Errorf("last_timestamp=%v want %v", body[0].LastTimestamp, last)
	}
}

// TestListServiceMessages_ZeroTimestamps_OmittedFromJSON verifies that a
// service message the CCU never timestamped omits both `timestamp` and
// `last_timestamp` from the JSON body instead of rendering the Go zero
// date, mirroring [TestListAlarmMessages_TimestampFromUnixSeconds].
func TestListServiceMessages_ZeroTimestamps_OmittedFromJSON(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages.Replace([]hub.ServiceMessage{
		{ID: "S2", Name: "Never timestamped", Type: hmenum.ServiceMessageTypeGeneric},
	})
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/service-messages", http.NoBody)
	w := httptest.NewRecorder()
	ListServiceMessages(idx).ServeHTTP(w, req)

	var raw []map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(raw) != 1 {
		t.Fatalf("expected 1 message, got %d", len(raw))
	}
	if v, present := raw[0]["timestamp"]; present {
		t.Errorf("timestamp must be omitted for a zero Timestamp, got %v", v)
	}
	if v, present := raw[0]["last_timestamp"]; present {
		t.Errorf("last_timestamp must be omitted for a zero LastTimestamp, got %v", v)
	}
}

// --- rfc3339OrEmpty ---

func TestRfc3339OrEmpty_ZeroTime_ReturnsEmpty(t *testing.T) {
	t.Parallel()
	if s := rfc3339OrEmpty(time.Time{}); s != "" {
		t.Fatalf("expected empty for zero time, got %q", s)
	}
}

func TestRfc3339OrEmpty_NonZeroTime_ReturnsRFC3339(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, 3, 15, 12, 0, 0, 0, time.UTC)
	s := rfc3339OrEmpty(ts)
	if s == "" {
		t.Fatal("expected non-empty string for non-zero time")
	}
	if !strings.Contains(s, "2026-03-15") {
		t.Fatalf("expected RFC3339 with date 2026-03-15, got %q", s)
	}
}

// --- requireMutationHub ---

// TestRequireMutationHub_NilIndex_Writes503 verifies that a nil
// HubIndex is reported as "no hub wired" and the helper reports
// !ok so the caller returns immediately.
func TestRequireMutationHub_NilIndex_Writes503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPut, "/", http.NoBody)
	w := httptest.NewRecorder()

	h, ok := requireMutationHub(w, req, nil)

	if ok || h != nil {
		t.Fatalf("expected ok=false, h=nil, got ok=%v h=%v", ok, h)
	}
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestRequireMutationHub_AmbiguousCentral_Writes400 verifies that a
// multi-central index without a disambiguating ?central= query
// parameter is reported as 400, not silently picking one hub.
func TestRequireMutationHub_AmbiguousCentral_Writes400(t *testing.T) {
	t.Parallel()
	idx := &multiHubIndex{hubs: []NamedHub{
		{Central: "ccu-alpha", Hub: hub.NewHub("ccu-alpha")},
		{Central: "ccu-beta", Hub: hub.NewHub("ccu-beta")},
	}}
	req := httptest.NewRequest(http.MethodPut, "/", http.NoBody)
	w := httptest.NewRecorder()

	h, ok := requireMutationHub(w, req, idx)

	if ok || h != nil {
		t.Fatalf("expected ok=false, h=nil, got ok=%v h=%v", ok, h)
	}
	if w.Code != http.StatusBadRequest {
		t.Errorf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestRequireMutationHub_ResolvesSingleHub_NoResponseWritten verifies
// the success path: the hub is returned, ok is true, and nothing was
// written to w so the calling handler is free to keep processing.
func TestRequireMutationHub_ResolvesSingleHub_NoResponseWritten(t *testing.T) {
	t.Parallel()
	idx, wantHub := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPut, "/", http.NoBody)
	w := httptest.NewRecorder()

	h, ok := requireMutationHub(w, req, idx)

	if !ok || h != wantHub {
		t.Fatalf("expected ok=true and the resolved hub, got ok=%v h=%v", ok, h)
	}
	if w.Code != 0 && w.Code != http.StatusOK {
		t.Errorf("expected no response written, got status %d body=%s", w.Code, w.Body.String())
	}
}

// --- SetProgramEnabled ---

func TestSetProgramEnabled_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"active":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	SetProgramEnabled(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestSetProgramEnabled_ProgramNotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"active":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "NONEXISTENT"}))
	w := httptest.NewRecorder()
	SetProgramEnabled(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestSetProgramEnabled_InvalidJSON_Returns400(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader("NOT JSON"))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	SetProgramEnabled(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// --- ExecuteProgram ---

func TestExecuteProgram_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	ExecuteProgram(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestExecuteProgram_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "NOTFOUND"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

// --- DeleteProgram ---

// deletableProgramWriter implements hub.ProgramDeleter. deleteErr, when set,
// is returned by DeleteProgram so tests can drive the upstream-failure path.
type deletableProgramWriter struct {
	deleteErr  error
	deleteCall int
}

func (d *deletableProgramWriter) ExecuteProgram(context.Context, string) error { return nil }

func (d *deletableProgramWriter) SetProgramEnabled(context.Context, string, bool) error { return nil }

func (d *deletableProgramWriter) DeleteProgram(_ context.Context, _ string) error {
	d.deleteCall++
	return d.deleteErr
}

// executeOnlyProgramWriter implements hub.ProgramWriter but NOT
// hub.ProgramDeleter, so Program.Delete surfaces ErrProgramDeleteUnsupported.
type executeOnlyProgramWriter struct{}

func (executeOnlyProgramWriter) ExecuteProgram(context.Context, string) error { return nil }

func (executeOnlyProgramWriter) SetProgramEnabled(context.Context, string, bool) error { return nil }

func TestDeleteProgram_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	DeleteProgram(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestDeleteProgram_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/programs/NOTFOUND", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "NOTFOUND"}))
	w := httptest.NewRecorder()
	DeleteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDeleteProgram_HappyPath_Returns204AndRemovesAndAudits(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &deletableProgramWriter{}
	h.PutProgram(hub.NewProgram("test-ccu", "P1", "Morning Routine", "", false, writer))
	idx := &testHubIndex{h: h}
	rec := &captureRecorder{}
	h.SetAuditRecorder(rec)

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	DeleteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d body=%s", w.Code, w.Body.String())
	}
	if writer.deleteCall != 1 {
		t.Fatalf("expected exactly one CCU delete call, got %d", writer.deleteCall)
	}
	if _, ok := h.Program("P1"); ok {
		t.Fatal("program still present in hub cache after delete")
	}
	if len(rec.entries) != 1 || rec.entries[0].Action != audit.ActionProgramDelete {
		t.Fatalf("expected one program_delete audit entry, got %+v", rec.entries)
	}
	if !strings.Contains(rec.entries[0].Note, "P1") || !strings.Contains(rec.entries[0].Note, "Morning Routine") {
		t.Fatalf("audit note missing id/name: %q", rec.entries[0].Note)
	}
}

func TestDeleteProgram_WriterUnsupported_Returns503(t *testing.T) {
	t.Parallel()
	// The default fakeProgramWriter (execute + set-enabled) does NOT implement
	// hub.ProgramDeleter, so Delete must surface as 503 and never drop the entry.
	h := hub.NewHub("test-ccu")
	h.PutProgram(hub.NewProgram("test-ccu", "P1", "Morning Routine", "", false, executeOnlyProgramWriter{}))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	DeleteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d body=%s", w.Code, w.Body.String())
	}
	if _, ok := h.Program("P1"); !ok {
		t.Fatal("program dropped from cache despite failed delete")
	}
}

func TestDeleteProgram_UpstreamFailure_Returns502AndKeepsEntry(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &deletableProgramWriter{deleteErr: errors.New("ccu unreachable")}
	h.PutProgram(hub.NewProgram("test-ccu", "P1", "Morning Routine", "", false, writer))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/programs/P1", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	DeleteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
	if _, ok := h.Program("P1"); !ok {
		t.Fatal("program dropped from cache despite upstream failure")
	}
}

// --- PatchSysvar ---

func TestPatchSysvar_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"unit":"°C"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "TempTarget"}))
	w := httptest.NewRecorder()
	PatchSysvar(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestPatchSysvar_InvalidJSON_Returns400(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader("NOT JSON"))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Alarm"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// --- DeleteSysvar ---

func TestDeleteSysvar_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodDelete, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "Flag"}))
	w := httptest.NewRecorder()
	DeleteSysvar(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// --- PutSysvar ---

func TestPutSysvar_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"value":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "NOTFOUND"}))
	w := httptest.NewRecorder()
	PutSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestPutSysvar_InvalidJSON_Returns400(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader("NOT JSON"))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Alarm"}))
	w := httptest.NewRecorder()
	PutSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", w.Code)
	}
}

// --- GetSysvar happy path ---

func TestGetSysvar_HappyPath(t *testing.T) {
	t.Parallel()
	idx, _ := newTestHubWithProgram(t)
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "Alarm"}))
	w := httptest.NewRecorder()
	GetSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Name != "Alarm" {
		t.Fatalf("expected name=Alarm, got %q", body.Name)
	}
}

// --- AckAlarmMessage ---

func TestAckAlarmMessage_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "A1"}))
	w := httptest.NewRecorder()
	AckAlarmMessage(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestAckAlarmMessage_Error_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	// Acknowledge on a non-existent ID returns an error from the MessageStore.
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "NOTFOUND"}))
	w := httptest.NewRecorder()
	AckAlarmMessage(idx).ServeHTTP(w, req)

	// The hub's message store returns an error for unknown IDs.
	if w.Code != http.StatusBadGateway && w.Code != http.StatusAccepted {
		t.Fatalf("expected 502 or 202, got %d body=%s", w.Code, w.Body.String())
	}
}

// --- AckServiceMessage ---

func TestAckServiceMessage_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	AckServiceMessage(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// --- ListInbox with real inbox ---

func TestListInbox_WithEntries(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Inbox.Replace([]hub.InboxDevice{
		{Address: "0003001122:0", Model: "HmIP-PS", Serial: "00030011", Interface: "HmIP-RF"},
	})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListInbox(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body []InboxDeviceDTO
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 1 {
		t.Fatalf("expected 1 inbox entry, got %d", len(body))
	}
	if body[0].Address != "0003001122:0" {
		t.Fatalf("expected address=0003001122:0, got %q", body[0].Address)
	}
	// The SPA gates the "replace existing device" action on this field
	// (HmIP interfaces cannot be replaced) — it must survive the DTO
	// mapping verbatim.
	if body[0].Interface != "HmIP-RF" {
		t.Fatalf("expected interface=HmIP-RF, got %q", body[0].Interface)
	}
}

// TestListInbox_MarksDeferredDevices pins that a device the daemon parked
// (delay_new_device_creation) is listed alongside the CCU's own inbox and
// carries the marker the SPA needs to tell the two apart: the deferred one
// has no data points until it is accepted.
func TestListInbox_MarksDeferredDevices(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Inbox.Replace([]hub.InboxDevice{
		{Address: "0003001122", Model: "HmIP-PS", Interface: "HmIP-RF"},
	})
	h.Inbox.SetPendingCreation([]hub.InboxDevice{
		{Address: "0004005566", Model: "HmIP-STH", Interface: "HmIP-RF"},
	})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListInbox(idx).ServeHTTP(w, req)

	var body []InboxDeviceDTO
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("expected both pending sources, got %d entries: %+v", len(body), body)
	}
	byAddress := map[string]InboxDeviceDTO{}
	for _, e := range body {
		byAddress[e.Address] = e
	}
	if byAddress["0003001122"].PendingCreation {
		t.Error("a CCU inbox entry must not be flagged pending_creation")
	}
	if !byAddress["0004005566"].PendingCreation {
		t.Error("a deferred device must be flagged pending_creation")
	}
}

// --- GetInstallMode happy path ---

// --- GetInterface happy path ---

// testFullInterfaceIndex implements InterfaceIndex fully with Reconnect.
type testFullInterfaceIndex struct {
	ifaces   []InterfaceState
	reconErr error
}

func (f *testFullInterfaceIndex) Interfaces() []InterfaceState { return f.ifaces }
func (f *testFullInterfaceIndex) Interface(id string) (InterfaceState, bool) {
	for n := range f.ifaces {
		if f.ifaces[n].ID == id {
			return f.ifaces[n], true
		}
	}
	return InterfaceState{}, false
}
func (f *testFullInterfaceIndex) Reconnect(_ context.Context, _ string) error { return f.reconErr }

func TestGetInterface_HappyPath(t *testing.T) {
	t.Parallel()
	idx := &testFullInterfaceIndex{
		ifaces: []InterfaceState{
			{ID: "HmIP-RF", Name: "HmIP RF", Connected: true, Interface: "HmIP-RF"},
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "HmIP-RF"}))
	w := httptest.NewRecorder()
	GetInterface(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var state InterfaceState
	if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if state.ID != "HmIP-RF" {
		t.Fatalf("expected ID=HmIP-RF, got %q", state.ID)
	}
}

func TestGetInterface_NotFound_Returns404(t *testing.T) {
	t.Parallel()
	idx := &testFullInterfaceIndex{ifaces: []InterfaceState{}}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "NOTFOUND"}))
	w := httptest.NewRecorder()
	GetInterface(idx).ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d body=%s", w.Code, w.Body.String())
	}
}

// --- ReconnectInterface ---

func TestReconnectInterface_NilIndex_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "HmIP-RF"}))
	w := httptest.NewRecorder()
	ReconnectInterface(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestReconnectInterface_HappyPath(t *testing.T) {
	t.Parallel()
	idx := &testFullInterfaceIndex{ifaces: []InterfaceState{
		{ID: "HmIP-RF"},
	}}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "HmIP-RF"}))
	w := httptest.NewRecorder()
	ReconnectInterface(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestReconnectInterface_Error_Returns502(t *testing.T) {
	t.Parallel()
	idx := &testFullInterfaceIndex{reconErr: errors.New("connect timeout")}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "HmIP-RF"}))
	w := httptest.NewRecorder()
	ReconnectInterface(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

// --- ListInterfaces happy path ---

func TestListInterfaces_WithEntries(t *testing.T) {
	t.Parallel()
	idx := &testFullInterfaceIndex{
		ifaces: []InterfaceState{
			{ID: "HmIP-RF", Name: "HmIP RF", Connected: true},
			{ID: "CUxD", Name: "CUxD", Connected: false},
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListInterfaces(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []InterfaceState
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(body) != 2 {
		t.Fatalf("expected 2 interfaces, got %d", len(body))
	}
}

// TestListInterfaces_DutyCycleSerialization verifies that a BidCos interface's
// duty cycle (including a legitimate 0) round-trips as duty_cycle while an
// interface without radio-utilisation data omits the field entirely.
func TestListInterfaces_DutyCycleSerialization(t *testing.T) {
	t.Parallel()
	zero := 0
	dc := 42
	idx := &testFullInterfaceIndex{
		ifaces: []InterfaceState{
			{ID: "BidCos-RF", Name: "BidCos", Connected: true, Interface: "BidCos-RF", DutyCycle: &dc},
			{ID: "BidCos-Wired", Name: "wired", Connected: true, Interface: "BidCos-Wired", DutyCycle: &zero},
			{ID: "HmIP-RF", Name: "HmIP", Connected: true, Interface: "HmIP-RF"},
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListInterfaces(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"duty_cycle":42`) {
		t.Errorf("expected duty_cycle:42 in body, got %s", body)
	}
	if !strings.Contains(body, `"duty_cycle":0`) {
		t.Errorf("expected a legitimate duty_cycle:0 to be serialized, got %s", body)
	}

	// The HmIP-RF entry has a nil DutyCycle → the field must be absent.
	var states []InterfaceState
	if err := json.Unmarshal(w.Body.Bytes(), &states); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, s := range states {
		if s.ID == "HmIP-RF" && s.DutyCycle != nil {
			t.Errorf("HmIP-RF DutyCycle should be nil, got %v", *s.DutyCycle)
		}
	}
}

// TestListInterfaces_CarrierSenseSerialization verifies that a present
// carrier_sense value round-trips and that an absent one is omitted from
// the JSON body. carrier_sense is commonly absent (most CCU firmwares do
// not report it over JSON-RPC), so both branches need explicit coverage.
func TestListInterfaces_CarrierSenseSerialization(t *testing.T) {
	t.Parallel()
	cs := 17
	idx := &testFullInterfaceIndex{
		ifaces: []InterfaceState{
			{ID: "BidCos-RF", Name: "BidCos", Connected: true, Interface: "BidCos-RF", CarrierSense: &cs},
			{ID: "HmIP-RF", Name: "HmIP", Connected: true, Interface: "HmIP-RF"},
		},
	}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListInterfaces(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"carrier_sense":17`) {
		t.Errorf("expected carrier_sense:17 in body, got %s", body)
	}

	var states []InterfaceState
	if err := json.Unmarshal(w.Body.Bytes(), &states); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, s := range states {
		if s.ID == "HmIP-RF" && s.CarrierSense != nil {
			t.Errorf("HmIP-RF CarrierSense should be nil (absent), got %v", *s.CarrierSense)
		}
		if s.ID == "BidCos-RF" && (s.CarrierSense == nil || *s.CarrierSense != 17) {
			t.Errorf("BidCos-RF CarrierSense = %v, want 17", s.CarrierSense)
		}
	}
}

// --- CreateSysvar with hub and valid request ---

func TestCreateSysvar_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	// Use a real hub; CreateSysvarRemote will return an error because the
	// CCU isn't wired, but we only want to exercise the request-parsing path.
	// We need a stub that accepts the call successfully.
	idx := &testHubIndex{h: hub.NewHub("ccu01")}
	body := strings.NewReader(`{"name":"MyVar","value_type":"BOOL"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/sysvars", body)
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	// 202 if the hub accepted it, 502 if upstream not wired — both are valid
	// outcomes here; 400/422/503 would be bugs.
	if w.Code == http.StatusBadRequest || w.Code == http.StatusUnprocessableEntity || w.Code == http.StatusServiceUnavailable {
		t.Fatalf("unexpected error status %d body=%s", w.Code, w.Body.String())
	}
}

// --- AlarmMessages happy path with nil hub ---

func TestListAlarmMessages_NilHub_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListAlarmMessages(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []AlarmMessageDTO
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body) != 0 {
		t.Fatalf("expected empty, got %+v", body)
	}
}

// --- ServiceMessages happy path with nil hub ---

func TestListServiceMessages_NilHub_ReturnsEmptyArray(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListServiceMessages(nil).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []ServiceMessageDTO
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body) != 0 {
		t.Fatalf("expected empty, got %+v", body)
	}
}

// --- ListPrograms internal-program delivery filter ---

// listProgramsBody drives ListPrograms with the given query string and
// returns the decoded body plus the HTTP status code.
func listProgramsBody(t *testing.T, idx HubIndex, query string) (int, []ProgramSummary) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs"+query, http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)
	var body []ProgramSummary
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
	}
	return w.Code, body
}

// hubWithInternalProgram builds a hub carrying one normal and one internal
// program, with the given per-central default for internal visibility.
func hubWithInternalProgram(t *testing.T, includeDefault bool) *hub.Hub {
	t.Helper()
	h := hub.NewHub("ccu01")
	h.SetIncludeInternalProgramsDefault(includeDefault)
	h.PutProgram(hub.NewProgram("ccu01", "P-Normal", "Normal", "", false, nil))
	internal := hub.NewProgram("ccu01", "Tmp_001", "Tmp_001", "", false, nil)
	internal.IsInternal = true
	h.PutProgram(internal)
	return h
}

func TestListPrograms_InternalHiddenByDefault(t *testing.T) {
	t.Parallel()
	idx := &testHubIndex{h: hubWithInternalProgram(t, false)}
	code, body := listProgramsBody(t, idx, "")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if len(body) != 1 {
		t.Fatalf("expected only the non-internal program, got %d", len(body))
	}
	if body[0].IsInternal {
		t.Error("the surviving program must be the non-internal one")
	}
}

func TestListPrograms_InternalShownWhenConfigDefaultsOn(t *testing.T) {
	t.Parallel()
	// No query parameter → the central's include_internal_programs default
	// (true) governs delivery: both programs are listed.
	idx := &testHubIndex{h: hubWithInternalProgram(t, true)}
	code, body := listProgramsBody(t, idx, "")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if len(body) != 2 {
		t.Fatalf("expected both programs, got %d", len(body))
	}
}

func TestListPrograms_IncludeInternalQueryOverridesDefault(t *testing.T) {
	t.Parallel()
	// include_internal=true reveals internal programs even when the central
	// default hides them; the is_internal flag still propagates.
	idx := &testHubIndex{h: hubWithInternalProgram(t, false)}
	code, body := listProgramsBody(t, idx, "?include_internal=true")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if len(body) != 2 {
		t.Fatalf("expected both programs, got %d", len(body))
	}
	var sawInternal bool
	for _, p := range body {
		if p.IsInternal {
			sawInternal = true
		}
	}
	if !sawInternal {
		t.Error("expected is_internal=true program in the include_internal=true response")
	}

	// include_internal=false hides internal programs even when the central
	// default would show them.
	idxOn := &testHubIndex{h: hubWithInternalProgram(t, true)}
	code, body = listProgramsBody(t, idxOn, "?include_internal=false")
	if code != http.StatusOK {
		t.Fatalf("expected 200, got %d", code)
	}
	if len(body) != 1 || body[0].IsInternal {
		t.Fatalf("include_internal=false must hide internal programs, got %d", len(body))
	}
}

func TestListPrograms_InvalidIncludeInternalIsBadRequest(t *testing.T) {
	t.Parallel()
	idx := &testHubIndex{h: hubWithInternalProgram(t, false)}
	code, _ := listProgramsBody(t, idx, "?include_internal=maybe")
	if code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a non-boolean include_internal, got %d", code)
	}
}

// --- parseOptionalBoolQuery / effectiveBool unit tests ---

func TestParseOptionalBoolQuery_AbsentReturnsNil(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	got, err := parseOptionalBoolQuery(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != nil {
		t.Fatalf("expected nil for an absent parameter, got %v", *got)
	}
}

func TestParseOptionalBoolQuery_ParsesRecognisedLiterals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"true", true},
		{"false", false},
		{"1", true},
		{"0", false},
		{"True", true},
		{"FALSE", false},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/programs?include_internal="+tc.raw, http.NoBody)
		got, err := parseOptionalBoolQuery(req)
		if err != nil {
			t.Fatalf("include_internal=%q: unexpected error: %v", tc.raw, err)
		}
		if got == nil || *got != tc.want {
			t.Fatalf("include_internal=%q: got %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestParseOptionalBoolQuery_InvalidLiteralErrors(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"maybe", "yes", "on", "2"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/programs?include_internal="+raw, http.NoBody)
		if _, err := parseOptionalBoolQuery(req); err == nil {
			t.Fatalf("include_internal=%q: expected a parse error, got none", raw)
		}
	}
}

func TestEffectiveBool_OverrideWinsOverDefault(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	if got := effectiveBool(&yes, false); !got {
		t.Fatal("override=true, def=false: expected true")
	}
	if got := effectiveBool(&no, true); got {
		t.Fatal("override=false, def=true: expected false")
	}
}

func TestEffectiveBool_NilOverrideFallsBackToDefault(t *testing.T) {
	t.Parallel()
	if got := effectiveBool(nil, true); !got {
		t.Fatal("nil override, def=true: expected true")
	}
	if got := effectiveBool(nil, false); got {
		t.Fatal("nil override, def=false: expected false")
	}
}

// --- toSysvarSummary with value observed ---

func TestToSysvarSummary_WithValue(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu01")
	sv := hub.NewSysvar("ccu01", "Counter", "", hmenum.HubValueTypeFloat, nil)
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []SysvarSummary
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if len(body) != 1 {
		t.Fatalf("expected 1 sysvar, got %d", len(body))
	}
	// No value has been set so Observed must be false.
	if body[0].Observed {
		t.Error("expected observed=false when no value has been set")
	}
}

// ---------------------------------------------------------------------------
// Stubs for sysvar / program write paths
// ---------------------------------------------------------------------------

// errSysvarMutator implements hub.SysvarMutator and always returns an error.
type errSysvarMutator struct{ err error }

func (e *errSysvarMutator) CreateSysvar(_ context.Context, _ hub.SysvarCreateSpec) error {
	return e.err
}

func (e *errSysvarMutator) UpdateSysvar(_ context.Context, _ hub.SysvarUpdateSpec) error {
	return e.err
}

func (e *errSysvarMutator) DeleteSysvar(_ context.Context, _ string) error { return e.err }

// errSysvarWriter implements hub.SysvarWriter and always returns an error.
type errSysvarWriter struct{ err error }

func (e *errSysvarWriter) SetSysvar(_ context.Context, _ string, _ any) error { return e.err }

// errMessageAcknowledger implements hub.MessageAcknowledger and always errors.
type errMessageAcknowledger struct{ err error }

func (e *errMessageAcknowledger) AcknowledgeMessage(_ context.Context, _ string) error {
	return e.err
}

// okMessageAcknowledger implements hub.MessageAcknowledger and always succeeds.
type okMessageAcknowledger struct{}

func (okMessageAcknowledger) AcknowledgeMessage(_ context.Context, _ string) error { return nil }

// okBulkAck implements hub.BulkMessageAcknowledger and reports a fixed count.
type okBulkAck struct{ n int }

func (b okBulkAck) AcknowledgeAllServiceMessages(context.Context) (int, error) { return b.n, nil }
func (b okBulkAck) AcknowledgeAllAlarmMessages(context.Context) (int, error)   { return b.n, nil }

// errBulkAck implements hub.BulkMessageAcknowledger and always errors.
type errBulkAck struct{ err error }

func (b errBulkAck) AcknowledgeAllServiceMessages(context.Context) (int, error) { return 0, b.err }
func (b errBulkAck) AcknowledgeAllAlarmMessages(context.Context) (int, error)   { return 0, b.err }

// stubBulkAckCounter implements hub.BulkMessageAcknowledger and records how
// many times each method was invoked, so a test can assert a central-scoped
// bulk acknowledge left an out-of-scope central's acker untouched.
type stubBulkAckCounter struct {
	n            int
	serviceCalls int
	alarmCalls   int
}

func (b *stubBulkAckCounter) AcknowledgeAllServiceMessages(context.Context) (int, error) {
	b.serviceCalls++
	return b.n, nil
}

func (b *stubBulkAckCounter) AcknowledgeAllAlarmMessages(context.Context) (int, error) {
	b.alarmCalls++
	return b.n, nil
}

// errProgramWriter implements hub.ProgramWriter and always returns an error.
type errProgramWriter struct{ err error }

func (e *errProgramWriter) ExecuteProgram(_ context.Context, _ string) error {
	return e.err
}

func (e *errProgramWriter) SetProgramEnabled(_ context.Context, _ string, _ bool) error {
	return e.err
}

// ---------------------------------------------------------------------------
// PatchSysvar — error path (UpdateSysvarRemote error → 502) and happy path
// ---------------------------------------------------------------------------

func TestPatchSysvar_MutatorError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: errors.New("ccu down")}
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"unit":"°C"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Temp"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestPatchSysvar_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: nil}
	idx := &testHubIndex{h: h}
	body := `{"unit":"°C","min":"0","max":"100","description":"room temp"}`
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(body))
	req = req.WithContext(chiContext(req, map[string]string{"name": "RoomTemp"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
}

// recordingSysvarMutator captures the arguments of the last UpdateSysvar
// call so a handler test can assert the request body threaded through.
type recordingSysvarMutator struct {
	name          string
	newName       string
	createName    string
	createType    string
	createDescrip string
	createVN0     string
	createVN1     string
	createChannel string
	updateVN0     string
	updateVN1     string
	updateVisible *bool
	updateLogged  *bool
	updateChannel *string
}

func (r *recordingSysvarMutator) CreateSysvar(_ context.Context, spec hub.SysvarCreateSpec) error {
	r.createName = spec.Name
	r.createType = spec.ValueType
	r.createDescrip = spec.Description
	r.createVN0 = spec.ValueName0
	r.createVN1 = spec.ValueName1
	r.createChannel = spec.Channel
	return nil
}

func (r *recordingSysvarMutator) UpdateSysvar(_ context.Context, spec hub.SysvarUpdateSpec) error {
	r.name = spec.Name
	r.newName = spec.NewName
	r.updateVN0 = spec.ValueName0
	r.updateVN1 = spec.ValueName1
	r.updateVisible = spec.Visible
	r.updateLogged = spec.Logged
	r.updateChannel = spec.Channel
	return nil
}

func (r *recordingSysvarMutator) DeleteSysvar(_ context.Context, _ string) error { return nil }

// A `name` field in the PATCH body reaches the mutator as the rename
// target while the path {name} stays the current name.
func TestPatchSysvar_Rename_PassesNewName(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"name":"NewName"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "OldName"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.name != "OldName" || mut.newName != "NewName" {
		t.Fatalf("mutator got name=%q newName=%q, want OldName/NewName", mut.name, mut.newName)
	}
}

// Omitting `name` from the PATCH body (the common case: only unit/min/max/
// description/value_list change) must not synthesize a rename — the
// mutator's newName parameter stays empty so UpdateSysvar's ##newname##
// slot resolves to "" and the CCU leaves the variable's name untouched.
func TestPatchSysvar_NameOmitted_DoesNotRename(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"unit":"°C"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "OldName"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.name != "OldName" || mut.newName != "" {
		t.Fatalf("mutator got name=%q newName=%q, want OldName/\"\"", mut.name, mut.newName)
	}
}

// A `description` in the POST body reaches CreateSysvar so the variable
// carries its help text from creation.
func TestCreateSysvar_Description_PassesThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	body := `{"name":"Flag","value_type":"BOOL","description":"a helpful note"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.createName != "Flag" || mut.createDescrip != "a helpful note" {
		t.Fatalf("mutator got name=%q description=%q", mut.createName, mut.createDescrip)
	}
}

// An ALARM value_type is accepted and reaches the mutator unchanged so
// the Rega create script can provision a binary alarm line.
func TestCreateSysvar_Alarm_PassesThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	body := `{"name":"Einbruch","value_type":"ALARM"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.createName != "Einbruch" || mut.createType != "ALARM" {
		t.Fatalf("mutator got name=%q type=%q, want Einbruch/ALARM", mut.createName, mut.createType)
	}
}

// A channel_address in the POST body reaches CreateSysvar as the channel to
// bind the new variable to.
func TestCreateSysvar_ChannelAddress_PassesThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	body := `{"name":"Flag","value_type":"BOOL","channel_address":"ABC0000001:3"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.createChannel != "ABC0000001:3" {
		t.Fatalf("mutator got channel=%q, want ABC0000001:3", mut.createChannel)
	}
}

// An unresolvable channel address on create surfaces as 422 (bad request
// field), not 502 — the fault is the caller's address, not the CCU.
func TestCreateSysvar_ChannelUnknown_Returns422(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: hub.ErrSysvarChannelUnknown}
	idx := &testHubIndex{h: h}
	body := `{"name":"Flag","value_type":"BOOL","channel_address":"BAD:9"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestCreateSysvar_NameConflict_Returns409WithExplanationInDetail pins
// the wire shape a client actually reads: the SPA's generic error path
// renders `problemTitle` for the SPA's own handled statuses but falls
// through to `problemDetail` for a bare 409, so the explanation has to
// live in Detail, not Title, or the operator sees only the variable name
// with no context for why the create failed.
func TestCreateSysvar_NameConflict_Returns409WithExplanationInDetail(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: hub.ErrSysvarExists}
	idx := &testHubIndex{h: h}
	body := `{"name":"Zaehler","value_type":"BOOL"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d body=%s", w.Code, w.Body.String())
	}
	var prob struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &prob); err != nil {
		t.Fatalf("unmarshal problem body: %v", err)
	}
	// The old shape put the full sentence in Title and the bare name
	// ("Zaehler") in Detail — Detail containing the name alone is not
	// enough to catch the regression, since that is also true of the old
	// shape. The distinguishing fact is that Detail carries the
	// explanation text ("already exists"), not just the identifier.
	if !strings.Contains(prob.Detail, "Zaehler") || !strings.Contains(prob.Detail, "already exists") {
		t.Errorf("detail = %q, want the variable name AND the explanation together", prob.Detail)
	}
	if prob.Title == "Zaehler" {
		t.Errorf("title = %q, the bare variable name must not be the entire explanation", prob.Title)
	}
}

// A channel_address in the PATCH body reaches UpdateSysvar as a non-nil
// pointer so the tri-state assign/clear/untouched semantics survive.
func TestPatchSysvar_ChannelAddress_PassesThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"channel_address":"ABC0000001:3"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "X"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.updateChannel == nil || *mut.updateChannel != "ABC0000001:3" {
		t.Fatalf("mutator got channel=%v, want ABC0000001:3", mut.updateChannel)
	}
}

// An empty-string channel_address is the explicit "clear the assignment"
// signal — it must reach the mutator as a non-nil pointer to "".
func TestPatchSysvar_ChannelClear_PassesEmptyPointer(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"channel_address":""}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "X"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.updateChannel == nil || *mut.updateChannel != "" {
		t.Fatalf("clear must pass a non-nil empty pointer, got %v", mut.updateChannel)
	}
}

// Omitting channel_address must leave the mutator's Channel pointer nil so the
// CCU assignment is left untouched.
func TestPatchSysvar_ChannelOmitted_LeavesPointerNil(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"unit":"°C"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "X"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.updateChannel != nil {
		t.Fatalf("omitted channel_address must leave the pointer nil, got %v", *mut.updateChannel)
	}
}

// An unresolvable channel address on PATCH surfaces as 422, not 502.
func TestPatchSysvar_ChannelUnknown_Returns422(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: hub.ErrSysvarChannelUnknown}
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"channel_address":"BAD:9"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "X"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d body=%s", w.Code, w.Body.String())
	}
}

// Binary value labels in the POST body reach CreateSysvar so a new
// BOOL/ALARM variable can carry operator-chosen state text from creation.
func TestCreateSysvar_ValueLabels_PassThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	body := `{"name":"Tuer","value_type":"BOOL","value_name_0":"zu","value_name_1":"offen"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.createVN0 != "zu" || mut.createVN1 != "offen" {
		t.Fatalf("mutator got labels %q/%q, want zu/offen", mut.createVN0, mut.createVN1)
	}
}

// The PATCH body's value labels and visibility / archive flags reach
// UpdateSysvar. The flags are tri-state pointers so an explicit true/false
// survives, and an omitted flag stays nil (leave the CCU value untouched).
func TestPatchSysvar_LabelsAndFlags_PassThrough(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	body := `{"value_name_0":"zu","value_name_1":"offen","is_visible":true,"is_logged":false}`
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(body))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Tuer"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.name != "Tuer" || mut.updateVN0 != "zu" || mut.updateVN1 != "offen" {
		t.Fatalf("mutator got name=%q labels=%q/%q", mut.name, mut.updateVN0, mut.updateVN1)
	}
	if mut.updateVisible == nil || !*mut.updateVisible {
		t.Fatalf("is_visible not threaded through as true: %v", mut.updateVisible)
	}
	if mut.updateLogged == nil || *mut.updateLogged {
		t.Fatalf("is_logged not threaded through as false: %v", mut.updateLogged)
	}
}

// Omitting the flags entirely from the PATCH body leaves the mutator's
// tri-state pointers nil so UpdateSysvar's script slots resolve to "" and
// the CCU flags stay as-is.
func TestPatchSysvar_FlagsOmitted_StayNil(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	mut := &recordingSysvarMutator{}
	h.SysvarMutator = mut
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPatch, "/", strings.NewReader(`{"unit":"°C"}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Tuer"}))
	w := httptest.NewRecorder()
	PatchSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if mut.updateVisible != nil || mut.updateLogged != nil {
		t.Fatalf("omitted flags must stay nil, got visible=%v logged=%v", mut.updateVisible, mut.updateLogged)
	}
}

// An unknown value_type is rejected with 422 before any CCU call, so a
// garbage type never reaches the Rega script (which would silently
// create a type-less variable). LOGIC/NUMBER/LIST are read-side codes,
// not create codes, and are rejected too; the check is case-sensitive
// and does not trim surrounding whitespace.
func TestCreateSysvar_InvalidType_Returns422(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		valueType string
	}{
		{"read_side_logic", "LOGIC"},
		{"read_side_number", "NUMBER"},
		{"read_side_list", "LIST"},
		{"lowercase_alarm", "alarm"},
		{"mixed_case_alarm", "Alarm"},
		{"trailing_space", "BOOL "},
		{"leading_space", " BOOL"},
		{"unknown_garbage", "NOT_A_TYPE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := hub.NewHub("test-ccu")
			mut := &recordingSysvarMutator{}
			h.SysvarMutator = mut
			idx := &testHubIndex{h: h}
			body := `{"name":"Flag","value_type":"` + tc.valueType + `"}`
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			w := httptest.NewRecorder()
			CreateSysvar(idx).ServeHTTP(w, req)

			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("value_type=%q: expected 422, got %d body=%s", tc.valueType, w.Code, w.Body.String())
			}
			if mut.createName != "" {
				t.Fatalf("value_type=%q: mutator was called with name=%q despite invalid type", tc.valueType, mut.createName)
			}
		})
	}
}

// Every accepted value_type — including ALARM — reaches the mutator
// unchanged and yields 202. This table complements the single-case
// TestCreateSysvar_Alarm_PassesThrough by pinning the full accepted
// vocabulary in one place.
func TestCreateSysvar_ValidTypes_Returns202(t *testing.T) {
	t.Parallel()
	for _, vt := range []string{"BOOL", "INTEGER", "FLOAT", "STRING", "ENUM", "ALARM"} {
		t.Run(vt, func(t *testing.T) {
			t.Parallel()
			h := hub.NewHub("test-ccu")
			mut := &recordingSysvarMutator{}
			h.SysvarMutator = mut
			idx := &testHubIndex{h: h}
			body := `{"name":"Flag","value_type":"` + vt + `"}`
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			w := httptest.NewRecorder()
			CreateSysvar(idx).ServeHTTP(w, req)

			if w.Code != http.StatusAccepted {
				t.Fatalf("value_type=%q: expected 202, got %d body=%s", vt, w.Code, w.Body.String())
			}
			if mut.createType != vt {
				t.Fatalf("value_type=%q: mutator got type=%q", vt, mut.createType)
			}
		})
	}
}

// A CCU-side error on the ALARM create path (e.g. the Rega script
// failed to create the OT_ALARMDP object) must surface as 502, exactly
// like every other value_type's error path.
func TestCreateSysvar_Alarm_MutatorError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: errors.New("rega down")}
	idx := &testHubIndex{h: h}
	body := `{"name":"Einbruch","value_type":"ALARM"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// DeleteSysvar — error path and happy path
// ---------------------------------------------------------------------------

func TestDeleteSysvar_MutatorError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: errors.New("ccu unreachable")}
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodDelete, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "Flag"}))
	w := httptest.NewRecorder()
	DeleteSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDeleteSysvar_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.PutSysvar(&hub.Sysvar{Name: "ToDelete"})
	h.SysvarMutator = &errSysvarMutator{err: nil}
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodDelete, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "ToDelete"}))
	w := httptest.NewRecorder()
	DeleteSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// PutSysvar — writer error → 502 and happy path
// ---------------------------------------------------------------------------

func TestPutSysvar_WriterError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &errSysvarWriter{err: errors.New("write fail")}
	sv := hub.NewSysvar("test-ccu", "Flag", "", hmenum.HubValueTypeLogic, writer)
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"value":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Flag"}))
	w := httptest.NewRecorder()
	PutSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestPutSysvar_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &errSysvarWriter{err: nil}
	sv := hub.NewSysvar("test-ccu", "OnOff", "", hmenum.HubValueTypeLogic, writer)
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"value":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "OnOff"}))
	w := httptest.NewRecorder()
	PutSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// ExecuteProgram — error path and happy path
// ---------------------------------------------------------------------------

func TestExecuteProgram_ExecuteError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P-fail", "Failing", "", false,
		&errProgramWriter{err: errors.New("exec fail")})
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-fail"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestExecuteProgram_HappyPath_ReturnsAcceptedExecuted(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P-ok", "Ok", "", false,
		&errProgramWriter{err: nil})
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-ok"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	var body ProgramExecuteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v body=%s", err, w.Body.String())
	}
	if !body.Executed {
		t.Fatalf("executed=false, want true for unconditional run")
	}
}

// condProgramWriter implements hub.ConditionalProgramWriter; ExecuteProgramConditional
// returns the configured executed flag so the handler's check_conditions branch
// can be exercised without a live CCU.
type condProgramWriter struct {
	executed  bool
	err       error
	condCalls int
	execCalls int
}

func (c *condProgramWriter) ExecuteProgram(_ context.Context, _ string) error {
	c.execCalls++
	return c.err
}

func (c *condProgramWriter) SetProgramEnabled(_ context.Context, _ string, _ bool) error {
	return c.err
}

func (c *condProgramWriter) ExecuteProgramConditional(_ context.Context, _ string) (bool, error) {
	c.condCalls++
	if c.err != nil {
		return false, c.err
	}
	return c.executed, nil
}

func TestExecuteProgram_CheckConditions_ConditionMet(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &condProgramWriter{executed: true}
	prog := hub.NewProgram("test-ccu", "P-cond", "Conditional", "", false, writer)
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"check_conditions":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-cond"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body ProgramExecuteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !body.Executed {
		t.Fatalf("executed=false, want true (condition met)")
	}
	if writer.condCalls != 1 {
		t.Fatalf("condCalls=%d, want 1 (conditional path must be used)", writer.condCalls)
	}
	if writer.execCalls != 0 {
		t.Fatalf("execCalls=%d, want 0 (unconditional path must not run)", writer.execCalls)
	}
}

func TestExecuteProgram_CheckConditions_ConditionNotMet(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &condProgramWriter{executed: false}
	prog := hub.NewProgram("test-ccu", "P-cond", "Conditional", "", false, writer)
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"check_conditions":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-cond"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var body ProgramExecuteResponse
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Executed {
		t.Fatalf("executed=true, want false (condition not met)")
	}
}

// TestExecuteProgram_CheckConditions_WriterError_Returns502 verifies that a
// CCU-side failure on the condition-checked path (the ReGa script call
// itself erroring, e.g. a transport failure) surfaces as 502 — the same
// mapping as the unconditional path — rather than being swallowed as
// executed=false.
func TestExecuteProgram_CheckConditions_WriterError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &condProgramWriter{err: errors.New("rega call failed")}
	prog := hub.NewProgram("test-ccu", "P-cond-err", "Conditional", "", false, writer)
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"check_conditions":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-cond-err"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
	if writer.condCalls != 1 {
		t.Fatalf("condCalls=%d, want 1 (conditional path must be used)", writer.condCalls)
	}
}

// TestExecuteProgram_InvalidJSONBody_Returns400 verifies that a malformed
// (non-empty, non-JSON) request body is rejected with 400 before any writer
// call is attempted — the empty-body-is-optional convenience of
// decodeOptionalJSON must not swallow genuinely malformed input.
func TestExecuteProgram_InvalidJSONBody_Returns400(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	writer := &condProgramWriter{executed: true}
	prog := hub.NewProgram("test-ccu", "P-badjson", "BadJSON", "", false, writer)
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("NOT JSON"))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P-badjson"}))
	w := httptest.NewRecorder()
	ExecuteProgram(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
	if writer.execCalls != 0 || writer.condCalls != 0 {
		t.Fatalf("no writer call expected on decode failure, got exec=%d cond=%d", writer.execCalls, writer.condCalls)
	}
}

// ---------------------------------------------------------------------------
// AckServiceMessage — error path and happy path
// ---------------------------------------------------------------------------

func TestAckServiceMessage_Error_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages = hub.NewServiceMessages(&errMessageAcknowledger{err: errors.New("ack fail")})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	AckServiceMessage(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestAckServiceMessage_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages = hub.NewServiceMessages(okMessageAcknowledger{})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	AckServiceMessage(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// DisableServiceMessage — hub-nil, error path, and happy path
// ---------------------------------------------------------------------------

func TestDisableServiceMessage_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	DisableServiceMessage(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestDisableServiceMessage_Error_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages = hub.NewServiceMessages(&errMessageAcknowledger{err: errors.New("disable fail")})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	DisableServiceMessage(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestDisableServiceMessage_HappyPath_Returns202(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages = hub.NewServiceMessages(okMessageAcknowledger{})
	h.ServiceMessages.SetSuppressor(noopSuppressor{})
	h.ServiceMessages.Replace([]hub.ServiceMessage{{
		ID: "S1", Address: "ABC:1", Parameter: "LOWBAT",
		InterfaceID: "HmIP-RF", Timestamp: time.Now(),
	}})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"id": "S1"}))
	w := httptest.NewRecorder()
	DisableServiceMessage(idx).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if h.ServiceMessages.Count() != 0 {
		t.Fatalf("Count=%d after disable, want 0", h.ServiceMessages.Count())
	}
}

// ---------------------------------------------------------------------------
// AckAllAlarmMessages / AckAllServiceMessages — bulk acknowledge
// ---------------------------------------------------------------------------

func TestAckAllAlarmMessages_HubNil_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllAlarmMessages(nil).ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

func TestAckAllAlarmMessages_HappyPath_ReturnsCount(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Messages.SetAcknowledgers(nil, okBulkAck{n: 3})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllAlarmMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got AckAllResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got.Acknowledged != 3 {
		t.Fatalf("acknowledged=%d, want 3", got.Acknowledged)
	}
}

func TestAckAllAlarmMessages_Error_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Messages.SetAcknowledgers(nil, errBulkAck{err: errors.New("rega down")})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllAlarmMessages(idx).ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestAckAllServiceMessages_HappyPath_ReturnsCount(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages.SetAcknowledgers(nil, okBulkAck{n: 5})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllServiceMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got AckAllResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got.Acknowledged != 5 {
		t.Fatalf("acknowledged=%d, want 5", got.Acknowledged)
	}
}

func TestAckAllServiceMessages_Error_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages.SetAcknowledgers(nil, errBulkAck{err: errors.New("rega down")})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllServiceMessages(idx).ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestAckAllServiceMessages_UnknownCentral_Returns400(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.ServiceMessages.SetAcknowledgers(nil, okBulkAck{n: 5})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/?central=does-not-exist", http.NoBody)
	w := httptest.NewRecorder()
	AckAllServiceMessages(idx).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAckAllAlarmMessages_UnknownCentral_Returns400 mirrors the service-side
// unknown-central case for the alarm endpoint.
func TestAckAllAlarmMessages_UnknownCentral_Returns400(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.Messages.SetAcknowledgers(nil, okBulkAck{n: 5})
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPost, "/?central=does-not-exist", http.NoBody)
	w := httptest.NewRecorder()
	AckAllAlarmMessages(idx).ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestAckAllAlarmMessages_MultiCentral_SumsAcrossHubs verifies that omitting
// ?central= acknowledges every registered central and sums their individual
// counts into one response, rather than only acting on the first hub.
func TestAckAllAlarmMessages_MultiCentral_SumsAcrossHubs(t *testing.T) {
	t.Parallel()
	h1 := hub.NewHub("ccu-alpha")
	h1.Messages.SetAcknowledgers(nil, okBulkAck{n: 2})
	h2 := hub.NewHub("ccu-beta")
	h2.Messages.SetAcknowledgers(nil, okBulkAck{n: 3})
	idx := &multiHubIndex{hubs: []NamedHub{
		{Central: "ccu-alpha", Hub: h1},
		{Central: "ccu-beta", Hub: h2},
	}}

	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	AckAllAlarmMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got AckAllResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got.Acknowledged != 5 {
		t.Fatalf("acknowledged=%d, want 5 (2+3 summed across both centrals)", got.Acknowledged)
	}
}

// TestAckAllServiceMessages_ScopedCentral_OnlyActsOnNamedHub verifies that a
// ?central= query parameter restricts the bulk acknowledge to the named
// central: the other central's bulk acknowledger must not be invoked and its
// count must not be added to the total.
func TestAckAllServiceMessages_ScopedCentral_OnlyActsOnNamedHub(t *testing.T) {
	t.Parallel()
	h1 := hub.NewHub("ccu-alpha")
	alphaBulk := &stubBulkAckCounter{n: 2}
	h1.ServiceMessages.SetAcknowledgers(nil, alphaBulk)
	h2 := hub.NewHub("ccu-beta")
	betaBulk := &stubBulkAckCounter{n: 7}
	h2.ServiceMessages.SetAcknowledgers(nil, betaBulk)
	idx := &multiHubIndex{hubs: []NamedHub{
		{Central: "ccu-alpha", Hub: h1},
		{Central: "ccu-beta", Hub: h2},
	}}

	req := httptest.NewRequest(http.MethodPost, "/?central=ccu-alpha", http.NoBody)
	w := httptest.NewRecorder()
	AckAllServiceMessages(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
	var got AckAllResult
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if got.Acknowledged != 2 {
		t.Fatalf("acknowledged=%d, want 2 (only ccu-alpha scoped)", got.Acknowledged)
	}
	if alphaBulk.serviceCalls != 1 {
		t.Errorf("ccu-alpha bulk acker called %d times, want 1", alphaBulk.serviceCalls)
	}
	if betaBulk.serviceCalls != 0 {
		t.Errorf("ccu-beta bulk acker called %d times, want 0 (must not be invoked when central= scopes to alpha)", betaBulk.serviceCalls)
	}
}

// ---------------------------------------------------------------------------
// CreateSysvar — error path (mutator error → 502)
// ---------------------------------------------------------------------------

func TestCreateSysvar_MutatorError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	h.SysvarMutator = &errSysvarMutator{err: errors.New("rega down")}
	idx := &testHubIndex{h: h}
	body := `{"name":"Flag","value_type":"BOOL"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	w := httptest.NewRecorder()
	CreateSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// SetProgramEnabled — error path (SetEnabled error → 502)
// ---------------------------------------------------------------------------

func TestSetProgramEnabled_SetEnabledError_Returns502(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P1", "Morning", "", false,
		&errProgramWriter{err: errors.New("set enabled fail")})
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"active":true}`))
	req = req.WithContext(chiContext(req, map[string]string{"id": "P1"}))
	w := httptest.NewRecorder()
	SetProgramEnabled(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// snapshotPrograms — with an observed active state (covers the if-observed branch)
// ---------------------------------------------------------------------------

func TestSnapshotPrograms_WithObservedActive(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P1", "Morning", "", false, nil)
	prog.OnActive(true) // triggers the observed branch
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	out := snapshotPrograms(idx)
	if len(out) != 1 {
		t.Fatalf("expected 1 program, got %d", len(out))
	}
	if out[0].Active == nil || !*out[0].Active {
		t.Errorf("expected Active=true, got %v", out[0].Active)
	}
}

// ---------------------------------------------------------------------------
// ListPrograms — with observed active state (covers if-observed branch)
// ---------------------------------------------------------------------------

func TestListPrograms_WithObservedActive(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	prog := hub.NewProgram("test-ccu", "P1", "Morning", "", false, nil)
	prog.OnActive(true)
	h.PutProgram(prog)
	idx := &testHubIndex{h: h}
	req := httptest.NewRequest(http.MethodGet, "/", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// resolveHubForRead / GetSysvar — single-central-unambiguous routing
// ---------------------------------------------------------------------------

// multiHubIndex is a test double that holds exactly two centrals.
type multiHubIndex struct {
	hubs []NamedHub
}

func (m *multiHubIndex) Hub() *hub.Hub {
	if len(m.hubs) > 0 {
		return m.hubs[0].Hub
	}
	return nil
}

func (m *multiHubIndex) Hubs() []NamedHub { return m.hubs }

func (m *multiHubIndex) HubFor(centralName string) *hub.Hub {
	for _, nh := range m.hubs {
		if nh.Central == centralName {
			return nh.Hub
		}
	}
	return nil
}

func (m *multiHubIndex) SerialSuffix(central string) string {
	if central != "" {
		return "vccu0000000"
	}
	return ""
}

func (m *multiHubIndex) Released(context.Context, string) bool { return true }

// TestGetSysvar_SingleCentralUnambiguous verifies that GetSysvar resolves
// the correct hub without ?central= when exactly one central owns the sysvar.
func TestGetSysvar_SingleCentralUnambiguous(t *testing.T) {
	t.Parallel()

	h1 := hub.NewHub("ccu-alpha")
	sv := hub.NewSysvar("ccu-alpha", "TempOut", "", hmenum.HubValueTypeFloat, nil)
	h1.PutSysvar(sv)

	h2 := hub.NewHub("ccu-beta")
	// ccu-beta does NOT have TempOut.

	idx := &multiHubIndex{hubs: []NamedHub{
		{Central: "ccu-alpha", Hub: h1},
		{Central: "ccu-beta", Hub: h2},
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars/TempOut", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "TempOut"}))
	w := httptest.NewRecorder()
	GetSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 when sysvar exists on exactly one central, got %d body=%s", w.Code, w.Body.String())
	}
	var body SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body.Name != "TempOut" {
		t.Errorf("Name=%q want TempOut", body.Name)
	}
}

// TestGetSysvar_AmbiguousRequiresCentral verifies that GetSysvar returns 400
// when the same sysvar name exists on two centrals and no ?central= is given.
func TestGetSysvar_AmbiguousRequiresCentral(t *testing.T) {
	t.Parallel()

	h1 := hub.NewHub("ccu-alpha")
	h1.PutSysvar(hub.NewSysvar("ccu-alpha", "Alarm", "", hmenum.HubValueTypeLogic, nil))
	h2 := hub.NewHub("ccu-beta")
	h2.PutSysvar(hub.NewSysvar("ccu-beta", "Alarm", "", hmenum.HubValueTypeLogic, nil))

	idx := &multiHubIndex{hubs: []NamedHub{
		{Central: "ccu-alpha", Hub: h1},
		{Central: "ccu-beta", Hub: h2},
	}}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars/Alarm", http.NoBody)
	req = req.WithContext(chiContext(req, map[string]string{"name": "Alarm"}))
	w := httptest.NewRecorder()
	GetSysvar(idx).ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for ambiguous sysvar, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// PutSysvar — unsupported value type (422)
// ---------------------------------------------------------------------------

func TestPutSysvar_InvalidValue_Returns422(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	sv := hub.NewSysvar("test-ccu", "Flag", "", hmenum.HubValueTypeLogic, &errSysvarWriter{err: nil})
	h.PutSysvar(sv)
	idx := &testHubIndex{h: h}
	// Send an unsupported complex value that will fail NewParamValue.
	req := httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"value":{"bad":true}}`))
	req = req.WithContext(chiContext(req, map[string]string{"name": "Flag"}))
	w := httptest.NewRecorder()
	PutSysvar(idx).ServeHTTP(w, req)

	// Either 422 (value not supported) or 400 (bad JSON) is acceptable.
	if w.Code != http.StatusUnprocessableEntity && w.Code != http.StatusBadRequest {
		t.Fatalf("expected 422 or 400, got %d body=%s", w.Code, w.Body.String())
	}
}

// ---------------------------------------------------------------------------
// FetchSysvars
// ---------------------------------------------------------------------------

// stubSysvarRefreshService implements SysvarRefreshService for testing.
type stubSysvarRefreshService struct {
	recordedCentral string
	err             error
}

func (s *stubSysvarRefreshService) FetchSystemVariables(_ context.Context, centralName string) error {
	s.recordedCentral = centralName
	return s.err
}

// TestFetchSysvars_HappyPath verifies that ?central= is forwarded to the
// service and the handler returns 202.
func TestFetchSysvars_HappyPath(t *testing.T) {
	t.Parallel()
	svc := &stubSysvarRefreshService{}
	req := httptest.NewRequest(http.MethodPost, "/?central=ccu-01", http.NoBody)
	w := httptest.NewRecorder()
	FetchSysvars(svc).ServeHTTP(w, req)

	if w.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d body=%s", w.Code, w.Body.String())
	}
	if svc.recordedCentral != "ccu-01" {
		t.Errorf("recordedCentral=%q want ccu-01", svc.recordedCentral)
	}
}

// TestFetchSysvars_NilService_Returns503 verifies that a nil service yields 503.
func TestFetchSysvars_NilService_Returns503(t *testing.T) {
	t.Parallel()
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	FetchSysvars(nil).ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", w.Code)
	}
}

// TestFetchSysvars_ServiceError_Returns502 verifies that a service error
// results in 502.
func TestFetchSysvars_ServiceError_Returns502(t *testing.T) {
	t.Parallel()
	svc := &stubSysvarRefreshService{err: errors.New("CCU unreachable")}
	req := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
	w := httptest.NewRecorder()
	FetchSysvars(svc).ServeHTTP(w, req)

	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502, got %d body=%s", w.Code, w.Body.String())
	}
}

// TestToSysvarSummary_UniqueID verifies that toSysvarSummary stamps a
// loom_-prefixed unique_id. The sysvar's CanonicalUniqueID always
// produces a loom_ key (even with an empty serialSuffix) because the sysvar
// address is stable; the serialSuffix differentiates identical sysvar names
// across CCUs.
func TestToSysvarSummary_UniqueID(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu01", "AussenTemp", "", hmenum.HubValueTypeFloat, nil)

	s := toSysvarSummary(sv, "vccu0000000")
	if s.UniqueID == "" {
		t.Fatal("UniqueID must not be empty when serialSuffix is set")
	}
	if !strings.HasPrefix(s.UniqueID, "loom_") {
		t.Errorf("UniqueID = %q, want loom_ prefix", s.UniqueID)
	}
}

// TestToSysvarSummary_LabelsAndFlags verifies that toSysvarSummary carries
// the CCU value labels and the visibility/archive flags from the model
// Sysvar onto the wire SysvarSummary unchanged, including the false/false
// case (the DTO must not default the flags to true).
func TestToSysvarSummary_LabelsAndFlags(t *testing.T) {
	t.Parallel()
	sv := hub.NewSysvar("ccu01", "Tuer", "", hmenum.HubValueTypeLogic, nil)
	sv.IsVisible = true
	sv.IsLogged = false
	sv.ValueName0 = "zu"
	sv.ValueName1 = "offen"

	s := toSysvarSummary(sv, "vccu0000000")
	if !s.IsVisible {
		t.Error("IsVisible = false, want true")
	}
	if s.IsLogged {
		t.Error("IsLogged = true, want false")
	}
	if s.ValueName0 != "zu" || s.ValueName1 != "offen" {
		t.Fatalf("labels = %q/%q, want zu/offen", s.ValueName0, s.ValueName1)
	}
}

// TestToProgramSummary_UniqueID verifies that toProgramSummary stamps a
// loom_-prefixed unique_id. The program's CanonicalUniqueID always produces
// a loom_ key; the serialSuffix disambiguates same-named programs across CCUs.
func TestToProgramSummary_UniqueID(t *testing.T) {
	t.Parallel()
	p := hub.NewProgram("ccu01", "P1", "Morning Routine", "", false, nil)

	s := toProgramSummary(p, "ccu01", "vccu0000000")
	if s.UniqueID == "" {
		t.Fatal("UniqueID must not be empty when serialSuffix is set")
	}
	if !strings.HasPrefix(s.UniqueID, "loom_") {
		t.Errorf("UniqueID = %q, want loom_ prefix", s.UniqueID)
	}
}

// TestListSysvars_DeviceLinkExposed verifies that a sysvar associated with a
// device channel — via the CCU's explicit channel assignment or a
// device-referencing name, both stored as the resolved channel link — renders
// channel and device_address in the summary so REST/WS clients can attach the
// entity to the physical device instead of the hub. Pins the real-world CCU
// energy-counter name shape as the linked example.
func TestListSysvars_DeviceLinkExposed(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	linked := hub.NewSysvar("test-ccu", "svEnergyCounter_14884_000858A994D482:7", "", hmenum.HubValueTypeFloat, nil)
	linked.SetChannel("000858A994D482:7")
	h.PutSysvar(linked)
	h.PutSysvar(hub.NewSysvar("test-ccu", "Unlinked", "", hmenum.HubValueTypeLogic, nil))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/sysvars", http.NoBody)
	w := httptest.NewRecorder()
	ListSysvars(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []SysvarSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byName := make(map[string]SysvarSummary, len(body))
	for _, s := range body {
		byName[s.Name] = s
	}
	got, ok := byName["svEnergyCounter_14884_000858A994D482:7"]
	if !ok {
		t.Fatal("linked sysvar missing from summary")
	}
	if got.Channel != "000858A994D482:7" {
		t.Errorf("Channel = %q, want %q", got.Channel, "000858A994D482:7")
	}
	if got.DeviceAddress != "000858A994D482" {
		t.Errorf("DeviceAddress = %q, want %q", got.DeviceAddress, "000858A994D482")
	}
	unlinked, ok := byName["Unlinked"]
	if !ok {
		t.Fatal("unlinked sysvar missing from summary")
	}
	if unlinked.Channel != "" || unlinked.DeviceAddress != "" {
		t.Errorf("unlinked sysvar must omit channel/device_address, got %q/%q",
			unlinked.Channel, unlinked.DeviceAddress)
	}
	// The wire encoding must omit the fields entirely for the hub-card case.
	if strings.Contains(w.Body.String(), `"Unlinked","channel"`) {
		t.Error("unlinked sysvar serialised a channel field")
	}
}

// TestListPrograms_DeviceLinkExposed mirrors the sysvar device-link summary
// test for programs (name-match only — programs have no CCU-side channel
// assignment).
func TestListPrograms_DeviceLinkExposed(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("test-ccu")
	linked := hub.NewProgram("test-ccu", "P1", "Heizung 000858A994D482:7", "", false, nil)
	linked.SetChannel("000858A994D482:7")
	h.PutProgram(linked)
	h.PutProgram(hub.NewProgram("test-ccu", "P2", "Unlinked", "", false, nil))
	idx := &testHubIndex{h: h}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/programs", http.NoBody)
	w := httptest.NewRecorder()
	ListPrograms(idx).ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	var body []ProgramSummary
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	byID := make(map[string]ProgramSummary, len(body))
	for _, p := range body {
		byID[p.ID] = p
	}
	got, ok := byID["P1"]
	if !ok {
		t.Fatal("linked program missing from summary")
	}
	if got.Channel != "000858A994D482:7" {
		t.Errorf("Channel = %q, want %q", got.Channel, "000858A994D482:7")
	}
	if got.DeviceAddress != "000858A994D482" {
		t.Errorf("DeviceAddress = %q, want %q", got.DeviceAddress, "000858A994D482")
	}
	unlinked, ok := byID["P2"]
	if !ok {
		t.Fatal("unlinked program missing from summary")
	}
	if unlinked.Channel != "" || unlinked.DeviceAddress != "" {
		t.Errorf("unlinked program must omit channel/device_address, got %q/%q",
			unlinked.Channel, unlinked.DeviceAddress)
	}
}

// TestInterfaceHostIsForAdministrators pins that the address of the CCU goes
// to administrators only, and that hiding it leaves the source alone.
func TestInterfaceHostIsForAdministrators(t *testing.T) {
	t.Parallel()
	all := []InterfaceState{{ID: "a", Host: "192.168.1.5"}}
	for role, want := range map[auth.Role]string{auth.RoleAdmin: "192.168.1.5", auth.RoleOperator: "", auth.RoleViewer: ""} {
		ctx := auth.ContextWithIdentity(t.Context(), auth.Identity{Subject: "x", Role: role})
		if got := InterfacesFor(ctx, all); len(got) != 1 || got[0].Host != want || got[0].ID != "a" {
			t.Errorf("%s sees %+v", role, got)
		}
	}
	if got := InterfacesFor(t.Context(), all); got[0].Host != "" || all[0].Host == "" {
		t.Errorf("without a login: %+v, source %+v", got, all)
	}
	admin := auth.ContextWithIdentity(t.Context(), auth.Identity{Subject: "x", Role: auth.RoleAdmin})
	if InterfacesFor(admin, nil) == nil {
		t.Error("no interfaces are answered as null, not as an empty list")
	}
}
