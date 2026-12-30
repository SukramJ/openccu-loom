// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Extended Operations implementations for CcuBackend — what goes beyond
// devices, paramsets and values: among others install mode, service/alarm
// messages, rooms, functions, renaming, inbox, programs, system variables,
// bulk device data, backup, reboot, and firmware trigger.

package backends

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/rega"
	"github.com/SukramJ/openccu-loom/internal/httpx"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// maxDownloadResponseSize bounds how much of a backup archive response body
// downloadBackup will buffer. Without a limit, a misbehaving proxy or
// compromised CCU could stream an unbounded response and exhaust process
// memory. 512 MiB is generous for a full CCU backup while still bounding
// worst-case memory use. Declared
// as a var rather than a const so tests can lower it to exercise the
// overflow path without generating a multi-hundred-MB fixture.
var maxDownloadResponseSize int64 = 512 * 1024 * 1024

// readLimitedResponse reads r up to limit+1 bytes and returns an error if
// the body exceeds limit, instead of buffering an unbounded amount of
// memory for a response of unknown size.
func readLimitedResponse(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d byte limit", limit)
	}
	return data, nil
}

// --- install mode -------------------------------------------------------

// GetInstallMode implements Operations. Returns the remaining seconds
// the CCU is in install (pairing) mode via JSON-RPC.
//
// Wire: Interface.getInstallMode, params: {interface: <this backend's
// interface>}. The `interface` argument is mandatory — the firmware
// declares ARGUMENTS {_session_id_ interface} and rejects a call without
// it as jsonrpc_error 402 "missing argument".
func (b *CcuBackend) GetInstallMode(ctx context.Context) (int, error) {
	if b.json == nil {
		return 0, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Interface.getInstallMode", map[string]any{
		"interface": string(b.ifaceType),
	})
	if err != nil {
		return 0, err
	}
	switch v := raw.(type) {
	case int:
		return v, nil
	case float64:
		return int(v), nil
	}
	return 0, nil
}

// SetInstallMode implements Operations. Enables or disables CCU pairing mode.
//
// HmIP-RF uses Interface.setInstallModeHMIP via JSON-RPC (named params).
// BidCos-RF uses setInstallMode via XML-RPC with positional arguments:
// (on, time, deviceAddress) when a device address is given, or
// (on, time, mode) otherwise. BidCos-Wired never gets here: its daemon has no
// such method and its devices are found with SearchDevices.
func (b *CcuBackend) SetInstallMode(ctx context.Context, on bool, duration, mode int, deviceAddress string) error {
	if b.ifaceType == hmenum.InterfaceHmIPRF {
		if b.json == nil {
			return ErrUnsupported
		}
		onStr := "false"
		if on {
			onStr = "true"
		}
		params := map[string]any{
			"interface":   string(b.ifaceType),
			"on":          onStr,
			"time":        duration,
			"installMode": "ALL",
			"address":     deviceAddress,
			"key":         "",
			"keymode":     "",
		}
		_, err := b.json.Call(ctx, "Interface.setInstallModeHMIP", params)
		return err
	}
	if b.xml == nil {
		return ErrUnsupported
	}
	if deviceAddress != "" {
		_, err := b.xml.Call(ctx, "setInstallMode", on, duration, deviceAddress)
		return err
	}
	_, err := b.xml.Call(ctx, "setInstallMode", on, duration, mode)
	return err
}

// SetInstallModeLocal implements Operations. Opens the HmIP pairing
// window in keyserver-less LOCAL mode: the CCU builds a one-device
// whitelist from SGTIN + device key and forwards it to the HmIP server
// as setInstallModeWithWhitelist. Every parameter key must be present
// on every call and the casing is part of the wire contract (`keymode`
// all-lowercase, `installMode` camelCase) — the CCU-side JSON-RPC
// wrapper dereferences all of them unconditionally.
func (b *CcuBackend) SetInstallModeLocal(ctx context.Context, duration int, sgtin, keyHex string) error {
	if b.ifaceType != hmenum.InterfaceHmIPRF || b.json == nil {
		return ErrUnsupported
	}
	params := map[string]any{
		"interface":   string(b.ifaceType),
		"on":          "true",
		"time":        duration,
		"installMode": "LOCAL",
		"address":     sgtin,
		"key":         keyHex,
		"keymode":     "LOCAL",
	}
	_, err := b.json.Call(ctx, "Interface.setInstallModeHMIP", params)
	return err
}

// comTestTimeLayout is the layout the CCU renders LastTestCompletedTime() in.
// It is settled by the firmware's own formatter, not by system.Date: ReGa
// TimeStamp.fn::TimeStampToString3 slices the value at fixed character offsets
// 0/4, 5/2, 8/2, 11/2, 14/2, 17/2, which can only be "YYYY-MM-DD HH:MM:SS",
// and no step in that chain applies an offset. The value is therefore CCU-local
// wall clock with no zone — see [CcuBackend.SetCCUTimezone].
const comTestTimeLayout = "2006-01-02 15:04:05"

type comTestStart struct {
	Success bool   `json:"success"`
	Started string `json:"started"`
	Error   string `json:"error"`
}

type comTestPoll struct {
	Passed    bool   `json:"passed"`
	Completed string `json:"completed"`
}

