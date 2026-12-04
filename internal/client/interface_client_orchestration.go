// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

// Package client provides IC-level orchestration methods: SetValue, PutParamset,
// fetch helpers, bulk-data discovery, and IC-level wrappers for backend
// operations (service messages, install mode, rooms, functions, etc.).
//
// These mirror the gap items from the Python reference parity analysis:
// - InterfaceClient.set_value / put_paramset (orchestration layer)
// - InterfaceClient.fetch_all_device_data / fetch_device_details
// fetch_paramset_descriptions
// - InterfaceClient._write_unconfirmed_value / last_value_send_tracker
// - IC-level delegate wrappers for all new backend Operations methods.
package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	paramconvert "github.com/SukramJ/openccu-loom/internal/parameter"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// ---------------------------------------------------------------------------
// LastValueSendTracker — optimistic update tracking
// ---------------------------------------------------------------------------

// CommandTracker returns the command tracker attached to this client (the
// last_value_send_tracker in Python terms). It is constructed lazily on first
// access and stored on the client itself, under c.mu — there is no setter,
// so this accessor is the only way one comes into existence.
//
// The tracker stamps every entry with this id, and its entries are cleared
// by [reliability.CommandTracker.ClearForKey] from the callback path, which
// builds its key from the id the CCU echo carries — the wire form
// `<central>-<interface>`. Keying the tracker on the bare interface tag
// instead would make the two keys never compare equal, so no confirmed echo
// would ever clear an entry and every write would linger for the full TTL.
func (c *InterfaceClient) CommandTracker() *reliability.CommandTracker {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.commandTracker == nil {
		c.commandTracker = reliability.NewCommandTracker(
			string(hmtypes.NewWireInterfaceID(c.cfg.CentralName, c.cfg.Interface)),
			reliability.CommandTrackerConfig{},
		)
	}
	return c.commandTracker
}

// WriteUnconfirmedValue records the sent value in the CommandTracker. The
// tracker's readers are the metrics aggregator (its `command_tracker` size
// gauge) and the callback path, which clears the entry on the CCU's echo;
// no north-bound adapter consults the recorded value — optimistic read-back
// lives on the data point itself (generic.DataPoint's unconfirmed slot).
//
// When parameter is in ConvertableParameters (COMBINED_PARAMETER or
// LEVEL_COMBINED), the combined wire string is decomposed into its constituent
// sub-parameters before recording — mirroring the Python add_set_value
// behaviour that routes convertable parameters through add_combined_parameter
// rather than recording the raw combined string. This ensures that subsequent
// north-bound reads on the constituent DPs (e.g. LEVEL, LEVEL_2) see the
// optimistic value rather than the opaque combined shorthand.
func (c *InterfaceClient) WriteUnconfirmedValue(
	channelAddress string,
	parameter hmenum.Parameter,
	paramsetKey hmenum.ParamsetKey,
	value any,
) {
	if paramconvert.IsConvertable(parameter) {
		if s, ok := value.(string); ok {
			// Parse here rather than inside the tracker: the combined-string
			// grammar is a wire concern owned by the backends package, and
			// the reliability primitives carry no transport dependency.
			if values, ok := backends.ParseCombinedParameter(string(parameter), s); ok && len(values) > 0 {
				c.CommandTracker().AddPutParamset(channelAddress, paramsetKey, values)
			}
			return
		}
	}
	c.CommandTracker().AddSetValue(channelAddress, parameter, paramsetKey, value)
}

// ---------------------------------------------------------------------------
// Discovery fetch helpers
// ---------------------------------------------------------------------------

