// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// commands_missing.go — WebSocket commands added after the initial
// command surface, registered through [RegisterMissingCommands].
//
// The daemon wires a provider for every command here except
// system.user_permissions, which needs none. For a nil provider some commands
// register [stubHandler], which returns the typed
// [CommandErrorNotImplemented] so a client can distinguish "registered but
// unwired" from "unknown_command", and the others are not registered; see
// [MissingCommandsConfig]. The authoritative command list is
// assets/wsapi.json, not this comment.

package ws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// ─── interfaces ──────────────────────────────────────────────────────────────

// SignalQualityProvider is the minimal read surface for
// `ccu.get_signal_quality`. The handler lists every device with its signal
// strength, reachability and low-battery flag. Counterpart of the
// integration's `ws_get_signal_quality` (websocket_api.py), which also
// reports `rssi_device` and `rssi_peer`.
type SignalQualityProvider interface {
	// AllDevices returns every known device across all centrals.
	AllDevices() []*device.Device
}

// ScheduleDevicesProvider is the minimal read surface for
// `schedules.list_devices`. Mirrors Python `ws_list_schedule_devices`
// (websocket_api.py), which calls `list_schedule_devices`.
type ScheduleDevicesProvider interface {
	// AllDevices returns every known device across all centrals.
	AllDevices() []*device.Device
}

// RSSIProvider is the read surface for `ccu.get_rssi_info`. It returns
// per-device RF reception strength (rssi_device = RSSI_DEVICE, rssi_peer
// = RSSI_PEER, both dBm), battery state and reachability, read from the
// device model's maintenance channel so it works for HmIP and BidCos alike.
type RSSIProvider interface {
	// RSSIInfo returns { "devices": [...] } across every central, limited
	// to devices with an RSSI reading. Each entry carries address, name,
	// interface_id, central, rssi_device, rssi_peer, battery_level,
	// low_battery (each null when absent), and reachable.
	RSSIInfo(ctx context.Context) (map[string]any, error)
}

// HubDataProvider is the minimal read surface for `ccu.get_hub_data`.
// Returns the service-message and the alarm-message count, summed over every
// central by the daemon's implementation. The integration has no such
// command, only the message lists (`ws_get_service_messages`,
// `ws_get_alarm_messages` in websocket_api.py).
type HubDataProvider interface {
	// HubMessageCounts returns (serviceMessages, alarmMessages).
	// Either field is nil when the data point has never been observed.
	HubMessageCounts() (serviceMessages, alarmMessages *int)
}

// ScheduleEnabler is the mutating surface for `schedules.set_enabled`.
// Mirrors Python `ws_set_schedule_enabled` (websocket_api.py).
// Implemented by SchedulesDomain.SetScheduleEnabled.
type ScheduleEnabler interface {
	SetScheduleEnabled(ctx context.Context, deviceAddress string, enabled bool, channelKey string) error
}

// LinkFormSchemaProvider is the read surface for `links.get_form_schema`.
// Mirrors Python `ws_get_link_form_schema` (websocket_api.py).
// Implemented by ParamsetsDomain.GetLinkFormSchema.
type LinkFormSchemaProvider interface {
	GetLinkFormSchema(ctx context.Context, interfaceID, receiverChannelAddr, senderChannelAddr string) (map[string]any, error)
}

// LinkProfilesProvider is the read + apply surface for `links.get_profiles`
// and `links.apply_profile`. Mirrors Python `ws_get_link_profiles`
// (websocket_api.py); for `links.apply_profile` see ADR 0069.
// Implemented by LinkProfilesAdapter.
type LinkProfilesProvider interface {
	GetLinkProfiles(ctx context.Context, receiverChannelAddress, senderChannelAddress, locale string) (profiles []map[string]any, activeID int, err error)
	// ApplyLinkProfile writes the named profile's value set to the LINK
	// paramset on (receiverChannelAddress, senderChannelAddress) and
	// returns the number of parameters written.
	ApplyLinkProfile(ctx context.Context, receiverChannelAddress, senderChannelAddress string, profileID int) (int, error)
}

// ParameterDeterminer backs `paramset.determine`: the device establishes one
// parameter itself, which can be a calibration run.
// Mirrors Python `ws_determine_parameter` (websocket_api.py) which
// calls `device.client.determine_parameter`.
type ParameterDeterminer interface {
	DetermineParameter(ctx context.Context, interfaceID, channelAddress, parameterID string) (any, error)
}

