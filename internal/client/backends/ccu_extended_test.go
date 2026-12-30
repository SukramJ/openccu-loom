// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests for all Operations implementations in ccu_extended.go:
// GetInstallMode, SetInstallMode, GetServiceMessages, SuppressServiceMessage,
// GetAlarmMessages, GetAllRooms, GetAllFunctions, RenameDevice, RenameChannel,
// AcceptDeviceInInbox, ExecuteProgram, GetSystemVariable, GetAllSystemVariables,
// GetAllDeviceData, GetDeviceDetails, GetDeviceDescription,
// CreateBackupAndDownload, TriggerFirmwareUpdate, DeleteSystemVariable,
// GetIseIDByAddress, GetLinkInfo, SetLinkInfo, GetSuppressedServiceMessages,
// HasProgramIDs, TestDevice.

package backends

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// ---------------------------------------------------------------------------
// GetInstallMode
// ---------------------------------------------------------------------------

func TestCcuGetInstallModeNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetInstallMode(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetInstallModeReturnsInt(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: int(60)}
	b := NewCcuBackend(&fakeCaller{}, j)
	secs, err := b.GetInstallMode(context.Background())
	if err != nil {
		t.Fatalf("GetInstallMode: %v", err)
	}
	if secs != 60 {
		t.Fatalf("secs=%d, want 60", secs)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "Interface.getInstallMode" {
		t.Fatalf("method=%s", method)
	}
}

func TestCcuGetInstallModeReturnsFloat64(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: float64(30)}
	b := NewCcuBackend(&fakeCaller{}, j)
	secs, err := b.GetInstallMode(context.Background())
	if err != nil {
		t.Fatalf("GetInstallMode: %v", err)
	}
	if secs != 30 {
		t.Fatalf("secs=%d, want 30", secs)
	}
}

func TestCcuGetInstallModeUnknownTypeIsZero(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: "unexpected"}
	b := NewCcuBackend(&fakeCaller{}, j)
	secs, err := b.GetInstallMode(context.Background())
	if err != nil {
		t.Fatalf("GetInstallMode: %v", err)
	}
	if secs != 0 {
		t.Fatalf("secs=%d, want 0", secs)
	}
}

// ---------------------------------------------------------------------------
// SetInstallMode
// ---------------------------------------------------------------------------

