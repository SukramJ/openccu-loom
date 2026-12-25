// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	paramcoerce "github.com/SukramJ/openccu-loom/internal/parameter"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// deviceSummary is the per-device projection shared by the device tools.
type deviceSummary struct {
	Address   string `json:"address"`
	Model     string `json:"model"`
	Name      string `json:"name"`
	Interface string `json:"interface"`
	Central   string `json:"central"`
	// Released reports whether the device finished onboarding. False
	// means an operator accepted it but has not released it yet: it is
	// listed and configurable, and acting on it as if it were in service
	// is what the release step exists to prevent. Absent (true) for every
	// device on an installation that does not use the wizard.
	Released bool `json:"released"`
	// LastSeen is the last time the device was observed from the CCU —
	// a report, changed or not, or a targeted read; the bulk reseed does
	// not count ([device.Device.LastRefreshed]). Exact, unlike the
	// rate-limited MQTT item. Absent for a device never observed.
	LastSeen *time.Time `json:"last_seen,omitempty"`
}

func summarize(d *device.Device, central string, released bool) deviceSummary {
	s := deviceSummary{
		Released:  released,
		Address:   d.Address,
		Model:     d.Model,
		Name:      d.Name(),
		Interface: string(d.Interface),
		Central:   central,
	}
	if at := d.LastRefreshed(); !at.IsZero() {
		at = at.UTC()
		s.LastSeen = &at
	}
	return s
}

// --- read tools -------------------------------------------------------

type listCentralsIn struct{}

type listCentralsOut struct {
	Centrals []string `json:"centrals" jsonschema:"the configured CCU names; pass one as central_name to scope other tools"`
}

type listDevicesIn struct {
	CentralName string `json:"central_name,omitempty" jsonschema:"optional CCU name to scope the list; omit to list every central's devices"`
}

type listDevicesOut struct {
	Devices []deviceSummary `json:"devices"`
}

type getDeviceIn struct {
	Address string `json:"address" jsonschema:"the device address / serial, e.g. 0001D3C99C1234"`
}

type getDeviceOut struct {
	Found  bool          `json:"found"`
	Device deviceSummary `json:"device"`
}

type listAuditIn struct {
	Limit int `json:"limit,omitempty" jsonschema:"maximum entries to return, newest first (default 50, max 1000)"`
}

type auditSummary struct {
	Timestamp     string `json:"timestamp"`
	User          string `json:"user,omitempty"`
	OnBehalfOf    string `json:"on_behalf_of,omitempty" jsonschema:"who the principal in user asserted it acted for; recorded, never verified"`
	Action        string `json:"action"`
	Central       string `json:"central,omitempty" jsonschema:"the CCU the change was recorded on; empty for a daemon-wide change and for rows recorded before the central was"`
	DeviceAddress string `json:"device_address,omitempty"`
	Parameter     string `json:"parameter,omitempty"`
	Note          string `json:"note,omitempty"`
}

type listAuditOut struct {
	Entries []auditSummary `json:"entries"`
}

type listIncidentsIn struct {
	CentralName string `json:"central_name,omitempty" jsonschema:"optional CCU name to scope the result; omit to span every central"`
	Limit       int    `json:"limit,omitempty" jsonschema:"maximum entries to return, newest first (default 50, max 1000)"`
}

type incidentSummary struct {
	ID          string `json:"id"`
	When        string `json:"when"`
	Component   string `json:"component"`
	Severity    string `json:"severity"`
	Summary     string `json:"summary"`
	Detail      string `json:"detail,omitempty"`
	Type        string `json:"type,omitempty"`
	InterfaceID string `json:"interface_id,omitempty"`
	Code        string `json:"code,omitempty" jsonschema:"diagnosis code of a timeline row"`
	ReportID    string `json:"report_id,omitempty" jsonschema:"id of the diagnostic report that proves the row's diagnosis"`
}

type listIncidentsOut struct {
	Incidents []incidentSummary `json:"incidents"`
}

type readParamsetIn struct {
	Address string `json:"address" jsonschema:"the channel address, e.g. 0001D3C99C1234:1"`
	Key     string `json:"key" jsonschema:"the paramset key: MASTER (configuration) or VALUES (current state)"`
}

type readParamsetOut struct {
	Values map[string]any `json:"values"`
}

type readLinkParamsetIn struct {
	ReceiverChannelAddress string `json:"receiver_channel_address" jsonschema:"the channel address the link terminates on, e.g. 0001D3C99C1234:1"`
	SenderChannelAddress   string `json:"sender_channel_address" jsonschema:"the peer channel address on the other end of the link"`
}

type readLinkParamsetOut struct {
	Values map[string]any `json:"values"`
}

type getHealthIn struct{}

type healthComponentSummary struct {
	Name   string `json:"name"`
	Status string `json:"status"`
}

type getHealthOut struct {
	Overall    string                   `json:"overall"`
	Components []healthComponentSummary `json:"components"`
	// Gauges carries the daemon's numeric health readings, keyed by gauge
	// name. Omitted when none are registered. It is where the latency legs
	// live: `ws.heartbeat_rtt_ms` is the distance to the client asking,
	// `mqtt.publish_ack_ms` the distance to the broker, and the CCU's own
	// round-trip surfaces per central as `connection_latency_ms` on the hub
	// metrics rather than here.
	Gauges map[string]float64 `json:"gauges,omitempty"`
}