// TestDevice implements Operations. Starts the CCU's per-device
// communication test (ReGa DevStartComTest) and polls until the device's
// last-completed-test time advances past the start, or the window
// elapses.
func (b *CcuBackend) TestDevice(ctx context.Context, address string, maxWaitSecs, pollIntervalSecs float64) (hmapi.CommunicationTestResult, error) {
	if b.rega == nil {
		return hmapi.CommunicationTestResult{}, ErrUnsupported
	}
	if maxWaitSecs <= 0 {
		maxWaitSecs = 30
	}
	if pollIntervalSecs <= 0 {
		pollIntervalSecs = 2
	}

	var start comTestStart
	if err := b.rega.RunJSON(ctx, hmenum.RegaScriptStartComTest, map[string]string{"address": address}, &start); err != nil {
		return hmapi.CommunicationTestResult{}, fmt.Errorf("ccu.TestDevice: start: %w", err)
	}
	if !start.Success {
		msg := start.Error
		if msg == "" {
			msg = "communication test start failed"
		}
		return hmapi.CommunicationTestResult{}, fmt.Errorf("ccu.TestDevice: %s", msg)
	}
	startedAt := time.Now()

	deadline := time.Now().Add(time.Duration(maxWaitSecs * float64(time.Second)))
	ticker := time.NewTicker(time.Duration(pollIntervalSecs * float64(time.Second)))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return hmapi.CommunicationTestResult{}, ctx.Err()
		case <-ticker.C:
		}
		var poll comTestPoll
		if err := b.rega.RunJSON(ctx, hmenum.RegaScriptPollComTest,
			map[string]string{"address": address, "started": start.Started}, &poll); err != nil {
			return hmapi.CommunicationTestResult{}, fmt.Errorf("ccu.TestDevice: poll: %w", err)
		}
		if poll.Passed {
			completedAt := startedAt
			if t, perr := time.ParseInLocation(comTestTimeLayout, poll.Completed, b.ccuLocation()); perr == nil {
				completedAt = t
			}
			return hmapi.CommunicationTestResult{
				Passed:      true,
				StartedAt:   startedAt,
				CompletedAt: completedAt,
				DurationMs:  time.Since(startedAt).Milliseconds(),
			}, nil
		}
		if !time.Now().Before(deadline) {
			return hmapi.CommunicationTestResult{
				Passed:     false,
				StartedAt:  startedAt,
				DurationMs: time.Since(startedAt).Milliseconds(),
				TimedOut:   true,
			}, nil
		}
	}
}

// --- service / alarm messages -------------------------------------------

// GetServiceMessages implements Operations. Returns all active service
// messages from the CCU via the get_service_messages ReGa script.
//
// When a ScriptRunner is wired in (via [CcuBackend.SetScriptRunner]), the
// call goes through the ReGa engine; without it the backend returns
// [ErrUnsupported]. The messageType filter is applied client-side because
// the script returns all messages unconditionally.
//
// Human-readable fields (name, device_name, and each rooms / functions entry)
// arrive percent-encoded Latin-1 and are passed through UNDECODED. Decoding
// them here would need the canonical ReGa decoder, which is not reachable
// from this package; a plain url.QueryUnescape is not a substitute, because
// it turns an umlaut into an invalid UTF-8 byte that every north-bound
// encoder then replaces with U+FFFD. Callers must decode before display.
// The live hub path reads the same script through the schema in
// internal/client/rega and does apply that decode; the two field sets are
// pinned to each other by a test in this package.
func (b *CcuBackend) GetServiceMessages(ctx context.Context, messageType string) ([]map[string]any, error) {
	if b.rega != nil {
		type svcMsg struct {
			ID            string   `json:"id"`
			Name          string   `json:"name"`
			Timestamp     int64    `json:"timestamp"`
			Type          int      `json:"type"`
			Address       string   `json:"address"`
			DeviceName    string   `json:"device_name"`
			LastTimestamp int64    `json:"last_timestamp"`
			Counter       int      `json:"counter"`
			Rooms         []string `json:"rooms"`
			Functions     []string `json:"functions"`
			Quittable     bool     `json:"quittable"`
			Value         string   `json:"value"`
			ValueText     string   `json:"value_text"`
		}
		var msgs []svcMsg
		if err := b.rega.RunJSON(ctx, hmenum.RegaScriptGetServiceMessages, nil, &msgs); err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(msgs))
		for i := range msgs {
			m := &msgs[i]
			if messageType != "" && strconv.Itoa(m.Type) != messageType {
				continue
			}
			out = append(out, map[string]any{
				"id":             m.ID,
				"name":           m.Name,
				"timestamp":      m.Timestamp,
				"type":           m.Type,
				"address":        m.Address,
				"device_name":    m.DeviceName,
				"last_timestamp": m.LastTimestamp,
				"counter":        m.Counter,
				"rooms":          m.Rooms,
				"functions":      m.Functions,
				"quittable":      m.Quittable,
				"value":          m.Value,
				"value_text":     m.ValueText,
			})
		}
		return out, nil
	}
	return nil, ErrUnsupported
}

