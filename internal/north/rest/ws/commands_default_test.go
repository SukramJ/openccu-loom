// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/configui"
	"github.com/SukramJ/openccu-loom/internal/health"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// --- system.health ---

type stubHealth struct {
	overall    health.Status
	score      float64
	components []health.Component
}

func (s *stubHealth) Snapshot() []health.Component { return s.components }
func (s *stubHealth) Overall() health.Status       { return s.overall }
func (s *stubHealth) Score() float64               { return s.score }

func TestRegisterDefaultCommandsSystemHealth(t *testing.T) {
	r := NewRouter()
	hp := &stubHealth{
		overall:    health.StatusDegraded,
		score:      0.75,
		components: []health.Component{{Name: "xml", Status: health.StatusHealthy}},
	}
	RegisterDefaultCommands(r, DefaultCommandsConfig{Health: hp})

	res := r.Dispatch(context.Background(), "system.health", nil)
	if res.Error != nil {
		t.Fatalf("dispatch err: %+v", res.Error)
	}
	m := res.Data.(map[string]any)
	if m["overall"] != "degraded" {
		t.Fatalf("overall=%v want degraded", m["overall"])
	}
	if m["score"] != 0.75 {
		t.Fatalf("score=%v want 0.75", m["score"])
	}
}

func TestRegisterDefaultCommandsSystemCommandsLists(t *testing.T) {
	r := NewRouter()
	r.Register("custom.x", func(context.Context, json.RawMessage) (any, error) { return nil, nil })
	RegisterDefaultCommands(r, DefaultCommandsConfig{})

	res := r.Dispatch(context.Background(), "system.commands", nil)
	if res.Error != nil {
		t.Fatalf("dispatch err: %+v", res.Error)
	}
	m := res.Data.(map[string]any)
	cmds := m["commands"].([]string)
	hasSelf := false
	hasCustom := false
	for _, c := range cmds {
		if c == "system.commands" {
			hasSelf = true
		}
		if c == "custom.x" {
			hasCustom = true
		}
	}
	if !hasSelf || !hasCustom {
		t.Fatalf("commands list incomplete: %v", cmds)
	}
}

// --- session.* ---

type stubBackend struct {
	openInitial      map[string]any
	openDescriptions map[string]any
	openErr          error
	saved            map[string]any
	saveErr          error
}

//nolint:gocritic // matches the production interface signature exactly
func (b *stubBackend) Open(_ context.Context, _ configui.SessionKey) (map[string]any, map[string]any, error) {
	if b.openErr != nil {
		return nil, nil, b.openErr
	}
	out := make(map[string]any, len(b.openInitial))
	maps.Copy(out, b.openInitial)
	var descs map[string]any
	if b.openDescriptions != nil {
		descs = make(map[string]any, len(b.openDescriptions))
		maps.Copy(descs, b.openDescriptions)
	}
	return descs, out, nil
}

func (b *stubBackend) PutParamset(_ context.Context, _ configui.SessionKey, changes map[string]any) error {
	if b.saveErr != nil {
		return b.saveErr
	}
	b.saved = changes
	return nil
}

func newSessionRouter(t *testing.T, backend *stubBackend) (*Router, *configui.SessionStore) {
	t.Helper()
	store := configui.NewSessionStore()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Sessions: store, SessionBackend: backend})
	return r, store
}

func sessionArgs(channel, ps string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": channel,
		"paramset_key":    ps,
	})
	return b
}

func TestSessionOpenStoresInitialValues(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, store := newSessionRouter(t, backend)

	res := r.Dispatch(opCtx(), "config.session.open", sessionArgs("0001ABCD:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("open err: %+v", res.Error)
	}
	if store.Len() != 1 {
		t.Fatalf("store.Len=%d want 1", store.Len())
	}
}

func TestSessionSetThenChangesReportsDirty(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, _ := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))

	setArgs, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": "addr:1",
		"paramset_key":    "MASTER",
		"parameter":       "BOOST_MODE",
		"value":           true,
	})
	res := r.Dispatch(opCtx(), "config.session.set", setArgs)
	if res.Error != nil {
		t.Fatalf("set err: %+v", res.Error)
	}
	state := res.Data.(map[string]any)
	if state["dirty"] != true || state["can_undo"] != true {
		t.Fatalf("after set: %+v want dirty + can_undo", state)
	}

	res = r.Dispatch(context.Background(), "config.session.changes", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("changes err: %+v", res.Error)
	}
	c := res.Data.(map[string]any)
	if c["dirty"] != true {
		t.Fatal("changes must report dirty")
	}
	delta := c["changes"].(map[string]any)
	if delta["BOOST_MODE"] != true {
		t.Fatalf("delta=%+v", delta)
	}
}

// A CCU paramset value is always a scalar, so a JSON array or object in
// `config.session.set` is client error, not data. It is rejected at the
// boundary instead of being staged and failing much later against the CCU.
func TestSessionSetRejectsNonScalarValue(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, store := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))

	for _, value := range []any{[]any{1, 2}, map[string]any{"a": 1}} {
		setArgs, _ := json.Marshal(map[string]any{
			"central_name":    "test",
			"channel_address": "addr:1",
			"paramset_key":    "MASTER",
			"parameter":       "BOOST_MODE",
			"value":           value,
		})
		res := r.Dispatch(opCtx(), "config.session.set", setArgs)
		if res.Error == nil {
			t.Fatalf("value %v must be rejected, got %+v", value, res.Data)
		}
		if res.Error.Code != CommandErrorBadRequest {
			t.Fatalf("code=%q want %q", res.Error.Code, CommandErrorBadRequest)
		}
	}
	if s := store.Get(configui.SessionKey{CentralName: "test", ChannelAddress: "addr:1", ParamsetKey: hmenum.ParamsetKeyMaster}); s == nil || s.IsDirty() {
		t.Fatal("a rejected value must not be staged into the session")
	}
}

func TestSessionUndoRedo(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, _ := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))

	setArgs, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": "addr:1",
		"paramset_key":    "MASTER",
		"parameter":       "BOOST_MODE",
		"value":           true,
	})
	r.Dispatch(opCtx(), "config.session.set", setArgs)

	res := r.Dispatch(opCtx(), "config.session.undo", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("undo err: %+v", res.Error)
	}
	if res.Data.(map[string]any)["performed"] != true {
		t.Fatal("undo must report performed")
	}

	res = r.Dispatch(opCtx(), "config.session.redo", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("redo err: %+v", res.Error)
	}
	if res.Data.(map[string]any)["performed"] != true {
		t.Fatal("redo must report performed")
	}
}

func TestSessionSaveCommitsAndDeletes(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, store := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))
	setArgs, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": "addr:1",
		"paramset_key":    "MASTER",
		"parameter":       "BOOST_MODE",
		"value":           true,
	})
	r.Dispatch(opCtx(), "config.session.set", setArgs)

	res := r.Dispatch(opCtx(), "config.session.save", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("save err: %+v", res.Error)
	}
	out := res.Data.(map[string]any)
	if out["saved"] != true {
		t.Fatalf("save out=%+v", out)
	}
	if backend.saved["BOOST_MODE"] != true {
		t.Fatalf("backend not invoked: %+v", backend.saved)
	}
	if store.Len() != 0 {
		t.Fatalf("store should be drained, len=%d", store.Len())
	}
}

func TestSessionSaveWithNoChangesIsNoOp(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	r, store := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))
	res := r.Dispatch(opCtx(), "config.session.save", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("save err: %+v", res.Error)
	}
	out := res.Data.(map[string]any)
	if out["saved"] != false {
		t.Fatalf("empty save out=%+v", out)
	}
	// Session is *not* dropped on no-op save — caller can keep editing.
	if store.Len() != 1 {
		t.Fatalf("session should remain, len=%d", store.Len())
	}
}

func TestSessionDiscard(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"X": 1}}
	r, store := newSessionRouter(t, backend)
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))
	res := r.Dispatch(opCtx(), "config.session.discard", sessionArgs("addr:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("discard err: %+v", res.Error)
	}
	if store.Len() != 0 {
		t.Fatalf("discard must drop session, len=%d", store.Len())
	}
}

func TestSessionCommandsSurfaceBackendErrors(t *testing.T) {
	backend := &stubBackend{openErr: errors.New("connection lost")}
	r, _ := newSessionRouter(t, backend)
	res := r.Dispatch(opCtx(), "config.session.open", sessionArgs("addr:1", "MASTER"))
	if res.Error == nil {
		t.Fatal("backend Open error must propagate")
	}
	if res.Error.Code != CommandErrorInternal {
		t.Fatalf("code=%q want internal_error", res.Error.Code)
	}
}