// resolveDataPoint resolves the VALUES data point for a channel address +
// parameter through the device model, returning nil when the model does
// not carry it (channel not hydrated, unknown parameter). It is the seam
// the write path uses to reach a parameter's descriptor so it can coerce
// the incoming value against it, exactly as the REST PUT /value handler
// does.
func resolveDataPoint(ctx context.Context, devices DeviceLister, channelAddress, parameterName string) device.ParameterDataPoint {
	if devices == nil {
		return nil
	}
	dev, ok := devices.Device(ctx, hmtypes.DeviceAddress(channelAddress))
	if !ok || dev == nil {
		return nil
	}
	ch := dev.Channel(channelAddress)
	if ch == nil {
		return nil
	}
	return ch.Parameter(hmenum.Parameter(parameterName))
}

// parseParamsetKey accepts the two channel-scoped paramset keys, MASTER
// and VALUES. LINK is deliberately not returned here: a LINK paramset is
// identified by a channel PAIR (receiver + sender), which this
// single-string signature has no way to carry, so LINK reads and writes go
// through their own tools (read_link_paramset, write_link_paramset) and
// LINK edit-lock keys are built by [editLockKey] instead of this parser.
//
// Case and surrounding whitespace are normalised first so a lower-case
// spelling from an agent still resolves; the normalised string then goes
// through the strict [hmenum.ParseParamsetKey], so nothing but a wire key
// is ever forwarded.
func parseParamsetKey(s string) (hmenum.ParamsetKey, bool) {
	key, ok := hmenum.ParseParamsetKey(strings.ToUpper(strings.TrimSpace(s)))
	if !ok || key == hmenum.ParamsetKeyLink {
		return "", false
	}
	return key, true
}

// editLockKey builds the edit-lock registry key for a MASTER or LINK edit
// session. LINK is keyed by the channel pair —
// channel:{address}:LINK:{peer} — the same grammar links.put_paramset and
// links.apply_profile enforce over WS, because a LINK paramset belongs to
// a channel pair: two links on one channel are two independent resources,
// and locking the channel alone would block an editor working a different
// partner. MASTER keeps the channel-only key.
func editLockKey(keyName, address, peer string) (string, error) {
	switch keyName {
	case "MASTER":
		return "channel:" + address + ":" + string(hmenum.ParamsetKeyMaster), nil
	case "LINK":
		if peer == "" {
			return "", errors.New("peer_address is required when key is LINK")
		}
		return "channel:" + address + ":" + string(hmenum.ParamsetKeyLink) + ":" + peer, nil
	default:
		return "", fmt.Errorf("key must be MASTER or LINK, got %q", keyName)
	}
}

// registerOperatorStateTools registers the read tools over what the daemon
// tells its operator about itself: the audit trail, the incident journal,
// the open diagnoses and the active warnings. Each is registered only when
// its source is wired.
func registerOperatorStateTools(s *mcpsdk.Server, d Deps) {
	if d.Audit != nil {
		registerListAudit(s, d)
	}
	if d.Incidents != nil {
		registerListIncidents(s, d)
	}
	if d.Diagnoses != nil {
		registerListDiagnoses(s, d)
	}
	if d.Warnings != nil {
		registerListWarnings(s, d)
	}
}

// registerReadTools wires the always-available read surface. Each tool
// gates on its own dependency so a partial wiring never exposes a tool
// that cannot answer.
//
// Tool names follow one taxonomy across the whole MCP surface so the
// catalogue reads as a single design rather than a grab-bag:
//
//   - list_<plural>   — enumerate like entities (list_devices, list_programs)
//   - get_<singular>  — fetch one record or an overall view (get_device, get_health)
//   - read_<noun>     — read a keyed sub-structure (read_paramset)
//   - <verb>_<noun>   — write / action tools (set_datapoint, trigger_program)
//
// Names also use the project's compact domain vocabulary (central,
// datapoint, paramset, sysvar) rather than verbose spelled-out forms.
// Every central-spanning read tool takes an optional central_name.
func registerReadTools(s *mcpsdk.Server, d Deps) {
	registerListCentrals(s, d)
	registerListDevices(s, d)
	registerGetDevice(s, d)
	if d.Projection != nil {
		registerGetDeviceProjection(s, d)
	}
	registerOperatorStateTools(s, d)
	if d.Paramsets != nil {
		registerReadParamset(s, d)
		registerReadLinkParamset(s, d)
	}
	if d.ParamsetApply != nil && d.Devices != nil {
		registerListParamsetApplyTargets(s, d)
	}
	if d.Health != nil {
		registerGetHealth(s, d)
	}
	if d.RSSIMatrix != nil {
		registerGetRSSIMatrix(s, d)
		registerGetReceiverProposal(s, d)
	}
	if d.Alarm != nil {
		registerListAlarmZones(s, d)
		registerListTriggeredMotion(s, d)
	}
	if d.Security != nil {
		registerGetSecurityStatus(s, d)
	}
	// Device-topology read tools project the device model directly.
	if d.Devices != nil {
		registerListRooms(s, d)
		registerListFunctions(s, d)
		registerListChannels(s, d)
		registerGetDeviceSchedule(s, d)
	}
	// Hub-aggregate read tools span the configured centrals via the
	// already-wired HubResolver + CentralLister seams.
	if d.Hubs != nil && d.Centrals != nil {
		registerListPrograms(s, d)
		registerListSysvars(s, d)
		registerListServiceMessages(s, d)
		registerListAlarmMessages(s, d)
		registerListInbox(s, d)
		registerGetSystemInfo(s, d)
	}
	// Operational-domain read tools each project a single narrow REST
	// facade the daemon already wires for its own routes: the Matter
	// bridge, stored CCU backups, and the add-on self-updater. The
	// bridge and the self-updater are each one instance per daemon, not
	// one per CCU, so neither tool takes central_name; list_backups
	// does, since each stored archive names the central it backs up.
	if d.Matter != nil {
		registerGetMatterStatus(s, d)
	}
	if d.MatterDiagnostics != nil {
		registerMatterDiagnosticReportReads(s, d)
	}
	if d.DiagnosticReports != nil {
		registerDiagnosticReportReads(s, d)
	}
	if d.Backups != nil {
		registerListBackups(s, d)
	}
	if d.AddonUpdate != nil {
		registerGetAddonUpdateStatus(s, d)
	}
	// The REST-parity tools (tests/contract/mcp_rest_parity_test.go keeps
	// restDomainsAwaitingMCPTools empty): groups, areas, interfaces,
	// visibility, links, schedules. Each projects a single narrow
	// REST facade; a nil seam leaves its tool unregistered.
	if d.Groups != nil {
		registerListGroups(s, d)
	}
	if d.Taxonomy != nil {
		registerGetTaxonomy(s, d)
	}
	if d.Areas != nil {
		registerListAreas(s, d)
	}
	if d.Interfaces != nil {
		registerListInterfaces(s, d)
	}
	if d.Visibility != nil && d.Centrals != nil {
		registerListHiddenParameters(s, d)
	}
	if d.Links != nil {
		registerListLinks(s, d)
	}
	if d.Schedules != nil {
		registerListSchedules(s, d)
	}
}