func TestCcuSetInstallModeNoXML(t *testing.T) {
	t.Parallel()
	// BidCos-path (default ifaceType) requires the XML caller.
	b := NewCcuBackend(nil, &fakeCaller{})
	err := b.SetInstallMode(context.Background(), true, 60, 1, "")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuSetInstallModeWithAddressDispatch(t *testing.T) {
	t.Parallel()
	x := &fakeCaller{reply: nil}
	b := NewCcuBackend(x, &fakeCaller{})
	if err := b.SetInstallMode(context.Background(), true, 60, 1, "AABBCCDD"); err != nil {
		t.Fatalf("SetInstallMode: %v", err)
	}
	method, args, ok := loadArgs(x)
	if !ok || method != "setInstallMode" {
		t.Fatalf("method=%s", method)
	}
	// XML-RPC positional args: (on bool, duration int, deviceAddress string)
	if len(args) != 3 {
		t.Fatalf("want 3 positional args, got %d: %v", len(args), args)
	}
	if args[0] != true {
		t.Fatalf("on=%v, want true", args[0])
	}
	if args[1] != 60 {
		t.Fatalf("duration=%v, want 60", args[1])
	}
	if args[2] != "AABBCCDD" {
		t.Fatalf("address=%v, want AABBCCDD", args[2])
	}
}

func TestCcuSetInstallModeWithoutAddress(t *testing.T) {
	t.Parallel()
	x := &fakeCaller{reply: nil}
	b := NewCcuBackend(x, &fakeCaller{})
	if err := b.SetInstallMode(context.Background(), false, 0, 0, ""); err != nil {
		t.Fatalf("SetInstallMode: %v", err)
	}
	method, args, ok := loadArgs(x)
	if !ok || method != "setInstallMode" {
		t.Fatalf("method=%s", method)
	}
	// XML-RPC positional args: (on bool, duration int, mode int)
	if len(args) != 3 {
		t.Fatalf("want 3 positional args, got %d: %v", len(args), args)
	}
	if args[0] != false {
		t.Fatalf("on=%v, want false", args[0])
	}
}

// ---------------------------------------------------------------------------
// SetInstallModeLocal — keyserver-less HmIP LOCAL teach-in
// ---------------------------------------------------------------------------

// TestCcuBackendSetInstallModeLocalPayload pins both the JSON-RPC method
// name and the exact full param map SetInstallModeLocal sends: every key
// must be present (the CCU-side wrapper dereferences all of them
// unconditionally) and "keymode"/"installMode" carry the exact casing the
// wire contract requires.
func TestCcuBackendSetInstallModeLocalPayload(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackendForInterface(hmenum.InterfaceHmIPRF, &fakeCaller{}, j)
	if err := b.SetInstallModeLocal(context.Background(), 300, "3014F711A061A7D569892A67", "0110C8531D0952D8D73E1194E95B5F19"); err != nil {
		t.Fatalf("SetInstallModeLocal: %v", err)
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.setInstallModeHMIP" {
		t.Fatalf("method=%s", method)
	}
	if len(args) != 1 {
		t.Fatalf("want 1 arg (params map), got %d: %v", len(args), args)
	}
	params, ok := args[0].(map[string]any)
	if !ok {
		t.Fatalf("params not a map: %T", args[0])
	}
	want := map[string]any{
		"interface":   "HmIP-RF",
		"on":          "true",
		"time":        300,
		"installMode": "LOCAL",
		"address":     "3014F711A061A7D569892A67",
		"key":         "0110C8531D0952D8D73E1194E95B5F19",
		"keymode":     "LOCAL",
	}
	if len(params) != len(want) {
		t.Fatalf("params has %d keys, want %d: %v", len(params), len(want), params)
	}
	for k, v := range want {
		if got := params[k]; got != v {
			t.Errorf("params[%q] = %v, want %v", k, got, v)
		}
	}
}

// TestCcuBackendSetInstallModeLocalNonHmIP verifies that any non-HmIP-RF
// interface refuses the LOCAL teach-in with ErrUnsupported — the CCU's
// setInstallModeHMIP wrapper only exists for HmIP.
func TestCcuBackendSetInstallModeLocalNonHmIP(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackendForInterface(hmenum.InterfaceBidCosRF, &fakeCaller{}, j)
	err := b.SetInstallModeLocal(context.Background(), 60, "3014F711A061A7D569892A67", "0110C8531D0952D8D73E1194E95B5F19")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
	if j.called.Load() != 0 {
		t.Fatal("SetInstallModeLocal must not call JSON-RPC for a non-HmIP interface")
	}
}

// TestCcuBackendSetInstallModeLocalNoJSON verifies that a HmIP-RF backend
// without a wired JSON-RPC caller also refuses with ErrUnsupported.
func TestCcuBackendSetInstallModeLocalNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackendForInterface(hmenum.InterfaceHmIPRF, &fakeCaller{}, nil)
	err := b.SetInstallModeLocal(context.Background(), 60, "3014F711A061A7D569892A67", "0110C8531D0952D8D73E1194E95B5F19")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCuxdBackendSetInstallModeLocalUnsupported verifies the CUxD stub:
// install mode (LOCAL or otherwise) is CCU-only.
func TestCuxdBackendSetInstallModeLocalUnsupported(t *testing.T) {
	t.Parallel()
	b := NewCuxdBackend(&fakeCaller{})
	err := b.SetInstallModeLocal(context.Background(), 60, "3014F711A061A7D569892A67", "0110C8531D0952D8D73E1194E95B5F19")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestHomegearBackendSetInstallModeLocalUnsupported verifies the Homegear
// stub: no HmIP JSON-RPC surface exists on Homegear.
func TestHomegearBackendSetInstallModeLocalUnsupported(t *testing.T) {
	t.Parallel()
	b := NewHomegearBackend(&fakeCaller{})
	err := b.SetInstallModeLocal(context.Background(), 60, "3014F711A061A7D569892A67", "0110C8531D0952D8D73E1194E95B5F19")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// GetServiceMessages
// ---------------------------------------------------------------------------

func TestCcuGetServiceMessagesNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetServiceMessages(context.Background(), "")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuGetServiceMessagesWithoutScriptRunner pins that the service-message
// read is a ReGa-script operation. The CCU's JSON-RPC method table has no
// Message.getAll, so without a ScriptRunner there is nothing to fall back to.
func TestCcuGetServiceMessagesWithoutScriptRunner(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	if _, err := b.GetServiceMessages(context.Background(), "LOWBAT"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuGetServiceMessagesRegaDispatchWithMultipleFunctions pins the
// regression: get_service_messages.fn emits rooms/functions as JSON
// arrays now (see the script's own header comment), not a single string
// joined by a raw tab — a control character that is illegal inside a
// JSON string, which used to make json.Unmarshal fail on any channel
// carrying two or more functions and silently drop the whole list. The
// fixture below is real CCU output (two functions on the first entry).
func TestCcuGetServiceMessagesRegaDispatchWithMultipleFunctions(t *testing.T) {
	t.Parallel()
	sr := &fakeScriptRunner{
		rawJSON: `[{"id":"2097","name":"AL%2DJEQ0702833%3A0%2ECONFIG%5FPENDING","timestamp":1785667096,` +
			`"type":5,"address":"JEQ0702833","device_name":"HM%2DSen%2DMDIR%2DO%20JEQ0702833%3A0",` +
			`"last_timestamp":1785923796,"counter":17,"rooms":[],` +
			`"functions":["Licht","Sicherheit","Umwelt"],"quittable":false},` +
			`{"id":"6893","name":"AL%2DKEQ0843929%3A0%2ESTICKY%5FUNREACH","timestamp":1785667096,` +
			`"type":5,"address":"KEQ0843929","device_name":"HM%2DLC%2DSw4%2DDR%20KEQ0843929%3A0",` +
			`"last_timestamp":1785862251,"counter":26,"rooms":[],"functions":[],"quittable":true}]`,
	}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	out, err := b.GetServiceMessages(context.Background(), "")
	if err != nil {
		t.Fatalf("GetServiceMessages: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("len=%d, want 2 — a multi-function channel must not drop the whole list", len(out))
	}
	fns, ok := out[0]["functions"].([]string)
	if !ok || len(fns) != 3 {
		t.Fatalf("functions=%v, want 3 entries", out[0]["functions"])
	}
	if out[0]["timestamp"] != int64(1785667096) {
		t.Errorf("timestamp = %v, want 1785667096 (Unix seconds)", out[0]["timestamp"])
	}
	if out[0]["last_timestamp"] != int64(1785923796) {
		t.Errorf("last_timestamp = %v, want 1785923796 (Unix seconds)", out[0]["last_timestamp"])
	}
	if out[1]["quittable"] != true {
		t.Errorf("out[1][quittable] = %v, want true", out[1]["quittable"])
	}
}

// ---------------------------------------------------------------------------
// SuppressServiceMessage
// ---------------------------------------------------------------------------

func TestCcuSuppressServiceMessageNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	err := b.SuppressServiceMessage(context.Background(), "ADDR:1", "LOWBAT", true)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuSuppressServiceMessageDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.SuppressServiceMessage(context.Background(), "AABBCCDD:1", "LOWBAT", true); err != nil {
		t.Fatalf("SuppressServiceMessage: %v", err)
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.suppressServiceMessages" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["channelAddress"] != "AABBCCDD:1" || params["parameterId"] != "LOWBAT" || params["suppress"] != true {
		t.Fatalf("params=%v", params)
	}
}

// ---------------------------------------------------------------------------
// GetAlarmMessages
// ---------------------------------------------------------------------------

func TestCcuGetAlarmMessagesNoRega(t *testing.T) {
	t.Parallel()
	// Without a ScriptRunner the operation must return ErrUnsupported.
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetAlarmMessages(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetAlarmMessagesDispatch(t *testing.T) {
	t.Parallel()
	// GetAlarmMessages routes through the ReGa script engine; wire a
	// ScriptRunner that returns a list of alarm messages in snake_case. An
	// alarm entry has no device, channel or room — see
	// get_alarm_messages.fn — so the raw fixture carries only identity,
	// counter and Unix-second timing fields.
	sr := &fakeScriptRunner{
		rawJSON: `[{"id":"al1","name":"Smoke Alarm","description":"Kitchen",` +
			`"timestamp":1700000000,"last_timestamp":0,"counter":2}]`,
	}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	out, err := b.GetAlarmMessages(context.Background())
	if err != nil {
		t.Fatalf("GetAlarmMessages: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("len=%d, want 1", len(out))
	}
	if sr.called.Load() != 1 {
		t.Fatalf("ScriptRunner.RunJSON call count = %d, want 1", sr.called.Load())
	}
	if out[0]["timestamp"] != int64(1700000000) {
		t.Errorf("timestamp = %v, want 1700000000 (Unix seconds)", out[0]["timestamp"])
	}
	if out[0]["last_timestamp"] != int64(0) {
		t.Errorf("last_timestamp = %v, want 0", out[0]["last_timestamp"])
	}
}

// ---------------------------------------------------------------------------
// GetAllRooms
// ---------------------------------------------------------------------------

func TestCcuGetAllRoomsNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetAllRooms(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetAllRoomsDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{
			"name":       "Wohnzimmer",
			"channelIds": []any{"1234", "1235"},
		},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	rooms, err := b.GetAllRooms(context.Background())
	if err != nil {
		t.Fatalf("GetAllRooms: %v", err)
	}
	if len(rooms) != 1 {
		t.Fatalf("rooms len=%d, want 1", len(rooms))
	}
	if len(rooms["Wohnzimmer"]) != 2 {
		t.Fatalf("channels=%v", rooms["Wohnzimmer"])
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "Room.getAll" {
		t.Fatalf("method=%s", method)
	}
}

func TestCcuGetAllRoomsSkipsEmptyName(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{"name": "", "channelIds": []any{"1234"}},
		map[string]any{"name": "Küche", "channelIds": []any{"1235"}},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	rooms, err := b.GetAllRooms(context.Background())
	if err != nil {
		t.Fatalf("GetAllRooms: %v", err)
	}
	if _, ok := rooms[""]; ok {
		t.Fatal("empty-name room must be skipped")
	}
	if _, ok := rooms["Küche"]; !ok {
		t.Fatal("Küche must be present")
	}
}

// ---------------------------------------------------------------------------
// GetAllFunctions
// ---------------------------------------------------------------------------

func TestCcuGetAllFunctionsNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetAllFunctions(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetAllFunctionsDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{
			"name":       "Heizung",
			"channelIds": []any{"4711"},
		},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	fns, err := b.GetAllFunctions(context.Background())
	if err != nil {
		t.Fatalf("GetAllFunctions: %v", err)
	}
	if fns["Heizung"][0] != "4711" {
		t.Fatalf("functions=%v", fns)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "Subsection.getAll" {
		t.Fatalf("method=%s", method)
	}
}

// ---------------------------------------------------------------------------
// RenameDevice
// ---------------------------------------------------------------------------

func TestCcuRenameDeviceNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.RenameDevice(context.Background(), 42, "NewName")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuRenameDeviceDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.RenameDevice(context.Background(), 42, "Schalter")
	if err != nil {
		t.Fatalf("RenameDevice: %v", err)
	}
	if !ok2 {
		t.Fatal("RenameDevice should return true on success")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Device.setName" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["id"] != "42" || params["name"] != "Schalter" {
		t.Fatalf("params=%v", params)
	}
}

func TestCcuRenameDeviceError(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("not found")
	j := &fakeCaller{err: sentinel}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.RenameDevice(context.Background(), 99, "X")
	if !errors.Is(err, sentinel) {
		t.Fatalf("want sentinel, got %v", err)
	}
	if ok2 {
		t.Fatal("ok should be false on error")
	}
}

// ---------------------------------------------------------------------------
// RenameChannel
// ---------------------------------------------------------------------------

func TestCcuRenameChannelNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.RenameChannel(context.Background(), 7, "CH")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuRenameChannelDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.RenameChannel(context.Background(), 7, "Kanal")
	if err != nil {
		t.Fatalf("RenameChannel: %v", err)
	}
	if !ok2 {
		t.Fatal("RenameChannel should return true on success")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Channel.setName" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["id"] != "7" || params["name"] != "Kanal" {
		t.Fatalf("params=%v", params)
	}
}

// ---------------------------------------------------------------------------
// AcceptDeviceInInbox
// ---------------------------------------------------------------------------

func TestCcuAcceptDeviceInInboxNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.AcceptDeviceInInbox(context.Background(), "ADDR")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuAcceptDeviceInInboxWithoutScriptRunner pins that accepting an inbox
// device is a ReGa-script operation: the CCU's method table carries no
// Interface.acceptDevice, so there is no JSON-RPC fallback.
func TestCcuAcceptDeviceInInboxWithoutScriptRunner(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	if _, err := b.AcceptDeviceInInbox(context.Background(), "AABBCCDD"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// ExecuteProgram
// ---------------------------------------------------------------------------

func TestCcuExecuteProgramNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.ExecuteProgram(context.Background(), "42")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuExecuteProgramDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.ExecuteProgram(context.Background(), "77")
	if err != nil {
		t.Fatalf("ExecuteProgram: %v", err)
	}
	if !ok2 {
		t.Fatal("ok should be true on success")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Program.execute" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["id"] != "77" {
		t.Fatalf("id=%v", params["id"])
	}
}

// ---------------------------------------------------------------------------
// GetSystemVariable
// ---------------------------------------------------------------------------

func TestCcuGetSystemVariableNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetSystemVariable(context.Background(), "sv1")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetSystemVariableDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: float64(21.5)}
	b := NewCcuBackend(&fakeCaller{}, j)
	val, err := b.GetSystemVariable(context.Background(), "temp")
	if err != nil {
		t.Fatalf("GetSystemVariable: %v", err)
	}
	if val.(float64) != 21.5 {
		t.Fatalf("val=%v", val)
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "SysVar.getValueByName" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["name"] != "temp" {
		t.Fatalf("name=%v", params["name"])
	}
}

// ---------------------------------------------------------------------------
// GetAllSystemVariables
// ---------------------------------------------------------------------------

func TestCcuGetAllSystemVariablesNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetAllSystemVariables(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetAllSystemVariablesDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{"name": "sv1", "value": "true"},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	out, err := b.GetAllSystemVariables(context.Background())
	if err != nil {
		t.Fatalf("GetAllSystemVariables: %v", err)
	}
	if len(out) != 1 || out[0]["name"] != "sv1" {
		t.Fatalf("out=%v", out)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "SysVar.getAll" {
		t.Fatalf("method=%s", method)
	}
}

// ---------------------------------------------------------------------------
// GetAllDeviceData
// ---------------------------------------------------------------------------

func TestCcuGetAllDeviceDataNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetAllDeviceData(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuGetAllDeviceDataWithoutScriptRunner pins that the bulk value read is
// a ReGa-script operation: the CCU's method table carries no
// Interface.getAllDeviceData.
func TestCcuGetAllDeviceDataWithoutScriptRunner(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	if _, err := b.GetAllDeviceData(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetAllDeviceDataBadType(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: "not a map"}
	b := NewCcuBackend(&fakeCaller{}, j)
	_, err := b.GetAllDeviceData(context.Background())
	if err == nil {
		t.Fatal("expected error for bad type, got nil")
	}
}

// ---------------------------------------------------------------------------
// GetDeviceDetails
// ---------------------------------------------------------------------------

func TestCcuGetDeviceDetailsNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetDeviceDetails(context.Background(), nil)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetDeviceDetailsDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{"address": "AABBCCDD", "name": "Thermometer"},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	out, err := b.GetDeviceDetails(context.Background(), []string{"AABBCCDD"})
	if err != nil {
		t.Fatalf("GetDeviceDetails: %v", err)
	}
	if len(out) != 1 || out[0]["address"] != "AABBCCDD" {
		t.Fatalf("out=%v", out)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "Device.listAllDetail" {
		t.Fatalf("method=%s", method)
	}
}

// ---------------------------------------------------------------------------
// GetDeviceDescription (XML-RPC)
// ---------------------------------------------------------------------------

func TestCcuGetDeviceDescriptionNoXML(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(nil, &fakeCaller{})
	_, err := b.GetDeviceDescription(context.Background(), "AABBCCDD")
	if !errors.Is(err, ErrNotWired) {
		t.Fatalf("want ErrNotWired, got %v", err)
	}
}

func TestCcuGetDeviceDescriptionDispatch(t *testing.T) {
	t.Parallel()
	x := &fakeCaller{reply: map[string]any{"ADDRESS": "AABBCCDD", "TYPE": "HmIP-STH"}}
	b := NewCcuBackend(x, nil)
	desc, err := b.GetDeviceDescription(context.Background(), "AABBCCDD")
	if err != nil {
		t.Fatalf("GetDeviceDescription: %v", err)
	}
	if desc["ADDRESS"] != "AABBCCDD" {
		t.Fatalf("ADDRESS=%v", desc["ADDRESS"])
	}
	method, args, ok := loadArgs(x)
	if !ok || method != "getDeviceDescription" {
		t.Fatalf("method=%s", method)
	}
	if len(args) != 1 || args[0] != "AABBCCDD" {
		t.Fatalf("args=%v", args)
	}
}

func TestCcuGetDeviceDescriptionBadType(t *testing.T) {
	t.Parallel()
	x := &fakeCaller{reply: "not a map"}
	b := NewCcuBackend(x, nil)
	_, err := b.GetDeviceDescription(context.Background(), "AABBCCDD")
	if err == nil {
		t.Fatal("expected error for bad type, got nil")
	}
}

// ---------------------------------------------------------------------------
// CreateBackupAndDownload
// ---------------------------------------------------------------------------

// multiScriptRunner sequences through its replies in order: first call gets
// replies[0], second gets replies[1], and so on. After the last reply, every
// subsequent call returns the last reply.
type multiScriptRunner struct {
	replies []string
	idx     int
}

func (m *multiScriptRunner) Run(_ context.Context, _ hmenum.RegaScript, _ map[string]string) (string, error) {
	if m.idx < len(m.replies) {
		r := m.replies[m.idx]
		m.idx++
		return r, nil
	}
	return m.replies[len(m.replies)-1], nil
}

func (m *multiScriptRunner) RunJSON(ctx context.Context, script hmenum.RegaScript, params map[string]string, v any) error {
	raw, err := m.Run(ctx, script, params)
	if err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	return jsonUnmarshal([]byte(raw), v)
}

// backupPollInterval is the poll cadence, in seconds, the backup tests hand
// to CreateBackupAndDownload. It is a plain call argument in production, so
// the tests can pick a value that keeps the status-poll loop honest without
// waiting a real second per tick: what they assert is which status reply the
// loop acts on, never how long it paused in between.
const backupPollInterval = 0.02

// TestCcuCreateBackupAndDownloadNoScriptRunner verifies that the archive
// download succeeds on the HTTP transport alone: a nil ScriptRunner is no
// longer an error, because the CGI builds the archive itself and the ReGa
// create_backup_start/create_backup_status prelude is gone.
func TestCcuCreateBackupAndDownloadNoScriptRunner(t *testing.T) {
	t.Parallel()
	const wantBody = "BACKUP_CONTENT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(wantBody))
	}))
	defer srv.Close()

	// No ScriptRunner wired at all.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "testsid" })

	data, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err != nil {
		t.Fatalf("CreateBackupAndDownload: %v", err)
	}
	if string(data) != wantBody {
		t.Fatalf("data=%q, want %q", data, wantBody)
	}
}

// recordingScriptRunner is a [ScriptRunner] test double that fails the test
// on any script invocation. CreateBackupAndDownload must never touch the
// ReGa engine at all: the CGI builds and streams the archive in one GET, so
// running create_backup_start/create_backup_status alongside it would tar
// the CCU's state a second time for nothing. This is the regression pin
// against that redundant prelude creeping back in.
type recordingScriptRunner struct {
	t       *testing.T
	scripts []hmenum.RegaScript
}

func (r *recordingScriptRunner) Run(_ context.Context, script hmenum.RegaScript, _ map[string]string) (string, error) {
	r.t.Helper()
	r.scripts = append(r.scripts, script)
	r.t.Errorf("unexpected ReGa script run: %s", script)
	return "", nil
}

func (r *recordingScriptRunner) RunJSON(_ context.Context, script hmenum.RegaScript, _ map[string]string, _ any) error {
	r.t.Helper()
	r.scripts = append(r.scripts, script)
	r.t.Errorf("unexpected ReGa script run: %s", script)
	return nil
}

// TestCcuCreateBackupAndDownloadNeverRunsRegaScript pins that the download
// path never invokes the ReGa engine, even when a ScriptRunner is wired in
// (e.g. for the hub's own trigger/status commands). A regression that
// reintroduces the create_backup_start/create_backup_status prelude must
// fail here first.
func TestCcuCreateBackupAndDownloadNeverRunsRegaScript(t *testing.T) {
	t.Parallel()
	const wantBody = "BACKUP_CONTENT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(wantBody))
	}))
	defer srv.Close()

	runner := &recordingScriptRunner{t: t}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "testsid" })

	data, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err != nil {
		t.Fatalf("CreateBackupAndDownload: %v", err)
	}
	if string(data) != wantBody {
		t.Fatalf("data=%q, want %q", data, wantBody)
	}
	if len(runner.scripts) != 0 {
		t.Fatalf("ReGa scripts invoked: %v, want none", runner.scripts)
	}
}

// TestCcuCreateBackupAndDownloadBoundedByMaxWaitTime verifies that
// maxWaitTime bounds the whole exchange: against a server that accepts the
// connection but never writes a response, the call must return a
// context-deadline error instead of hanging until the transport's own
// (much longer) timeout.
func TestCcuCreateBackupAndDownloadBoundedByMaxWaitTime(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "testsid" })

	start := time.Now()
	_, err := b.CreateBackupAndDownload(context.Background(), 0.05, backupPollInterval)
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("call took %v, want it bounded by maxWaitTime well under the 2s test-suite budget", elapsed)
	}
}