// UserPermissionsProvider supplies the backend model for
// `system.user_permissions`. The permissions themselves come from the
// auth.Identity in the command context (auth.IdentityFrom). The daemon wires
// no provider, so `backend` is "" there. The integration's
// `ws_get_user_permissions` (websocket_api.py) answers with scopes instead of
// a role.
type UserPermissionsProvider interface {
	// BackendModel returns the CCU model string, e.g. "CCU3".
	// May return "" when not yet known.
	BackendModel() string
}

// ─── config struct ────────────────────────────────────────────────────────────

// MissingCommandsConfig bundles the optional providers consumed by
// RegisterMissingCommands. A nil SignalQuality, RSSIInfo, ScheduleDevices or
// HubData leaves its command unregistered; a nil ScheduleEnabler,
// LinkFormSchema, LinkProfiles or ParameterDeterminer registers a stub.
type MissingCommandsConfig struct {
	// SignalQuality backs `ccu.get_signal_quality` (wired).
	SignalQuality SignalQualityProvider
	// RSSIInfo backs `ccu.get_rssi_info` (wired).
	RSSIInfo RSSIProvider
	// ScheduleDevices backs `schedules.list_devices` (wired).
	ScheduleDevices ScheduleDevicesProvider
	// HubData backs `ccu.get_hub_data` (wired).
	HubData HubDataProvider
	// UserPermissions adds the backend model to `system.user_permissions`
	// (not wired; the rest is read from ctx).
	UserPermissions UserPermissionsProvider
	// ScheduleEnabler backs `schedules.set_enabled` (wired).
	ScheduleEnabler ScheduleEnabler
	// LinkFormSchema backs `links.get_form_schema` (wired).
	LinkFormSchema LinkFormSchemaProvider
	// LinkProfiles backs `links.get_profiles` and `links.apply_profile`.
	LinkProfiles LinkProfilesProvider
	// EditLocks enforces the per-resource edit lock on `links.apply_profile`,
	// the same strict gate `links.put_paramset` and REST's PUT
	// /devices/{addr}/link-ps/{peer} apply to LINK writes. A nil verifier
	// disables enforcement — a test-only escape hatch; the production mount
	// always wires the shared registry.
	EditLocks EditLockVerifier
	// ParameterDeterminer backs `paramset.determine` (wired).
	ParameterDeterminer ParameterDeterminer
}

// RegisterMissingCommands wires ten WebSocket commands onto router
// that the default set does not carry. Call alongside RegisterDefaultCommands,
// RegisterExtendedCommands, and RegisterCustomDPCommands at boot time.
func RegisterMissingCommands(router *Router, cfg MissingCommandsConfig) {
	if router == nil {
		return
	}
	if cfg.SignalQuality != nil {
		// ccu.get_signal_quality — RSSI + reachability per device.
		router.Register("ccu.get_signal_quality", ccuGetSignalQualityHandler(cfg.SignalQuality))
	}
	if cfg.RSSIInfo != nil {
		// ccu.get_rssi_info — per-device RF reception strength.
		router.Register("ccu.get_rssi_info", ccuGetRSSIInfoHandler(cfg.RSSIInfo))
	}
	if cfg.ScheduleDevices != nil {
		// schedules.list_devices — devices that expose a week-profile.
		router.Register("schedules.list_devices", schedulesListDevicesHandler(cfg.ScheduleDevices))
	}
	if cfg.HubData != nil {
		// ccu.get_hub_data — service/alarm message counts.
		router.Register("ccu.get_hub_data", ccuGetHubDataHandler(cfg.HubData))
	}
	// system.user_permissions reads from ctx; provider gives the CCU model.
	// We always register it — without a provider the model field is "".
	router.Register("system.user_permissions", systemUserPermissionsHandler(cfg.UserPermissions))

	if cfg.ScheduleEnabler != nil {
		// schedules.set_enabled — enable/disable the weekly program.
		router.Register("schedules.set_enabled", schedulesSetEnabledHandler(cfg.ScheduleEnabler))
	} else {
		// Stub registration so the command appears in system.commands even
		// without a provider.
		router.Register("schedules.set_enabled", stubHandler("ws: schedules.set_enabled: schedule domain provider not configured in this deployment"))
	}

	if cfg.LinkFormSchema != nil {
		router.Register("links.get_form_schema", linksGetFormSchemaHandler(cfg.LinkFormSchema))
	} else {
		router.Register("links.get_form_schema", stubHandler("ws: links.get_form_schema: link form-schema provider not configured in this deployment"))
	}

	if cfg.LinkProfiles != nil {
		router.Register("links.get_profiles", linksGetProfilesHandler(cfg.LinkProfiles))
		router.Register("links.apply_profile", linksApplyProfileHandler(cfg.LinkProfiles, cfg.EditLocks))
	} else {
		router.Register("links.get_profiles", stubHandler("ws: links.get_profiles: link-profile provider not configured in this deployment"))
		router.Register("links.apply_profile", stubHandler("ws: links.apply_profile: link-profile provider not configured in this deployment"))
	}

	if cfg.ParameterDeterminer != nil {
		router.Register("paramset.determine", paramsetDetermineHandler(cfg.ParameterDeterminer))
	} else {
		router.Register("paramset.determine", stubHandler("ws: paramset.determine: parameter-determiner provider not configured in this deployment"))
	}
}