func registerListCentrals(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_centrals",
		Description: "List the configured Homematic CCUs (centrals). The returned names are the scoping dimension for every other tool.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, _ listCentralsIn) (*mcpsdk.CallToolResult, listCentralsOut, error) {
		var names []string
		if d.Centrals != nil {
			names = d.Centrals.Names()
		}
		return nil, listCentralsOut{Centrals: names}, nil
	})
}

func registerListDevices(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_devices",
		Description: "List devices, optionally scoped to one central via central_name. Each entry carries `released`: false means an operator accepted the device but has not finished onboarding it, so it is configurable but not yet in service — do not act on it as if it were. `last_seen` (RFC 3339, absent if never observed) is the last time the device was heard from the CCU, whether or not a value changed.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listDevicesIn) (*mcpsdk.CallToolResult, listDevicesOut, error) {
		out := listDevicesOut{Devices: []deviceSummary{}}
		if d.Devices == nil {
			return nil, out, nil
		}
		want := strings.TrimSpace(in.CentralName)
		if want != "" && !centralKnown(d, want) {
			return nil, listDevicesOut{}, errUnknownCentral(d, want)
		}
		// The GET /devices?central= rule: with a central the list is that
		// central's devices, decided by the scoped resolution (identity,
		// since the unbound list carries one entry per central for a
		// repeated address), and `released` is that central's hold alone.
		ctx = hmreqctx.WithCentralScope(ctx, want)
		for _, dev := range d.Devices.Devices() {
			central := want
			if want == "" {
				central = d.Devices.CentralOf(dev.Address)
			} else if held, ok := d.Devices.Device(ctx, dev.Address); !ok || held != dev {
				continue
			}
			out.Devices = append(out.Devices, summarize(dev, central, d.Devices.Released(ctx, dev.Address)))
		}
		return nil, out, nil
	})
}

func registerGetDevice(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "get_device",
		Description: "Look up a single device by address, with its owning central and `last_seen`, the last time it was heard from the CCU.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in getDeviceIn) (*mcpsdk.CallToolResult, getDeviceOut, error) {
		if d.Devices == nil {
			return nil, getDeviceOut{}, nil
		}
		dev, ok := d.Devices.Device(ctx, strings.TrimSpace(in.Address))
		if !ok {
			return nil, getDeviceOut{Found: false}, nil
		}
		return nil, getDeviceOut{Found: true, Device: summarize(dev, d.Devices.CentralOf(dev.Address), d.Devices.Released(ctx, dev.Address))}, nil
	})
}

// callerIsAdmin reports whether the identity the mount's resolve chain
// attached to the session context has the admin role.
//
// The mount gates the whole tool set at a single role — viewer, or
// operator once writes are allowed — which is the right bar for the read
// surface as a whole but one step below the bar a few individual tools
// need. A tool whose REST twin is mounted With(admin) re-checks here so
// both surfaces draw the same boundary; everything else keeps trusting
// the mount.
func callerIsAdmin(ctx context.Context) bool {
	id, ok := auth.IdentityFrom(ctx)
	return ok && id.HasRole(auth.RoleAdmin)
}

// callerSubject is the actor an audit row records for a write driven
// through this surface: the identity the mount's resolve chain attached
// to the request, the same one [callerIsAdmin] judges. Without it the
// change-log answers "who changed this?" with an empty cell for every
// assistant-driven write, which is the one question the log exists for.
// Empty only when no identity was resolved — a tool set mounted without
// authentication.
func callerSubject(ctx context.Context) string {
	id, ok := auth.IdentityFrom(ctx)
	if !ok {
		return ""
	}
	return id.Subject
}

func registerListAudit(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_audit",
		Description: "Read the recent configuration change-log (who changed what, when). Newest first. Requires an admin identity.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listAuditIn) (*mcpsdk.CallToolResult, listAuditOut, error) {
		// REST mounts GET /audit With(admin): the change-log names which
		// operator changed which credential-bearing section, which device
		// parameters were written and the notes attached to both. A viewer
		// identity must not read it here either.
		if !callerIsAdmin(ctx) {
			return nil, listAuditOut{}, errors.New("the configuration change-log is admin-only")
		}
		limit := in.Limit
		if limit <= 0 {
			limit = 50
		}
		if limit > 1000 {
			limit = 1000
		}
		entries := d.Audit.List(limit)
		out := listAuditOut{Entries: make([]auditSummary, 0, len(entries))}
		for i := range entries {
			e := &entries[i]
			out.Entries = append(out.Entries, auditSummary{
				Timestamp:     e.Timestamp.UTC().Format(time.RFC3339),
				User:          e.User,
				OnBehalfOf:    e.OnBehalfOf,
				Action:        string(e.Action),
				Central:       e.Central,
				DeviceAddress: e.DeviceAddress,
				Parameter:     e.Parameter,
				Note:          e.Note,
			})
		}
		return nil, out, nil
	})
}