// SuppressServiceMessage implements Operations. Suppresses or
// unsuppresses a service message for a channel via JSON-RPC.
//
// Wire: Interface.suppressServiceMessages, params: {interface, channelAddress,
// parameterId, suppress}.
func (b *CcuBackend) SuppressServiceMessage(ctx context.Context, channelAddress, parameterID string, suppress bool) error {
	if b.json == nil {
		return ErrUnsupported
	}
	_, err := b.json.Call(ctx, "Interface.suppressServiceMessages", map[string]any{
		"interface":      string(b.ifaceType),
		"channelAddress": channelAddress,
		"parameterId":    parameterID,
		"suppress":       suppress,
	})
	return err
}

// GetAlarmMessages implements Operations. Returns all active alarm messages
// from the CCU via the get_alarm_messages ReGa script — the reference stack
// reads alarms the same way; there is no JSON-RPC alarm method on the CCU.
// Without a ScriptRunner alarm messages are unavailable.
//
// The name and description fields arrive percent-encoded Latin-1 and are
// passed through UNDECODED — see [CcuBackend.GetServiceMessages] for why the
// decode does not happen here and what callers owe.
func (b *CcuBackend) GetAlarmMessages(ctx context.Context) ([]map[string]any, error) {
	if b.rega == nil {
		return nil, ErrUnsupported
	}
	type alarmMsg struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Description   string `json:"description"`
		Timestamp     int64  `json:"timestamp"`
		LastTimestamp int64  `json:"last_timestamp"`
		Counter       int    `json:"counter"`
	}
	var msgs []alarmMsg
	if err := b.rega.RunJSON(ctx, hmenum.RegaScriptGetAlarmMessages, nil, &msgs); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(msgs))
	for i := range msgs {
		m := &msgs[i]
		out = append(out, map[string]any{
			"id":             m.ID,
			"name":           m.Name,
			"description":    m.Description,
			"timestamp":      m.Timestamp,
			"last_timestamp": m.LastTimestamp,
			"counter":        m.Counter,
		})
	}
	return out, nil
}

// --- BidCos interfaces --------------------------------------------------

// ListBidcosInterfaces returns the BidCos gateways attached to the named
// interface together with their radio-utilisation state. It is a
// read-only JSON-RPC query and generates no radio traffic. Each returned
// map carries the CCU-defined keys "address", "description", "dutyCycle",
// "isConnected", "isDefault", "fwVersion", and "type".
//
// Wire: Interface.listBidcosInterfaces, params: {interface: iface}.
func (b *CcuBackend) ListBidcosInterfaces(ctx context.Context, iface string) ([]map[string]any, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Interface.listBidcosInterfaces", map[string]any{"interface": iface})
	if err != nil {
		return nil, err
	}
	return toSliceOfMaps(raw, "ListBidcosInterfaces")
}

// --- rooms / functions --------------------------------------------------

// GetAllRooms implements Operations. Returns a map of roomName →
// []channelISEID via JSON-RPC (Room.getAll).
func (b *CcuBackend) GetAllRooms(ctx context.Context) (map[string][]string, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Room.getAll")
	if err != nil {
		return nil, err
	}
	return extractGroupMap(raw, "GetAllRooms")
}

// GetAllFunctions implements Operations. Returns a map of functionName →
// []channelISEID via JSON-RPC (Subsection.getAll).
func (b *CcuBackend) GetAllFunctions(ctx context.Context) (map[string][]string, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Subsection.getAll")
	if err != nil {
		return nil, err
	}
	return extractGroupMap(raw, "GetAllFunctions")
}

// extractGroupMap converts the CCU's Room/Subsection response into a
// map of name → channel ISE-IDs.
//
// The firmware emits the member channels under "channelIds" and the entries
// are ReGa ISE-IDs, not channel addresses (room/getall.tcl and
// subsection/getall.tcl both build `"channelIds":[…]` from the room's
// channel objects). Mapping an ISE-ID to an address needs a second ReGa
// lookup, so this function returns what the CCU gives.
func extractGroupMap(raw any, method string) (map[string][]string, error) {
	list, err := toSliceOfMaps(raw, method)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(list))
	for _, item := range list {
		name, _ := item["name"].(string)
		if name == "" {
			continue
		}
		if channels, ok := item["channelIds"].([]any); ok {
			for _, ch := range channels {
				if id, ok := ch.(string); ok && id != "" {
					out[name] = append(out[name], id)
				}
			}
		}
	}
	return out, nil
}

// --- renaming -----------------------------------------------------------

// RenameDevice implements Operations. Renames a CCU device identified
// by ISE-ID via JSON-RPC.
func (b *CcuBackend) RenameDevice(ctx context.Context, iseID int, newName string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	if err := rega.CheckMethodText(newName); err != nil {
		return false, err
	}
	_, err := b.json.Call(ctx, "Device.setName", map[string]any{
		"id":   strconv.Itoa(iseID),
		"name": newName,
	})
	return err == nil, err
}

// RenameChannel implements Operations. Renames a CCU channel identified
// by ISE-ID via JSON-RPC.
func (b *CcuBackend) RenameChannel(ctx context.Context, iseID int, newName string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	if err := rega.CheckMethodText(newName); err != nil {
		return false, err
	}
	_, err := b.json.Call(ctx, "Channel.setName", map[string]any{
		"id":   strconv.Itoa(iseID),
		"name": newName,
	})
	return err == nil, err
}