// ─── handler implementations ──────────────────────────────────────────────────

// ccuGetSignalQualityHandler implements `ccu.get_signal_quality`.
// Returns is_reachable, low_battery and signal_strength per device, all from
// AvailabilityInfo.
//
// Request: {} (no params required).
// Response: { "devices": [ { "address", "name", "model", "interface_id",
//
//	"is_reachable", "low_battery", "signal_strength" }, … ] }
func ccuGetSignalQualityHandler(p SignalQualityProvider) CommandHandler {
	return func(_ context.Context, _ json.RawMessage) (any, error) {
		devs := p.AllDevices()
		out := make([]map[string]any, 0, len(devs))
		for _, d := range devs {
			info := d.AvailabilityInfo()
			entry := map[string]any{
				"address":      d.Address,
				"name":         d.Name(),
				"model":        d.Model,
				"interface_id": d.InterfaceID,
				"is_reachable": info.IsReachable,
			}
			// Optional nullable fields — nil when the parameter is absent.
			if info.SignalStrength != nil {
				entry["signal_strength"] = *info.SignalStrength
			} else {
				entry["signal_strength"] = nil
			}
			if info.LowBattery != nil {
				entry["low_battery"] = *info.LowBattery
			} else {
				entry["low_battery"] = nil
			}
			out = append(out, entry)
		}
		return map[string]any{"devices": out}, nil
	}
}

// ccuGetRSSIInfoHandler implements `ccu.get_rssi_info`. Returns per-device
// RF reception strength across every central; see [RSSIProvider].
//
// Request: {} (no params required).
// Response: { "devices": [ { "address", "name", "interface_id",
//
//	"central", "rssi_device", "rssi_peer", "battery_level",
//	"low_battery", "reachable" }, … ] }
func ccuGetRSSIInfoHandler(p RSSIProvider) CommandHandler {
	return func(ctx context.Context, _ json.RawMessage) (any, error) {
		return p.RSSIInfo(ctx)
	}
}

// schedulesListDevicesHandler implements `schedules.list_devices`.
// Returns only devices that carry a week-profile data point.
// Mirrors Python `ws_list_schedule_devices` (websocket_api.py).
//
// Request: {} (no params required).
// Response: { "devices": [ { "address", "name", "model", "interface_id",
//
//	"interface" }, … ] }
func schedulesListDevicesHandler(p ScheduleDevicesProvider) CommandHandler {
	return func(_ context.Context, _ json.RawMessage) (any, error) {
		devs := p.AllDevices()
		out := make([]map[string]any, 0)
		for _, d := range devs {
			if !d.HasWeekProfile() {
				continue
			}
			out = append(out, map[string]any{
				"address":      d.Address,
				"name":         d.Name(),
				"model":        d.Model,
				"interface_id": d.InterfaceID,
				"interface":    string(d.Interface),
			})
		}
		return map[string]any{"devices": out}, nil
	}
}

// ccuGetHubDataHandler implements `ccu.get_hub_data`.
// Returns service_messages count and alarm_messages count.
//
// Request: {} (no params required).
// Response: { "service_messages": <int|null>, "alarm_messages": <int|null> }
func ccuGetHubDataHandler(p HubDataProvider) CommandHandler {
	return func(_ context.Context, _ json.RawMessage) (any, error) {
		svc, alarm := p.HubMessageCounts()
		return map[string]any{
			"service_messages": svc,
			"alarm_messages":   alarm,
		}, nil
	}
}