func registerListIncidents(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "list_incidents",
		Description: "Read the incident timeline: one row per diagnosis that opened or cleared (with its code and the id of the report that proves it). Newest first. Optionally scope to one CCU via central_name.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in listIncidentsIn) (*mcpsdk.CallToolResult, listIncidentsOut, error) {
		limit := in.Limit
		if limit <= 0 {
			limit = 50
		}
		if limit > 1000 {
			limit = 1000
		}
		incidents := d.Incidents.Incidents()
		// Optional central filter: Component is "<central>" or
		// "<central>/<interface>" (toAPIIncident), so match the central
		// segment exactly.
		if central := strings.TrimSpace(in.CentralName); central != "" {
			filtered := incidents[:0:0]
			for i := range incidents {
				if c := incidents[i].Component; c == central || strings.HasPrefix(c, central+"/") {
					filtered = append(filtered, incidents[i])
				}
			}
			incidents = filtered
		}
		// Newest first; Incidents() ordering is not guaranteed, so sort
		// explicitly before clamping to the limit.
		sort.SliceStable(incidents, func(i, j int) bool {
			return incidents[i].When.After(incidents[j].When)
		})
		if len(incidents) > limit {
			incidents = incidents[:limit]
		}
		out := listIncidentsOut{Incidents: make([]incidentSummary, 0, len(incidents))}
		for i := range incidents {
			inc := &incidents[i]
			out.Incidents = append(out.Incidents, incidentSummary{
				ID:          inc.ID,
				When:        inc.When.UTC().Format(time.RFC3339),
				Component:   inc.Component,
				Severity:    inc.Severity,
				Summary:     inc.Summary,
				Detail:      inc.Detail,
				Type:        inc.Type,
				InterfaceID: inc.InterfaceID,
				Code:        inc.Code,
				ReportID:    inc.ReportID,
			})
		}
		return nil, out, nil
	})
}

type listDiagnosesIn struct {
	CentralName string `json:"central_name,omitempty" jsonschema:"optional CCU name to scope the result; omit to span every central"`
}

type listDiagnosesOut struct {
	Diagnoses []hmapi.Diagnosis `json:"diagnoses"`
}

func registerListDiagnoses(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "list_diagnoses",
		Description: "List the open diagnoses: conditions such as a CCU that cannot be reached, refused credentials or a callback path the CCU cannot use, " +
			"each with a catalogue code, who has to act (responsibility), whether the verdict is inferred (likely), its scope and the placeholder values. " +
			"The codes are those of the shared CCU diagnosis catalogue; the same set GET /diagnoses serves. Optionally scope to one CCU via central_name.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in listDiagnosesIn) (*mcpsdk.CallToolResult, listDiagnosesOut, error) {
		open := d.Diagnoses.OpenDiagnoses(ctx, strings.TrimSpace(in.CentralName))
		out := listDiagnosesOut{Diagnoses: make([]hmapi.Diagnosis, 0, len(open))}
		for i := range open {
			out.Diagnoses = append(out.Diagnoses, diagnosis.ToAPI(&open[i]))
		}
		return nil, out, nil
	})
}

func registerReadParamset(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "read_paramset",
		Description: "Read a device paramset: MASTER (configuration) or VALUES (current state) for a channel address.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in readParamsetIn) (*mcpsdk.CallToolResult, readParamsetOut, error) {
		key, ok := parseParamsetKey(in.Key)
		if !ok {
			return nil, readParamsetOut{}, fmt.Errorf("key must be MASTER or VALUES, got %q", in.Key)
		}
		values, err := d.Paramsets.GetParamset(ctx, strings.TrimSpace(in.Address), key)
		if err != nil {
			return nil, readParamsetOut{}, fmt.Errorf("read paramset: %w", err)
		}
		return nil, readParamsetOut{Values: values}, nil
	})
}

// registerReadLinkParamset implements `read_link_paramset`, the LINK
// counterpart of read_paramset. LINK has no fixed key string — the CCU
// addresses it by the peer channel — so this tool takes the channel pair
// explicitly rather than a `key` argument. Reads are always available, no
// edit lock required. Mirrors WS `links.get_paramset`
// (commands_default.go, linksGetParamsetHandler).
func registerReadLinkParamset(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "read_link_paramset",
		Description: "Read a device's LINK paramset for one channel pair: the configuration a direct link carries between receiver_channel_address and sender_channel_address.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in readLinkParamsetIn) (*mcpsdk.CallToolResult, readLinkParamsetOut, error) {
		receiver := strings.TrimSpace(in.ReceiverChannelAddress)
		sender := strings.TrimSpace(in.SenderChannelAddress)
		if receiver == "" || sender == "" {
			return nil, readLinkParamsetOut{}, errors.New("receiver_channel_address and sender_channel_address are required")
		}
		values, err := d.Paramsets.GetLinkParamset(ctx, receiver, sender)
		if err != nil {
			return nil, readLinkParamsetOut{}, fmt.Errorf("read link paramset: %w", err)
		}
		return nil, readLinkParamsetOut{Values: values}, nil
	})
}