// FetchAllDeviceData fetches all current parameter values for all devices via
// the backend and returns the raw data map.
//
// The returned map is keyed by channelAddress → paramName → value. Returns
// nil, nil when the backend does not support the call (ErrUnsupported).
func (c *InterfaceClient) FetchAllDeviceData(ctx context.Context, b backends.Operations) (map[string]map[string]any, error) {
	data, err := b.GetAllDeviceData(ctx)
	if err != nil {
		if isUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	return data, nil
}

// FetchDeviceDetails fetches device-name / ISE-ID / interface details for all
// known device addresses and returns the raw slice.
//
// addresses is the list of addresses to resolve (backend may ignore it and
// return all at once — e.g. CcuBackend.GetDeviceDetails). Returns nil, nil
// when the backend does not support the call.
func (c *InterfaceClient) FetchDeviceDetails(ctx context.Context, b backends.Operations, addresses []string) ([]map[string]any, error) {
	details, err := b.GetDeviceDetails(ctx, addresses)
	if err != nil {
		if isUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	return details, nil
}

// FetchParamsetDescriptions fetches the paramset descriptions for a single
// device description from the backend.
//
// It iterates over the PARAMSETS field of deviceDescription and fetches each
// non-LINK paramset description. Returns a map of channelAddress →
// paramsetKey → paramName → ParameterData.
//
// The data is NOT written to any store — the coordinator is responsible for
// persisting the results.
func (c *InterfaceClient) FetchParamsetDescriptions(
	ctx context.Context,
	b backends.Operations,
	deviceDescription map[string]any,
) (map[string]map[hmenum.ParamsetKey]map[string]any, error) {
	address, _ := deviceDescription["ADDRESS"].(string)
	if address == "" {
		return nil, nil
	}
	rawParamsets, _ := deviceDescription["PARAMSETS"].([]any)

	result := make(map[string]map[hmenum.ParamsetKey]map[string]any)
	result[address] = make(map[hmenum.ParamsetKey]map[string]any)

	for _, rawKey := range rawParamsets {
		pKeyStr, _ := rawKey.(string)
		if pKeyStr == "" {
			continue
		}
		pKey := hmenum.ParamsetKey(pKeyStr)
		// Skip LINK paramsets — they are only relevant for device linking
		// and are fetched dynamically.
		if pKey == hmenum.ParamsetKeyLink {
			continue
		}
		desc, err := b.GetParamsetDescription(ctx, address, pKey)
		if err != nil {
			if isUnsupported(err) {
				continue
			}
			c.cfg.Logger.Warn(
				"FetchParamsetDescriptions: GetParamsetDescription failed",
				slog.String("central", c.cfg.CentralName),
				slog.String("address", address),
				slog.String("paramset_key", string(pKey)),
				slog.Any("err", err),
			)
			continue
		}
		// Convert hmproto.ParameterData map to map[string]any for
		// compatibility with the coordinator store layer.
		flat := make(map[string]any, len(desc))
		for k := range desc {
			flat[k] = desc[k]
		}
		result[address][pKey] = flat
	}
	return result, nil
}

// GetDeviceDescriptionWithCoalescing fetches the raw device description for
// address. Concurrent identical reads share one wire call: the reliability
// stack coalesces every read the method catalogue marks as such, and
// getDeviceDescription is one. Returns nil, nil on ErrUnsupported.
func (c *InterfaceClient) GetDeviceDescriptionWithCoalescing(
	ctx context.Context,
	b backends.Operations,
	address string,
) (map[string]any, error) {
	m, err := b.GetDeviceDescription(ctx, address)
	if err != nil {
		if isUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	return m, nil
}

// ---------------------------------------------------------------------------
// IC-level delegate wrappers for new backend Operations methods
// ---------------------------------------------------------------------------

// AcceptDeviceInInbox accepts a device from the pairing inbox. Returns false
// when the capability is not available.
func (c *InterfaceClient) AcceptDeviceInInbox(ctx context.Context, b backends.Operations, deviceAddress string) (bool, error) {
	if !b.Capabilities().InboxDevices {
		return false, nil
	}
	return b.AcceptDeviceInInbox(ctx, deviceAddress)
}

// GetInstallMode returns the remaining pairing-mode time in seconds. Returns
// 0 when the capability is not available.
func (c *InterfaceClient) GetInstallMode(ctx context.Context, b backends.Operations) (int, error) {
	if !b.Capabilities().InstallMode {
		return 0, nil
	}
	return b.GetInstallMode(ctx)
}

// SetInstallMode enables or disables CCU pairing mode. Returns false when the
// capability is not available.
func (c *InterfaceClient) SetInstallMode(ctx context.Context, b backends.Operations, on bool, duration, mode int, deviceAddress string) (bool, error) {
	if !b.Capabilities().InstallMode {
		return false, nil
	}
	err := b.SetInstallMode(ctx, on, duration, mode, deviceAddress)
	return err == nil, err
}

// GetServiceMessages returns all active service messages. Returns nil when
// the capability is not available.
func (c *InterfaceClient) GetServiceMessages(ctx context.Context, b backends.Operations, messageType string) ([]map[string]any, error) {
	if !b.Capabilities().ServiceMessages {
		return nil, nil
	}
	return b.GetServiceMessages(ctx, messageType)
}

// SuppressServiceMessage suppresses or unsuppresses a service message.
func (c *InterfaceClient) SuppressServiceMessage(ctx context.Context, b backends.Operations, channelAddress, parameterID string, suppress bool) (bool, error) {
	if !b.Capabilities().SuppressServiceMessage {
		return false, nil
	}
	err := b.SuppressServiceMessage(ctx, channelAddress, parameterID, suppress)
	return err == nil, err
}

// GetAlarmMessages returns all active alarm messages. Returns nil when the
// capability is not available.
func (c *InterfaceClient) GetAlarmMessages(ctx context.Context, b backends.Operations) ([]map[string]any, error) {
	if !b.Capabilities().AlarmMessages {
		return nil, nil
	}
	return b.GetAlarmMessages(ctx)
}

// GetAllRooms returns all CCU rooms as roomName → channel ISE-IDs (see
// [backends.Operations]). Returns nil when the capability is not available.
func (c *InterfaceClient) GetAllRooms(ctx context.Context, b backends.Operations) (map[string][]string, error) {
	if !b.Capabilities().Rooms {
		return nil, nil
	}
	return b.GetAllRooms(ctx)
}

// GetAllFunctions returns all CCU functions (Gewerke) as functionName →
// channel ISE-IDs (see [backends.Operations]). Returns nil when the
// capability is not available.
func (c *InterfaceClient) GetAllFunctions(ctx context.Context, b backends.Operations) (map[string][]string, error) {
	if !b.Capabilities().Functions {
		return nil, nil
	}
	return b.GetAllFunctions(ctx)
}

// RenameDevice renames a device by ISE-ID. Returns false when the capability
// is not available.
func (c *InterfaceClient) RenameDevice(ctx context.Context, b backends.Operations, iseID int, newName string) (bool, error) {
	if !b.Capabilities().Rename {
		return false, nil
	}
	return b.RenameDevice(ctx, iseID, newName)
}

// RenameChannel renames a channel by ISE-ID. Returns false when the
// capability is not available.
func (c *InterfaceClient) RenameChannel(ctx context.Context, b backends.Operations, iseID int, newName string) (bool, error) {
	if !b.Capabilities().Rename {
		return false, nil
	}
	return b.RenameChannel(ctx, iseID, newName)
}

// ExecuteProgram executes a CCU program. Returns false when the capability is
// not available.
func (c *InterfaceClient) ExecuteProgram(ctx context.Context, b backends.Operations, iseID string) (bool, error) {
	if !b.Capabilities().ExecuteProgram {
		return false, nil
	}
	return b.ExecuteProgram(ctx, iseID)
}

// GetSystemVariable returns a single system variable by name.
func (c *InterfaceClient) GetSystemVariable(ctx context.Context, b backends.Operations, name string) (any, error) {
	return b.GetSystemVariable(ctx, name)
}

// GetAllSystemVariables returns all system variables.
func (c *InterfaceClient) GetAllSystemVariables(ctx context.Context, b backends.Operations) ([]map[string]any, error) {
	return b.GetAllSystemVariables(ctx)
}

// CreateBackupAndDownload triggers a CCU config backup and downloads it.
// Returns nil when the capability is not available.
func (c *InterfaceClient) CreateBackupAndDownload(ctx context.Context, b backends.Operations, maxWaitTime, pollInterval float64) ([]byte, error) {
	if !b.Capabilities().Backup {
		return nil, nil
	}
	return b.CreateBackupAndDownload(ctx, maxWaitTime, pollInterval)
}

// TriggerFirmwareUpdate triggers a CCU firmware update. Returns false when
// the capability is not available.
func (c *InterfaceClient) TriggerFirmwareUpdate(ctx context.Context, b backends.Operations) (bool, error) {
	if !b.Capabilities().FirmwareUpdate {
		return false, nil
	}
	return b.TriggerFirmwareUpdate(ctx)
}

// AddLink creates a direct link between two channels. No-op when the
// capability is not available.
func (c *InterfaceClient) AddLink(ctx context.Context, b backends.Operations, senderAddress, receiverAddress, name, description string) error {
	if !b.Capabilities().LinkOperations {
		return nil
	}
	return b.AddLink(ctx, senderAddress, receiverAddress, name, description)
}

// GetLinkPeers returns peer channel addresses. Returns nil when the
// capability is not available.
func (c *InterfaceClient) GetLinkPeers(ctx context.Context, b backends.Operations, channelAddress string) ([]string, error) {
	if !b.Capabilities().LinkOperations {
		return nil, nil
	}
	return b.GetLinkPeers(ctx, channelAddress)
}

// RemoveLink removes a direct link. No-op when the capability is not
// available.
func (c *InterfaceClient) RemoveLink(ctx context.Context, b backends.Operations, senderAddress, receiverAddress string) error {
	if !b.Capabilities().LinkOperations {
		return nil
	}
	return b.RemoveLink(ctx, senderAddress, receiverAddress)
}

// ---------------------------------------------------------------------------
// IC-level wrappers for new Operations methods
// ---------------------------------------------------------------------------

// DeleteSystemVariable deletes a CCU system variable by name. Returns false
// when the capability is not available.
func (c *InterfaceClient) DeleteSystemVariable(ctx context.Context, b backends.Operations, name string) (bool, error) {
	if !b.Capabilities().DeleteSystemVariable {
		return false, nil
	}
	return b.DeleteSystemVariable(ctx, name)
}

// GetIseIDByAddress resolves a device or channel address to its ReGa ISE-ID.
// Returns 0 when the capability is not available.
func (c *InterfaceClient) GetIseIDByAddress(ctx context.Context, b backends.Operations, address string) (int, error) {
	if !b.Capabilities().IseIDLookup {
		return 0, nil
	}
	return b.GetIseIDByAddress(ctx, address)
}

// GetLinkInfo returns the name and description of a direct link. Returns nil
// when the capability is not available.
func (c *InterfaceClient) GetLinkInfo(ctx context.Context, b backends.Operations, iface, senderAddress, receiverAddress string) (map[string]any, error) {
	if !b.Capabilities().LinkOperations {
		return nil, nil
	}
	return b.GetLinkInfo(ctx, iface, senderAddress, receiverAddress)
}

// SetLinkInfo sets the name and description of a direct link. Returns false
// when the capability is not available.
func (c *InterfaceClient) SetLinkInfo(ctx context.Context, b backends.Operations, iface, senderAddress, receiverAddress, name, description string) (bool, error) {
	if !b.Capabilities().LinkOperations {
		return false, nil
	}
	return b.SetLinkInfo(ctx, iface, senderAddress, receiverAddress, name, description)
}

// GetSuppressedServiceMessages returns the list of suppressed service message
// parameter IDs for channelAddress. Returns nil when the capability is not
// available.
func (c *InterfaceClient) GetSuppressedServiceMessages(ctx context.Context, b backends.Operations, iface, channelAddress string) ([]string, error) {
	if !b.Capabilities().SuppressServiceMessage {
		return nil, nil
	}
	return b.GetSuppressedServiceMessages(ctx, iface, channelAddress)
}

// HasProgramIDs reports whether the CCU program identified by iseID exists.
// Returns false when the capability is not available.
func (c *InterfaceClient) HasProgramIDs(ctx context.Context, b backends.Operations, iseID string) (bool, error) {
	if !b.Capabilities().GetAllPrograms {
		return false, nil
	}
	return b.HasProgramIDs(ctx, iseID)
}

// GetParamsetDescriptionOnDemand fetches a single paramset description on
// demand (without caching). Unlike FetchParamsetDescriptions this does NOT
// skip LINK paramsets and does NOT write to any store — the caller owns the
// result.
func (c *InterfaceClient) GetParamsetDescriptionOnDemand(
	ctx context.Context,
	b backends.Operations,
	channelAddress string,
	paramsetKey hmenum.ParamsetKey,
) (map[string]any, error) {
	desc, err := b.GetParamsetDescription(ctx, channelAddress, paramsetKey)
	if err != nil {
		if isUnsupported(err) {
			return nil, nil
		}
		return nil, err
	}
	// Convert hmproto.ParameterData map to map[string]any.
	flat := make(map[string]any, len(desc))
	for k := range desc {
		flat[k] = desc[k]
	}
	return flat, nil
}

// ---------------------------------------------------------------------------
// MarkAllDevicesForced — forced-availability marking
// ---------------------------------------------------------------------------

// ForcedAvailability describes the forced availability mode for all devices
// on an interface.
type ForcedAvailability int

const (
	// ForcedAvailabilityNone means no forced override — use the real state.
	ForcedAvailabilityNone ForcedAvailability = 0
	// ForcedAvailabilityTrue forces all devices to report as available.
	ForcedAvailabilityTrue ForcedAvailability = 1
	// ForcedAvailabilityFalse forces all devices to report as unavailable.
	ForcedAvailabilityFalse ForcedAvailability = 2
)

// MarkAllDevicesForced stores the forced-availability mode for this interface
// so the domain layer can override real availability. The actual
// device-marking logic is left to the caller (coordinator / device registry)
// which holds the device list. This method stores the requested mode so
// coordinators can query it.
func (c *InterfaceClient) MarkAllDevicesForced(mode ForcedAvailability) {
	c.mu.Lock()
	c.forcedAvailability = mode
	c.mu.Unlock()
}

// ForcedAvailabilityMode returns the current forced-availability mode.
// Coordinators call this on reconnect / disconnect events to learn what
// availability state to push to the device registry.
func (c *InterfaceClient) ForcedAvailabilityMode() ForcedAvailability {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.forcedAvailability
}

// ---------------------------------------------------------------------------
// UpdateParamsetDescriptions — convenience wrapper
// ---------------------------------------------------------------------------

// DeviceDescriptionFinder resolves a device address to its raw device
// description map. The consumer-side interface placed here mirrors the
// Go convention of defining interfaces in the consumer package; the
// concrete implementation is the central's CacheCoordinator
// (DeviceDescriptionRegistry).
//
// Returns (nil, nil) when the address is unknown — matching Python's
// None return from find_device_description.
type DeviceDescriptionFinder interface {
	FindDeviceDescription(ctx context.Context, address string) (map[string]any, error)
}

// ParamsetDescriptionPersister is called after new paramset descriptions have
// been fetched to trigger a durable write.
type ParamsetDescriptionPersister interface {
	PersistParamsetDescriptions(ctx context.Context) error
}

// UpdateParamsetDescriptions is a convenience wrapper that:
//
//  1. Looks up the device description for deviceAddress via finder.
//  2. When found, fetches fresh paramset descriptions from the backend via
//     [FetchParamsetDescriptions].
//  3. Persists the result via persister (mirrors Python
//     `central.save_files(save_paramset_descriptions=True)`).
//
// Returns nil silently when the address is not found in the finder — this
// matches the Python reference implementation's early-return behavior
// (interface_client.py:1284). Mirrors `update_paramset_descriptions`
// (interface_client.py:1280).
func (c *InterfaceClient) UpdateParamsetDescriptions(
	ctx context.Context,
	b backends.Operations,
	finder DeviceDescriptionFinder,
	persister ParamsetDescriptionPersister,
	deviceAddress string,
) error {
	desc, err := finder.FindDeviceDescription(ctx, deviceAddress)
	if err != nil {
		return fmt.Errorf("UpdateParamsetDescriptions: find device description: %w", err)
	}
	if desc == nil {
		// Address unknown — silent no-op, mirrors Python's guard check.
		return nil
	}
	if _, err := c.FetchParamsetDescriptions(ctx, b, desc); err != nil {
		return fmt.Errorf("UpdateParamsetDescriptions: fetch: %w", err)
	}
	if err := persister.PersistParamsetDescriptions(ctx); err != nil {
		return fmt.Errorf("UpdateParamsetDescriptions: persist: %w", err)
	}
	return nil
}

// isUnsupported reports whether err is or wraps an unsupported-operation
// sentinel. Two exist: backends.ErrUnsupported, raised by a backend that
// has no counterpart for the call, and hmerr.ErrUnsupported, raised by the
// transport/API layers — both mean "skip this capability", and both must
// survive the %w wraps the call chain adds.
func isUnsupported(err error) bool {
	return errors.Is(err, backends.ErrUnsupported) || errors.Is(err, hmerr.ErrUnsupported)
}

// ---------------------------------------------------------------------------
// GetValue — direct single-parameter read
// ---------------------------------------------------------------------------

// ---------------------------------------------------------------------------
// GetAllPrograms with client-side marker filtering
// ---------------------------------------------------------------------------

// GetAllProgramsFiltered returns all CCU automation programs, optionally
// filtered by markers. When markers is non-empty only programs whose
// description contains at least one of the marker strings are returned.
// Returns nil when the capability is not available.
func (c *InterfaceClient) GetAllProgramsFiltered(
	ctx context.Context,
	b backends.Operations,
	markers []string,
) ([]map[string]any, error) {
	if !b.Capabilities().GetAllPrograms {
		return nil, nil
	}
	all, err := b.GetAllPrograms(ctx)
	if err != nil {
		return nil, err
	}
	if len(markers) == 0 {
		return all, nil
	}
	out := make([]map[string]any, 0, len(all))
	for _, p := range all {
		desc, _ := p["description"].(string)
		if containsAnyMarker(desc, markers) {
			out = append(out, p)
		}
	}
	return out, nil
}

// containsAnyMarker returns true when s contains at least one marker as
// a substring. The client-side filter mirrors the substring check in
// json_rpc.py:get_all_programs.
func containsAnyMarker(s string, markers []string) bool {
	for _, m := range markers {
		if m != "" && containsSubstring(s, m) {
			return true
		}
	}
	return false
}

func containsSubstring(s, sub string) bool {
	if sub == "" || len(s) < len(sub) {
		return sub == ""
	}
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// GetAllSystemVariablesFiltered with markedOnly filter
// ---------------------------------------------------------------------------

// GetAllSystemVariablesFiltered returns all CCU system variables, optionally
// filtering to only those whose name starts with a marker prefix. When
// markedOnly is false all variables are returned.
func (c *InterfaceClient) GetAllSystemVariablesFiltered(
	ctx context.Context,
	b backends.Operations,
	markedOnly bool,
	markers []string,
) ([]map[string]any, error) {
	all, err := b.GetAllSystemVariables(ctx)
	if err != nil {
		return nil, err
	}
	if !markedOnly || len(markers) == 0 {
		return all, nil
	}
	out := make([]map[string]any, 0, len(all))
	for _, sv := range all {
		name, _ := sv["name"].(string)
		if containsAnyMarker(name, markers) {
			out = append(out, sv)
		}
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// GetValue — direct single-parameter read
// ---------------------------------------------------------------------------

// GetValue reads one parameter's current value directly from the CCU
// (bypassing the event-coordinator cache). Used for refresh + initial
// load.
func (c *InterfaceClient) GetValue(
	ctx context.Context,
	b backends.Operations,
	channelAddress string,
	parameter hmenum.Parameter,
) (any, error) {
	return b.GetValue(ctx, channelAddress, parameter)
}

// ---------------------------------------------------------------------------
// UpdateDeviceFirmware — delegate to backend UpdateFirmware
// ---------------------------------------------------------------------------

// UpdateDeviceFirmware requests a firmware update for the device at
// deviceAddress. Returns ErrUnsupported on backends without that capability.
func (c *InterfaceClient) UpdateDeviceFirmware(
	ctx context.Context,
	b backends.Operations,
	deviceAddress string,
) error {
	return b.UpdateFirmware(ctx, deviceAddress)
}

// ---------------------------------------------------------------------------
// ReportValueUsage — central-link event routing
// ---------------------------------------------------------------------------

// ReportValueUsage tells the CCU that an event-parameter on the given channel
// is consumed by a logic peer. The CCU uses the ref-counter to decide whether
// to deliver press events to the central. Delegates to
// [backends.Operations.ReportValueUsage]. Returns [backends.ErrUnsupported]
// on backends that do not support central-link routing (e.g. CUxD).
func (c *InterfaceClient) ReportValueUsage(
	ctx context.Context,
	b backends.Operations,
	channelAddress, valueID string,
	refCounter int,
) error {
	return b.ReportValueUsage(ctx, channelAddress, valueID, refCounter)
}

// ---------------------------------------------------------------------------
// GetMetadata / SetMetadata — device-metadata operations
// ---------------------------------------------------------------------------

// GetMetadata reads a metadata blob attached to a device. Delegates to
// [backends.Operations.GetMetadata]. Returns [backends.ErrUnsupported] on
// backends that do not support metadata (all non-Homegear backends).
func (c *InterfaceClient) GetMetadata(
	ctx context.Context,
	b backends.Operations,
	address, dataID string,
) (any, error) {
	return b.GetMetadata(ctx, address, dataID)
}

// SetMetadata writes a metadata blob for a device.
// Delegates to [backends.Operations.SetMetadata]. Returns
// [backends.ErrUnsupported] on backends that do not support metadata.
func (c *InterfaceClient) SetMetadata(
	ctx context.Context,
	b backends.Operations,
	address, dataID string,
	value any,
) error {
	return b.SetMetadata(ctx, address, dataID, value)
}

// ---------------------------------------------------------------------------
// CreateSysvar* wrappers
// ---------------------------------------------------------------------------

// CreateSystemVariableBool creates a new boolean system variable on the CCU.
// Returns nil when the capability is not available.
func (c *InterfaceClient) CreateSystemVariableBool(
	ctx context.Context,
	b backends.Operations,
	name string,
	initVal bool,
) (map[string]any, error) {
	if !b.Capabilities().CreateSystemVariable {
		return nil, nil
	}
	return b.CreateSystemVariableBool(ctx, name, initVal)
}

// CreateSystemVariableEnum creates a new enum system variable on the CCU.
// Returns nil when the capability is not available.
func (c *InterfaceClient) CreateSystemVariableEnum(
	ctx context.Context,
	b backends.Operations,
	name string,
	valueList []string,
) (map[string]any, error) {
	if !b.Capabilities().CreateSystemVariable {
		return nil, nil
	}
	return b.CreateSystemVariableEnum(ctx, name, valueList)
}

// CreateSystemVariableFloat creates a new float system variable on the CCU.
// Returns nil when the capability is not available.
func (c *InterfaceClient) CreateSystemVariableFloat(
	ctx context.Context,
	b backends.Operations,
	name string,
	minValue, maxValue float64,
) (map[string]any, error) {
	if !b.Capabilities().CreateSystemVariable {
		return nil, nil
	}
	return b.CreateSystemVariableFloat(ctx, name, minValue, maxValue)
}