// --- inbox --------------------------------------------------------------

// AcceptDeviceInInbox implements Operations. Accepts a discovered device
// from the CCU pairing inbox.
//
// When a ScriptRunner is wired in (via [CcuBackend.SetScriptRunner]), the
// operation runs the accept_device_in_inbox ReGa script. Without a
// ScriptRunner the backend returns [ErrUnsupported].
func (b *CcuBackend) AcceptDeviceInInbox(ctx context.Context, deviceAddress string) (bool, error) {
	if b.rega != nil {
		var resp struct {
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		if err := b.rega.RunJSON(ctx, hmenum.RegaScriptAcceptDeviceInInbox,
			map[string]string{"device_address": deviceAddress}, &resp); err != nil {
			return false, err
		}
		if !resp.Success && resp.Error != "" {
			return false, fmt.Errorf("ccu.AcceptDeviceInInbox(%s): %s", deviceAddress, resp.Error)
		}
		return resp.Success, nil
	}
	return false, ErrUnsupported
}

// --- programs -----------------------------------------------------------

// ExecuteProgram implements Operations. Triggers a CCU program by ISE-ID
// via JSON-RPC.
func (b *CcuBackend) ExecuteProgram(ctx context.Context, iseID string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	_, err := b.json.Call(ctx, "Program.execute", map[string]any{
		"id": iseID,
	})
	return err == nil, err
}

// --- system variables ---------------------------------------------------

// GetSystemVariable implements Operations. Returns the value of a
// single system variable by name via JSON-RPC.
func (b *CcuBackend) GetSystemVariable(ctx context.Context, name string) (any, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	if err := rega.CheckMethodText(name); err != nil {
		return nil, err
	}
	raw, err := b.json.Call(ctx, "SysVar.getValueByName", map[string]any{
		"name": name,
	})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// GetAllSystemVariables implements Operations. Returns all CCU system
// variables as raw maps via JSON-RPC.
func (b *CcuBackend) GetAllSystemVariables(ctx context.Context) ([]map[string]any, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "SysVar.getAll")
	if err != nil {
		return nil, err
	}
	return toSliceOfMaps(raw, "GetAllSystemVariables")
}

// GetHeatingGroupList implements the heating-group read capability.
// It calls CCU.getHeatingGroupList, which returns the raw contents of
// the CCU's /etc/config/groups.gson as a JSON string (or the sentinel
// "-1" when the file is absent). The string is returned verbatim; the
// caller parses it via internal/model/group.ParseGroupList.
func (b *CcuBackend) GetHeatingGroupList(ctx context.Context) (string, error) {
	if b.json == nil {
		return "", ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "CCU.getHeatingGroupList")
	if err != nil {
		return "", err
	}
	s, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("GetHeatingGroupList: unexpected result type %T", raw)
	}
	return s, nil
}

// --- bulk device data ---------------------------------------------------

// GetAllDeviceData implements Operations. Fetches all current data-point
// values for all devices on the interface, keyed channelAddress → parameter
// → value. Both branches below produce that one grammar; it is the shape the
// wrapping call documents, and a caller that has to ask which branch answered
// has no contract at all.
//
// When a ScriptRunner is wired in (via [CcuBackend.SetScriptRunner]), the
// operation runs the fetch_all_device_data ReGa script, which requires the
// interface name as a parameter. Without a ScriptRunner the backend
// returns [ErrUnsupported].
//
// Values are returned as the script emits them. String-valued data points
// arrive percent-encoded (fetch_all_device_data.fn writes
// `oDP.Value().UriEncode()` for value type 20) and are NOT decoded here: the
// decode is Latin-1-aware, a plain unescape corrupts every umlaut
// irreversibly, and the one implementation of it is not reachable from this
// package. Callers must decode string values through the canonical ReGa
// decoder before seeding them anywhere. Exporting that decoder into a package
// both readers can import is what would let this method finish the job.
func (b *CcuBackend) GetAllDeviceData(ctx context.Context) (map[string]map[string]any, error) {
	if b.rega != nil {
		// The script returns one flat object whose keys are the data point's
		// full ReGa name, UriEncoded (`oDP.Name().UriEncode()` in
		// internal/client/rega/scripts/fetch_all_device_data.fn) — three
		// dot-separated components, "<interface>.<channelAddress>.<PARAM>".
		// Unescaping before the split is what makes it irrelevant whether
		// UriEncode escapes the channel separator ':', which no source here
		// states.
		var flat map[string]any
		if err := b.rega.RunJSON(ctx, hmenum.RegaScriptFetchAllDeviceData,
			map[string]string{"interface": string(b.ifaceType)}, &flat); err != nil {
			return nil, err
		}
		out := make(map[string]map[string]any, len(flat))
		for rawKey, v := range flat {
			key, err := url.QueryUnescape(rawKey)
			if err != nil {
				continue
			}
			parts := strings.SplitN(key, ".", 3)
			if len(parts) != 3 {
				continue
			}
			channelAddress, parameter := parts[1], parts[2]
			if channelAddress == "" || parameter == "" {
				continue
			}
			params, ok := out[channelAddress]
			if !ok {
				params = make(map[string]any, 4)
				out[channelAddress] = params
			}
			params[parameter] = v
		}
		return out, nil
	}
	return nil, ErrUnsupported
}