func registerGetHealth(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "get_health",
		Description: "Report the daemon's health: an overall status, per-component status (CCU connectivity, subsystems), and the numeric gauges — including the client, broker and controller latency legs.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, _ getHealthIn) (*mcpsdk.CallToolResult, getHealthOut, error) {
		out := getHealthOut{
			Overall:    string(d.Health.Overall()),
			Components: []healthComponentSummary{},
		}
		for _, c := range d.Health.Snapshot() {
			out.Components = append(out.Components, healthComponentSummary{
				Name:   c.Name,
				Status: string(c.Status),
			})
		}
		if g := d.Health.Gauges(); len(g) > 0 {
			out.Gauges = g
		}
		return nil, out, nil
	})
}

// --- write tools (gated by AllowWrites) -------------------------------

type setDatapointIn struct {
	CentralName string `json:"central_name" jsonschema:"the CCU that holds the device (required; the call acts on that CCU's device)"`
	Address     string `json:"address" jsonschema:"the channel address to write, e.g. 0001D3C99C1234:4"`
	Parameter   string `json:"parameter" jsonschema:"the parameter name, e.g. STATE or LEVEL"`
	Value       any    `json:"value" jsonschema:"the value to write (boolean, number, or string as the parameter expects)"`
}

type setDatapointOut struct {
	OK bool `json:"ok"`
}

type writeParamsetIn struct {
	CentralName string         `json:"central_name" jsonschema:"the CCU that holds the device (required; the call acts on that CCU's device)"`
	Address     string         `json:"address" jsonschema:"the channel address, e.g. 0001D3C99C1234:1"`
	Key         string         `json:"key" jsonschema:"the paramset key: MASTER or VALUES"`
	Values      map[string]any `json:"values" jsonschema:"the parameter→value map to write"`
	// EditToken carries the edit-lock token a MASTER/LINK write must
	// present under strict enforcement, mirroring the WS paramset.put
	// `edit_token` field. Open an edit session first to obtain it.
	// Ignored for VALUES writes.
	EditToken string `json:"edit_token,omitempty" jsonschema:"edit-lock token for a MASTER write; obtain it by opening an edit session for the channel"`
}

type writeParamsetOut struct {
	OK bool `json:"ok"`
	// Report is absent for a VALUES write, which is not read back.
	Report *paramsetWriteReportOut `json:"report,omitempty" jsonschema:"post-write read-back of a MASTER write: what was sent and where the stored value differs"`
}

// paramsetWriteReportOut is the read-back comparison of a configuration
// write. An interface process may answer ok and still drop, clamp or coerce
// a value, so an assistant must see the divergences rather than a bare ok.
type paramsetWriteReportOut struct {
	Written             []string                `json:"written" jsonschema:"parameter names sent to the CCU, sorted"`
	ReadbackDivergences []paramsetDivergenceOut `json:"readback_divergences" jsonschema:"parameters whose stored value after the write differs from the sent one; empty means every value is stored as sent"`
	ReadbackError       string                  `json:"readback_error,omitempty" jsonschema:"set when the post-write read failed; the divergences are then unknown, not empty"`
}

// paramsetDivergenceOut names one parameter stored differently than sent.
type paramsetDivergenceOut struct {
	Parameter string `json:"parameter"`
	// Sent and Stored are paramset values whose type depends on the
	// parameter (bool, number, string, list), hence any.
	Sent any `json:"sent"`
	// Stored is null when the parameter is absent from the stored paramset.
	Stored any `json:"stored"`
}

// writeReportOut maps the domain report onto the tool output; nil stays nil.
func writeReportOut(report *interfaces.ParamsetWriteReport) *paramsetWriteReportOut {
	if report == nil {
		return nil
	}
	out := &paramsetWriteReportOut{
		Written:             append([]string{}, report.Written...),
		ReadbackDivergences: make([]paramsetDivergenceOut, 0, len(report.Divergences)),
		ReadbackError:       report.ReadbackError,
	}
	for _, d := range report.Divergences {
		out.ReadbackDivergences = append(out.ReadbackDivergences,
			paramsetDivergenceOut{Parameter: d.Parameter, Sent: d.Sent, Stored: d.Stored})
	}
	return out
}

type writeLinkParamsetIn struct {
	CentralName            string         `json:"central_name" jsonschema:"the CCU that holds the receiver channel (required; the call acts on that CCU's channel)"`
	ReceiverChannelAddress string         `json:"receiver_channel_address" jsonschema:"the channel address the link terminates on, e.g. 0001D3C99C1234:1"`
	SenderChannelAddress   string         `json:"sender_channel_address" jsonschema:"the peer channel address on the other end of the link"`
	Values                 map[string]any `json:"values" jsonschema:"the parameter→value map to write to the LINK paramset"`
	// EditToken carries the edit-lock token for the per-pair key
	// channel:{receiver_channel_address}:LINK:{sender_channel_address}.
	// Open it with open_edit_session (key LINK, peer_address set to
	// sender_channel_address).
	EditToken string `json:"edit_token,omitempty" jsonschema:"edit-lock token for the receiver/sender pair; obtain it by opening an edit session with key LINK and peer_address set to sender_channel_address"`
}

type writeLinkParamsetOut struct {
	OK     bool                    `json:"ok"`
	Report *paramsetWriteReportOut `json:"report,omitempty" jsonschema:"post-write read-back of the LINK write: what was sent and where the stored value differs"`
}