func TestCcuCreateBackupAndDownloadNoTransport(t *testing.T) {
	t.Parallel()
	// No download transport wired → ErrUnsupported.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(&fakeScriptRunner{rawJSON: `{"success":true}`})
	_, err := b.CreateBackupAndDownload(context.Background(), 1, 1)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuCreateBackupAndDownloadHappyPath(t *testing.T) {
	t.Parallel()
	const wantBody = "BACKUP_CONTENT"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(wantBody))
	}))
	defer srv.Close()

	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"status":"running","message":""}`,
		`{"status":"completed","file":"/tmp/b.sbk","filename":"b.sbk","size":14}`,
	}}

	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "testsid" })

	data, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err != nil {
		t.Fatalf("CreateBackupAndDownload: %v", err)
	}
	if string(data) != wantBody {
		t.Fatalf("data=%q, want %q", data, wantBody)
	}
}

func TestCcuCreateBackupAndDownloadStartFailed(t *testing.T) {
	t.Parallel()
	runner := &fakeScriptRunner{
		rawJSON: `{"success":false,"status":"error","message":"CCU busy"}`,
	}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport("http://ccu", http.DefaultClient, func() string { return "sid" })

	_, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err == nil {
		t.Fatal("expected error when start reports failure")
	}
}

func TestCcuCreateBackupAndDownloadStatusFailed(t *testing.T) {
	t.Parallel()
	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"status":"running","message":""}`,
		`{"status":"failed","file":"","filename":"","size":0}`,
	}}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport("http://ccu", http.DefaultClient, func() string { return "sid" })

	_, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err == nil {
		t.Fatal("expected error when status reports failure")
	}
}