// GetDeviceDetails implements Operations. Returns name / ISE-ID /
// interface details for all devices via JSON-RPC. addresses is ignored
// for the CCU backend (CCU returns all at once).
func (b *CcuBackend) GetDeviceDetails(ctx context.Context, _ []string) ([]map[string]any, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Device.listAllDetail")
	if err != nil {
		return nil, err
	}
	return toSliceOfMaps(raw, "GetDeviceDetails")
}

// GetDeviceDescription implements Operations. Returns the raw device
// description for a single address via XML-RPC.
func (b *CcuBackend) GetDeviceDescription(ctx context.Context, address string) (map[string]any, error) {
	return getDeviceDescriptionViaCaller(ctx, b.xml, "ccu", address)
}

// --- backup -------------------------------------------------------------

// CreateBackupAndDownload implements Operations. It downloads a `.sbk`
// archive over HTTP from the CCU's cp_security.cgi maintenance endpoint,
// which builds the archive on the fly, and returns the raw bytes.
// A positive maxWaitTime bounds the whole exchange in seconds; zero or
// negative leaves the bound to the caller's context and the HTTP client,
// which is what every production caller wants — its own deadline is the
// budget for the backup, and a second, shorter one here would abort a run
// the caller still had time for. pollInterval is accepted for interface
// compatibility and unused.
//
// There is deliberately no `create_backup_start` / `create_backup_status`
// prelude. The CGI builds the archive itself within the one request and
// serves what it built: the stock WebUI packs `/usr/local` directly (occu
// WebUI/www/config/backup.tcl, proc create_backup), OpenCCU runs its own
// /bin/createBackup.sh first (OpenCCU-Base
// src/webui/www/config/backup.tcl:24-56). An archive staged beforehand is
// never served, so a prelude would pack the CCU's whole state twice, spend
// the caller's timeout budget on the half that is discarded, and depend on a
// helper script only OpenCCU ships.
//
// Requires the plain-HTTP transport (SetHTTPTransport). The
// ReGa scripts stay in the catalogue for the hub's own trigger/status
// commands, which run the CCU's own backup tool and report what it
// produced; that flow now removes its archive once it has read its name and
// size, so it no longer leaves one behind either.
func (b *CcuBackend) CreateBackupAndDownload(ctx context.Context, maxWaitTime, _ float64) ([]byte, error) {
	if b.baseURL == "" || b.sessionIDFn == nil {
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: HTTP download transport not wired: %w", ErrUnsupported)
	}
	if maxWaitTime > 0 {
		// The CGI answers only once the archive is complete, so the deadline
		// has to cover the build, not just the transfer.
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(maxWaitTime*float64(time.Second)))
		defer cancel()
	}
	return b.downloadBackup(ctx)
}

// downloadBackup fetches a freshly created backup archive from the CCU's
// cp_security.cgi maintenance endpoint. The CGI both creates and streams the
// archive in one GET. It authenticates by session id wrapped in `@` symbols
// (sid=@SESSION_ID@).
//
// Critically, the CGI answers an unauthenticated request with HTTP 200 + an
// HTML login page (not a 401), so a stale session would otherwise be saved as
// a bogus "backup". To avoid that we force a fresh login first and reject any
// non-archive response.
func (b *CcuBackend) downloadBackup(ctx context.Context) ([]byte, error) {
	sid, err := b.backupSessionID(ctx)
	if err != nil {
		return nil, err
	}
	if sid == "" {
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: no active JSON-RPC session: %w", ErrUnsupported)
	}

	// The session delimiter @ stays literal (the CGI matches sid=@SID@
	// verbatim); url.Values.Encode would percent-encode it.
	downloadURL := strings.TrimRight(b.baseURL, "/") +
		"/config/cp_security.cgi?sid=@" + sid + "@&action=create_backup"

	hc := b.httpClient
	if hc == nil {
		hc = httpx.NewClient(firmwareDownloadTimeout)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: build download request: %w", err)
	}

	resp, err := hc.Do(req)
	if err != nil {
		// The URL in the error carries the session id.
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: download: %w", httpx.WithoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: CCU returned HTTP %d", resp.StatusCode)
	}

	content, err := readLimitedResponse(resp.Body, maxDownloadResponseSize)
	if err != nil {
		return nil, fmt.Errorf("ccu.CreateBackupAndDownload: read archive: %w", err)
	}
	// An empty body or an HTML page means the CGI rejected the session (it
	// returns the login page under HTTP 200 instead of a 401). Treat both as
	// a failure rather than persisting a worthless 0-byte / HTML "backup".
	if len(content) == 0 {
		return nil, errors.New("ccu.CreateBackupAndDownload: empty archive (session rejected by cp_security.cgi)")
	}
	if looksLikeHTML(content) {
		return nil, errors.New("ccu.CreateBackupAndDownload: CCU returned an HTML page, not an archive (session rejected)")
	}
	return content, nil
}