type openEditSessionIn struct {
	Address string `json:"address" jsonschema:"the channel address to lock, e.g. 0001D3C99C1234:1"`
	Key     string `json:"key" jsonschema:"the paramset key to lock: MASTER or LINK"`
	// PeerAddress is required when Key is LINK: it is the sender channel
	// of the pair, and together with Address (the receiver) builds the
	// per-pair lock key channel:{address}:LINK:{peer_address}. Ignored
	// for MASTER.
	PeerAddress string `json:"peer_address,omitempty" jsonschema:"required when key is LINK: the peer (sender) channel address the lock is scoped to"`
}

type openEditSessionOut struct {
	// Opened is false when another live session already holds the lock;
	// Token is then empty and the caller must retry once it is released
	// (Close, or the registry's own TTL) instead of writing.
	Opened  bool      `json:"opened"`
	Token   string    `json:"token,omitempty"`
	Key     string    `json:"key"`
	Expires time.Time `json:"expires,omitzero"`
}

type closeEditSessionIn struct {
	Address string `json:"address" jsonschema:"the channel address the session was opened for"`
	Key     string `json:"key" jsonschema:"the paramset key the session was opened for: MASTER or LINK"`
	// PeerAddress is required when Key is LINK, matching the value passed
	// to open_edit_session — see openEditSessionIn.PeerAddress.
	PeerAddress string `json:"peer_address,omitempty" jsonschema:"required when key is LINK: the peer (sender) channel address the session was opened for"`
	EditToken   string `json:"edit_token" jsonschema:"the token open_edit_session returned"`
}

type closeEditSessionOut struct {
	// Closed is false when the key was already unheld or edit_token did
	// not match its current holder — the lock is not this caller's to
	// release either way, so nothing was changed.
	Closed bool `json:"closed"`
}

type triggerProgramIn struct {
	CentralName string `json:"central_name" jsonschema:"the CCU that owns the program (required)"`
	ProgramID   string `json:"program_id" jsonschema:"the CCU program ID (ISE object id)"`
}

type triggerProgramOut struct {
	OK bool `json:"ok"`
}

// registerWriteTools wires the write surface. Called when AllowWrites is
// set; each tool still gates on its own dependency so a partial wiring
// never exposes a half-functional tool.
func registerWriteTools(s *mcpsdk.Server, d Deps) {
	if d.Writer != nil {
		registerSetDatapoint(s, d)
	}
	if d.Paramsets != nil {
		registerWriteParamset(s, d)
		registerWriteLinkParamset(s, d)
	}
	if d.ParamsetApply != nil && d.Devices != nil {
		registerApplyParamsetToChannels(s, d)
	}
	if d.ConfigRepair != nil {
		registerRepairDeviceConfig(s, d)
	}
	if d.ConfigCache != nil {
		registerClearDeviceConfigCache(s, d)
	}
	if d.RFInterface != nil {
		registerAssignRFInterface(s, d)
	}
	if d.EditLocks != nil {
		registerOpenEditSession(s, d)
		registerCloseEditSession(s, d)
	}
	if d.Hubs != nil {
		registerTriggerProgram(s, d)
	}
	if d.MatterDiagnostics != nil {
		registerTriggerMatterDiagnosis(s, d)
	}
	if d.DiagnosticReports != nil {
		registerCutDiagnosticReport(s, d)
	}
	if d.AlarmControl != nil {
		registerArmAlarmZone(s, d)
		registerDisarmAlarmZone(s, d)
		registerResetMotion(s, d)
	}
}

func registerSetDatapoint(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "set_datapoint",
		Description: "Write a value to a device data point. Requires central_name; the named central must own the device.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in setDatapointIn) (*mcpsdk.CallToolResult, setDatapointOut, error) {
		central := strings.TrimSpace(in.CentralName)
		address := strings.TrimSpace(in.Address)
		parameter := strings.TrimSpace(in.Parameter)
		if central == "" || address == "" || parameter == "" {
			return nil, setDatapointOut{}, errors.New("central_name, address and parameter are required")
		}
		// Multi-CCU safety: central_name is explicit and authoritative,
		// never an implicit fallback (ADR 0002). The call is bound to it,
		// so the descriptor lookup and the write both act on that
		// central's device even when another CCU repeats the address.
		ctx, err := bindDeviceCentral(ctx, d, central, address)
		if err != nil {
			return nil, setDatapointOut{}, err
		}
		// Coerce the JSON value against the parameter descriptor before it
		// reaches the wire — the same first step the REST PUT /value handler
		// takes. MCP JSON numbers arrive as float64, so an INTEGER given 21
		// or a BOOL given a number would otherwise reach the CCU mistyped,
		// and an ENUM given its option label would be sent verbatim instead
		// of the integer index the CCU expects. A parameter the model does
		// not carry (unhydrated channel, unknown parameter) falls through
		// with the raw value, preserving the prior best-effort behaviour.
		writeValue := in.Value
		if dp := resolveDataPoint(ctx, d.Devices, address, parameter); dp != nil {
			pv, cerr := paramcoerce.Coerce(dp.ParameterData(), in.Value)
			if cerr != nil {
				return nil, setDatapointOut{}, fmt.Errorf("coerce value: %w", cerr)
			}
			writeValue = pv.Unwrap()
		}
		// CommandPriorityHigh mirrors the REST default for user-initiated
		// writes — never the zero value (CommandPriorityCritical).
		if err := d.Writer.SetValue(ctx, address, hmenum.Parameter(parameter), writeValue, hmenum.CommandPriorityHigh); err != nil {
			return nil, setDatapointOut{}, fmt.Errorf("set value: %w", err)
		}
		if d.Audit != nil {
			audit.RecordFrom(ctx, d.Audit, audit.Entry{
				Timestamp:     time.Now().UTC(),
				User:          callerSubject(ctx),
				Action:        audit.ActionDataPointWrite,
				DeviceAddress: address,
				Parameter:     parameter,
				Note:          "via mcp",
			})
		}
		return nil, setDatapointOut{OK: true}, nil
	})
}