// TestCcuCreateBackupAndDownloadRejectsOversizedResponse verifies that a
// backup archive larger than maxDownloadResponseSize is rejected with an
// error instead of being buffered into memory in full. Not parallel: it
// temporarily lowers the package-level limit, which other tests in this
// package rely on at its production default.
func TestCcuCreateBackupAndDownloadRejectsOversizedResponse(t *testing.T) {
	original := maxDownloadResponseSize
	maxDownloadResponseSize = 4
	defer func() { maxDownloadResponseSize = original }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("BACKUP_CONTENT")) // 14 bytes, over the 4-byte test limit
	}))
	defer srv.Close()

	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"status":"running","message":""}`,
		`{"status":"completed","file":"/tmp/b.sbk","filename":"b.sbk","size":14}`,
	}}

	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "testsid" })

	_, err := b.CreateBackupAndDownload(context.Background(), 10, backupPollInterval)
	if err == nil {
		t.Fatal("expected error for oversized backup archive, got nil")
	}
}

func TestCcuCreateBackupAndDownloadTimeout(t *testing.T) {
	t.Parallel()
	// Status always returns "running" so the loop hits the deadline.
	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"status":"running","message":""}`,
		`{"status":"running","file":"","filename":"","size":0}`,
	}}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	b.SetHTTPTransport("http://ccu", http.DefaultClient, func() string { return "sid" })

	// maxWaitTime == pollInterval: the first poll tick arrives one interval
	// in and the deadline check triggers immediately after, whatever the
	// interval happens to be.
	_, err := b.CreateBackupAndDownload(context.Background(), backupPollInterval, backupPollInterval)
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

// ---------------------------------------------------------------------------
// TriggerFirmwareUpdate
// ---------------------------------------------------------------------------

func TestCcuTriggerFirmwareUpdateNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.TriggerFirmwareUpdate(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuTriggerFirmwareUpdateWithoutScriptRunner pins that the firmware
// trigger is a ReGa-script operation: the CCU's method table carries no
// System.runFirmwareUpdate.
func TestCcuTriggerFirmwareUpdateWithoutScriptRunner(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	if _, err := b.TriggerFirmwareUpdate(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// RebootCCU
// ---------------------------------------------------------------------------

func TestCcuRebootCCUNoScriptRunner(t *testing.T) {
	t.Parallel()
	// Without a ScriptRunner the reboot has no wire path (no JSON-RPC reboot
	// method exists), so it must return ErrUnsupported.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	_, err := b.RebootCCU(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuRebootCCUDispatch(t *testing.T) {
	t.Parallel()
	sr := &fakeScriptRunner{rawJSON: `{"success":true,"message":"CCU reboot triggered"}`}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	ok, err := b.RebootCCU(context.Background())
	if err != nil {
		t.Fatalf("RebootCCU: %v", err)
	}
	if !ok {
		t.Fatal("ok should be true on success")
	}
	if sr.lastScript != hmenum.RegaScriptRebootCCU {
		t.Fatalf("script = %q, want reboot_ccu", sr.lastScript)
	}
}

func TestCcuRebootCCUScriptError(t *testing.T) {
	t.Parallel()
	sr := &fakeScriptRunner{err: errors.New("rega down")}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	if _, err := b.RebootCCU(context.Background()); err == nil {
		t.Fatal("expected error when the ReGa script fails")
	}
}

// ---------------------------------------------------------------------------
// SetCCUPosition
// ---------------------------------------------------------------------------

// fakePositionScriptRunner is a ScriptRunner that also implements the
// narrow position-setter capability CcuBackend.SetCCUPosition type-asserts
// for. Run/RunJSON are never exercised by these tests — only the position
// seam matters, so they are inherited unused from fakeScriptRunner.
type fakePositionScriptRunner struct {
	fakeScriptRunner

	calls   int
	lastLon float64
	lastLat float64
	gotLon  float64
	gotLat  float64
	err     error
}

func (f *fakePositionScriptRunner) SetPosition(_ context.Context, longitude, latitude float64) (gotLon, gotLat float64, err error) { //nolint:gocritic // named results mirror the runner method this fake stands in for
	f.calls++
	f.lastLon, f.lastLat = longitude, latitude
	if f.err != nil {
		return 0, 0, f.err
	}
	return f.gotLon, f.gotLat, nil
}

func TestCcuSetCCUPositionNoRega(t *testing.T) {
	t.Parallel()
	// The position lives in ReGa, not on the wire — without a ScriptRunner
	// there is no path to write it.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	err := b.SetCCUPosition(context.Background(), 10, 50)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// TestCcuSetCCUPositionRunnerWithoutPositionCapability verifies that a
// ScriptRunner implementing only Run/RunJSON (no SetPosition) — the shape
// every non-position ReGa call uses — also reports ErrUnsupported through
// the narrow type assertion, rather than panicking on a failed cast.
func TestCcuSetCCUPositionRunnerWithoutPositionCapability(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(&fakeScriptRunner{})
	err := b.SetCCUPosition(context.Background(), 10, 50)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuSetCCUPositionForwardsToRunner(t *testing.T) {
	t.Parallel()
	runner := &fakePositionScriptRunner{gotLon: 10, gotLat: 50}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	if err := b.SetCCUPosition(context.Background(), 10, 50); err != nil {
		t.Fatalf("SetCCUPosition: %v", err)
	}
	if runner.calls != 1 || runner.lastLon != 10 || runner.lastLat != 50 {
		t.Fatalf("runner not called with the expected position: calls=%d lon=%g lat=%g",
			runner.calls, runner.lastLon, runner.lastLat)
	}
}

// TestCcuSetCCUPositionPropagatesRunnerError verifies that a runner-side
// failure (validation or read-back mismatch) surfaces to the caller
// unchanged — SetCCUPosition adds no error translation of its own.
func TestCcuSetCCUPositionPropagatesRunnerError(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("ccu rejected the position")
	runner := &fakePositionScriptRunner{err: sentinel}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)
	err := b.SetCCUPosition(context.Background(), 10, 50)
	if !errors.Is(err, sentinel) {
		t.Fatalf("want sentinel error, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// DeleteSystemVariable
// ---------------------------------------------------------------------------

func TestCcuDeleteSystemVariableNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.DeleteSystemVariable(context.Background(), "sv1")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuDeleteSystemVariableDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.DeleteSystemVariable(context.Background(), "sv1")
	if err != nil {
		t.Fatalf("DeleteSystemVariable: %v", err)
	}
	if !ok2 {
		t.Fatal("ok should be true on success")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "SysVar.deleteSysVarByName" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["name"] != "sv1" {
		t.Fatalf("name=%v", params["name"])
	}
}

// ---------------------------------------------------------------------------
// GetIseIDByAddress
// ---------------------------------------------------------------------------

func TestCcuGetIseIDByAddressNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetIseIDByAddress(context.Background(), "ADDR")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// The CCU has no address→ise-id method, so the lookup reads
// Device.listAllDetail and matches the address itself. The reply below is
// decoded from the CCU's verbatim response envelope (device-level fields
// are strings, channel ids too) the same way the production caller decodes
// it.
const iseDetailEnvelope = `{"result":[{"id":"18470","name":"Alarmsirene FL",` +
	`"address":"00245A49949662","interface":"HmIP-RF","type":"HmIP-ASIR-2",` +
	`"channels":[{"id":"18471","name":"Alarmsirene FL:0","address":"00245A49949662:0"},` +
	`{"id":"18499","name":"Alarmsirene FL:1","address":"00245A49949662:1"}]}],"error":null}`

func TestCcuGetIseIDByAddressResolvesChannelFromDeviceList(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	id, err := b.GetIseIDByAddress(context.Background(), "00245A49949662:1")
	if err != nil {
		t.Fatalf("GetIseIDByAddress: %v", err)
	}
	if id != 18499 {
		t.Fatalf("id=%d, want 18499", id)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "Device.listAllDetail" {
		t.Fatalf("method=%s, want Device.listAllDetail (the CCU implements no address lookup)", method)
	}
}

func TestCcuGetIseIDByAddressResolvesDeviceFromDeviceList(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	id, err := b.GetIseIDByAddress(context.Background(), "00245A49949662")
	if err != nil {
		t.Fatalf("GetIseIDByAddress: %v", err)
	}
	if id != 18470 {
		t.Fatalf("id=%d, want 18470", id)
	}
}

func TestCcuGetIseIDByAddressAcceptsNumericIDs(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t,
		`{"result":[{"id":5677,"address":"ABC","channels":[{"id":5678,"address":"ABC:3"}]}],"error":null}`)}
	b := NewCcuBackend(&fakeCaller{}, j)
	id, err := b.GetIseIDByAddress(context.Background(), "ABC:3")
	if err != nil {
		t.Fatalf("GetIseIDByAddress: %v", err)
	}
	if id != 5678 {
		t.Fatalf("id=%d, want 5678", id)
	}
}

func TestCcuGetIseIDByAddressUnknownAddressIsZero(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	id, err := b.GetIseIDByAddress(context.Background(), "NOSUCH:1")
	if err != nil {
		t.Fatalf("GetIseIDByAddress unknown: %v", err)
	}
	if id != 0 {
		t.Fatalf("id=%d, want 0 for an address the CCU does not list", id)
	}
}

func TestCcuGetIseIDByAddressUnexpectedResultErrors(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: "unexpected"}
	b := NewCcuBackend(&fakeCaller{}, j)
	if _, err := b.GetIseIDByAddress(context.Background(), "ADDR"); err == nil {
		t.Fatal("expected an error for an undecodable device list")
	}
}

// TestCcuGetIseIDsByAddressesUsesOneRoundTripForEveryAddress is the cost
// guard behind the batched rename. Device.listAllDetail returns the whole
// CCU inventory, so resolving the addresses one by one refetched it once
// per address — a device rename that carries its channels along cost one
// full listing per channel.
func TestCcuGetIseIDsByAddressesUsesOneRoundTripForEveryAddress(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetIseIDsByAddresses(context.Background(), []string{
		"00245A49949662", "00245A49949662:0", "00245A49949662:1",
	})
	if err != nil {
		t.Fatalf("GetIseIDsByAddresses: %v", err)
	}
	want := map[string]int{
		"00245A49949662":   18470,
		"00245A49949662:0": 18471,
		"00245A49949662:1": 18499,
	}
	for address, wantID := range want {
		if ids[address] != wantID {
			t.Errorf("ise id for %s = %d, want %d", address, ids[address], wantID)
		}
	}
	if calls := j.called.Load(); calls != 1 {
		t.Fatalf("Device.listAllDetail was called %d time(s) for 3 addresses, want exactly 1 — "+
			"the whole CCU inventory is fetched per address again", calls)
	}
}

// TestCcuGetIseIDsByAddressesOmitsUnknownAddresses pins the difference
// between "the CCU does not list this address" and "the CCU answered 0":
// an unknown address has no entry at all, so the caller can refuse the
// rename instead of dispatching setName against object 0.
func TestCcuGetIseIDsByAddressesOmitsUnknownAddresses(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetIseIDsByAddresses(context.Background(), []string{"00245A49949662", "NOSUCH:1"})
	if err != nil {
		t.Fatalf("GetIseIDsByAddresses: %v", err)
	}
	if _, present := ids["NOSUCH:1"]; present {
		t.Errorf("unknown address is in the map as %d, want absent", ids["NOSUCH:1"])
	}
	if ids["00245A49949662"] != 18470 {
		t.Errorf("known address resolved to %d, want 18470", ids["00245A49949662"])
	}
}

// TestCcuGetIseIDsByAddressesEmptyInputMakesNoCall pins that an empty
// rename set costs the CCU nothing.
func TestCcuGetIseIDsByAddressesEmptyInputMakesNoCall(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, iseDetailEnvelope)}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetIseIDsByAddresses(context.Background(), nil)
	if err != nil {
		t.Fatalf("GetIseIDsByAddresses: %v", err)
	}
	if len(ids) != 0 {
		t.Errorf("ids = %v, want empty", ids)
	}
	if calls := j.called.Load(); calls != 0 {
		t.Errorf("the CCU was called %d time(s) for an empty address set", calls)
	}
}

func TestCcuGetIseIDsByAddressesNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetIseIDsByAddresses(context.Background(), []string{"ADDR"})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// GetLinkInfo
// ---------------------------------------------------------------------------

func TestCcuGetLinkInfoNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetLinkInfo(context.Background(), "HmIP-RF", "SENDER:1", "RECV:1")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetLinkInfoDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: map[string]any{"name": "Treppe", "description": "auto"}}
	b := NewCcuBackend(&fakeCaller{}, j)
	m, err := b.GetLinkInfo(context.Background(), "HmIP-RF", "SENDER:1", "RECV:1")
	if err != nil {
		t.Fatalf("GetLinkInfo: %v", err)
	}
	if m["name"] != "Treppe" {
		t.Fatalf("name=%v", m["name"])
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.getLinkInfo" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["interface"] != "HmIP-RF" || params["senderAddress"] != "SENDER:1" || params["receiverAddress"] != "RECV:1" {
		t.Fatalf("params=%v", params)
	}
}

func TestCcuGetLinkInfoNilReply(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	m, err := b.GetLinkInfo(context.Background(), "HmIP-RF", "S:1", "R:1")
	if err != nil {
		t.Fatalf("GetLinkInfo nil: %v", err)
	}
	if m != nil {
		t.Fatalf("expected nil map, got %v", m)
	}
}

// ---------------------------------------------------------------------------
// SetLinkInfo
// ---------------------------------------------------------------------------

func TestCcuSetLinkInfoNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.SetLinkInfo(context.Background(), "HmIP-RF", "S:1", "R:1", "name", "desc")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuSetLinkInfoDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ok2, err := b.SetLinkInfo(context.Background(), "HmIP-RF", "SENDER:1", "RECV:1", "Treppe", "auto")
	if err != nil {
		t.Fatalf("SetLinkInfo: %v", err)
	}
	if !ok2 {
		t.Fatal("ok should be true on success")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.setLinkInfo" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["name"] != "Treppe" || params["description"] != "auto" {
		t.Fatalf("params=%v", params)
	}
}