// backupSessionID returns a session id for the backup download, preferring a
// freshly renewed session (sessionRenewFn) over the current one (sessionIDFn).
func (b *CcuBackend) backupSessionID(ctx context.Context) (string, error) {
	if b.sessionRenewFn != nil {
		sid, err := b.sessionRenewFn(ctx)
		if err != nil {
			return "", fmt.Errorf("ccu.CreateBackupAndDownload: renew session: %w", err)
		}
		return sid, nil
	}
	if b.sessionIDFn != nil {
		return b.sessionIDFn(), nil
	}
	return "", nil
}

// looksLikeHTML reports whether data begins with an HTML/XML document marker,
// after skipping leading whitespace. Used to detect the CCU login page the
// maintenance CGI serves under HTTP 200 when the session is invalid.
func looksLikeHTML(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	for _, prefix := range [][]byte{[]byte("<!DOCTYPE"), []byte("<!doctype"), []byte("<html"), []byte("<HTML"), []byte("<?xml")} {
		if bytes.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// --- trigger firmware update -------------------------------------------

// TriggerFirmwareUpdate implements Operations. Triggers a CCU software
// update.
//
// When a ScriptRunner is wired in (via [CcuBackend.SetScriptRunner]), the
// operation runs the trigger_firmware_update ReGa script, which calls the
// CCU's checkFirmwareUpdate.sh with -a -r flags (apply + reboot).
// Without a ScriptRunner the backend returns [ErrUnsupported].
func (b *CcuBackend) TriggerFirmwareUpdate(ctx context.Context) (bool, error) {
	if b.rega != nil {
		var resp struct {
			Success         bool   `json:"success"`
			ScriptAvailable bool   `json:"script_available"`
			Message         string `json:"message"`
		}
		if err := b.rega.RunJSON(ctx, hmenum.RegaScriptTriggerFirmwareUpdate, nil, &resp); err != nil {
			return false, err
		}
		return resp.Success, nil
	}
	return false, ErrUnsupported
}

// --- reboot CCU --------------------------------------------------------

// RebootCCU reboots the CCU. It runs the reboot_ccu ReGa script, which
// persists runtime state (system.Save) and then triggers /sbin/reboot in
// the background. Requires a wired ScriptRunner (via
// [CcuBackend.SetScriptRunner]); without one it returns [ErrUnsupported]
// because no JSON-RPC method plainly reboots the box; the two that restart
// it enter the safe or the recovery mode.
//
// Modelled on [CcuBackend.TriggerFirmwareUpdate].
func (b *CcuBackend) RebootCCU(ctx context.Context) (bool, error) {
	if b.rega == nil {
		return false, ErrUnsupported
	}
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := b.rega.RunJSON(ctx, hmenum.RegaScriptRebootCCU, nil, &resp); err != nil {
		return false, err
	}
	return resp.Success, nil
}

// SetCCUPosition writes the CCU's astro reference position in decimal
// degrees via the set_ccu_position ReGa script. Backends without a ReGa
// runner (CUxD, Homegear) report [ErrUnsupported]: the position lives in
// ReGa, not on the wire.
//
// It returns no values because the runner already compares the script's
// read-back against what was sent and fails on a mismatch - a successful
// return means the CCU holds exactly the requested position.
func (b *CcuBackend) SetCCUPosition(ctx context.Context, longitude, latitude float64) error {
	if b.rega == nil {
		return ErrUnsupported
	}
	// ScriptRunner is deliberately a thin transport seam (Run/RunJSON), so
	// the position semantics stay in the ReGa runner and are reached
	// through this narrow assertion rather than by widening that seam with
	// a domain method every other backend would have to carry.
	pw, ok := b.rega.(interface {
		SetPosition(ctx context.Context, longitude, latitude float64) (float64, float64, error)
	})
	if !ok {
		return ErrUnsupported
	}
	_, _, err := pw.SetPosition(ctx, longitude, latitude)
	return err
}

// PoweroffCCU shuts the CCU host down via the poweroff_ccu ReGa script.
// Nothing brings it back: the readiness gate holds the central in
// "waiting for CCU" until someone powers it on again.
func (b *CcuBackend) PoweroffCCU(ctx context.Context) (bool, error) {
	if b.rega == nil {
		return false, ErrUnsupported
	}
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := b.rega.RunJSON(ctx, hmenum.RegaScriptPoweroffCCU, nil, &resp); err != nil {
		return false, err
	}
	return resp.Success, nil
}

// EnterSafeMode restarts the CCU into its safe mode, where the ReGa logic
// layer stays down so a broken configuration can be repaired.
//
// EnterRecoveryMode restarts it into the separate recovery system.
//
// Both go through JSON-RPC and answer alike: the CCU sets a flag file and
// persists the ReGa object model, schedules a reboot two seconds out, then
// answers `true` — so the response arrives normally and neither call
// needs a connection error treated as success (OpenCCU-Base
// src/webui/www/api/methods/{safemode,recoverymode}/enter.tcl). Recovery
// mode is an OpenCCU feature: a container install refuses it with an error,
// and a stock CCU3 has no such method. Both must fail loudly rather than
// silently doing nothing.
func (b *CcuBackend) EnterSafeMode(ctx context.Context) error {
	if b.json == nil {
		return ErrUnsupported
	}
	_, err := b.json.Call(ctx, "SafeMode.enter")
	return err
}

// EnterRecoveryMode restarts the CCU into its recovery system. See
// [CcuBackend.EnterSafeMode] for the shared wire behaviour.
func (b *CcuBackend) EnterRecoveryMode(ctx context.Context) error {
	if b.json == nil {
		return ErrUnsupported
	}
	_, err := b.json.Call(ctx, "RecoveryMode.enter")
	return err
}

// --- system variable deletion ------------------------------------------

// DeleteSystemVariable implements Operations. Deletes a CCU system variable
// by name via JSON-RPC.
//
// Wire: SysVar.deleteSysVarByName, params: {name}.
func (b *CcuBackend) DeleteSystemVariable(ctx context.Context, name string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	if err := rega.CheckMethodText(name); err != nil {
		return false, err
	}
	_, err := b.json.Call(ctx, "SysVar.deleteSysVarByName", map[string]any{"name": name})
	return err == nil, err
}

// --- ISE-ID lookup ----------------------------------------------------

// GetIseIDByAddress implements Operations. Resolves a device or channel
// address to its ReGa ISE-ID from Device.listAllDetail, which reports every
// device's and every channel's id next to its address.
//
// It does not ask the CCU to resolve the address: the JSON-RPC API exposes
// no address→ise-id lookup. Interface.getIseIDByAddress is absent from the
// CCU's method directory and answers "method not found" for every address,
// and Device.getReGaIDByAddress covers device addresses only (it reports
// "noDeviceFound" for a channel address). The device- and channel-rename
// path resolves through here, so an unresolvable address means no rename
// ever reaches the CCU.
//
// A missing address yields (0, nil) — the caller distinguishes "not found"
// from a transport failure by the error, and reports a non-positive id as
// an unknown address.
//
// Wire: Device.listAllDetail, no params.
func (b *CcuBackend) GetIseIDByAddress(ctx context.Context, address string) (int, error) {
	ids, err := b.GetIseIDsByAddresses(ctx, []string{address})
	if err != nil {
		return 0, fmt.Errorf("resolve ise id for %s: %w", address, err)
	}
	return ids[address], nil
}

// GetIseIDsByAddresses resolves several device and / or channel addresses
// to their ReGa ISE-IDs in a single Device.listAllDetail round trip.
//
// The listing is the whole CCU inventory and carries every address in it,
// so resolving n addresses one at a time means fetching that same
// inventory n times. Renaming a device along with its channels is exactly
// that shape: a 13-channel device cost 14 full listings.
//
// Addresses the CCU does not list are absent from the map rather than
// present with a zero id, so the caller tells "unknown address" from "the
// CCU answered 0" without a second convention.
//
// Wire: Device.listAllDetail, no params.
func (b *CcuBackend) GetIseIDsByAddresses(ctx context.Context, addresses []string) (map[string]int, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	out := make(map[string]int, len(addresses))
	if len(addresses) == 0 {
		return out, nil
	}
	wanted := make(map[string]struct{}, len(addresses))
	for _, address := range addresses {
		wanted[address] = struct{}{}
	}
	raw, err := b.json.Call(ctx, "Device.listAllDetail")
	if err != nil {
		return nil, err
	}
	devices, ok := raw.([]any)
	if !ok {
		return nil, fmt.Errorf("list device details: unexpected result type %T", raw)
	}
	for _, entry := range devices {
		device, isMap := entry.(map[string]any)
		if !isMap {
			continue
		}
		collectDetailEntryISEID(device, wanted, out)
		channels, _ := device["channels"].([]any)
		for _, channelEntry := range channels {
			channel, isMap := channelEntry.(map[string]any)
			if !isMap {
				continue
			}
			collectDetailEntryISEID(channel, wanted, out)
		}
	}
	return out, nil
}

// collectDetailEntryISEID records one Device.listAllDetail entry's id in
// out when its address is one of the wanted ones.
func collectDetailEntryISEID(entry map[string]any, wanted map[string]struct{}, out map[string]int) {
	address, _ := entry["address"].(string)
	if _, want := wanted[address]; !want {
		return
	}
	if id, found := detailEntryISEID(entry, address); found {
		out[address] = id
	}
}

// detailEntryISEID reports the numeric id of one Device.listAllDetail entry
// when its address matches. The CCU transports both fields as strings, but
// a JSON number decodes to float64, so both shapes are accepted.
func detailEntryISEID(entry map[string]any, address string) (int, bool) {
	if addr, _ := entry["address"].(string); addr != address {
		return 0, false
	}
	switch v := entry["id"].(type) {
	case string:
		id, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, false
		}
		return id, true
	case float64:
		return int(v), true
	case int:
		return v, true
	}
	return 0, false
}

// --- link info ---------------------------------------------------------

// GetLinkInfo implements Operations. Returns the name and description
// of the direct link between senderAddress and receiverAddress on iface
// via JSON-RPC.
//
// Wire: Interface.getLinkInfo, params: {interface, senderAddress,
// receiverAddress}.
func (b *CcuBackend) GetLinkInfo(ctx context.Context, iface, senderAddress, receiverAddress string) (map[string]any, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Interface.getLinkInfo", map[string]any{
		"interface":       iface,
		"senderAddress":   senderAddress,
		"receiverAddress": receiverAddress,
	})
	if err != nil {
		return nil, err
	}
	m, _ := raw.(map[string]any)
	return m, nil
}