func registerWriteParamset(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "write_paramset",
		Description: "Write a device paramset (MASTER configuration or VALUES state). Requires central_name; the named central must own the device. LINK is not supported here — a LINK paramset belongs to a channel pair; use write_link_paramset.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in writeParamsetIn) (*mcpsdk.CallToolResult, writeParamsetOut, error) {
		central := strings.TrimSpace(in.CentralName)
		address := strings.TrimSpace(in.Address)
		if central == "" || address == "" {
			return nil, writeParamsetOut{}, errors.New("central_name and address are required")
		}
		if len(in.Values) == 0 {
			return nil, writeParamsetOut{}, errors.New("values must not be empty")
		}
		if strings.EqualFold(strings.TrimSpace(in.Key), "LINK") {
			return nil, writeParamsetOut{}, errors.New(
				"key LINK is not supported by write_paramset; a LINK paramset belongs to a channel pair — use write_link_paramset instead",
			)
		}
		key, ok := parseParamsetKey(in.Key)
		if !ok {
			return nil, writeParamsetOut{}, fmt.Errorf("key must be MASTER or VALUES, got %q", in.Key)
		}
		ctx, err := bindDeviceCentral(ctx, d, central, address)
		if err != nil {
			return nil, writeParamsetOut{}, err
		}
		// Strict edit-lock enforcement for MASTER configuration writes,
		// mirroring the REST enforceEditLock gate and the WS paramset.put
		// handler: MASTER is a configuration write that requires holding the
		// per-channel edit lock, so a write another editor's open session is
		// protected against cannot arrive through this sibling instead.
		// Verify returns false when no session holds the lock and when the
		// token does not match, so the lock is required always — not only
		// under contention. A nil verifier disables enforcement (test-only
		// escape hatch). LINK never reaches this point — it is refused
		// above, before a key is even parsed.
		if d.EditLocks != nil && key == hmenum.ParamsetKeyMaster {
			lockKey := "channel:" + address + ":" + string(key)
			if !d.EditLocks.Verify(lockKey, strings.TrimSpace(in.EditToken)) {
				return nil, writeParamsetOut{}, fmt.Errorf(
					"edit lock required for %s write on %s; open an edit session and pass edit_token", key, address,
				)
			}
		}
		// The paramset domain this tool writes through records the change
		// itself, with the per-parameter before/after pairs. A row added
		// here would be a second entry for one write — the change history
		// would show the same write twice, once with values and once
		// without, so an operator counting or diffing changes sees one that
		// never happened.
		//
		// Provenance rides the request context instead, the same way the
		// program trigger below stamps itself: without it an assistant's
		// write and an operator's write are indistinguishable afterwards,
		// and "who changed this" is the first question asked about one.
		ctx = hmreqctx.WithOperation(ctx, "mcp:paramset-write")
		report, err := d.Paramsets.PutParamset(ctx, address, key, in.Values)
		if err != nil {
			return nil, writeParamsetOut{}, fmt.Errorf("write paramset: %w", err)
		}
		return nil, writeParamsetOut{OK: true, Report: writeReportOut(report)}, nil
	})
}

// registerWriteLinkParamset implements `write_link_paramset`, the LINK
// counterpart write_paramset refuses to perform (ADR 0069). It routes
// through the same [ParamsetService.PutLinkParamset] method the WS
// `links.put_paramset` handler calls (linksPutParamsetHandler,
// commands_default.go) — there is exactly one LINK write path in this
// daemon, and this tool does not become a second one.
func registerWriteLinkParamset(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "write_link_paramset",
		Description: "Write a device's LINK paramset for one channel pair. Requires central_name; the named central must own the receiver channel (receiver_channel_address). Configuration write — requires the per-pair edit lock (open_edit_session with key LINK and peer_address set to sender_channel_address).",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in writeLinkParamsetIn) (*mcpsdk.CallToolResult, writeLinkParamsetOut, error) {
		central := strings.TrimSpace(in.CentralName)
		receiver := strings.TrimSpace(in.ReceiverChannelAddress)
		sender := strings.TrimSpace(in.SenderChannelAddress)
		if central == "" || receiver == "" || sender == "" {
			return nil, writeLinkParamsetOut{}, errors.New("central_name, receiver_channel_address and sender_channel_address are required")
		}
		if len(in.Values) == 0 {
			return nil, writeLinkParamsetOut{}, errors.New("values must not be empty")
		}
		// Same central binding write_paramset performs, on the receiver
		// channel — the peer may live behind a different interface, but
		// the write itself targets the receiver's backend.
		ctx, err := bindDeviceCentral(ctx, d, central, receiver)
		if err != nil {
			return nil, writeLinkParamsetOut{}, err
		}
		// A LINK write is configuration and holds the same per-pair lock
		// links.put_paramset enforces over WS and PUT
		// /devices/{addr}/link-ps/{peer} enforces over REST:
		// channel:{receiver}:LINK:{sender}, never the channel-wide
		// MASTER-style key. A nil verifier disables enforcement (test-only
		// escape hatch).
		if d.EditLocks != nil {
			lockKey := "channel:" + receiver + ":" + string(hmenum.ParamsetKeyLink) + ":" + sender
			if !d.EditLocks.Verify(lockKey, strings.TrimSpace(in.EditToken)) {
				return nil, writeLinkParamsetOut{}, fmt.Errorf(
					"edit lock required for LINK write on %s; open an edit session for %s and pass edit_token", receiver, lockKey,
				)
			}
		}
		ctx = hmreqctx.WithOperation(ctx, "mcp:link-paramset-write")
		report, err := d.Paramsets.PutLinkParamset(ctx, receiver, sender, in.Values)
		if err != nil {
			return nil, writeLinkParamsetOut{}, fmt.Errorf("write link paramset: %w", err)
		}
		return nil, writeLinkParamsetOut{OK: true, Report: writeReportOut(report)}, nil
	})
}