// ---------------------------------------------------------------------------
// GetSuppressedServiceMessages
// ---------------------------------------------------------------------------

func TestCcuGetSuppressedServiceMessagesNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "ADDR:1")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuGetSuppressedServiceMessagesDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{"LOWBAT", "UNREACH"}}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "ADDR:1")
	if err != nil {
		t.Fatalf("GetSuppressedServiceMessages: %v", err)
	}
	if len(ids) != 2 || ids[0] != "LOWBAT" || ids[1] != "UNREACH" {
		t.Fatalf("ids=%v", ids)
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.getSuppressedServiceMessages" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["interface"] != "HmIP-RF" || params["channelAddress"] != "ADDR:1" {
		t.Fatalf("params=%v", params)
	}
}

func TestCcuGetSuppressedServiceMessagesNilReply(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "ADDR:1")
	if err != nil {
		t.Fatalf("GetSuppressedServiceMessages nil: %v", err)
	}
	if ids != nil {
		t.Fatalf("expected nil ids, got %v", ids)
	}
}

func TestCcuGetSuppressedServiceMessagesFiltersEmpty(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{"LOWBAT", "", "UNREACH"}}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "ADDR:1")
	if err != nil {
		t.Fatalf("GetSuppressedServiceMessages: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("expected 2 ids (empty filtered), got %d: %v", len(ids), ids)
	}
}

// An undecodable result must surface as an error. The reconciler in
// hub.ServiceMessages.Suppressed treats an empty list as "the CCU cleared
// this channel" and drops every parameter-scoped record, so answering
// (nil, nil) on a shape we cannot read erases the operator's suppression
// view; an error leaves the records in place.
func TestCcuGetSuppressedServiceMessagesUndecodableResultErrors(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: "not a list"}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "ADDR:1")
	if err == nil {
		t.Fatalf("expected an error for an undecodable result, got ids=%v", ids)
	}
	if ids != nil {
		t.Fatalf("expected nil ids on error, got %v", ids)
	}
}

// The CCU renders the parameter array as text and then JSON-encodes that
// text a second time, so the result arrives as a string carrying the array
// rather than as an array. Both the populated and the empty answer take
// that shape. The replies below are decoded from the CCU's verbatim
// response envelope the same way the production caller decodes it (into
// `any`), so the test asserts against the real wire shape rather than a
// hand-built Go value.
func TestCcuGetSuppressedServiceMessagesDoubleEncodedList(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, `{"result":"[\"LOW_BAT\",\"UNREACH\"]","error":null}`)}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "00245A49949662:0")
	if err != nil {
		t.Fatalf("GetSuppressedServiceMessages: %v", err)
	}
	if len(ids) != 2 || ids[0] != "LOW_BAT" || ids[1] != "UNREACH" {
		t.Fatalf("ids=%v, want [LOW_BAT UNREACH]", ids)
	}
}

func TestCcuGetSuppressedServiceMessagesDoubleEncodedEmptyList(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: decodeCCUResult(t, `{"result":"[]","error":null}`)}
	b := NewCcuBackend(&fakeCaller{}, j)
	ids, err := b.GetSuppressedServiceMessages(context.Background(), "HmIP-RF", "00245A49949662:0")
	if err != nil {
		t.Fatalf("GetSuppressedServiceMessages: %v", err)
	}
	if len(ids) != 0 {
		t.Fatalf("ids=%v, want empty", ids)
	}
}