// TestSessionOpenIncludesDescriptions verifies that session.open forwards the
// descriptions returned by the backend into the response frame.
func TestSessionOpenIncludesDescriptions(t *testing.T) {
	backend := &stubBackend{
		openInitial: map[string]any{"TEMPERATURE_OFFSET": 0.0},
		openDescriptions: map[string]any{
			"TEMPERATURE_OFFSET": map[string]any{
				"TYPE": "FLOAT",
				"MIN":  -10.0,
				"MAX":  10.0,
				"UNIT": "°C",
			},
		},
	}
	r, _ := newSessionRouter(t, backend)
	res := r.Dispatch(opCtx(), "config.session.open", sessionArgs("0001ABCD:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("open err: %+v", res.Error)
	}
	m := res.Data.(map[string]any)
	// current_values must be present as before.
	if m["current_values"] == nil {
		t.Fatal("current_values must be present in session.open response")
	}
	// descriptions must be forwarded from the backend.
	rawDescs, ok := m["descriptions"]
	if !ok {
		t.Fatal("descriptions key must be present in session.open response")
	}
	descs, ok := rawDescs.(map[string]any)
	if !ok {
		t.Fatalf("descriptions must be map[string]any, got %T", rawDescs)
	}
	if _, ok := descs["TEMPERATURE_OFFSET"]; !ok {
		t.Fatalf("descriptions must contain TEMPERATURE_OFFSET; got keys: %v", descs)
	}
}

// TestSessionOpenDescriptionsNilIsForwarded verifies that when the backend
// returns nil descriptions (e.g. lightweight stub or not-yet-implemented
// backend), the response still includes the descriptions key (as null or
// empty map) — the frontend must not panic on a missing key.
func TestSessionOpenDescriptionsNilIsForwarded(t *testing.T) {
	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	// openDescriptions is nil → backend returns nil
	r, _ := newSessionRouter(t, backend)
	res := r.Dispatch(opCtx(), "config.session.open", sessionArgs("0001ABCD:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("open err: %+v", res.Error)
	}
	m := res.Data.(map[string]any)
	// The key must be present even when descriptions are nil.
	if _, ok := m["descriptions"]; !ok {
		t.Fatal("descriptions key must always be present in session.open response, even when nil")
	}
}

// --- devices.* / paramset.* ---

type stubDeviceQuery struct {
	devices   []map[string]any
	device    map[string]any
	deviceErr error
	descs     map[string]any
	descsErr  error
	values    map[string]any
	valuesErr error
	listErr   error
}

func (q *stubDeviceQuery) ListDevices(context.Context) ([]map[string]any, error) {
	return q.devices, q.listErr
}

func (q *stubDeviceQuery) GetDevice(_ context.Context, _ string) (map[string]any, error) {
	return q.device, q.deviceErr
}

func (q *stubDeviceQuery) GetParamsetDescription(context.Context, configui.SessionKey) (map[string]any, error) {
	return q.descs, q.descsErr
}

func (q *stubDeviceQuery) GetParamset(context.Context, configui.SessionKey) (map[string]any, error) {
	return q.values, q.valuesErr
}

func TestDevicesListReturnsRegisteredDevices(t *testing.T) {
	q := &stubDeviceQuery{devices: []map[string]any{
		{"address": "0001ABCD", "name": "x"},
		{"address": "0002BCDE", "name": "y"},
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	res := r.Dispatch(context.Background(), "devices.list", nil)
	if res.Error != nil {
		t.Fatalf("err: %+v", res.Error)
	}
	got := res.Data.(map[string]any)["devices"].([]map[string]any)
	if len(got) != 2 {
		t.Fatalf("len=%d", len(got))
	}
}

func TestDevicesGetReportsNotFoundOnNilDevice(t *testing.T) {
	q := &stubDeviceQuery{device: nil}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	args, _ := json.Marshal(map[string]any{"address": "0001GHOST"})
	res := r.Dispatch(context.Background(), "devices.get", args)
	if res.Error == nil || res.Error.Code != "not_found" {
		t.Fatalf("got %+v want not_found", res.Error)
	}
}

// TestDevicesGetClassifiesNotFoundQueryErrorAsNotFound verifies that a
// DeviceQuery.GetDevice failure phrased as "... not found ..." — the
// shape every not-found lookup in this package uses — surfaces as
// CommandErrorNotFound rather than CommandErrorInternal, so a client can
// tell a bad address apart from a genuine daemon fault.
func TestDevicesGetClassifiesNotFoundQueryErrorAsNotFound(t *testing.T) {
	q := &stubDeviceQuery{deviceErr: errors.New("ws: device not found: 0001GHOST")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	args, _ := json.Marshal(map[string]any{"address": "0001GHOST"})
	res := r.Dispatch(context.Background(), "devices.get", args)
	if res.Error == nil || res.Error.Code != CommandErrorNotFound {
		t.Fatalf("got %+v want not_found", res.Error)
	}
}

// TestDevicesGetClassifiesOtherQueryErrorAsInternal verifies a
// DeviceQuery.GetDevice failure unrelated to a missing resource (a
// transport or database fault) still surfaces as CommandErrorInternal —
// the not-found reclassification must not swallow real daemon faults.
func TestDevicesGetClassifiesOtherQueryErrorAsInternal(t *testing.T) {
	q := &stubDeviceQuery{deviceErr: errors.New("store: query timed out")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	args, _ := json.Marshal(map[string]any{"address": "0001ABCD"})
	res := r.Dispatch(context.Background(), "devices.get", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("got %+v want internal_error", res.Error)
	}
}

func TestDevicesGetRequiresAddress(t *testing.T) {
	q := &stubDeviceQuery{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	res := r.Dispatch(context.Background(), "devices.get", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("got %+v want bad_request", res.Error)
	}
}

func TestParamsetDescriptionAndGet(t *testing.T) {
	q := &stubDeviceQuery{
		descs:  map[string]any{"BOOST_MODE": map[string]any{"TYPE": "BOOL"}},
		values: map[string]any{"BOOST_MODE": false},
	}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})

	args, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": "0001ABCD:1",
		"paramset_key":    "MASTER",
	})
	res := r.Dispatch(context.Background(), "paramset.description", args)
	if res.Error != nil {
		t.Fatalf("description err: %+v", res.Error)
	}
	if _, ok := res.Data.(map[string]any)["descriptions"]; !ok {
		t.Fatalf("missing descriptions key in %+v", res.Data)
	}

	res = r.Dispatch(context.Background(), "paramset.get", args)
	if res.Error != nil {
		t.Fatalf("get err: %+v", res.Error)
	}
	got := res.Data.(map[string]any)["values"].(map[string]any)
	if got["BOOST_MODE"] != false {
		t.Fatalf("values=%+v", got)
	}
}

func TestParamsetGetSurfacesBackendError(t *testing.T) {
	q := &stubDeviceQuery{valuesErr: errors.New("connection lost")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Devices: q})
	args, _ := json.Marshal(map[string]any{
		"central_name":    "test",
		"channel_address": "0001ABCD:1",
		"paramset_key":    "MASTER",
	})
	res := r.Dispatch(context.Background(), "paramset.get", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("got %+v want internal_error", res.Error)
	}
}

// --- programs.* / sysvars.* ---

type stubHub struct {
	// centralHubs, when set, is the set of centrals this stub knows, so a
	// test can reproduce a multi-CCU daemon. The zero value keeps the
	// single-central convenience case every command test relies on.
	centralHubs []string
	// boundCentral records what the last CentralHub call resolved to — the
	// stub would otherwise accept a target it never inspects, which is
	// exactly the wrong-CCU bug this contract exists to prevent.
	boundCentral       string
	localCalls         map[string]string
	wiredSearches      map[string]string
	wiredFound         int
	programs           []map[string]any
	executedID         string
	executeChecked     bool
	executeExecuted    bool
	executeErr         error
	deletedProgramID   string
	deleteProgramErr   error
	sysvars            []map[string]any
	listErr            error
	setName            string
	setValue           any
	setErr             error
	usagePrograms      []map[string]any
	usageErr           error
	usageCentral       string
	usageName          string
	gotIncludeInternal *bool // captures the override ListPrograms last received

	fetchCentral string
	fetchErr     error

	alarmMessages   []map[string]any
	serviceMessages []map[string]any
	ackedAlarmID    string
	ackedServiceID  string
	ackErr          error
	ackAllAlarms    bool
	ackAllServices  bool
	ackAllCount     int

	installStatus       map[string]any
	installEnabledID    string
	installDurationSecs int
	installDisabledID   string
	installErr          error

	backupTriggered   bool
	backupStatus      map[string]any
	backupErr         error
	firmwareInfo      map[string]any
	firmwareTriggered bool
	firmwareErr       error
	inboxDevices      []map[string]any
	inboxAccepted     string
	inboxAcceptOpts   InboxAcceptOptions
	inboxErr          error
}

// CentralHub mirrors the production resolution: an explicit name must be
// known, an empty name is the single-central convenience case, and an
// empty name with several centrals is refused rather than guessed.
func (h *stubHub) CentralHub(centralName string) (CentralHub, error) {
	switch {
	case centralName != "":
		if len(h.centralHubs) > 0 && !slices.Contains(h.centralHubs, centralName) {
			return nil, fmt.Errorf("%w: %s", ErrCentralUnknown, centralName)
		}
	case len(h.centralHubs) > 1:
		return nil, ErrCentralRequired
	case len(h.centralHubs) == 1:
		centralName = h.centralHubs[0]
	}
	h.boundCentral = centralName
	return h, nil
}

func (h *stubHub) ListPrograms(_ context.Context, includeInternal *bool) ([]map[string]any, error) {
	h.gotIncludeInternal = includeInternal
	return h.programs, h.listErr
}

func (h *stubHub) ExecuteProgram(_ context.Context, id string, checkConditions bool) (bool, error) {
	h.executedID = id
	h.executeChecked = checkConditions
	if h.executeErr != nil {
		return false, h.executeErr
	}
	// Unconditional runs always execute; conditional runs report the
	// stub's configured executeExecuted flag.
	if checkConditions {
		return h.executeExecuted, nil
	}
	return true, nil
}

func (h *stubHub) DeleteProgram(_ context.Context, id string) error {
	h.deletedProgramID = id
	return h.deleteProgramErr
}

func (h *stubHub) ListSysvars(context.Context) ([]map[string]any, error) {
	return h.sysvars, h.listErr
}

func (h *stubHub) SetSysvar(_ context.Context, name string, value any) error {
	h.setName = name
	h.setValue = value
	return h.setErr
}

func (h *stubHub) FetchSystemVariables(_ context.Context, centralName string) error {
	h.fetchCentral = centralName
	return h.fetchErr
}

func (h *stubHub) SysvarUsagePrograms(_ context.Context, centralName, name string) ([]map[string]any, error) {
	h.usageCentral = centralName
	h.usageName = name
	return h.usagePrograms, h.usageErr
}

func (h *stubHub) ListAlarmMessages(context.Context) ([]map[string]any, error) {
	return h.alarmMessages, h.listErr
}

func (h *stubHub) AcknowledgeAlarmMessage(_ context.Context, id string) error {
	h.ackedAlarmID = id
	return h.ackErr
}

func (h *stubHub) AcknowledgeAllAlarmMessages(context.Context) (int, error) {
	h.ackAllAlarms = true
	return h.ackAllCount, h.ackErr
}

func (h *stubHub) ListServiceMessages(context.Context) ([]map[string]any, error) {
	return h.serviceMessages, h.listErr
}

func (h *stubHub) AcknowledgeServiceMessage(_ context.Context, id string) error {
	h.ackedServiceID = id
	return h.ackErr
}

func (h *stubHub) AcknowledgeAllServiceMessages(context.Context) (int, error) {
	h.ackAllServices = true
	return h.ackAllCount, h.ackErr
}

func (h *stubHub) InstallModeStatus(context.Context) (map[string]any, error) {
	return h.installStatus, h.installErr
}

func (h *stubHub) EnableInstallMode(_ context.Context, ifaceID string, durationSecs int) error {
	h.installEnabledID = ifaceID
	h.installDurationSecs = durationSecs
	return h.installErr
}

func (h *stubHub) EnableInstallModeLocal(_ context.Context, ifaceID string, durationSecs int, sgtin, key string) error {
	if h.localCalls == nil {
		h.localCalls = map[string]string{}
	}
	h.localCalls[ifaceID] = sgtin + "/" + key + "/" + strconv.Itoa(durationSecs)
	return nil
}

func (h *stubHub) SearchWiredDevices(_ context.Context, ifaceID, central string) (int, error) {
	if h.wiredSearches == nil {
		h.wiredSearches = map[string]string{}
	}
	h.wiredSearches[ifaceID] = central
	return h.wiredFound, nil
}

func (h *stubHub) DisableInstallMode(_ context.Context, ifaceID string) error {
	h.installDisabledID = ifaceID
	return h.installErr
}

func (h *stubHub) TriggerBackup(context.Context) error { h.backupTriggered = true; return h.backupErr }

func (h *stubHub) BackupStatus(context.Context) (map[string]any, error) {
	return h.backupStatus, h.backupErr
}

func (h *stubHub) FirmwareInfo(context.Context) (map[string]any, error) {
	return h.firmwareInfo, h.firmwareErr
}

func (h *stubHub) TriggerFirmwareUpdate(context.Context) error {
	h.firmwareTriggered = true
	return h.firmwareErr
}

func (h *stubHub) InboxDevices(context.Context) ([]map[string]any, error) {
	return h.inboxDevices, h.inboxErr
}

func (h *stubHub) AcceptInboxDevice(_ context.Context, address string, opts InboxAcceptOptions) error {
	h.inboxAccepted = address
	h.inboxAcceptOpts = opts
	return h.inboxErr
}

func TestProgramsListAndExecute(t *testing.T) {
	hub := &stubHub{programs: []map[string]any{
		{"id": "P1", "name": "Wake-Up"},
		{"id": "P2", "name": "Bedtime"},
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "programs.list", nil)
	if res.Error != nil {
		t.Fatalf("list err: %+v", res.Error)
	}
	progs := res.Data.(map[string]any)["programs"].([]map[string]any)
	if len(progs) != 2 {
		t.Fatalf("len=%d want 2", len(progs))
	}

	args, _ := json.Marshal(map[string]any{"id": "P1"})
	res = r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error != nil {
		t.Fatalf("execute err: %+v", res.Error)
	}
	if hub.executedID != "P1" {
		t.Fatalf("executed=%q want P1", hub.executedID)
	}
}

func TestProgramsExecuteRequiresID(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})
	res := r.Dispatch(opCtx(), "programs.execute", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

// TestProgramsExecuteConditional verifies that programs.execute forwards the
// check_conditions flag and returns the executed result the hub reports:
// a condition that is not met yields executed=false without erroring.
func TestProgramsExecuteConditional(t *testing.T) {
	hub := &stubHub{executeExecuted: false}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P1", "check_conditions": true})
	res := r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error != nil {
		t.Fatalf("execute err: %+v", res.Error)
	}
	if !hub.executeChecked {
		t.Fatal("check_conditions flag was not forwarded to the hub")
	}
	if got := res.Data.(map[string]any)["executed"]; got != false {
		t.Fatalf("executed=%v want false (condition not met)", got)
	}

	// When the condition is met the program runs and executed is true.
	hub.executeExecuted = true
	res = r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error != nil {
		t.Fatalf("execute err: %+v", res.Error)
	}
	if got := res.Data.(map[string]any)["executed"]; got != true {
		t.Fatalf("executed=%v want true (condition met)", got)
	}
}

// TestProgramsExecuteErrorMapsToInternal verifies that a HubQuery-side
// failure (the CCU round-trip erroring, whether checked or unconditional)
// surfaces as a CommandErrorInternal instead of a successful response with
// a stale executed flag.
func TestProgramsExecuteErrorMapsToInternal(t *testing.T) {
	hub := &stubHub{executeErr: errors.New("ccu unreachable")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P1"})
	res := r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal error, got %+v", res.Error)
	}

	// Same mapping applies to the condition-checked branch.
	args, _ = json.Marshal(map[string]any{"id": "P1", "check_conditions": true})
	res = r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal error (checked), got %+v", res.Error)
	}
}

// TestProgramsExecuteNotFoundMapsToNotFound verifies that a
// HubQuery.ExecuteProgram failure phrased as "program not found"
// surfaces as CommandErrorNotFound, distinguishing a bad program id
// from the genuine daemon fault TestProgramsExecuteErrorMapsToInternal
// covers.
func TestProgramsExecuteNotFoundMapsToNotFound(t *testing.T) {
	hub := &stubHub{executeErr: errors.New("hub: program not found")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P999"})
	res := r.Dispatch(opCtx(), "programs.execute", args)
	if res.Error == nil || res.Error.Code != CommandErrorNotFound {
		t.Fatalf("expected not_found, got %+v", res.Error)
	}
}

// TestProgramsDeleteNotFoundMapsToNotFound mirrors
// TestProgramsExecuteNotFoundMapsToNotFound for programs.delete.
func TestProgramsDeleteNotFoundMapsToNotFound(t *testing.T) {
	hub := &stubHub{deleteProgramErr: errors.New("hub: program not found")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P999"})
	res := r.Dispatch(adminCtx(), "programs.delete", args)
	if res.Error == nil || res.Error.Code != CommandErrorNotFound {
		t.Fatalf("expected not_found, got %+v", res.Error)
	}
}

// TestSysvarsSetNotFoundMapsToNotFound mirrors
// TestProgramsExecuteNotFoundMapsToNotFound for sysvars.set.
func TestSysvarsSetNotFoundMapsToNotFound(t *testing.T) {
	hub := &stubHub{setErr: errors.New("ws: sysvar not found")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"name": "DoesNotExist", "value": true})
	res := r.Dispatch(opCtx(), "sysvars.set", args)
	if res.Error == nil || res.Error.Code != CommandErrorNotFound {
		t.Fatalf("expected not_found, got %+v", res.Error)
	}
}

func TestProgramsDeleteRequiresID(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})
	res := r.Dispatch(adminCtx(), "programs.delete", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestProgramsDeleteForwardsID(t *testing.T) {
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P1"})
	res := r.Dispatch(adminCtx(), "programs.delete", args)
	if res.Error != nil {
		t.Fatalf("delete err: %+v", res.Error)
	}
	if hub.deletedProgramID != "P1" {
		t.Fatalf("deleted id=%q want P1", hub.deletedProgramID)
	}
	data := res.Data.(map[string]any)
	if data["deleted"] != true || data["id"] != "P1" {
		t.Fatalf("unexpected result: %+v", data)
	}
}

func TestProgramsDeleteErrorMapsToInternal(t *testing.T) {
	hub := &stubHub{deleteProgramErr: errors.New("ccu unreachable")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"id": "P1"})
	res := r.Dispatch(adminCtx(), "programs.delete", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal error, got %+v", res.Error)
	}
}

// TestProgramsListOmittedArgsPassesNilOverride verifies that dispatching
// programs.list with no args body at all leaves the include_internal
// override unset, so the underlying HubQuery applies its own default.
func TestProgramsListOmittedArgsPassesNilOverride(t *testing.T) {
	hub := &stubHub{programs: []map[string]any{{"id": "P1"}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "programs.list", nil)
	if res.Error != nil {
		t.Fatalf("list err: %+v", res.Error)
	}
	if hub.gotIncludeInternal != nil {
		t.Fatalf("expected nil override for omitted args, got %v", *hub.gotIncludeInternal)
	}
}

// TestProgramsListForwardsIncludeInternal verifies both explicit
// include_internal values decode and reach the HubQuery unchanged.
func TestProgramsListForwardsIncludeInternal(t *testing.T) {
	for _, want := range []bool{true, false} {
		hub := &stubHub{programs: []map[string]any{{"id": "P1"}}}
		r := NewRouter()
		RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

		args, _ := json.Marshal(map[string]any{"include_internal": want})
		res := r.Dispatch(context.Background(), "programs.list", args)
		if res.Error != nil {
			t.Fatalf("include_internal=%v: list err: %+v", want, res.Error)
		}
		if hub.gotIncludeInternal == nil || *hub.gotIncludeInternal != want {
			t.Fatalf("include_internal=%v: HubQuery received %v", want, hub.gotIncludeInternal)
		}
	}
}

// TestProgramsListRejectsNonBooleanIncludeInternal exercises the parsing
// edge case of a wrong-typed include_internal value (a string instead of
// a bool): decodeOrEmpty must surface it as bad_request, not panic or
// silently coerce.
func TestProgramsListRejectsNonBooleanIncludeInternal(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})

	res := r.Dispatch(context.Background(), "programs.list", json.RawMessage(`{"include_internal":"yes"}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request for a non-boolean include_internal, got %+v", res.Error)
	}
}

// TestProgramsListPropagatesHubError checks that a HubQuery/CCU-side
// failure surfaces as a command error instead of a silently empty list.
func TestProgramsListPropagatesHubError(t *testing.T) {
	hub := &stubHub{listErr: errors.New("rega: program list unavailable")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "programs.list", nil)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal_error, got %+v", res.Error)
	}
}

func TestSysvarsListAndSet(t *testing.T) {
	hub := &stubHub{sysvars: []map[string]any{
		{"name": "PartyMode", "type": "LOGIC", "value": false},
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "sysvars.list", nil)
	if res.Error != nil {
		t.Fatalf("list err: %+v", res.Error)
	}
	if len(res.Data.(map[string]any)["sysvars"].([]map[string]any)) != 1 {
		t.Fatalf("sysvars=%+v", res.Data)
	}

	args, _ := json.Marshal(map[string]any{"name": "PartyMode", "value": true})
	res = r.Dispatch(opCtx(), "sysvars.set", args)
	if res.Error != nil {
		t.Fatalf("set err: %+v", res.Error)
	}
	if hub.setName != "PartyMode" || hub.setValue != true {
		t.Fatalf("set=(%q,%v)", hub.setName, hub.setValue)
	}
}

func TestSysvarsSetRequiresName(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})
	args, _ := json.Marshal(map[string]any{"value": 42})
	res := r.Dispatch(opCtx(), "sysvars.set", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestAlarmAndServiceMessagesListAndAck(t *testing.T) {
	hub := &stubHub{
		alarmMessages:   []map[string]any{{"id": "A1", "name": "Smoke"}},
		serviceMessages: []map[string]any{{"id": "S1", "name": "Battery low"}},
	}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "alarm_messages.list", nil)
	if res.Error != nil {
		t.Fatalf("alarm list err: %+v", res.Error)
	}
	if len(res.Data.(map[string]any)["messages"].([]map[string]any)) != 1 {
		t.Fatalf("alarms=%+v", res.Data)
	}

	args, _ := json.Marshal(map[string]any{"id": "A1"})
	res = r.Dispatch(opCtx(), "alarm_messages.ack", args)
	if res.Error != nil || hub.ackedAlarmID != "A1" {
		t.Fatalf("ack alarm: err=%+v hub.ackedAlarmID=%q", res.Error, hub.ackedAlarmID)
	}

	res = r.Dispatch(context.Background(), "service_messages.list", nil)
	if res.Error != nil {
		t.Fatalf("service list err: %+v", res.Error)
	}

	args2, _ := json.Marshal(map[string]any{"id": "S1"})
	res = r.Dispatch(opCtx(), "service_messages.ack", args2)
	if res.Error != nil || hub.ackedServiceID != "S1" {
		t.Fatalf("ack service: err=%+v hub.ackedServiceID=%q", res.Error, hub.ackedServiceID)
	}
}

func TestAlarmAndServiceMessagesAckAll(t *testing.T) {
	hub := &stubHub{ackAllCount: 4}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(opCtx(), "alarm_messages.ack_all", nil)
	if res.Error != nil || !hub.ackAllAlarms {
		t.Fatalf("ack_all alarm: err=%+v called=%v", res.Error, hub.ackAllAlarms)
	}
	if n := res.Data.(map[string]any)["acknowledged"]; n != 4 {
		t.Fatalf("alarm ack_all acknowledged=%v, want 4", n)
	}

	res = r.Dispatch(opCtx(), "service_messages.ack_all", nil)
	if res.Error != nil || !hub.ackAllServices {
		t.Fatalf("ack_all service: err=%+v called=%v", res.Error, hub.ackAllServices)
	}
	if n := res.Data.(map[string]any)["acknowledged"]; n != 4 {
		t.Fatalf("service ack_all acknowledged=%v, want 4", n)
	}
}

func TestAckAllPropagatesError(t *testing.T) {
	hub := &stubHub{ackErr: errors.New("rega down")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})
	res := r.Dispatch(opCtx(), "service_messages.ack_all", nil)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal_error, got %+v", res.Error)
	}
}

// TestAlarmAckAllPropagatesError mirrors TestAckAllPropagatesError for the
// alarm_messages.ack_all command — the two bulk-acknowledge commands are
// registered from separate handler closures, so each needs its own error-path
// pin.
func TestAlarmAckAllPropagatesError(t *testing.T) {
	hub := &stubHub{ackErr: errors.New("rega down")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})
	res := r.Dispatch(opCtx(), "alarm_messages.ack_all", nil)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal_error, got %+v", res.Error)
	}
	if !hub.ackAllAlarms {
		t.Error("alarm_messages.ack_all must dispatch to AcknowledgeAllAlarmMessages, not the service path")
	}
}

func TestAlarmAckRequiresID(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})
	res := r.Dispatch(opCtx(), "alarm_messages.ack", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestInstallModeFullCycle(t *testing.T) {
	hub := &stubHub{installStatus: map[string]any{"HmIP-RF": map[string]any{"enabled": false}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "install_mode.status", nil)
	if res.Error != nil {
		t.Fatalf("status err: %+v", res.Error)
	}

	enableArgs, _ := json.Marshal(map[string]any{"interface_id": "HmIP-RF", "duration_seconds": 60})
	res = r.Dispatch(opCtx(), "install_mode.enable", enableArgs)
	if res.Error != nil {
		t.Fatalf("enable err: %+v", res.Error)
	}
	if hub.installEnabledID != "HmIP-RF" || hub.installDurationSecs != 60 {
		t.Fatalf("enable saw (%q, %d) want (HmIP-RF, 60)", hub.installEnabledID, hub.installDurationSecs)
	}

	disableArgs, _ := json.Marshal(map[string]any{"interface_id": "HmIP-RF"})
	res = r.Dispatch(opCtx(), "install_mode.disable", disableArgs)
	if res.Error != nil {
		t.Fatalf("disable err: %+v", res.Error)
	}
	if hub.installDisabledID != "HmIP-RF" {
		t.Fatalf("disabled=%q want HmIP-RF", hub.installDisabledID)
	}
}

// TestInstallModeEnableDisableAcceptCompositeInterfaceID verifies
// install_mode.enable/disable accept the composite `<central>-<interface>`
// wire id every other WS surface publishes for interface_id (devices.list,
// ccu.get_signal_quality, the hub.*.connectivity.* broadcast topic), not
// just the bare interface type the install-mode registry is keyed by.
func TestInstallModeEnableDisableAcceptCompositeInterfaceID(t *testing.T) {
	hub := &stubHub{installStatus: map[string]any{"HmIP-RF": map[string]any{"enabled": false}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	enableArgs, _ := json.Marshal(map[string]any{"interface_id": "ccu-01-HmIP-RF", "duration_seconds": 60})
	res := r.Dispatch(opCtx(), "install_mode.enable", enableArgs)
	if res.Error != nil {
		t.Fatalf("enable err: %+v", res.Error)
	}
	if hub.installEnabledID != "HmIP-RF" {
		t.Fatalf("enable saw ifaceID=%q, want the bare form HmIP-RF", hub.installEnabledID)
	}
	data, ok := res.Data.(map[string]any)
	if !ok || data["interface_id"] != "ccu-01-HmIP-RF" {
		t.Fatalf("result interface_id=%v, want the caller's original composite id echoed back", res.Data)
	}

	disableArgs, _ := json.Marshal(map[string]any{"interface_id": "ccu-01-BidCos-RF"})
	res = r.Dispatch(opCtx(), "install_mode.disable", disableArgs)
	if res.Error != nil {
		t.Fatalf("disable err: %+v", res.Error)
	}
	if hub.installDisabledID != "BidCos-RF" {
		t.Fatalf("disable saw ifaceID=%q, want the bare form BidCos-RF", hub.installDisabledID)
	}
}

// TestInstallModeRefusesTheWiredBus pins that no pairing window opens or
// closes on BidCos-Wired: the refusal names the bus search, and the hub is
// not asked for a data point it does not have.
func TestInstallModeRefusesTheWiredBus(t *testing.T) {
	for _, id := range []string{"BidCos-Wired", "ccu-01-BidCos-Wired"} {
		for command, args := range map[string]map[string]any{
			"install_mode.enable":  {"interface_id": id, "duration_seconds": 60},
			"install_mode.disable": {"interface_id": id},
		} {
			hub := &stubHub{}
			r := NewRouter()
			RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})
			raw, _ := json.Marshal(args)
			res := r.Dispatch(opCtx(), command, raw)
			if res.Error == nil || res.Error.Code != CommandErrorBadRequest ||
				!strings.Contains(res.Error.Message, "bus search") {
				t.Errorf("%s %s: error = %+v, want bad_request naming the bus search", command, id, res.Error)
			}
			if hub.installEnabledID != "" || hub.installDisabledID != "" {
				t.Errorf("%s %s reached the hub", command, id)
			}
		}
	}
}

// TestInstallModeSearchAcceptsCompositeInterfaceID verifies that the wired
// bus scan takes the same two forms of interface_id as enable and disable.
func TestInstallModeSearchAcceptsCompositeInterfaceID(t *testing.T) {
	t.Parallel()
	hub := &stubHub{wiredFound: 1}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"interface_id": "ccu-01-BidCos-Wired", "central_name": "ccu-01"})
	res := r.Dispatch(opCtx(), "install_mode.search", args)
	if res.Error != nil {
		t.Fatalf("install_mode.search: %+v", res.Error)
	}
	if _, ok := hub.wiredSearches["BidCos-Wired"]; !ok {
		t.Errorf("searched %v, want the bare form BidCos-Wired", hub.wiredSearches)
	}
	if data, _ := res.Data.(map[string]any); data["interface_id"] != "ccu-01-BidCos-Wired" {
		t.Errorf("result %v, want the caller's composite id echoed back", res.Data)
	}
}

// TestInstallModeSearchDispatchesToHubQueryAndReturnsFound verifies
// "install_mode.search" forwards interface_id/central to
// HubQuery.SearchWiredDevices and echoes the found count back in the
// result, keyed as {interface_id, found}.
func TestInstallModeSearchDispatchesToHubQueryAndReturnsFound(t *testing.T) {
	t.Parallel()
	hub := &stubHub{wiredFound: 4}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"interface_id": "BidCos-Wired", "central": "ccu-01"})
	res := r.Dispatch(opCtx(), "install_mode.search", args)
	if res.Error != nil {
		t.Fatalf("install_mode.search: %+v", res.Error)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("result not a map: %T", res.Data)
	}
	if data["interface_id"] != "BidCos-Wired" {
		t.Fatalf("interface_id=%v, want BidCos-Wired", data["interface_id"])
	}
	if found, _ := data["found"].(int); found != 4 {
		t.Fatalf("found=%v, want 4", data["found"])
	}
	got, ok := hub.wiredSearches["BidCos-Wired"]
	if !ok || got != "ccu-01" {
		t.Fatalf("wiredSearches[BidCos-Wired]=%q ok=%v, want (ccu-01, true)", got, ok)
	}
}

// TestInstallModeSearchRequiresInterfaceID verifies a missing interface_id
// is rejected as bad_request before HubQuery.SearchWiredDevices is called.
func TestInstallModeSearchRequiresInterfaceID(t *testing.T) {
	t.Parallel()
	hub := &stubHub{wiredFound: 4}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(opCtx(), "install_mode.search", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
	if len(hub.wiredSearches) != 0 {
		t.Fatalf("HubQuery.SearchWiredDevices must not be called without interface_id, got %v", hub.wiredSearches)
	}
}

// TestInstallModeSearchAcceptsCentralNameLikeSiblingCommands verifies
// install_mode.search resolves its target CCU via `central_name`, the
// key every sibling install_mode.* command uses, and not just the
// deprecated `central` alias.
func TestInstallModeSearchAcceptsCentralNameLikeSiblingCommands(t *testing.T) {
	t.Parallel()
	hub := &stubHub{wiredFound: 2}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"interface_id": "BidCos-Wired", "central_name": "ccu-02"})
	res := r.Dispatch(opCtx(), "install_mode.search", args)
	if res.Error != nil {
		t.Fatalf("install_mode.search: %+v", res.Error)
	}
	got, ok := hub.wiredSearches["BidCos-Wired"]
	if !ok || got != "ccu-02" {
		t.Fatalf("wiredSearches[BidCos-Wired]=%q ok=%v, want (ccu-02, true)", got, ok)
	}
}

func TestInstallModeEnableValidatesArgs(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})

	noIface, _ := json.Marshal(map[string]any{"duration_seconds": 60})
	res := r.Dispatch(opCtx(), "install_mode.enable", noIface)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("missing interface: %+v", res.Error)
	}

	zeroDur, _ := json.Marshal(map[string]any{"interface_id": "HmIP-RF", "duration_seconds": 0})
	res = r.Dispatch(opCtx(), "install_mode.enable", zeroDur)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("zero duration: %+v", res.Error)
	}
}

// TestInstallModeEnableLocalRequiresSGTINAndKeyTogether verifies that
// supplying sgtin without key (or vice versa) is rejected as bad_request —
// the two must arrive together for the keyserver-less HmIP LOCAL teach-in.
func TestInstallModeEnableLocalRequiresSGTINAndKeyTogether(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})

	sgtinOnly, _ := json.Marshal(map[string]any{
		"interface_id":     "HmIP-RF",
		"duration_seconds": 300,
		"sgtin":            "3014F711A061A7D569892A67",
	})
	res := r.Dispatch(opCtx(), "install_mode.enable", sgtinOnly)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("sgtin without key: %+v", res.Error)
	}
}

// TestInstallModeEnableLocalDispatchesToHubQuery verifies the LOCAL
// teach-in happy path: interface_id/sgtin/key/duration reach
// EnableInstallModeLocal on the HubQuery, and the response carries
// "local": true so the SPA can distinguish the two enable flavours.
func TestInstallModeEnableLocalDispatchesToHubQuery(t *testing.T) {
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{
		"interface_id":     "HmIP-RF",
		"duration_seconds": 300,
		"sgtin":            "3014F711A061A7D569892A67",
		"key":              "0110C8531D0952D8D73E1194E95B5F19",
	})
	res := r.Dispatch(opCtx(), "install_mode.enable", args)
	if res.Error != nil {
		t.Fatalf("enable local: %+v", res.Error)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("result not a map: %T", res.Data)
	}
	if local, _ := data["local"].(bool); !local {
		t.Fatalf("result[\"local\"] = %v, want true", data["local"])
	}
	got, ok := hub.localCalls["HmIP-RF"]
	if !ok {
		t.Fatal("EnableInstallModeLocal was not called for interface HmIP-RF")
	}
	const want = "3014F711A061A7D569892A67/0110C8531D0952D8D73E1194E95B5F19/300"
	if got != want {
		t.Fatalf("localCalls[HmIP-RF] = %q, want %q", got, want)
	}
}

// TestInstallModeEnableWithoutSGTINStillUsesLegacyPath verifies that
// omitting sgtin/key entirely still dispatches through the pre-existing
// broadcast EnableInstallMode path (no "local" key in the result), so the
// LOCAL teach-in addition is fully backwards compatible.
func TestInstallModeEnableWithoutSGTINStillUsesLegacyPath(t *testing.T) {
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"interface_id": "HmIP-RF", "duration_seconds": 60})
	res := r.Dispatch(opCtx(), "install_mode.enable", args)
	if res.Error != nil {
		t.Fatalf("legacy enable: %+v", res.Error)
	}
	if hub.installEnabledID != "HmIP-RF" || hub.installDurationSecs != 60 {
		t.Fatalf("legacy enable saw (%q, %d) want (HmIP-RF, 60)", hub.installEnabledID, hub.installDurationSecs)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("result not a map: %T", res.Data)
	}
	if _, present := data["local"]; present {
		t.Fatalf("legacy enable result must not carry \"local\", got %v", data["local"])
	}
	if len(hub.localCalls) != 0 {
		t.Fatalf("legacy enable must not call EnableInstallModeLocal, got %v", hub.localCalls)
	}
}

// --- links.* / schedules.* ---

type stubLinks struct {
	links            []map[string]any
	allLinks         []map[string]any
	listAllErr       error
	listAllCentral   string
	linkable         []map[string]any
	listErr          error
	addedSender      string
	addedReceiver    string
	addedName        string
	addedDescription string
	removedSender    string
	removedReceiver  string
	addErr           error
	removeErr        error

	// set_info
	setSender      string
	setReceiver    string
	setName        string
	setDescription string
	setInfoErr     error

	// link paramset
	linkParamsetValues map[string]any
	linkParamsetErr    error
	putParamsetAddr    string
	putParamsetPeer    string
	putParamsetValues  map[string]any
	putParamsetErr     error
	putParamsetReport  *interfaces.ParamsetWriteReport
	activateReceiver   string
	activateSender     string
	activateLong       bool
	activateErr        error
}

func (l *stubLinks) ListLinks(_ context.Context, _ string) ([]map[string]any, error) {
	return l.links, l.listErr
}

func (l *stubLinks) ListAllLinks(_ context.Context, central string) ([]map[string]any, error) {
	l.listAllCentral = central
	if l.allLinks != nil || l.listAllErr != nil {
		return l.allLinks, l.listAllErr
	}
	return l.links, l.listErr
}

func (l *stubLinks) AddLink(_ context.Context, sender, receiver, name, description string) error {
	l.addedSender = sender
	l.addedReceiver = receiver
	l.addedName = name
	l.addedDescription = description
	return l.addErr
}

func (l *stubLinks) SetLinkInfo(_ context.Context, sender, receiver, name, description string) error {
	l.setSender = sender
	l.setReceiver = receiver
	l.setName = name
	l.setDescription = description
	return l.setInfoErr
}

func (l *stubLinks) RemoveLink(_ context.Context, sender, receiver string) error {
	l.removedSender = sender
	l.removedReceiver = receiver
	return l.removeErr
}

func (l *stubLinks) LinkableChannels(_ context.Context, _ string) ([]map[string]any, error) {
	return l.linkable, l.listErr
}

func (l *stubLinks) GetLinkParamset(_ context.Context, _, _ string) (map[string]any, error) {
	return l.linkParamsetValues, l.linkParamsetErr
}

func (l *stubLinks) PutLinkParamset(
	_ context.Context, addr, peer string, values map[string]any,
) (*interfaces.ParamsetWriteReport, error) {
	l.putParamsetAddr = addr
	l.putParamsetPeer = peer
	l.putParamsetValues = values
	if l.putParamsetErr != nil {
		return nil, l.putParamsetErr
	}
	if l.putParamsetReport != nil {
		return l.putParamsetReport, nil
	}
	return &interfaces.ParamsetWriteReport{}, nil
}

func (l *stubLinks) ActivateLinkParamset(_ context.Context, receiver, sender string, longPress bool) error {
	l.activateReceiver = receiver
	l.activateSender = sender
	l.activateLong = longPress
	return l.activateErr
}

type stubSchedules struct {
	schedule      map[string]any
	getErr        error
	setChannel    string
	setProfile    map[string]any
	setErr        error
	activeChannel string
	activeIndex   int
	activeErr     error

	// Device-level tracking.
	deviceGetCalled    string
	deviceGetErr       error
	deviceSet          string
	deviceSetProfile   map[string]any
	deviceSetErr       error
	deviceActiveDevice string
	deviceActiveID     string
	deviceActiveErr    error

	// Copy tracking.
	copySrcDevice  string
	copyDstDevice  string
	copyErr        error
	copyProfSrcCh  string
	copyProfSrcP   int
	copyProfDstCh  string
	copyProfDstP   int
	copyProfileErr error
}

func (s *stubSchedules) GetClimateSchedule(_ context.Context, _ string) (map[string]any, error) {
	return s.schedule, s.getErr
}

func (s *stubSchedules) SetClimateSchedule(_ context.Context, channelAddress string, profile map[string]any) ([]hmapi.ClimateTimeCorrection, error) {
	s.setChannel = channelAddress
	s.setProfile = profile
	return nil, s.setErr
}

func (s *stubSchedules) SetActiveProfile(_ context.Context, channelAddress string, profileIndex int) error {
	s.activeChannel = channelAddress
	s.activeIndex = profileIndex
	return s.activeErr
}

func (s *stubSchedules) GetDeviceSchedule(_ context.Context, deviceAddress string) (map[string]any, error) {
	s.deviceGetCalled = deviceAddress
	return s.schedule, s.deviceGetErr
}

func (s *stubSchedules) SetDeviceSchedule(_ context.Context, deviceAddress string, profile map[string]any) ([]hmapi.ClimateTimeCorrection, error) {
	s.deviceSet = deviceAddress
	s.deviceSetProfile = profile
	return nil, s.deviceSetErr
}

func (s *stubSchedules) SetDeviceActiveProfile(_ context.Context, deviceAddress, profile string) error {
	s.deviceActiveDevice = deviceAddress
	s.deviceActiveID = profile
	return s.deviceActiveErr
}

func (s *stubSchedules) CopySchedule(_ context.Context, srcDeviceAddress, dstDeviceAddress string) error {
	s.copySrcDevice = srcDeviceAddress
	s.copyDstDevice = dstDeviceAddress
	return s.copyErr
}

func (s *stubSchedules) CopyClimateProfile(_ context.Context, srcChannelAddress string, srcProfile int, dstChannelAddress string, dstProfile int) error {
	s.copyProfSrcCh = srcChannelAddress
	s.copyProfSrcP = srcProfile
	s.copyProfDstCh = dstChannelAddress
	s.copyProfDstP = dstProfile
	return s.copyProfileErr
}

func TestLinksListAddRemove(t *testing.T) {
	links := &stubLinks{links: []map[string]any{{"sender": "S:1", "receiver": "R:1"}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	listArgs, _ := json.Marshal(map[string]any{"device_address": "0001ABCD"})
	res := r.Dispatch(context.Background(), "links.list", listArgs)
	if res.Error != nil {
		t.Fatalf("list err: %+v", res.Error)
	}
	if len(res.Data.(map[string]any)["links"].([]map[string]any)) != 1 {
		t.Fatalf("links=%+v", res.Data)
	}

	addArgs, _ := json.Marshal(map[string]any{"sender": "S:1", "receiver": "R:1", "name": "test"})
	res = r.Dispatch(opCtx(), "links.add", addArgs)
	if res.Error != nil {
		t.Fatalf("add err: %+v", res.Error)
	}
	if links.addedSender != "S:1" || links.addedReceiver != "R:1" || links.addedName != "test" {
		t.Fatalf("add stub: %+v", links)
	}

	removeArgs, _ := json.Marshal(map[string]any{"sender": "S:1", "receiver": "R:1"})
	res = r.Dispatch(opCtx(), "links.remove", removeArgs)
	if res.Error != nil {
		t.Fatalf("remove err: %+v", res.Error)
	}
}

func TestLinksActivateParamset(t *testing.T) {
	links := &stubLinks{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	args, _ := json.Marshal(map[string]any{
		"receiver_channel_address": "RCV:3",
		"sender_channel_address":   "SND:1",
		"long_press":               true,
	})
	res := r.Dispatch(opCtx(), "links.activate_paramset", args)
	if res.Error != nil {
		t.Fatalf("activate err: %+v", res.Error)
	}
	if links.activateReceiver != "RCV:3" || links.activateSender != "SND:1" || !links.activateLong {
		t.Errorf("args not forwarded: %+v", links)
	}
	if res.Data.(map[string]any)["long_press"] != true {
		t.Errorf("result missing long_press: %+v", res.Data)
	}
}

func TestLinksActivateParamset_RequiresAddresses(t *testing.T) {
	links := &stubLinks{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})
	res := r.Dispatch(opCtx(), "links.activate_paramset", nil)
	if res.Error == nil {
		t.Fatal("expected a bad-request error when addresses are missing")
	}
}

func TestLinksListAll(t *testing.T) {
	links := &stubLinks{allLinks: []map[string]any{
		{"sender_address": "DEVA:1", "receiver_address": "PEERA:1", "central_name": "ccu-a"},
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	// No device_address required; an optional central is forwarded.
	args, _ := json.Marshal(map[string]any{"central": "ccu-a"})
	res := r.Dispatch(context.Background(), "links.list_all", args)
	if res.Error != nil {
		t.Fatalf("list_all err: %+v", res.Error)
	}
	if got := res.Data.(map[string]any)["links"].([]map[string]any); len(got) != 1 {
		t.Fatalf("links=%+v", res.Data)
	}
	if links.listAllCentral != "ccu-a" {
		t.Errorf("central not forwarded: got %q", links.listAllCentral)
	}
}

func TestLinksAddRequiresSenderAndReceiver(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: &stubLinks{}})
	args, _ := json.Marshal(map[string]any{"sender": "S:1"})
	res := r.Dispatch(opCtx(), "links.add", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestLinksSetInfoForwardsArgs(t *testing.T) {
	links := &stubLinks{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	args, _ := json.Marshal(map[string]any{
		"sender": "S:1", "receiver": "R:1", "name": "Stairs", "description": "auto",
	})
	res := r.Dispatch(opCtx(), "links.set_info", args)
	if res.Error != nil {
		t.Fatalf("set_info err: %+v", res.Error)
	}
	if links.setSender != "S:1" || links.setReceiver != "R:1" ||
		links.setName != "Stairs" || links.setDescription != "auto" {
		t.Fatalf("set_info stub captured wrong args: %+v", links)
	}
	data, ok := res.Data.(map[string]any)
	if !ok || data["updated"] != true {
		t.Fatalf("expected updated=true, got %+v", res.Data)
	}
}

func TestLinksSetInfoRequiresSenderAndReceiver(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: &stubLinks{}})
	args, _ := json.Marshal(map[string]any{"sender": "S:1"})
	res := r.Dispatch(opCtx(), "links.set_info", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestLinksSetInfoBackendError(t *testing.T) {
	links := &stubLinks{setInfoErr: errors.New("ccu boom")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})
	args, _ := json.Marshal(map[string]any{"sender": "S:1", "receiver": "R:1"})
	res := r.Dispatch(opCtx(), "links.set_info", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal error, got %+v", res.Error)
	}
}

func TestLinkableChannels(t *testing.T) {
	links := &stubLinks{linkable: []map[string]any{{"channel": "C:1"}, {"channel": "C:2"}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})
	args, _ := json.Marshal(map[string]any{"device_address": "0001ABCD"})
	res := r.Dispatch(context.Background(), "links.linkable_channels", args)
	if res.Error != nil {
		t.Fatalf("err: %+v", res.Error)
	}
	if len(res.Data.(map[string]any)["channels"].([]map[string]any)) != 2 {
		t.Fatalf("channels=%+v", res.Data)
	}
}

func TestWSLinksGetParamset(t *testing.T) {
	t.Parallel()
	links := &stubLinks{linkParamsetValues: map[string]any{"SHORT_ACTION_TYPE": int32(0)}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	args, _ := json.Marshal(map[string]any{"address": "0001ABCD:1", "peer_address": "0002EFGH:1"})
	res := r.Dispatch(context.Background(), "links.get_paramset", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatal("expected map result")
	}
	if _, ok := data["values"]; !ok {
		t.Fatal("expected 'values' key in result")
	}
}

func TestWSLinksGetParamset_MissingAddress(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: &stubLinks{}})

	args, _ := json.Marshal(map[string]any{"address": "0001ABCD:1"}) // missing peer_address
	res := r.Dispatch(context.Background(), "links.get_paramset", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestWSLinksPutParamset(t *testing.T) {
	t.Parallel()
	links := &stubLinks{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	params := map[string]any{"SHORT_ACTION_TYPE": float64(1)}
	args, _ := json.Marshal(map[string]any{
		"address":      "0001ABCD:1",
		"peer_address": "0002EFGH:1",
		"parameters":   params,
	})
	res := r.Dispatch(opCtx(), "links.put_paramset", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	data, ok := res.Data.(map[string]any)
	if !ok || data["written"] != 1 {
		t.Fatalf("expected written=1, got %+v", res.Data)
	}
	if divs, ok := data["readback_divergences"].([]hmapi.ParamsetDivergence); !ok || len(divs) != 0 {
		t.Fatalf("expected an empty readback_divergences list, got %#v", data["readback_divergences"])
	}
	if _, present := data["readback_error"]; present {
		t.Fatalf("readback_error must be omitted when the read-back succeeded, got %+v", data)
	}
	if links.putParamsetAddr != "0001ABCD:1" {
		t.Fatalf("addr: got %q want %q", links.putParamsetAddr, "0001ABCD:1")
	}
	if links.putParamsetPeer != "0002EFGH:1" {
		t.Fatalf("peer: got %q want %q", links.putParamsetPeer, "0002EFGH:1")
	}
}

// TestWSLinksPutParamset_ReportsReadback pins that links.put_paramset
// carries the read-back report of the domain write: the divergence and the
// read-back error reach the caller in the shape wsapi.json declares.
func TestWSLinksPutParamset_ReportsReadback(t *testing.T) {
	t.Parallel()
	links := &stubLinks{putParamsetReport: &interfaces.ParamsetWriteReport{
		Written:       []string{"SHORT_ON_TIME"},
		Divergences:   []interfaces.ParamsetDivergence{{Parameter: "SHORT_ON_TIME", Sent: 900.0, Stored: 111600.0}},
		ReadbackError: "",
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: links})

	args, _ := json.Marshal(map[string]any{
		"address":      "0001ABCD:1",
		"peer_address": "0002EFGH:1",
		"parameters":   map[string]any{"SHORT_ON_TIME": 900.0},
	})
	res := r.Dispatch(opCtx(), "links.put_paramset", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	raw, err := json.Marshal(res.Data)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	const want = `{"readback_divergences":[{"parameter":"SHORT_ON_TIME","sent":900,"stored":111600}],"written":1}`
	if string(raw) != want {
		t.Fatalf("result\n got: %s\nwant: %s", raw, want)
	}

	links.putParamsetReport = &interfaces.ParamsetWriteReport{Written: []string{"SHORT_ON_TIME"}, ReadbackError: "read failed"}
	res = r.Dispatch(opCtx(), "links.put_paramset", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	data, _ := res.Data.(map[string]any)
	if data["readback_error"] != "read failed" {
		t.Fatalf("readback_error = %v, want %q", data["readback_error"], "read failed")
	}
}

func TestWSLinksPutParamset_MissingPeer(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Links: &stubLinks{}})

	args, _ := json.Marshal(map[string]any{"address": "0001ABCD:1"}) // missing peer_address
	res := r.Dispatch(opCtx(), "links.put_paramset", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

// TestWSLinksPutParamset_EditLockEnforced asserts that links.put_paramset
// gates the write behind EditLockVerifier.Verify using the per-link lock
// key "channel:{address}:LINK:{peer_address}" — not the channel-wide key
// "channel:{address}:LINK", which addresses a different resource and must
// not satisfy the per-link gate.
func TestWSLinksPutParamset_EditLockEnforced(t *testing.T) {
	t.Parallel()

	rawArgs, _ := json.Marshal(map[string]any{
		"address":      "0001ABCD:1",
		"peer_address": "0002EFGH:1",
		"parameters":   map[string]any{"SHORT_ACTION_TYPE": float64(1)},
	})

	// a) no token, verifier present: locked, no write reaches LinkQuery.
	links := &stubLinks{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{
		Links:     links,
		EditLocks: fakeEditLocks{key: "channel:0001ABCD:1:LINK:0002EFGH:1", token: "good-token"},
	})
	res := r.Dispatch(opCtx(), "links.put_paramset", rawArgs)
	if res.Error == nil || res.Error.Code != CommandErrorLocked {
		t.Fatalf("no token: expected code %q, got %+v", CommandErrorLocked, res.Error)
	}
	if links.putParamsetAddr != "" {
		t.Fatalf("no token: write must not reach LinkQuery, got addr %q", links.putParamsetAddr)
	}

	// b) a token valid for the per-link key: the write reaches LinkQuery.
	links = &stubLinks{}
	r = NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{
		Links:     links,
		EditLocks: fakeEditLocks{key: "channel:0001ABCD:1:LINK:0002EFGH:1", token: "good-token"},
	})
	withToken, _ := json.Marshal(map[string]any{
		"address":      "0001ABCD:1",
		"peer_address": "0002EFGH:1",
		"parameters":   map[string]any{"SHORT_ACTION_TYPE": float64(1)},
		"edit_token":   "good-token",
	})
	res = r.Dispatch(opCtx(), "links.put_paramset", withToken)
	if res.Error != nil {
		t.Fatalf("valid per-link token: unexpected error: %+v", res.Error)
	}
	if links.putParamsetAddr != "0001ABCD:1" || links.putParamsetPeer != "0002EFGH:1" {
		t.Fatalf("valid per-link token: write not forwarded, got addr=%q peer=%q",
			links.putParamsetAddr, links.putParamsetPeer)
	}

	// c) a token valid only for the channel-wide key (no peer): still
	// refused. The old channel-wide grammar must not satisfy the new
	// per-link gate.
	links = &stubLinks{}
	r = NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{
		Links:     links,
		EditLocks: fakeEditLocks{key: "channel:0001ABCD:1:LINK", token: "channel-token"},
	})
	channelWide, _ := json.Marshal(map[string]any{
		"address":      "0001ABCD:1",
		"peer_address": "0002EFGH:1",
		"parameters":   map[string]any{"SHORT_ACTION_TYPE": float64(1)},
		"edit_token":   "channel-token",
	})
	res = r.Dispatch(opCtx(), "links.put_paramset", channelWide)
	if res.Error == nil || res.Error.Code != CommandErrorLocked {
		t.Fatalf("channel-wide token: expected code %q, got %+v", CommandErrorLocked, res.Error)
	}
	if links.putParamsetAddr != "" {
		t.Fatalf("channel-wide token: write must not reach LinkQuery, got addr %q", links.putParamsetAddr)
	}
}

func TestSchedulesClimateGetSet(t *testing.T) {
	sched := &stubSchedules{schedule: map[string]any{"P1": map[string]any{}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: sched})

	getArgs, _ := json.Marshal(map[string]any{"channel_address": "0001ABCD:1"})
	res := r.Dispatch(context.Background(), "schedules.climate.get", getArgs)
	if res.Error != nil {
		t.Fatalf("get err: %+v", res.Error)
	}
	if _, ok := res.Data.(map[string]any)["schedule"]; !ok {
		t.Fatalf("missing schedule key")
	}

	setArgs, _ := json.Marshal(map[string]any{
		"channel_address": "0001ABCD:1",
		"profile":         map[string]any{"P1": "data"},
	})
	res = r.Dispatch(opCtx(), "schedules.climate.set", setArgs)
	if res.Error != nil {
		t.Fatalf("set err: %+v", res.Error)
	}
	if sched.setChannel != "0001ABCD:1" || sched.setProfile["P1"] != "data" {
		t.Fatalf("set stub: %+v", sched)
	}
}

// Generic device-level schedules.

func TestSchedulesDeviceGetSet(t *testing.T) {
	sched := &stubSchedules{schedule: map[string]any{"kind": "simple"}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: sched})

	getArgs, _ := json.Marshal(map[string]any{"device_address": "0001ABCD"})
	res := r.Dispatch(context.Background(), "schedules.device.get", getArgs)
	if res.Error != nil {
		t.Fatalf("get err: %+v", res.Error)
	}
	if sched.deviceGetCalled != "0001ABCD" {
		t.Fatalf("device get not invoked: %+v", sched.deviceGetCalled)
	}
	if _, ok := res.Data.(map[string]any)["schedule"]; !ok {
		t.Fatalf("missing schedule key")
	}

	setArgs, _ := json.Marshal(map[string]any{
		"device_address": "0001ABCD",
		"profile":        map[string]any{"kind": "simple", "x": 1},
	})
	res = r.Dispatch(opCtx(), "schedules.device.set", setArgs)
	if res.Error != nil {
		t.Fatalf("set err: %+v", res.Error)
	}
	if sched.deviceSet != "0001ABCD" || sched.deviceSetProfile["kind"] != "simple" {
		t.Fatalf("device set stub: %+v", sched)
	}
}

func TestSchedulesDeviceGetRejectsMissingAddress(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})
	args, _ := json.Marshal(map[string]any{})
	res := r.Dispatch(context.Background(), "schedules.device.get", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestSchedulesDeviceSetRejectsMissingProfile(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})
	args, _ := json.Marshal(map[string]any{"device_address": "X"})
	res := r.Dispatch(opCtx(), "schedules.device.set", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestSchedulesDeviceActiveProfileSet(t *testing.T) {
	sched := &stubSchedules{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: sched})

	args, _ := json.Marshal(map[string]any{"device_address": "0001ABCD", "profile": "P2"})
	res := r.Dispatch(opCtx(), "schedules.device.active_profile.set", args)
	if res.Error != nil {
		t.Fatalf("err: %+v", res.Error)
	}
	if sched.deviceActiveDevice != "0001ABCD" || sched.deviceActiveID != "P2" {
		t.Fatalf("active profile stub: %+v", sched)
	}
}

func TestSchedulesDeviceActiveProfileRejectsEmptyProfile(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})
	args, _ := json.Marshal(map[string]any{"device_address": "X"})
	res := r.Dispatch(opCtx(), "schedules.device.active_profile.set", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

func TestBackupTriggerAndStatus(t *testing.T) {
	hub := &stubHub{backupStatus: map[string]any{"status": "running"}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(adminCtx(), "backup.trigger", nil)
	if res.Error != nil {
		t.Fatalf("trigger err: %+v", res.Error)
	}
	if !hub.backupTriggered {
		t.Fatal("backup not triggered on stub")
	}

	res = r.Dispatch(adminCtx(), "backup.status", nil)
	if res.Error != nil {
		t.Fatalf("status err: %+v", res.Error)
	}
	if res.Data.(map[string]any)["status"] != "running" {
		t.Fatalf("status data=%+v", res.Data)
	}
}

// stubBackups is an inline fake for [BackupsService]. It records every
// central name it was invoked with, so tests can assert the handler
// routed to exactly the requested central.
type stubBackups struct {
	id       string
	err      error
	calledOn []string
}

func (s *stubBackups) TriggerBackupForCentral(_ context.Context, centralName string) (string, error) {
	s.calledOn = append(s.calledOn, centralName)
	return s.id, s.err
}

// TestBackupsTriggerDelegatesToNamedCentral pins the scope of
// `backups.trigger`: it must call
// BackupsService.TriggerBackupForCentral with exactly the central_name
// the caller supplied — never a different central, and never the
// legacy unscoped (first-central) `backup.trigger` path.
func TestBackupsTriggerDelegatesToNamedCentral(t *testing.T) {
	svc := &stubBackups{id: "beta-20260101-000000"}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Backups: svc})

	args, _ := json.Marshal(map[string]any{"central_name": "beta"})
	res := r.Dispatch(adminCtx(), "backups.trigger", args)
	if res.Error != nil {
		t.Fatalf("trigger err: %+v", res.Error)
	}
	if len(svc.calledOn) != 1 || svc.calledOn[0] != "beta" {
		t.Fatalf("calledOn = %v, want [beta]", svc.calledOn)
	}
	data, ok := res.Data.(map[string]any)
	if !ok || data["id"] != "beta-20260101-000000" || data["central_name"] != "beta" {
		t.Fatalf("unexpected data: %+v", res.Data)
	}
}

// TestBackupsTriggerMissingCentralNameIsBadRequest ensures an operator
// typo (empty/missing central_name) is rejected explicitly instead of
// silently falling back to any particular central.
func TestBackupsTriggerMissingCentralNameIsBadRequest(t *testing.T) {
	svc := &stubBackups{id: "x"}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Backups: svc})

	res := r.Dispatch(adminCtx(), "backups.trigger", nil)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
	if len(svc.calledOn) != 0 {
		t.Fatalf("service must not be invoked without a central_name, calledOn=%v", svc.calledOn)
	}
}

// TestBackupsTriggerPropagatesServiceError checks that a backend failure
// (e.g. unknown central) surfaces as a command error rather than a
// silently-successful response.
func TestBackupsTriggerPropagatesServiceError(t *testing.T) {
	svc := &stubBackups{err: errors.New("backup: unknown central")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Backups: svc})

	args, _ := json.Marshal(map[string]any{"central_name": "no-such-central"})
	res := r.Dispatch(adminCtx(), "backups.trigger", args)
	if res.Error == nil || res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected internal_error, got %+v", res.Error)
	}
}

func TestFirmwareInfoAndUpdate(t *testing.T) {
	hub := &stubHub{firmwareInfo: map[string]any{"current": "1.0", "available": "1.1"}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "firmware.info", nil)
	if res.Error != nil {
		t.Fatalf("info err: %+v", res.Error)
	}
	if res.Data.(map[string]any)["current"] != "1.0" {
		t.Fatalf("info=%+v", res.Data)
	}

	res = r.Dispatch(adminCtx(), "firmware.update", nil)
	if res.Error != nil {
		t.Fatalf("update err: %+v", res.Error)
	}
	if !hub.firmwareTriggered {
		t.Fatal("update not triggered on stub")
	}
}

func TestInboxListAndAccept(t *testing.T) {
	hub := &stubHub{inboxDevices: []map[string]any{
		{"address": "0009ABCD", "type": "HmIP-STH"},
	}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "inbox.list", nil)
	if res.Error != nil {
		t.Fatalf("list err: %+v", res.Error)
	}
	if len(res.Data.(map[string]any)["devices"].([]map[string]any)) != 1 {
		t.Fatalf("inbox=%+v", res.Data)
	}

	args, _ := json.Marshal(map[string]any{"device_address": "0009ABCD"})
	res = r.Dispatch(opCtx(), "inbox.accept", args)
	if res.Error != nil {
		t.Fatalf("accept err: %+v", res.Error)
	}
	if hub.inboxAccepted != "0009ABCD" {
		t.Fatalf("accepted=%q want 0009ABCD", hub.inboxAccepted)
	}
}

func TestInboxAcceptRequiresAddress(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: &stubHub{}})
	res := r.Dispatch(opCtx(), "inbox.accept", json.RawMessage(`{}`))
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("missing address: %+v", res.Error)
	}
}

// TestInboxAccept_HubError_ReturnsCommandError verifies that a failing
// AcceptInboxDevice call (e.g. the CCU rejects the accept, or a follow-up
// configuration step failed) surfaces as a CommandErrorInternal rather than
// a silent success — the WS caller must be able to tell the accept did not
// go through cleanly.
func TestInboxAccept_HubError_ReturnsCommandError(t *testing.T) {
	hub := &stubHub{inboxErr: errors.New("ccu unreachable")}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"device_address": "0009ABCD"})
	res := r.Dispatch(opCtx(), "inbox.accept", args)
	if res.Error == nil {
		t.Fatal("expected a command error when AcceptInboxDevice fails")
	}
	if res.Error.Code != CommandErrorInternal {
		t.Fatalf("expected CommandErrorInternal, got %+v", res.Error)
	}
	// The address must still have reached the hub before the failure —
	// this is not a parsing rejection.
	if hub.inboxAccepted != "0009ABCD" {
		t.Fatalf("expected the accept to have been attempted, got %q", hub.inboxAccepted)
	}
}

// TestInboxAcceptForwardsConfigOptions verifies the WS handler parses the
// optional first-time-configuration fields and forwards them into the
// InboxAcceptOptions passed to the hub.
func TestInboxAcceptForwardsConfigOptions(t *testing.T) {
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{
		"device_address":   "0009ABCD",
		"name":             "Kitchen",
		"include_channels": true,
		"rooms":            []string{"Living Room"},
		"functions":        []string{"Lights"},
	})
	res := r.Dispatch(opCtx(), "inbox.accept", args)
	if res.Error != nil {
		t.Fatalf("accept err: %+v", res.Error)
	}
	got := hub.inboxAcceptOpts
	if got.Name != "Kitchen" || !got.IncludeChannels {
		t.Fatalf("name/include_channels not forwarded: %+v", got)
	}
	if len(got.Rooms) != 1 || got.Rooms[0] != "Living Room" {
		t.Fatalf("rooms not forwarded: %+v", got.Rooms)
	}
	if len(got.Functions) != 1 || got.Functions[0] != "Lights" {
		t.Fatalf("functions not forwarded: %+v", got.Functions)
	}
}

// TestInboxAcceptEmptyOptionsAcceptOnly verifies a bare address accepts
// with a zero-value options struct (no first-time configuration).
func TestInboxAcceptEmptyOptionsAcceptOnly(t *testing.T) {
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"device_address": "0009ABCD"})
	res := r.Dispatch(opCtx(), "inbox.accept", args)
	if res.Error != nil {
		t.Fatalf("accept err: %+v", res.Error)
	}
	if hub.inboxAccepted != "0009ABCD" {
		t.Fatalf("accepted=%q want 0009ABCD", hub.inboxAccepted)
	}
	got := hub.inboxAcceptOpts
	if got.Name != "" || got.IncludeChannels || got.Rooms != nil || got.Functions != nil {
		t.Fatalf("expected zero options, got %+v", got)
	}
}

func TestSchedulesActiveProfileBoundsCheck(t *testing.T) {
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})
	for _, idx := range []int{0, 7, -1, 99} {
		args, _ := json.Marshal(map[string]any{"channel_address": "0001ABCD:1", "profile_index": idx})
		res := r.Dispatch(opCtx(), "schedules.active_profile.set", args)
		if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
			t.Fatalf("idx=%d: got %+v want bad_request", idx, res.Error)
		}
	}
	// In-bounds index passes.
	args, _ := json.Marshal(map[string]any{"channel_address": "0001ABCD:1", "profile_index": 2})
	res := r.Dispatch(opCtx(), "schedules.active_profile.set", args)
	if res.Error != nil {
		t.Fatalf("valid idx: %+v", res.Error)
	}
}

func TestSessionMutationsRequireOpenSession(t *testing.T) {
	r, _ := newSessionRouter(t, &stubBackend{})
	for _, cmd := range []string{
		"config.session.set",
		"config.session.undo",
		"config.session.redo",
		"config.session.discard",
		"config.session.changes",
		"config.session.save",
	} {
		res := r.Dispatch(ctxForCommand(cmd), cmd, sessionArgs("ghost:1", "MASTER"))
		if res.Error == nil {
			t.Fatalf("%s without open must error", cmd)
		}
	}
}

// TestSessionSaveRecordsToChangeLog verifies that a successful
// config.session.save appends a ChangeEntry to the wired ChangeLog with the
// correct before/after diff.
func TestSessionSaveRecordsToChangeLog(t *testing.T) {
	t.Parallel()

	backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
	store := configui.NewSessionStore()
	cl := audit.NewChangeLog()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{
		Sessions:       store,
		SessionBackend: backend,
		ChangeLog:      cl,
	})

	// Open a session then change a parameter.
	r.Dispatch(opCtx(), "config.session.open", sessionArgs("ch:1", "MASTER"))
	setArgs, _ := json.Marshal(map[string]any{
		"central_name": "test", "channel_address": "ch:1",
		"paramset_key": "MASTER", "parameter": "BOOST_MODE", "value": true,
	})
	r.Dispatch(opCtx(), "config.session.set", setArgs)

	res := r.Dispatch(opCtx(), "config.session.save", sessionArgs("ch:1", "MASTER"))
	if res.Error != nil {
		t.Fatalf("save err: %+v", res.Error)
	}

	// Verify the changelog was populated.
	sessionID := "test/ch:1/MASTER"
	entries, total, found := cl.GetEntries(sessionID, "", 10)
	if !found {
		t.Fatal("ChangeLog has no sessions after save")
	}
	if total != 1 {
		t.Fatalf("expected 1 change entry, got %d", total)
	}
	entry := entries[0]
	if entry.ChannelAddress != "ch:1" {
		t.Fatalf("entry.ChannelAddress=%q want ch:1", entry.ChannelAddress)
	}
	if entry.ParamsetKey != "MASTER" {
		t.Fatalf("entry.ParamsetKey=%q want MASTER", entry.ParamsetKey)
	}
	ch, ok := entry.Changes["BOOST_MODE"]
	if !ok {
		t.Fatal("entry.Changes must contain BOOST_MODE")
	}
	if ch.Old != false {
		t.Fatalf("change.Old=%v want false", ch.Old)
	}
	if ch.New != true {
		t.Fatalf("change.New=%v want true", ch.New)
	}
}

// ---------------------------------------------------------------------------
// schedules.copy
// ---------------------------------------------------------------------------

// TestSchedulesCopy_HappyPath verifies that schedules.copy dispatches both
// device addresses to the stub's CopySchedule method and reports success.
func TestSchedulesCopy_HappyPath(t *testing.T) {
	t.Parallel()
	sched := &stubSchedules{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: sched})

	args, _ := json.Marshal(map[string]any{
		"source_device_address": "DEV1",
		"target_device_address": "DEV2",
	})
	res := r.Dispatch(opCtx(), "schedules.copy", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	if sched.copySrcDevice != "DEV1" {
		t.Errorf("copySrcDevice=%q want DEV1", sched.copySrcDevice)
	}
	if sched.copyDstDevice != "DEV2" {
		t.Errorf("copyDstDevice=%q want DEV2", sched.copyDstDevice)
	}
	if res.Data.(map[string]any)["copied"] != true {
		t.Errorf("result does not carry copied=true: %+v", res.Data)
	}
}

// TestSchedulesCopy_MissingTarget verifies that an absent target_device_address
// yields a bad_request error.
func TestSchedulesCopy_MissingTarget(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})

	args, _ := json.Marshal(map[string]any{"source_device_address": "DEV1"})
	res := r.Dispatch(opCtx(), "schedules.copy", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request, got %+v", res.Error)
	}
}

// ---------------------------------------------------------------------------
// schedules.climate.copy_profile
// ---------------------------------------------------------------------------

// TestSchedulesClimateCopyProfile_HappyPath verifies that the handler
// forwards all four arguments to the stub unchanged.
func TestSchedulesClimateCopyProfile_HappyPath(t *testing.T) {
	t.Parallel()
	sched := &stubSchedules{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: sched})

	args, _ := json.Marshal(map[string]any{
		"source_channel_address": "A:1",
		"source_profile":         1,
		"target_channel_address": "B:2",
		"target_profile":         2,
	})
	res := r.Dispatch(opCtx(), "schedules.climate.copy_profile", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	if sched.copyProfSrcCh != "A:1" {
		t.Errorf("copyProfSrcCh=%q want A:1", sched.copyProfSrcCh)
	}
	if sched.copyProfDstP != 2 {
		t.Errorf("copyProfDstP=%d want 2", sched.copyProfDstP)
	}
	if res.Data.(map[string]any)["copied"] != true {
		t.Errorf("result does not carry copied=true: %+v", res.Data)
	}
}

// TestSchedulesClimateCopyProfile_InvalidProfile verifies that a source_profile
// of 0 (below the 1..6 range) yields a bad_request error.
func TestSchedulesClimateCopyProfile_InvalidProfile(t *testing.T) {
	t.Parallel()
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Schedules: &stubSchedules{}})

	args, _ := json.Marshal(map[string]any{
		"source_channel_address": "A:1",
		"source_profile":         0, // out of range
		"target_channel_address": "B:2",
		"target_profile":         2,
	})
	res := r.Dispatch(opCtx(), "schedules.climate.copy_profile", args)
	if res.Error == nil || res.Error.Code != CommandErrorBadRequest {
		t.Fatalf("expected bad_request for profile 0, got %+v", res.Error)
	}
}

// ---------------------------------------------------------------------------
// sysvars.fetch
// ---------------------------------------------------------------------------

// TestSysvarsFetch_WithCentralName verifies that the central_name arg is
// forwarded to the stub's FetchSystemVariables method.
func TestSysvarsFetch_WithCentralName(t *testing.T) {
	t.Parallel()
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"central_name": "ccu-01"})
	res := r.Dispatch(opCtx(), "sysvars.fetch", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	if hub.fetchCentral != "ccu-01" {
		t.Errorf("fetchCentral=%q want ccu-01", hub.fetchCentral)
	}
	if res.Data.(map[string]any)["fetched"] != true {
		t.Errorf("result does not carry fetched=true: %+v", res.Data)
	}
}

func TestSysvarsUsage_Success(t *testing.T) {
	t.Parallel()
	hub := &stubHub{usagePrograms: []map[string]any{{"id": "P1", "name": "Morning", "active": true}}}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	args, _ := json.Marshal(map[string]any{"name": "Alarm", "central_name": "ccu-01"})
	res := r.Dispatch(context.Background(), "sysvars.usage", args)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	if hub.usageName != "Alarm" || hub.usageCentral != "ccu-01" {
		t.Errorf("args not forwarded: name=%q central=%q", hub.usageName, hub.usageCentral)
	}
	data := res.Data.(map[string]any)
	if data["sysvar"] != "Alarm" || len(data["programs"].([]map[string]any)) != 1 {
		t.Errorf("result shape wrong: %+v", data)
	}
}

func TestSysvarsUsage_RequiresName(t *testing.T) {
	t.Parallel()
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(context.Background(), "sysvars.usage", nil)
	if res.Error == nil {
		t.Fatal("expected a bad-request error when name is missing")
	}
}

// TestSysvarsFetch_EmptyBody verifies that an empty body is valid (refreshes
// all centrals) and that the stub receives an empty central_name.
func TestSysvarsFetch_EmptyBody(t *testing.T) {
	t.Parallel()
	hub := &stubHub{}
	r := NewRouter()
	RegisterDefaultCommands(r, DefaultCommandsConfig{Hub: hub})

	res := r.Dispatch(opCtx(), "sysvars.fetch", nil)
	if res.Error != nil {
		t.Fatalf("unexpected error: %+v", res.Error)
	}
	if hub.fetchCentral != "" {
		t.Errorf("fetchCentral=%q want empty (refresh-all)", hub.fetchCentral)
	}
}

// lockHolder answers for one edit lock.
type lockHolder struct{ resource, token string }

func (l lockHolder) Verify(resource, token string) bool {
	return resource == l.resource && token == l.token
}

// TestSessionSaveNeedsTheEditLock pins that a save writes a MASTER paramset
// only with the lock `paramset.put` asks for.
func TestSessionSaveNeedsTheEditLock(t *testing.T) {
	t.Parallel()
	for token, want := range map[string]string{"": CommandErrorLocked, "other": CommandErrorLocked, "mine": ""} {
		backend := &stubBackend{openInitial: map[string]any{"BOOST_MODE": false}}
		r := NewRouter()
		RegisterDefaultCommands(r, DefaultCommandsConfig{
			Sessions: configui.NewSessionStore(), SessionBackend: backend, EditLocks: lockHolder{"channel:ch:1:MASTER", "mine"},
		})
		args := map[string]any{
			"central_name": "test", "channel_address": "ch:1", "paramset_key": "MASTER",
			"parameter": "BOOST_MODE", "value": true, "edit_token": token,
		}
		raw, _ := json.Marshal(args)
		r.Dispatch(opCtx(), "config.session.open", raw)
		r.Dispatch(opCtx(), "config.session.set", raw)
		res := r.Dispatch(opCtx(), "config.session.save", raw)
		var code string
		if res.Error != nil {
			code = res.Error.Code
		}
		if code != want || (backend.saved != nil) != (want == "") {
			t.Errorf("token %q: error %q, written %v", token, code, backend.saved)
		}
	}
}