// systemUserPermissionsHandler implements `system.user_permissions`.
// Reads auth.Identity from the request context (populated by the HTTP
// middleware that authenticates the WS upgrade). If no identity is
// present the handler returns viewer-level permissions.
// Mirrors Python `ws_get_user_permissions` (websocket_api.py).
//
// Request: {} (no params required).
// Response: { "is_admin": bool, "role": string, "backend": string|"" }
func systemUserPermissionsHandler(p UserPermissionsProvider) CommandHandler {
	return func(ctx context.Context, _ json.RawMessage) (any, error) {
		id, ok := auth.IdentityFrom(ctx)
		isAdmin := ok && id.Role == auth.RoleAdmin
		role := string(auth.RoleViewer)
		if ok {
			role = string(id.Role)
		}
		backend := ""
		if p != nil {
			backend = p.BackendModel()
		}
		return map[string]any{
			"is_admin": isAdmin,
			"role":     role,
			"backend":  backend,
		}, nil
	}
}

// schedulesSetEnabledHandler implements `schedules.set_enabled`.
// Enables or disables the weekly program on a device.
// Mirrors Python `ws_set_schedule_enabled` (websocket_api.py).
//
// Request: { "device_address": str, "enabled": bool, "channel_key"?: str }
// Response: { "success": true }
func schedulesSetEnabledHandler(e ScheduleEnabler) CommandHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p struct {
			DeviceAddress string `json:"device_address"`
			Enabled       bool   `json:"enabled"`
			ChannelKey    string `json:"channel_key"`
		}
		if err := decodeOrEmpty(raw, &p); err != nil {
			return nil, err
		}
		if p.DeviceAddress == "" {
			return nil, NewCommandError(CommandErrorBadRequest, "device_address is required")
		}
		if err := e.SetScheduleEnabled(ctx, p.DeviceAddress, p.Enabled, p.ChannelKey); err != nil {
			return nil, fmt.Errorf("schedules.set_enabled: %w", err)
		}
		return map[string]any{"success": true}, nil
	}
}

// linksGetFormSchemaHandler implements `links.get_form_schema`.
// Returns the form schema for a link paramset between sender and receiver.
// Mirrors Python `ws_get_link_form_schema` (websocket_api.py).
//
// Request: { "interface_id": str, "sender_channel_address": str, "receiver_channel_address": str }
// Response: { form schema map }
func linksGetFormSchemaHandler(p LinkFormSchemaProvider) CommandHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			InterfaceID     string `json:"interface_id"`
			SenderChannel   string `json:"sender_channel_address"`
			ReceiverChannel string `json:"receiver_channel_address"`
		}
		if err := decodeOrEmpty(raw, &req); err != nil {
			return nil, err
		}
		if req.InterfaceID == "" || req.SenderChannel == "" || req.ReceiverChannel == "" {
			return nil, NewCommandError(CommandErrorBadRequest, "interface_id, sender_channel_address, and receiver_channel_address are required")
		}
		schema, err := p.GetLinkFormSchema(ctx, req.InterfaceID, req.ReceiverChannel, req.SenderChannel)
		if err != nil {
			return nil, fmt.Errorf("links.get_form_schema: %w", err)
		}
		return schema, nil
	}
}

// linksGetProfilesHandler implements `links.get_profiles`.
// Returns available easymode profiles for a link and the active profile id.
// Mirrors Python `ws_get_link_profiles` (websocket_api.py).
//
// Request: { "interface_id": str, "sender_channel_address": str,
//
//	"receiver_channel_address": str, "locale"?: str }
//
// Response: { "profiles": [...] | null, "active_profile_id": int }
//
// active_profile_id is derived, not stored: the link's current LINK
// paramset is read and matched against the archive's constraint sets.
// Zero means no profile matched, and equally that the current values
// could not be read — an unknown state has no known active profile.
func linksGetProfilesHandler(p LinkProfilesProvider) CommandHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			InterfaceID     string `json:"interface_id"`
			SenderChannel   string `json:"sender_channel_address"`
			ReceiverChannel string `json:"receiver_channel_address"`
			Locale          string `json:"locale"`
		}
		if err := decodeOrEmpty(raw, &req); err != nil {
			return nil, err
		}
		if req.SenderChannel == "" || req.ReceiverChannel == "" {
			return nil, NewCommandError(CommandErrorBadRequest, "sender_channel_address and receiver_channel_address are required")
		}
		if req.Locale == "" {
			req.Locale = "en"
		}
		profiles, activeID, err := p.GetLinkProfiles(ctx, req.ReceiverChannel, req.SenderChannel, req.Locale)
		if err != nil {
			return nil, fmt.Errorf("links.get_profiles: %w", err)
		}
		return map[string]any{
			"profiles":          profiles,
			"active_profile_id": activeID,
		}, nil
	}
}