// editLockSubject is the fixed identity open_edit_session records on
// the lock it opens. The REST route records the subject string the
// client sends in the request body (advisory, for the "locked by"
// banner — the route itself sits behind the operator gate); MCP write
// tools have no per-call human identity of their own (the mount
// authenticates the transport, not each tool call — see the package
// doc comment), so every MCP-opened lock is attributed to this
// constant rather than left blank or fabricated.
const editLockSubject = "mcp"

// registerOpenEditSession implements `open_edit_session`, the MCP-side
// counterpart of REST `POST /sessions/edit` and the seam write_paramset /
// write_link_paramset's MASTER/LINK gate needs: without a way to mint a
// token, that gate makes every MASTER or LINK write unreachable over MCP
// even though it never rejects a legitimate one over REST or WS. LINK
// requires peer_address — without it, opening a lock for LINK would either
// fail or silently fall back to a channel-wide key, and the channel-wide
// grammar was retired (a LINK paramset belongs to a channel pair; two
// links on one channel are two independent resources).
func registerOpenEditSession(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name: "open_edit_session",
		Description: "Acquire the edit lock a MASTER write_paramset or LINK write_link_paramset call requires " +
			"(pass peer_address for LINK). Returns a token to pass as the write tool's edit_token, and the " +
			"deadline the lock expires at if not renewed. Call close_edit_session when done, or let it expire.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in openEditSessionIn) (*mcpsdk.CallToolResult, openEditSessionOut, error) {
		address := strings.TrimSpace(in.Address)
		if address == "" {
			return nil, openEditSessionOut{}, errors.New("address is required")
		}
		keyName := strings.ToUpper(strings.TrimSpace(in.Key))
		lockKey, err := editLockKey(keyName, address, strings.TrimSpace(in.PeerAddress))
		if err != nil {
			return nil, openEditSessionOut{}, err
		}
		lock, opened := d.EditLocks.Open(lockKey, editLockSubject)
		if !opened {
			return nil, openEditSessionOut{Key: keyName},
				fmt.Errorf("edit lock for %s is already held by another session; retry once it is released or expires", lockKey)
		}
		return nil, openEditSessionOut{Opened: true, Token: lock.Token, Key: keyName, Expires: lock.Expires}, nil
	})
}

// registerCloseEditSession implements `close_edit_session`, releasing a
// lock open_edit_session opened. Mirrors REST `DELETE /sessions/edit`.
func registerCloseEditSession(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "close_edit_session",
		Description: "Release an edit lock opened by open_edit_session, e.g. once a write_paramset MASTER write or write_link_paramset LINK write completes.",
	}, func(_ context.Context, _ *mcpsdk.CallToolRequest, in closeEditSessionIn) (*mcpsdk.CallToolResult, closeEditSessionOut, error) {
		address := strings.TrimSpace(in.Address)
		if address == "" {
			return nil, closeEditSessionOut{}, errors.New("address is required")
		}
		keyName := strings.ToUpper(strings.TrimSpace(in.Key))
		lockKey, err := editLockKey(keyName, address, strings.TrimSpace(in.PeerAddress))
		if err != nil {
			return nil, closeEditSessionOut{}, err
		}
		token := strings.TrimSpace(in.EditToken)
		if token == "" {
			return nil, closeEditSessionOut{}, errors.New("edit_token is required")
		}
		closed := d.EditLocks.Close(lockKey, token)
		return nil, closeEditSessionOut{Closed: closed}, nil
	})
}

func registerTriggerProgram(s *mcpsdk.Server, d Deps) {
	mcpsdk.AddTool(s, &mcpsdk.Tool{
		Name:        "trigger_program",
		Description: "Run a CCU automation program by its ID on the named central.",
	}, func(ctx context.Context, _ *mcpsdk.CallToolRequest, in triggerProgramIn) (*mcpsdk.CallToolResult, triggerProgramOut, error) {
		central := strings.TrimSpace(in.CentralName)
		programID := strings.TrimSpace(in.ProgramID)
		if central == "" || programID == "" {
			return nil, triggerProgramOut{}, errors.New("central_name and program_id are required")
		}
		hubModel := d.Hubs.HubFor(central)
		if hubModel == nil {
			return nil, triggerProgramOut{}, fmt.Errorf("unknown central %q", central)
		}
		prog, ok := hubModel.Program(programID)
		if !ok {
			return nil, triggerProgramOut{}, fmt.Errorf("program %q not found on central %q", programID, central)
		}
		// Stamp the surface so the program-execute audit/log subscriber
		// can attribute the run to the MCP server. That subscriber
		// (cmd/openccu-loom/program_execute_audit.go) is the ONE audit and
		// log writer for program runs on every route — REST, WS, MQTT and
		// this tool alike — so no entry is recorded here: a second row made
		// every MCP-triggered run read as if it had run twice, which is
		// precisely the question the audit record exists to answer.
		ctx = hmreqctx.WithOperation(ctx, "mcp:program-trigger")
		if err := prog.Execute(ctx); err != nil {
			return nil, triggerProgramOut{}, fmt.Errorf("execute program: %w", err)
		}
		return nil, triggerProgramOut{OK: true}, nil
	})
}