// decodeCCUResult extracts the `result` member of a verbatim CCU JSON-RPC
// response into `any`, mirroring how the production caller hands a decoded
// result to the backend.
func decodeCCUResult(t *testing.T, envelope string) any {
	t.Helper()
	var out struct {
		Result any `json:"result"`
	}
	if err := json.Unmarshal([]byte(envelope), &out); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	return out.Result
}

// ---------------------------------------------------------------------------
// HasProgramIDs
// ---------------------------------------------------------------------------

func TestCcuHasProgramIDsNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	_, err := b.HasProgramIDs(context.Background(), "42")
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuHasProgramIDsFound(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: map[string]any{"id": "42"}}
	b := NewCcuBackend(&fakeCaller{}, j)
	found, err := b.HasProgramIDs(context.Background(), "42")
	if err != nil {
		t.Fatalf("HasProgramIDs: %v", err)
	}
	if !found {
		t.Fatal("expected found=true for non-nil reply")
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Program.get" {
		t.Fatalf("method=%s", method)
	}
	params := args[0].(map[string]any)
	if params["id"] != "42" {
		t.Fatalf("id=%v", params["id"])
	}
}

func TestCcuHasProgramIDsNotFound(t *testing.T) {
	t.Parallel()
	// RPC error → not found (nilerr is intentional per the production code)
	j := &fakeCaller{err: errors.New("not found")}
	b := NewCcuBackend(&fakeCaller{}, j)
	found, err := b.HasProgramIDs(context.Background(), "99")
	if err != nil {
		t.Fatalf("HasProgramIDs not-found should return nil err, got %v", err)
	}
	if found {
		t.Fatal("expected found=false for error reply")
	}
}

func TestCcuHasProgramIDsNilReply(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: nil}
	b := NewCcuBackend(&fakeCaller{}, j)
	found, err := b.HasProgramIDs(context.Background(), "99")
	if err != nil {
		t.Fatalf("HasProgramIDs nil: %v", err)
	}
	if found {
		t.Fatal("expected found=false for nil reply")
	}
}

// ---------------------------------------------------------------------------
// ListBidcosInterfaces
// ---------------------------------------------------------------------------

func TestCcuListBidcosInterfacesNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	if _, err := b.ListBidcosInterfaces(context.Background(), "BidCos-RF"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuListBidcosInterfacesDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: []any{
		map[string]any{
			"address":     "OEQ1234567",
			"type":        "CCU2",
			"dutyCycle":   "27",
			"isConnected": true,
			"isDefault":   true,
		},
	}}
	b := NewCcuBackend(&fakeCaller{}, j)
	out, err := b.ListBidcosInterfaces(context.Background(), "BidCos-RF")
	if err != nil {
		t.Fatalf("ListBidcosInterfaces: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("len=%d, want 1", len(out))
	}
	if out[0]["address"] != "OEQ1234567" {
		t.Fatalf("address=%v", out[0]["address"])
	}
	method, args, ok := loadArgs(j)
	if !ok || method != "Interface.listBidcosInterfaces" {
		t.Fatalf("method=%s", method)
	}
	params, _ := args[0].(map[string]any)
	if params["interface"] != "BidCos-RF" {
		t.Fatalf("interface param=%v", params["interface"])
	}
}

func TestCcuListBidcosInterfacesError(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{err: errors.New("boom")}
	b := NewCcuBackend(&fakeCaller{}, j)
	if _, err := b.ListBidcosInterfaces(context.Background(), "BidCos-RF"); err == nil {
		t.Fatal("expected error to propagate")
	}
}

// ---------------------------------------------------------------------------
// TestDevice — per-device communication/function test
// ---------------------------------------------------------------------------

func TestCcuTestDeviceNoRega(t *testing.T) {
	t.Parallel()
	// Without a ScriptRunner the operation must return ErrUnsupported —
	// there is no JSON-RPC method for the com-test, only the ReGa scripts.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	_, err := b.TestDevice(context.Background(), "AABBCCDD", 1, 1)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuTestDeviceStartFailureReturnsError(t *testing.T) {
	t.Parallel()
	runner := &fakeScriptRunner{
		rawJSON: `{"success":false,"error":"device unreachable"}`,
	}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)

	_, err := b.TestDevice(context.Background(), "AABBCCDD", 1, 1)
	if err == nil {
		t.Fatal("expected error when start reports failure")
	}
	if !strings.Contains(err.Error(), "device unreachable") {
		t.Errorf("error should surface the CCU-reported message, got: %v", err)
	}
}

func TestCcuTestDeviceStartFailureDefaultMessage(t *testing.T) {
	t.Parallel()
	// No "error" field on a failed start: the backend substitutes a
	// generic message rather than returning an empty error string.
	runner := &fakeScriptRunner{rawJSON: `{"success":false}`}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)

	_, err := b.TestDevice(context.Background(), "AABBCCDD", 1, 1)
	if err == nil {
		t.Fatal("expected error when start reports failure")
	}
	if !strings.Contains(err.Error(), "communication test start failed") {
		t.Errorf("expected default failure message, got: %v", err)
	}
}

// TestCcuTestDeviceHappyPathPassesAfterPolling verifies the poll loop:
// the first poll_com_test reply reports passed:false, the second reports
// passed:true with a completed timestamp — TestDevice must keep polling
// until it sees passed:true and parse CompletedAt with the ReGa
// "%Y-%m-%d %H:%M:%S" layout.
func TestCcuTestDeviceHappyPathPassesAfterPolling(t *testing.T) {
	t.Parallel()
	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"started":"2026-07-22 10:00:00"}`,
		`{"passed":false}`,
		`{"passed":true,"completed":"2026-07-22 10:00:05"}`,
	}}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)

	// maxWaitSecs/pollIntervalSecs small so the two poll ticks (false, then
	// true) fire quickly — the test asserts behaviour, not real timing.
	result, err := b.TestDevice(context.Background(), "AABBCCDD", 1, 0.01)
	if err != nil {
		t.Fatalf("TestDevice: %v", err)
	}
	if !result.Passed {
		t.Fatalf("result=%+v, want Passed=true", result)
	}
	if result.TimedOut {
		t.Fatalf("result=%+v, want TimedOut=false", result)
	}
	if result.StartedAt.IsZero() {
		t.Error("StartedAt must be set")
	}
	wantCompleted := "2026-07-22 10:00:05"
	if got := result.CompletedAt.Format(comTestTimeLayout); got != wantCompleted {
		t.Errorf("CompletedAt=%q, want %q", got, wantCompleted)
	}
	if result.DurationMs < 0 {
		t.Errorf("DurationMs=%d, want >= 0", result.DurationMs)
	}
}

// TestCcuTestDeviceTimeoutWhenNeverPasses verifies that a device that
// never reports passed:true surfaces TimedOut=true, Passed=false once the
// poll window elapses — small maxWaitSecs/pollIntervalSecs keep the test
// fast (tens of milliseconds) without faking the clock.
func TestCcuTestDeviceTimeoutWhenNeverPasses(t *testing.T) {
	t.Parallel()
	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"started":"2026-07-22 10:00:00"}`,
		`{"passed":false}`,
	}}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)

	start := time.Now()
	result, err := b.TestDevice(context.Background(), "AABBCCDD", 0.05, 0.01)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("TestDevice: %v", err)
	}
	if result.Passed {
		t.Fatalf("result=%+v, want Passed=false", result)
	}
	if !result.TimedOut {
		t.Fatalf("result=%+v, want TimedOut=true", result)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout test took %v, want well under the 2s test-suite budget", elapsed)
	}
}

