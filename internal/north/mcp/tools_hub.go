// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/internal/model/weekprofile"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// This file holds the hub- and device-derived read tools that project the
// CCU domain aggregates (programs, sysvars, messages, inbox, system info)
// and the device topology (rooms, functions, channels), and the device-wide
// schedule summary. They follow the
// same naming taxonomy as the core surface — see registerReadTools — and
// reuse the already-wired HubResolver + CentralLister + DeviceLister
// seams, so no new dependency is introduced. Every central-spanning tool
// takes an optional central_name: set it to scope to one CCU, omit it to
// span every configured central.

// centralScopeIn is the shared input for the central-spanning read tools.
type centralScopeIn struct {
	CentralName string `json:"central_name,omitempty" jsonschema:"optional CCU name to scope the result; omit to span every central"`
}

// centralKnown reports whether centralName is empty (no scoping
// requested, so there is nothing to validate) or matches one of the
// configured centrals. A nil CentralLister cannot be consulted, so it
// treats every name as unverifiable rather than unknown — the caller
// falls back to its pre-validation behaviour in that case.
func centralKnown(d Deps, centralName string) bool {
	if centralName == "" || d.Centrals == nil {
		return true
	}
	return slices.Contains(d.Centrals.Names(), centralName)
}

// errUnknownCentral reports centralName against the configured centrals,
// mirroring the WS ErrCentralUnknown path (ws/commands_default.go
// centralHub): a mistyped or hallucinated central_name is a client
// error the caller must be told about, not silently degraded to an
// empty result that reads as "this central genuinely has none".
func errUnknownCentral(d Deps, centralName string) error {
	return fmt.Errorf("unknown central %q; configured centrals: %s",
		centralName, strings.Join(d.Centrals.Names(), ", "))
}

// centralsToScan resolves the centrals a central-spanning read tool should
// iterate: just the named one when central_name is set, else every
// configured central. A named-but-unknown central is reported as an
// error (see [errUnknownCentral]) rather than yielding an empty scan.
func centralsToScan(d Deps, centralName string) ([]string, error) {
	if d.Centrals == nil {
		return nil, nil
	}
	want := strings.TrimSpace(centralName)
	if want == "" {
		return d.Centrals.Names(), nil
	}
	if !centralKnown(d, want) {
		return nil, errUnknownCentral(d, want)
	}
	return []string{want}, nil
}

// unavailableEntry names a central a tool skipped because it does not
// offer the feature the tool reads, and why — so an empty list is never
// mistaken for "this central has none".
type unavailableEntry struct {
	Central string `json:"central"`
	Key     string `json:"key"`
	Reason  string `json:"reason"`
	Scope   string `json:"scope,omitempty"`
	Addon   string `json:"addon,omitempty"`
}

// unavailableFor reports whether central does not offer feature k.
func unavailableFor(d Deps, central string, k hmenum.Feature) (unavailableEntry, bool) {
	if d.Features == nil {
		return unavailableEntry{}, false
	}
	fe, ok := errors.AsType[*hmerr.FeatureUnavailableError](d.Features.FeatureUnavailable(central, k))
	if !ok {
		return unavailableEntry{}, false
	}
	return unavailableEntry{Central: central, Key: string(fe.Feature), Reason: string(fe.Reason), Scope: fe.Scope, Addon: fe.Addon}, true
}

// rfc3339OrEmpty formats a timestamp as RFC3339, or "" for the zero value
// so an unobserved timestamp is omitted from the projection.
func rfc3339OrEmpty(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// --- programs ---------------------------------------------------------

type programSummary struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	Central      string `json:"central"`
	Active       *bool  `json:"active,omitempty"`
	LastExecuted string `json:"last_executed,omitempty"`
}

type listProgramsOut struct {
	Programs []programSummary `json:"programs"`
	// Unavailable lists the scanned centrals that do not offer this.
	Unavailable []unavailableEntry `json:"unavailable,omitempty"`
}