// SetLinkInfo implements Operations. Sets the name and description of a
// direct link via JSON-RPC.
//
// Wire: Interface.setLinkInfo, params: {interface, sender, receiver, name,
// description} — the SHORT address keys, which is what the CCU declares for
// this method and not what it declares for getLinkInfo. See
// [sukramj.dev/go-hmrpc/jsonrpc.Client.SetLinkInfo]
// for the firmware citation and why this diverges from the reference.
func (b *CcuBackend) SetLinkInfo(ctx context.Context, iface, senderAddress, receiverAddress, name, description string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	_, err := b.json.Call(ctx, "Interface.setLinkInfo", map[string]any{
		"interface":   iface,
		"sender":      senderAddress,
		"receiver":    receiverAddress,
		"name":        name,
		"description": description,
	})
	return err == nil, err
}

// --- suppressed service messages ---------------------------------------

// GetSuppressedServiceMessages implements Operations. Returns the list of
// currently suppressed service message parameter IDs for channelAddress on
// iface via JSON-RPC.
//
// Wire: Interface.getSuppressedServiceMessages, params: {interface,
// channelAddress}.
//
// The CCU renders the array as text and then JSON-encodes that text a
// second time, so the result arrives as a STRING carrying the array
// (`"[]"`, `"[\"LOW_BAT\"]"`) rather than as an array. Both shapes are
// accepted; a shape that is neither is an error, never an empty list.
// The reconciler in [hub.ServiceMessages.Suppressed] reads an empty list
// as "the CCU no longer suppresses anything on this channel" and drops
// every parameter-scoped record, while an error leaves them in place —
// so a decode failure that answers `nil, nil` erases the operator's
// suppression view instead of degrading it.
func (b *CcuBackend) GetSuppressedServiceMessages(ctx context.Context, iface, channelAddress string) ([]string, error) {
	if b.json == nil {
		return nil, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Interface.getSuppressedServiceMessages", map[string]any{
		"interface":      iface,
		"channelAddress": channelAddress,
	})
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	list, ok := raw.([]any)
	if !ok {
		encoded, isString := raw.(string)
		if !isString {
			return nil, fmt.Errorf("suppressed service messages for %s: unexpected result type %T", channelAddress, raw)
		}
		if err := json.Unmarshal([]byte(encoded), &list); err != nil {
			return nil, fmt.Errorf("suppressed service messages for %s: decode %q: %w", channelAddress, encoded, err)
		}
	}
	out := make([]string, 0, len(list))
	for _, entry := range list {
		if s, ok := entry.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// --- programs ----------------------------------------------------------

// HasProgramIDs implements Operations. Reports whether the CCU program
// identified by iseID exists via JSON-RPC.
//
// Wire: Program.get, params: {id}. That is the firmware's per-program
// getter (ARGUMENTS {_session_id_ id}); the CCU's method table has no
// per-id variant under any other name.
func (b *CcuBackend) HasProgramIDs(ctx context.Context, iseID string) (bool, error) {
	if b.json == nil {
		return false, ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "Program.get", map[string]any{"id": iseID})
	if err != nil {
		return false, nil //nolint:nilerr // not found → false, nil
	}
	return raw != nil, nil
}

// --- firmware download (JSON-RPC) -----------------------------------------

// DownloadFirmware implements Operations. Asks the CCU to fetch the newest
// firmware for itself, via the JSON-RPC method CCU.downloadFirmware. Returns
// [ErrUnsupported] when no JSON-RPC caller is wired.
//
// The operation takes no target: the CCU chooses the image and where it
// stores it. OpenCCU fetches its latest release for the box's platform and
// stores it at /usr/local/tmp/firmwareUpdateFile (OpenCCU-Base
// www/api/methods/ccu/downloadFirmware.tcl). Which path another CCU firmware
// uses is not verified, so no answer of this method names one.
//
// Two properties of the CCU-side method shape this implementation:
//
//   - It answers with a JSON boolean, and false is a real failure: there is
//     no image for the box, or the transfer failed. A successful transport
//     exchange is therefore not a successful download, and the result is
//     checked here.
//   - Downloading is not installing. The CCU's own WebUI follows a true
//     result with a second, separate step. This method deliberately stops
//     after the download; [CcuBackend.TriggerFirmwareUpdate] is the install.
func (b *CcuBackend) DownloadFirmware(ctx context.Context) error {
	if b.json == nil {
		return ErrUnsupported
	}
	raw, err := b.json.Call(ctx, "CCU.downloadFirmware")
	if err != nil {
		return fmt.Errorf("ccu.DownloadFirmware: %w", err)
	}
	ok, isBool := raw.(bool)
	if !isBool {
		return fmt.Errorf("ccu.DownloadFirmware: CCU answered %T, want a boolean result", raw)
	}
	if !ok {
		return errors.New("ccu.DownloadFirmware: the CCU reported the download failed " +
			"(it could not determine an image for this system, or the transfer failed)")
	}
	return nil
}