// linksApplyProfileHandler implements `links.apply_profile`.
// Writes a link profile's value set (fixed constraints plus the defaults of
// its loose constraints — see [linkprofile.Profile.ApplyValues]) to the LINK
// paramset; the reasoning is in ADR 0069. A LINK write is configuration, so
// the caller must hold the per-resource edit lock, keyed exactly like
// `links.put_paramset` and REST's PUT /devices/{addr}/link-ps/{peer}.
//
// Request: { "interface_id"?: str, "sender_channel_address": str,
//
//	"receiver_channel_address": str, "profile_id": int, "edit_token": str }
//
// Response: { "success": true, "profile_id": int, "written": int,
//
//	"interface_id": str }
func linksApplyProfileHandler(p LinkProfilesProvider, locks EditLockVerifier) CommandHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			InterfaceID     string `json:"interface_id"`
			SenderChannel   string `json:"sender_channel_address"`
			ReceiverChannel string `json:"receiver_channel_address"`
			ProfileID       int    `json:"profile_id"`
			EditToken       string `json:"edit_token"`
		}
		if err := decodeOrEmpty(raw, &req); err != nil {
			return nil, err
		}
		if req.SenderChannel == "" || req.ReceiverChannel == "" {
			return nil, NewCommandError(CommandErrorBadRequest, "sender_channel_address and receiver_channel_address are required")
		}
		if locks != nil {
			lockKey := "channel:" + req.ReceiverChannel + ":" + string(hmenum.ParamsetKeyLink) + ":" + req.SenderChannel
			if !locks.Verify(lockKey, req.EditToken) {
				return nil, NewCommandError(CommandErrorLocked,
					"edit lock required for LINK write; open an edit session and pass edit_token")
			}
		}
		written, err := p.ApplyLinkProfile(ctx, req.ReceiverChannel, req.SenderChannel, req.ProfileID)
		if err != nil {
			return nil, fmt.Errorf("links.apply_profile: %w", err)
		}
		return map[string]any{
			"success":      true,
			"profile_id":   req.ProfileID,
			"written":      written,
			"interface_id": req.InterfaceID,
		}, nil
	}
}

// paramsetDetermineHandler implements `paramset.determine`.
// The device establishes one parameter itself, which can be a calibration run.
// Mirrors Python `ws_determine_parameter` (websocket_api.py).
//
// Request: { "interface_id": str, "channel_address": str, "parameter_id": str }
// Response: { "success": true, "value": any }
func paramsetDetermineHandler(d ParameterDeterminer) CommandHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var req struct {
			InterfaceID    string `json:"interface_id"`
			ChannelAddress string `json:"channel_address"`
			ParameterID    string `json:"parameter_id"`
		}
		if err := decodeOrEmpty(raw, &req); err != nil {
			return nil, err
		}
		if req.InterfaceID == "" || req.ChannelAddress == "" || req.ParameterID == "" {
			return nil, NewCommandError(CommandErrorBadRequest, "interface_id, channel_address, and parameter_id are required")
		}
		value, err := d.DetermineParameter(ctx, req.InterfaceID, req.ChannelAddress, req.ParameterID)
		if err != nil {
			return nil, fmt.Errorf("paramset.determine: %w", err)
		}
		return map[string]any{"success": true, "value": value}, nil
	}
}

// stubHandler returns a handler that always answers
// [CommandErrorNotImplemented] with msg. Distinct from
// CommandErrorUnknownCommand: the command is registered, its provider is
// not wired. A client can branch on the typed code without string-matching
// the message.
func stubHandler(msg string) CommandHandler {
	return func(_ context.Context, _ json.RawMessage) (any, error) {
		return nil, NewCommandError(CommandErrorNotImplemented, msg)
	}
}