func registerListPrograms(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_programs",
		Description: "List CCU automation programs, optionally scoped to one central via central_name. Returns each program's id (pass it to trigger_program), name, and last-execution state. Internal Tmp_* programs are omitted.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listProgramsOut, error) {
		out := listProgramsOut{Programs: []programSummary{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, listProgramsOut{}, err
		}
		for _, c := range scan {
			if u, ok := unavailableFor(d, c, hmenum.FeatureHubPrograms); ok {
				out.Unavailable = append(out.Unavailable, u)
				continue
			}
			h := d.Hubs.HubFor(c)
			if h == nil {
				continue
			}
			for _, p := range h.Programs() {
				if p.Internal() {
					continue
				}
				ps := programSummary{
					ID:           p.ID,
					Name:         p.LegacyName(),
					Description:  p.Description,
					Central:      c,
					LastExecuted: p.LastExecuteTimeString(),
				}
				if active, observed := p.Active(); observed {
					ps.Active = &active
				}
				out.Programs = append(out.Programs, ps)
			}
		}
		return nil, out, nil
	})
}

// --- system variables -------------------------------------------------

type sysvarSummary struct {
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Value     any      `json:"value,omitempty"`
	Unit      string   `json:"unit,omitempty"`
	ValueList []string `json:"value_list,omitempty"`
	Central   string   `json:"central"`
	// LastChanged is when the value changed last, kept across daemon
	// restarts ([hub.Sysvar.LastChangedAt]). Absent for a variable never
	// observed.
	LastChanged *time.Time `json:"last_changed,omitempty"`
}

type listSysvarsOut struct {
	Sysvars []sysvarSummary `json:"sysvars"`
	// Unavailable lists the scanned centrals that do not offer this.
	Unavailable []unavailableEntry `json:"unavailable,omitempty"`
}

func registerListSysvars(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_sysvars",
		Description: "List CCU system variables (sysvars), optionally scoped to one central via central_name. Returns each variable's name, type, current value, unit, and when its value last changed. Internal sysvars are omitted.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listSysvarsOut, error) {
		out := listSysvarsOut{Sysvars: []sysvarSummary{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, listSysvarsOut{}, err
		}
		for _, c := range scan {
			if u, ok := unavailableFor(d, c, hmenum.FeatureHubSysvars); ok {
				out.Unavailable = append(out.Unavailable, u)
				continue
			}
			h := d.Hubs.HubFor(c)
			if h == nil {
				continue
			}
			for _, sv := range h.Sysvars() {
				if sv.Internal() {
					continue
				}
				m := sv.Meta()
				ss := sysvarSummary{
					Name:      sv.LegacyName(),
					Type:      string(m.ValueType),
					Unit:      m.Unit,
					ValueList: m.ValueList,
					Central:   c,
				}
				if v, ok := sv.Value(); ok {
					ss.Value = v.Unwrap()
				}
				if at := sv.LastChangedAt(); !at.IsZero() {
					at = at.UTC()
					ss.LastChanged = &at
				}
				out.Sysvars = append(out.Sysvars, ss)
			}
		}
		return nil, out, nil
	})
}

// --- service messages -------------------------------------------------

type serviceMessageSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DisplayName is the localized rendering of the message code. Name stays
	// the raw CCU string, so an assistant that shows the operator a label
	// needs this one — without it the answer reads "LOWBAT" rather than
	// "Battery low". Empty when no catalogue entry covers the code.
	DisplayName string `json:"display_name,omitempty"`
	// Value is the alarm's value as the CCU prints it, ValueText the
	// value-list entry it resolves to for an enum trigger datapoint.
	// Both omitted when the CCU reports none.
	Value      string `json:"value,omitempty"`
	ValueText  string `json:"value_text,omitempty"`
	Address    string `json:"address,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
	Type       string `json:"type"`
	Timestamp  string `json:"timestamp,omitempty"`
	// LastTimestamp is when the message last recurred. Omitted when the
	// CCU reports no such occurrence.
	LastTimestamp string   `json:"last_timestamp,omitempty"`
	Rooms         []string `json:"rooms,omitempty"`
	Functions     []string `json:"functions,omitempty"`
	Quittable     bool     `json:"quittable"`
	Central       string   `json:"central"`
}

type listServiceMessagesOut struct {
	Messages []serviceMessageSummary `json:"messages"`
	// Unavailable lists the scanned centrals that do not offer this.
	Unavailable []unavailableEntry `json:"unavailable,omitempty"`
}

func registerListServiceMessages(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_service_messages",
		Description: "List active CCU service messages (e.g. low battery, sabotage, communication errors), optionally scoped to one central via central_name. These surface device-maintenance conditions that get_health does not report.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listServiceMessagesOut, error) {
		out := listServiceMessagesOut{Messages: []serviceMessageSummary{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, listServiceMessagesOut{}, err
		}
		for _, c := range scan {
			if u, ok := unavailableFor(d, c, hmenum.FeatureHubServiceMessages); ok {
				out.Unavailable = append(out.Unavailable, u)
				continue
			}
			h := d.Hubs.HubFor(c)
			if h == nil || h.ServiceMessages == nil {
				continue
			}
			msgs := h.ServiceMessages.List()
			for i := range msgs {
				m := &msgs[i]
				out.Messages = append(out.Messages, serviceMessageSummary{
					ID:            m.ID,
					Name:          m.Name,
					DisplayName:   m.DisplayName,
					Value:         m.Value,
					ValueText:     m.ValueText,
					Address:       m.Address,
					DeviceName:    m.DeviceName,
					Type:          m.Type.String(),
					Timestamp:     rfc3339OrEmpty(m.Timestamp),
					LastTimestamp: rfc3339OrEmpty(m.LastTimestamp),
					Rooms:         m.Rooms,
					Functions:     m.Functions,
					Quittable:     m.Quittable,
					Central:       c,
				})
			}
		}
		return nil, out, nil
	})
}

// --- alarm messages ---------------------------------------------------

// alarmMessageSummary describes one active alarm entry. An alarm entry
// has no device, channel or room — the CCU backs it by an alarm system
// variable, not a device datapoint — so this carries only identity and
// timing fields. See [hub.AlarmMessage].
type alarmMessageSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// DisplayName is the localized rendering of the message code; see
	// [serviceMessageSummary.DisplayName].
	DisplayName string `json:"display_name,omitempty"`
	Description string `json:"description,omitempty"`
	Timestamp   string `json:"timestamp,omitempty"`
	// LastTimestamp is when the backing alarm variable last changed.
	// Omitted when the CCU reports no such occurrence.
	LastTimestamp string `json:"last_timestamp,omitempty"`
	Central       string `json:"central"`
}

type listAlarmMessagesOut struct {
	Messages []alarmMessageSummary `json:"messages"`
	// Unavailable lists the scanned centrals that do not offer this.
	Unavailable []unavailableEntry `json:"unavailable,omitempty"`
}

func registerListAlarmMessages(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_alarm_messages",
		Description: "List active CCU alarm messages (the alarm set, distinct from service messages), optionally scoped to one central via central_name.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listAlarmMessagesOut, error) {
		out := listAlarmMessagesOut{Messages: []alarmMessageSummary{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, listAlarmMessagesOut{}, err
		}
		for _, c := range scan {
			if u, ok := unavailableFor(d, c, hmenum.FeatureHubAlarmMessages); ok {
				out.Unavailable = append(out.Unavailable, u)
				continue
			}
			h := d.Hubs.HubFor(c)
			if h == nil || h.Messages == nil {
				continue
			}
			msgs := h.Messages.List()
			for i := range msgs {
				m := &msgs[i]
				out.Messages = append(out.Messages, alarmMessageSummary{
					ID:            m.ID,
					Name:          m.Name,
					DisplayName:   m.DisplayName,
					Description:   m.Description,
					Timestamp:     rfc3339OrEmpty(m.Timestamp),
					LastTimestamp: rfc3339OrEmpty(m.LastTimestamp),
					Central:       c,
				})
			}
		}
		return nil, out, nil
	})
}

// --- inbox (pending devices) ------------------------------------------

type inboxDeviceSummary struct {
	Address      string `json:"address"`
	Name         string `json:"name,omitempty"`
	Model        string `json:"model,omitempty"`
	Interface    string `json:"interface,omitempty"`
	Serial       string `json:"serial,omitempty"`
	Manufacturer string `json:"manufacturer,omitempty"`
	Central      string `json:"central"`
	// PendingCreation marks a device the daemon parked because
	// delay_new_device_creation is enabled; it exists on the CCU but has
	// no data points here until it is accepted.
	PendingCreation bool `json:"pending_creation,omitempty"`
	// AwaitingRelease marks a device that is already accepted and
	// materialised — it can be renamed and assigned rooms now — but is
	// still withheld from the ecosystems until an operator finishes
	// onboarding it. Do not offer to accept such a device: it is
	// accepted. The remaining step is releasing it.
	AwaitingRelease bool `json:"awaiting_release,omitempty"`
}

type listInboxOut struct {
	Devices []inboxDeviceSummary `json:"devices"`
	// Unavailable lists the scanned centrals that do not offer this.
	Unavailable []unavailableEntry `json:"unavailable,omitempty"`
}

func registerListInbox(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_inbox",
		Description: "List devices waiting for acceptance — newly detected devices in the CCU inbox plus any this daemon parked because delay_new_device_creation is enabled (pending_creation), plus devices already accepted but not yet released (awaiting_release) — optionally scoped to one central via central_name. The two flags are different asks: pending_creation needs an accept, awaiting_release needs a release.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listInboxOut, error) {
		out := listInboxOut{Devices: []inboxDeviceSummary{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, listInboxOut{}, err
		}
		for _, c := range scan {
			if u, ok := unavailableFor(d, c, hmenum.FeatureHubInbox); ok {
				out.Unavailable = append(out.Unavailable, u)
				continue
			}
			h := d.Hubs.HubFor(c)
			if h == nil || h.Inbox == nil {
				continue
			}
			inbox := h.Inbox.List()
			for i := range inbox {
				dev := &inbox[i]
				out.Devices = append(out.Devices, inboxDeviceSummary{
					Address:         dev.Address,
					Name:            dev.Name,
					Model:           dev.Model,
					Interface:       dev.Interface,
					Serial:          dev.Serial,
					Manufacturer:    dev.Manufacturer,
					Central:         c,
					PendingCreation: dev.PendingCreation,
					AwaitingRelease: dev.AwaitingRelease,
				})
			}
		}
		return nil, out, nil
	})
}

// --- system info ------------------------------------------------------

type systemInfoCentral struct {
	Central           string `json:"central"`
	ProgramCount      int    `json:"program_count"`
	SysvarCount       int    `json:"sysvar_count"`
	CurrentFirmware   string `json:"current_firmware,omitempty"`
	AvailableFirmware string `json:"available_firmware,omitempty"`
	UpdateAvailable   bool   `json:"update_available"`
	UpdateInProgress  bool   `json:"update_in_progress"`
}

type getSystemInfoOut struct {
	DaemonVersion string              `json:"daemon_version"`
	Centrals      []systemInfoCentral `json:"centrals"`
}

func registerGetSystemInfo(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "get_system_info",
		Description: "Report the daemon version and, per central (optionally scoped via central_name), the program/sysvar counts and CCU firmware-update state (current/available firmware, whether an update is available or running).",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, getSystemInfoOut, error) {
		out := getSystemInfoOut{DaemonVersion: d.Version, Centrals: []systemInfoCentral{}}
		scan, err := centralsToScan(d, in.CentralName)
		if err != nil {
			return nil, getSystemInfoOut{}, err
		}
		for _, c := range scan {
			h := d.Hubs.HubFor(c)
			if h == nil {
				continue
			}
			sic := systemInfoCentral{
				Central:      c,
				ProgramCount: len(h.Programs()),
				SysvarCount:  len(h.Sysvars()),
			}
			if h.Update != nil {
				if info, ok := h.Update.UpdateInfo(); ok {
					sic.CurrentFirmware = info.CurrentFirmware
					sic.AvailableFirmware = info.AvailableFirmware
					sic.UpdateAvailable = info.UpdateAvailable
				}
				sic.UpdateInProgress = h.Update.InProgress()
			}
			out.Centrals = append(out.Centrals, sic)
		}
		return nil, out, nil
	})
}

// --- rooms / functions (device topology) ------------------------------

type namedGroupSummary struct {
	Name        string `json:"name"`
	DeviceCount int    `json:"device_count"`
	// Paths are the taxonomy nodes carrying this name, per central — two
	// rooms of one name on two floors are one entry with two paths.
	Paths []groupNodePath `json:"paths,omitempty"`
}

// groupNodePath locates one taxonomy node carrying a name.
type groupNodePath struct {
	Central string `json:"central"`
	Path    string `json:"path"`
}

type listRoomsOut struct {
	Rooms []namedGroupSummary `json:"rooms"`
}

type listFunctionsOut struct {
	Functions []namedGroupSummary `json:"functions"`
}

// countGroups tallies how many devices reference each group label, scoped
// to one central when want is set. selector pulls the room or function
// labels off a device; it receives the device value directly so the tally
// never depends on a stable iteration order across separate Devices()
// calls.
func countGroups(d Deps, want string, enum taxonomy.EnumID, selector func(dev *device.Device) []string) []namedGroupSummary {
	if d.Devices == nil {
		return []namedGroupSummary{}
	}
	want = strings.TrimSpace(want)
	counts := map[string]int{}
	order := []string{}
	paths := map[string][]groupNodePath{}
	seen := map[groupNodePath]bool{}
	for _, dev := range d.Devices.Devices() {
		central := d.Devices.CentralOf(dev.Address)
		if want != "" && central != want {
			continue
		}
		for _, a := range dev.Taxonomy() {
			np := groupNodePath{Central: central, Path: string(a.Ref.Path)}
			if a.Ref.Enum != enum || a.Name == "" || seen[np] {
				continue
			}
			seen[np] = true
			paths[a.Name] = append(paths[a.Name], np)
		}
		for _, label := range selector(dev) {
			if label == "" {
				continue
			}
			if _, seen := counts[label]; !seen {
				order = append(order, label)
			}
			counts[label]++
		}
	}
	out := make([]namedGroupSummary, 0, len(order))
	for _, name := range order {
		out = append(out, namedGroupSummary{Name: name, DeviceCount: counts[name], Paths: paths[name]})
	}
	return out
}

func registerListRooms(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_rooms",
		Description: "List the configured rooms with the number of devices assigned to each and the taxonomy paths behind each name (two rooms of one name on two floors show two paths), optionally scoped to one central via central_name.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listRoomsOut, error) {
		want := strings.TrimSpace(in.CentralName)
		if want != "" && !centralKnown(d, want) {
			return nil, listRoomsOut{}, errUnknownCentral(d, want)
		}
		rooms := countGroups(d, want, taxonomy.EnumRoom, func(dev *device.Device) []string { return dev.Rooms() })
		return nil, listRoomsOut{Rooms: rooms}, nil
	})
}

func registerListFunctions(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_functions",
		Description: "List the configured functions (Gewerke) with the number of devices assigned to each, optionally scoped to one central via central_name.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in centralScopeIn) (*mcpsdk.CallToolResult, listFunctionsOut, error) {
		want := strings.TrimSpace(in.CentralName)
		if want != "" && !centralKnown(d, want) {
			return nil, listFunctionsOut{}, errUnknownCentral(d, want)
		}
		funcs := countGroups(d, want, taxonomy.EnumFunction, func(dev *device.Device) []string { return dev.Functions() })
		return nil, listFunctionsOut{Functions: funcs}, nil
	})
}

// --- channels ---------------------------------------------------------

// ChannelTypeLabeler resolves the localised label of a channel type. An
// untranslated type answers with the type itself.
type ChannelTypeLabeler interface {
	ChannelTypeLabel(channelType string) string
}

type channelSummary struct {
	Address     string `json:"address"`
	Number      int    `json:"number"`
	Type        string `json:"type"`
	TypeLabel   string `json:"type_label,omitempty"`
	Name        string `json:"name,omitempty"`
	Room        string `json:"room,omitempty"`
	ParamsetKey string `json:"paramset_key,omitempty"`
	DataPoints  int    `json:"data_points"`
	// LinkSourceRoles / LinkTargetRoles are the raw CCU LINK_SOURCE_ROLES /
	// LINK_TARGET_ROLES tokens — they answer whether a channel can act as a
	// direct-link sender, a receiver, or both, without a second call.
	LinkSourceRoles []string `json:"link_source_roles,omitempty"`
	LinkTargetRoles []string `json:"link_target_roles,omitempty"`
}

type listChannelsIn struct {
	Address string `json:"address" jsonschema:"the device address / serial, e.g. 0001D3C99C1234 (device-level, not a channel address)"`
}

type listChannelsOut struct {
	Found    bool             `json:"found"`
	Central  string           `json:"central,omitempty"`
	Channels []channelSummary `json:"channels"`
}

func registerListChannels(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_channels",
		Description: "List the channels of a device by its address, so an agent can discover channel addresses (<device>:<n>) before calling read_paramset. Returns each channel's address, number, type, name, room, data-point count, and its direct-link source/target roles.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listChannelsIn) (*mcpsdk.CallToolResult, listChannelsOut, error) {
		out := listChannelsOut{Channels: []channelSummary{}}
		if d.Devices == nil {
			return nil, out, nil
		}
		dev, ok := d.Devices.Device(ctx, strings.TrimSpace(in.Address))
		if !ok {
			return nil, out, nil
		}
		out.Found = true
		out.Central = d.Devices.CentralOf(dev.Address)
		for _, ch := range dev.Channels() {
			typeLabel := ""
			if d.ChannelTypes != nil {
				typeLabel = d.ChannelTypes.ChannelTypeLabel(ch.LabelType())
			}
			out.Channels = append(out.Channels, channelSummary{
				Address:     ch.Address,
				Number:      ch.Number,
				Type:        ch.Type,
				TypeLabel:   typeLabel,
				Name:        ch.Name(),
				Room:        ch.Room(),
				ParamsetKey: string(ch.ParamsetIn),
				DataPoints:  len(ch.DataPoints()),

				LinkSourceRoles: ch.LinkSourceRoles(),
				LinkTargetRoles: ch.LinkTargetRoles(),
			})
		}
		return nil, out, nil
	})
}

// channelScheduleSummary projects one channel's week profile — enough
// for an agent to answer "does this device have a schedule, what
// profile is active, how many entries does it use" without needing the
// REST schedule surface's full climate/simple entry payloads.
type channelScheduleSummary struct {
	ChannelAddress string `json:"channel_address"`
	// ScheduleType is "climate" (thermostats) or "default" (switches,
	// lights, covers, valves, locks) — mirrors weekprofile.ScheduleType.
	ScheduleType string `json:"schedule_type"`
	EntryCount   int    `json:"entry_count"`
	MaxEntries   int    `json:"max_entries"`
	// AvailableProfiles / CurrentProfile / MinTemp / MaxTemp are climate-only
	// (empty/zero for a default schedule, which has exactly one profile).
	AvailableProfiles []string `json:"available_profiles,omitempty"`
	CurrentProfile    string   `json:"current_profile,omitempty"`
	MinTemp           float64  `json:"min_temp,omitempty"`
	MaxTemp           float64  `json:"max_temp,omitempty"`
	// ScheduleEnabled maps a target-channel key ("1_1") to whether the weekly
	// program currently drives that channel (vs. manual/hold override).
	ScheduleEnabled map[string]bool `json:"schedule_enabled,omitempty"`
}

type getDeviceScheduleIn struct {
	Address string `json:"address" jsonschema:"the device address / serial, e.g. 0001D3C99C1234 (device-level, not a channel address)"`
}

type getDeviceScheduleOut struct {
	Found    bool                     `json:"found"`
	Central  string                   `json:"central,omitempty"`
	Channels []channelScheduleSummary `json:"channels"`
}

// registerGetDeviceSchedule implements `get_device_schedule`, a read
// projection of the device model's week-profile data points — the same
// seam list_channels already reads off d.Devices, so no new dependency
// is introduced. Complements the REST `GET
// /devices/{addr}/channels/{no}/schedule` family with a device-wide,
// agent-friendly summary rather than one call per channel.
func registerGetDeviceSchedule(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "get_device_schedule",
		Description: "Read a device's weekly schedule (week profile): schedule type (climate/default), " +
			"active/available profiles, entry counts, and per-channel schedule-enabled state. " +
			"One entry per channel that carries a schedule; empty when the device has none.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in getDeviceScheduleIn) (*mcpsdk.CallToolResult, getDeviceScheduleOut, error) {
		out := getDeviceScheduleOut{Channels: []channelScheduleSummary{}}
		if d.Devices == nil {
			return nil, out, nil
		}
		dev, ok := d.Devices.Device(ctx, strings.TrimSpace(in.Address))
		if !ok {
			return nil, out, nil
		}
		out.Found = true
		out.Central = d.Devices.CentralOf(dev.Address)
		for _, ch := range dev.Channels() {
			if !ch.HasWeekProfile() {
				continue
			}
			wp := ch.WeekProfile()
			sum := channelScheduleSummary{
				ChannelAddress:  ch.Address,
				EntryCount:      wp.Value(),
				MaxEntries:      wp.MaxEntries(),
				ScheduleEnabled: wp.ScheduleEnabled(),
			}
			if wp.ScheduleType() == weekprofile.ScheduleTypeClimate {
				sum.ScheduleType = "climate"
				sum.AvailableProfiles = wp.AvailableProfiles()
				sum.CurrentProfile = wp.CurrentProfile()
				sum.MinTemp = wp.MinTemp()
				sum.MaxTemp = wp.MaxTemp()
			} else {
				sum.ScheduleType = "default"
			}
			out.Channels = append(out.Channels, sum)
		}
		return nil, out, nil
	})
}