// TestCcuTestDeviceDefaultsAppliedWhenZeroOrNegative verifies the
// maxWaitSecs<=0 / pollIntervalSecs<=0 fallback to 30s/2s does not panic
// or divide by zero — it exercises the branch via a context that is
// cancelled almost immediately so the test does not actually wait 2s.
func TestCcuTestDeviceDefaultsAppliedWhenZeroOrNegative(t *testing.T) {
	t.Parallel()
	runner := &multiScriptRunner{replies: []string{
		`{"success":true,"started":"2026-07-22 10:00:00"}`,
		`{"passed":false}`,
	}}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(runner)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	_, err := b.TestDevice(ctx, "AABBCCDD", 0, -1)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded (proving the 2s default poll interval is in effect), got %v", err)
	}
}

// ---------------------------------------------------------------------------
// TestDevice — CUxD / Homegear always ErrUnsupported (no ReGa surface)
// ---------------------------------------------------------------------------

func TestCuxdBackendTestDeviceUnsupported(t *testing.T) {
	t.Parallel()
	b := NewCuxdBackend(&fakeCaller{})
	_, err := b.TestDevice(context.Background(), "CUX0001", 1, 1)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestHomegearBackendTestDeviceUnsupported(t *testing.T) {
	t.Parallel()
	b := NewHomegearBackend(&fakeCaller{})
	_, err := b.TestDevice(context.Background(), "HG0001", 1, 1)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// PoweroffCCU
// ---------------------------------------------------------------------------

func TestCcuPoweroffCCUNoScriptRunner(t *testing.T) {
	t.Parallel()
	// The poweroff_ccu script is the only wire path (no JSON-RPC
	// equivalent), so without a ScriptRunner this must be ErrUnsupported.
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	_, err := b.PoweroffCCU(context.Background())
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuPoweroffCCUDispatch(t *testing.T) {
	t.Parallel()
	sr := &fakeScriptRunner{rawJSON: `{"success":true,"message":"CCU poweroff triggered"}`}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	ok, err := b.PoweroffCCU(context.Background())
	if err != nil {
		t.Fatalf("PoweroffCCU: %v", err)
	}
	if !ok {
		t.Fatal("ok should be true on success")
	}
	if sr.lastScript != hmenum.RegaScriptPoweroffCCU {
		t.Fatalf("script = %q, want poweroff_ccu", sr.lastScript)
	}
}

func TestCcuPoweroffCCUScriptError(t *testing.T) {
	t.Parallel()
	sr := &fakeScriptRunner{err: errors.New("rega down")}
	b := NewCcuBackend(&fakeCaller{}, &fakeCaller{})
	b.SetScriptRunner(sr)
	if _, err := b.PoweroffCCU(context.Background()); err == nil {
		t.Fatal("expected error when the ReGa script fails")
	}
}

// ---------------------------------------------------------------------------
// EnterSafeMode / EnterRecoveryMode
// ---------------------------------------------------------------------------

func TestCcuEnterSafeModeNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	if err := b.EnterSafeMode(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuEnterSafeModeDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: true}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.EnterSafeMode(context.Background()); err != nil {
		t.Fatalf("EnterSafeMode: %v", err)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "SafeMode.enter" {
		t.Fatalf("method=%s, want SafeMode.enter", method)
	}
}

// TestCcuEnterSafeModePropagatesError verifies that a JSON-RPC failure
// (e.g. the CCU rejects the call) surfaces to the caller unchanged.
func TestCcuEnterSafeModePropagatesError(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("ccu rejected safe mode")
	j := &fakeCaller{err: sentinel}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.EnterSafeMode(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("want sentinel error, got %v", err)
	}
}

func TestCcuEnterRecoveryModeNoJSON(t *testing.T) {
	t.Parallel()
	b := NewCcuBackend(&fakeCaller{}, nil)
	if err := b.EnterRecoveryMode(context.Background()); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
}

func TestCcuEnterRecoveryModeDispatch(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: true}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.EnterRecoveryMode(context.Background()); err != nil {
		t.Fatalf("EnterRecoveryMode: %v", err)
	}
	method, _, ok := loadArgs(j)
	if !ok || method != "RecoveryMode.enter" {
		t.Fatalf("method=%s, want RecoveryMode.enter", method)
	}
}

// TestCcuEnterRecoveryModePropagatesError verifies that a stock CCU3 (no
// RecoveryMode.enter method) fails loudly rather than silently doing
// nothing — a stock CCU3 has no such method.
func TestCcuEnterRecoveryModePropagatesError(t *testing.T) {
	t.Parallel()
	sentinel := errors.New("unknown method RecoveryMode.enter")
	j := &fakeCaller{err: sentinel}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.EnterRecoveryMode(context.Background()); !errors.Is(err, sentinel) {
		t.Fatalf("want sentinel error, got %v", err)
	}
}

// TestCcuEnterSafeModeAndRecoveryModeAreIndependentCalls verifies the two
// JSON-RPC methods never bleed into each other: a caller that wires only
// one of them must never accidentally trigger the other.
func TestCcuEnterSafeModeAndRecoveryModeAreIndependentCalls(t *testing.T) {
	t.Parallel()
	j := &fakeCaller{reply: true}
	b := NewCcuBackend(&fakeCaller{}, j)
	if err := b.EnterSafeMode(context.Background()); err != nil {
		t.Fatalf("EnterSafeMode: %v", err)
	}
	if method, _, _ := loadArgs(j); method != "SafeMode.enter" {
		t.Fatalf("after EnterSafeMode, method=%s, want SafeMode.enter", method)
	}
	if err := b.EnterRecoveryMode(context.Background()); err != nil {
		t.Fatalf("EnterRecoveryMode: %v", err)
	}
	if method, _, _ := loadArgs(j); method != "RecoveryMode.enter" {
		t.Fatalf("after EnterRecoveryMode, method=%s, want RecoveryMode.enter", method)
	}
}

// TestTextTheCCUMethodsCannotTakeIsRefusedUnsent verifies that a name with a
// backslash or a control character never reaches the CCU's own methods, which
// put it into a script.
func TestTextTheCCUMethodsCannotTakeIsRefusedUnsent(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for _, name := range []string{`a\b`, "a\nb"} {
		for method, call := range map[string]func(*CcuBackend) error{
			"RenameDevice":  func(b *CcuBackend) error { _, err := b.RenameDevice(ctx, 1, name); return err },
			"RenameChannel": func(b *CcuBackend) error { _, err := b.RenameChannel(ctx, 1, name); return err },
			"SetBool":       func(b *CcuBackend) error { return b.SetSystemVariable(ctx, name, true) },
			"SetMetadata":   func(b *CcuBackend) error { return b.SetInHeatingGroupMetadata(ctx, name, true) },
			"DeviceRegaID":  func(b *CcuBackend) error { _, err := b.DeviceRegaID(ctx, name); return err },
			"Get":           func(b *CcuBackend) error { _, err := b.GetSystemVariable(ctx, name); return err },
			"Delete":        func(b *CcuBackend) error { _, err := b.DeleteSystemVariable(ctx, name); return err },
			"CreateBool":    func(b *CcuBackend) error { _, err := b.CreateSystemVariableBool(ctx, name, true); return err },
			"CreateFloat":   func(b *CcuBackend) error { _, err := b.CreateSystemVariableFloat(ctx, name, 0, 1); return err },
			"CreateEnum": func(b *CcuBackend) error {
				_, err := b.CreateSystemVariableEnum(ctx, "ok", []string{"on", name})
				return err
			},
		} {
			j := &fakeCaller{}
			if err := call(NewCcuBackend(nil, j)); !errors.Is(err, hmerr.ErrUnencodableString) {
				t.Errorf("%s(%q) = %v, want ErrUnencodableString", method, name, err)
			}
			if _, _, sent := loadArgs(j); sent {
				t.Errorf("%s(%q) reached the CCU", method, name)
			}
		}
	}
}
