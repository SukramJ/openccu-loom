// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package handlers

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// SnapshotEnvelope is the wire shape of `GET /api/v1/snapshot`.
// The endpoint dumps the daemon's structural state in one round
// trip — useful for cold-restore tooling, periodic external backups,
// and debugging session replays. Run-time values (current data
// point readings) live alongside metadata so the snapshot is
// genuinely self-contained.
type SnapshotEnvelope struct {
	GeneratedAt string           `json:"generated_at"`
	Devices     []DeviceSummary  `json:"devices"`
	Programs    []ProgramSummary `json:"programs,omitempty"`
	Sysvars     []SysvarSummary  `json:"sysvars,omitempty"`
	Rooms       []RoomEntry      `json:"rooms,omitempty"`
	Functions   []FunctionEntry  `json:"functions,omitempty"`
	Interfaces  []InterfaceState `json:"interfaces,omitempty"`
	// DeviceChannels is populated only when the caller opts in via
	// `?include=channels` (or `data_points`). It nests each device's
	// channels — and, with `data_points`, their data points — so an
	// external client can bootstrap structure + values in one round trip
	// instead of N×M per-channel calls. Kept parallel to Devices so the
	// flat summary list stays byte-identical for clients that do not ask
	// for nesting.
	DeviceChannels []SnapshotDeviceChannels `json:"device_channels,omitempty"`
}

// SnapshotDeviceChannels groups one device's channels under its address
// for the nested snapshot shape. A slice (not a map) keeps the ordering
// deterministic.
type SnapshotDeviceChannels struct {
	DeviceAddress string                 `json:"device_address"`
	Channels      []SnapshotChannelEntry `json:"channels"`
}

// SnapshotChannelEntry is a ChannelSummary plus, when `?include=data_points`
// is set, the channel's data points. The embedded summary's
// `data_points_count` stays alongside the expanded `data_points` list.
type SnapshotChannelEntry struct {
	ChannelSummary
	DataPoints []DataPointSummary `json:"data_points,omitempty"`
}

// snapshotChannelLine is the NDJSON `kind:"channel"` shape: a channel
// summary stamped with its parent device address so the stream stays
// self-routable line by line.
type snapshotChannelLine struct {
	DeviceAddress string `json:"device_address"`
	*ChannelSummary
}

// snapshotDataPointLine is the NDJSON `kind:"data_point"` shape: a data
// point summary stamped with its parent channel address.
type snapshotDataPointLine struct {
	ChannelAddress string `json:"channel_address"`
	*DataPointSummary
}

// snapshotLine is one NDJSON line. Data precedes Kind because the stream
// was first written as map[string]any, whose keys encoding/json sorts —
// the struct reproduces those bytes. The encoder is always handed a
// pointer, and Data holds pointers into the envelope: since Go 1.27,
// encoding/json runs on the v2 engine, which copies every value it cannot
// address into a fresh allocation, and doing that per line made a large
// stream allocate roughly a third more.
type snapshotLine struct {
	Data any    `json:"data"`
	Kind string `json:"kind"`
}

// SnapshotDeps bundles the indices Snapshot pulls from. Every field
// is optional — a missing source contributes an empty slice rather
// than failing the whole request.
type SnapshotDeps struct {
	Devices    DeviceIndex
	Hub        HubIndex
	Interfaces InterfaceIndex
	// Labels resolves channel-type and parameter labels for the nested
	// `?include=` shape. Nil is safe — entries then carry empty labels.
	Labels ParameterLabeler
}

// snapshotInclude captures which nested entities the caller asked for.
type snapshotInclude struct {
	channels   bool
	dataPoints bool
}

// Snapshot dumps the structural state. Negotiates response shape by
// Accept header:
//
//   - default (`application/json` or no Accept) — one envelope object
//     in a single JSON response (friendly for small installations and
//     quick `curl | jq`).
//   - `application/x-ndjson` — line-delimited stream: one entity per
//     line, each `{"kind": ..., "data": ...}`. The client need not hold
//     the full payload in memory; the daemon still assembles the
//     envelope before it writes the first line.
//
// Always answers 200 — sources that aren't wired just contribute empty
// lists / no lines.
//
// Privacy: callers may pass `?anonymize=1` (or `true`) to receive an
// anonymised copy; [anonymiseSnapshot] names what is replaced. CCU
// addresses, numeric values, and structural relationships stay intact so
// the snapshot remains useful for diagnostics. Applies to both response
// shapes.
func Snapshot(deps SnapshotDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		env := buildSnapshotEnvelope(r.Context(), deps, snapshotIncludes(r), strings.TrimSpace(r.URL.Query().Get("central")),
			r.URL.Query().Get("released_only") == "true")
		if wantsAnonymise(r) {
			anonymiseSnapshot(&env)
		}
		if wantsNDJSON(r) {
			writeSnapshotNDJSON(w, env)
			return
		}
		JSON(w, http.StatusOK, env)
	}
}

// snapshotIncludes parses the `?include=` query parameter. Tokens are
// comma-separated; `channels` nests each device's channels and
// `data_points` additionally expands each channel's data points (and
// implies `channels`, since a data point only makes sense under its
// channel). Unknown tokens are ignored.
func snapshotIncludes(r *http.Request) snapshotInclude {
	var inc snapshotInclude
	if r == nil {
		return inc
	}
	for tok := range strings.SplitSeq(r.URL.Query().Get("include"), ",") {
		switch strings.TrimSpace(tok) {
		case "channels":
			inc.channels = true
		case "data_points", "data-points":
			inc.dataPoints = true
			inc.channels = true
		}
	}
	return inc
}

// buildSnapshotEnvelope assembles the envelope from the deps. Pulled
// out of [Snapshot] so the NDJSON path can reuse the same source-of-truth
// projection.
//
// A non-empty `central` scopes the device tree (devices + channels) and
// the hub entities (programs + sysvars) to that one CCU via exact match
// on the canonical central name. Rooms and functions are not
// central-tagged in the model and stay fleet-wide.
func buildSnapshotEnvelope(ctx context.Context, deps SnapshotDeps, inc snapshotInclude, centralName string, releasedOnly bool) SnapshotEnvelope {
	env := SnapshotEnvelope{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	if deps.Devices != nil {
		devs := deps.Devices.Devices()
		if centralName != "" {
			scoped := make([]*device.Device, 0, len(devs))
			for _, d := range devs {
				if deps.Devices.CentralOf(d.Address) == centralName {
					scoped = append(scoped, d)
				}
			}
			devs = scoped
		}
		sort.Slice(devs, func(i, j int) bool { return devs[i].Address < devs[j].Address })
		env.Devices = make([]DeviceSummary, 0, len(devs))
		// The nested channels cover exactly the devices listed.
		listed := make([]*device.Device, 0, len(devs))
		for _, d := range devs {
			released := deps.Devices.Released(ctx, d.Address)
			// Same opt-in as GET /devices: a snapshot is what an
			// ecosystem client seeds from, and it is also what the
			// Config UI reloads. Only the caller knows which it is.
			if releasedOnly && !released {
				continue
			}
			listed = append(listed, d)
			env.Devices = append(env.Devices, toDeviceSummary(d, deps.Devices.CentralOf(d.Address), released))
		}
		if inc.channels {
			env.DeviceChannels = snapshotDeviceChannels(ctx, deps.Devices, listed, deps.Labels, inc.dataPoints)
		}
		env.Rooms = snapshotRooms(deps.Devices)
		env.Functions = snapshotFunctions(deps.Devices)
	}
	if deps.Hub != nil {
		env.Programs = filterProgramsByCentral(snapshotPrograms(deps.Hub), centralName)
		env.Sysvars = filterSysvarsByCentral(snapshotSysvars(deps.Hub), centralName)
	}
	if deps.Interfaces != nil {
		env.Interfaces = snapshotInterfaces(deps.Interfaces)
	}
	return env
}

// filterProgramsByCentral keeps only programs owned by central; an empty
// central returns the input unchanged (fleet-wide).
func filterProgramsByCentral(programs []ProgramSummary, centralName string) []ProgramSummary {
	if centralName == "" {
		return programs
	}
	out := make([]ProgramSummary, 0, len(programs))
	for i := range programs {
		if programs[i].Central == centralName {
			out = append(out, programs[i])
		}
	}
	return out
}

// filterSysvarsByCentral keeps only sysvars owned by central; an empty
// central returns the input unchanged (fleet-wide).
func filterSysvarsByCentral(sysvars []SysvarSummary, centralName string) []SysvarSummary {
	if centralName == "" {
		return sysvars
	}
	out := make([]SysvarSummary, 0, len(sysvars))
	for i := range sysvars {
		if sysvars[i].Central == centralName {
			out = append(out, sysvars[i])
		}
	}
	return out
}

// wantsNDJSON reports whether the client opts into the streaming
// shape. Recognises `application/x-ndjson` in any Accept entry
// (q-values ignored — first match wins).
func wantsNDJSON(r *http.Request) bool {
	if r == nil {
		return false
	}
	for part := range strings.SplitSeq(r.Header.Get("Accept"), ",") {
		mt := strings.TrimSpace(part)
		// Strip parameters (e.g. "application/x-ndjson; q=0.9").
		if i := strings.Index(mt, ";"); i >= 0 {
			mt = strings.TrimSpace(mt[:i])
		}
		if mt == "application/x-ndjson" || mt == "application/ndjson" {
			return true
		}
	}
	return false
}

// writeSnapshotNDJSON streams the envelope one entity per line.
// The first line is a `meta` record with `generated_at`; subsequent
// lines are `{kind, data}` per entity in deterministic order
// (interfaces → devices → rooms → functions → programs → sysvars).
// Nested channel and data-point lines (when requested) follow the
// devices, and rooms / functions precede programs / sysvars. The order
// is a streaming order chosen so a parent is always emitted before its
// children; it is not the field order of [SnapshotEnvelope]. Consumers
// route each line by its `kind`, so they can rebuild the envelope by
// buffering regardless of order.
func writeSnapshotNDJSON(w http.ResponseWriter, env SnapshotEnvelope) {
	w.Header().Set("Content-Type", "application/x-ndjson")
	enc := json.NewEncoder(w)
	flusher, _ := w.(http.Flusher)

	line := &snapshotLine{}
	emit := func(kind string, data any) {
		line.Kind, line.Data = kind, data
		_ = enc.Encode(line)
		if flusher != nil {
			flusher.Flush()
		}
	}

	emit("meta", map[string]any{"generated_at": env.GeneratedAt})
	for i := range env.Interfaces {
		emit("interface", &env.Interfaces[i])
	}
	for i := range env.Devices {
		emit("device", &env.Devices[i])
	}
	// Nested channels / data points (only present when the caller opted
	// in via ?include=). Each line carries the parent coordinate so a
	// stream consumer can route it without buffering the whole device.
	for i := range env.DeviceChannels {
		dc := &env.DeviceChannels[i]
		for j := range dc.Channels {
			ch := &dc.Channels[j]
			emit("channel", &snapshotChannelLine{
				DeviceAddress:  dc.DeviceAddress,
				ChannelSummary: &ch.ChannelSummary,
			})
			for k := range ch.DataPoints {
				emit("data_point", &snapshotDataPointLine{
					ChannelAddress:   ch.Address,
					DataPointSummary: &ch.DataPoints[k],
				})
			}
		}
	}
	for i := range env.Rooms {
		emit("room", &env.Rooms[i])
	}
	for i := range env.Functions {
		emit("function", &env.Functions[i])
	}
	for i := range env.Programs {
		emit("program", &env.Programs[i])
	}
	for i := range env.Sysvars {
		emit("sysvar", &env.Sysvars[i])
	}
}

// wantsAnonymise reports whether the request opts into the privacy
// mode. Accepts the exact strings `1`, `true`, `True`, `TRUE`, `yes` and
// `Yes` on the `anonymize` (US) and `anonymise` (UK) query parameters.
func wantsAnonymise(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, key := range []string{"anonymize", "anonymise"} {
		switch r.URL.Query().Get(key) {
		case "1", "true", "True", "TRUE", "yes", "Yes":
			return true
		}
	}
	return false
}

// anonymiseSnapshot replaces the text an operator typed, in place.
// Identifiers used as join keys (addresses, ReGa ids, central names) stay
// intact so the envelope is still self-consistent. Tokenised are the names of
// devices, channels, sub-devices, programs, sysvars, rooms and functions
// wherever they appear, the taxonomy nodes, the composed data-point names
// (they can carry the channel name), the state labels of a sysvar, text
// values and the host of an interface. Blanked are the descriptions of
// programs and sysvars and the rule summaries of a program, which quote
// object names inside running text.
//
// Tokens are stable hashes (12 hex chars from SHA-256) so the same
// input always yields the same anonymised output — diagnostics that
// span two snapshots can still correlate "device foo".
//
// String slices are replaced, never written through: some of them are the
// model's own.
func anonymiseSnapshot(env *SnapshotEnvelope) {
	for i := range env.Devices {
		d := &env.Devices[i]
		d.Name = anonToken("device", d.Name)
		d.Rooms = mapStrings(d.Rooms, anonRoom)
		d.Functions = mapStrings(d.Functions, anonFunction)
		anonymiseTaxonomy(d.Taxonomy)
	}
	for i := range env.DeviceChannels {
		for j := range env.DeviceChannels[i].Channels {
			anonymiseSnapshotChannel(&env.DeviceChannels[i].Channels[j])
		}
	}
	for i := range env.Programs {
		p := &env.Programs[i]
		p.UniqueID = anonHubKey(p.UniqueID, "program", p.Name)
		p.ID = anonHubKey(p.ID, "program", "")
		p.Name = anonToken("program", p.Name)
		p.Description, p.ConditionSummary, p.ActivitySummary = "", "", ""
	}
	for i := range env.Sysvars {
		s := &env.Sysvars[i]
		s.UniqueID = anonHubKey(s.UniqueID, "sysvar", s.Name)
		s.Name = anonToken("sysvar", s.Name)
		s.Description = ""
		s.Value = anonTextValue(s.Value)
		s.ValueList = mapStrings(s.ValueList, anonText)
		s.ValueName0, s.ValueName1 = anonText(s.ValueName0), anonText(s.ValueName1)
	}
	for i := range env.Rooms {
		env.Rooms[i].Name = anonRoom(env.Rooms[i].Name)
	}
	for i := range env.Functions {
		env.Functions[i].Name = anonFunction(env.Functions[i].Name)
	}
	for i := range env.Interfaces {
		env.Interfaces[i].Host = anonToken("host", env.Interfaces[i].Host)
	}
}

// anonymiseSnapshotChannel is the channel part of [anonymiseSnapshot]. What
// the CCU's descriptors supply — parameter names, labels, numeric and enum
// values — stays intact.
func anonymiseSnapshotChannel(ch *SnapshotChannelEntry) {
	ch.Name = anonToken("channel", ch.Name)
	ch.SubDeviceName = anonToken("channel", ch.SubDeviceName)
	ch.Room = anonRoom(ch.Room)
	ch.Rooms = mapStrings(ch.Rooms, anonRoom)
	ch.Functions = mapStrings(ch.Functions, anonFunction)
	anonymiseTaxonomy(ch.Taxonomy)
	for i := range ch.DataPoints {
		dp := &ch.DataPoints[i]
		dp.TranslatedName = anonToken("name", dp.TranslatedName)
		if dp.Type == string(hmenum.ParameterTypeString) {
			dp.Value = anonTextValue(dp.Value)
		}
	}
}

// anonymiseTaxonomy tokenises the nodes in place. A node id can be derived
// from the node's name, so every path segment is tokenised on its own, which
// keeps parent and child paths comparable. An enum other than rooms and
// functions is one the operator defined.
func anonymiseTaxonomy(nodes []TaxonomyAssignment) {
	path := func(p string) string {
		return strings.Join(mapStrings(strings.Split(p, "/"), func(id string) string { return anonToken("node", id) }), "/")
	}
	for i := range nodes {
		n := &nodes[i]
		n.Path, n.ParentPath = path(n.Path), path(n.ParentPath)
		switch taxonomy.EnumID(n.Enum) {
		case taxonomy.EnumRoom:
			n.Name = anonRoom(n.Name)
		case taxonomy.EnumFunction:
			n.Name = anonFunction(n.Name)
		default:
			n.Enum, n.Name = anonToken("enum", n.Enum), anonToken("node", n.Name)
		}
	}
}

func anonRoom(name string) string     { return anonToken("room", name) }
func anonFunction(name string) string { return anonToken("fn", name) }
func anonText(text string) string     { return anonToken("text", text) }

// anonTextValue tokenises a text value and returns every other kind as it is.
// any: a value is whatever the wire decoded to.
func anonTextValue(v any) any {
	if s, ok := v.(string); ok {
		return anonText(s)
	}
	return v
}

// logicKeyMark opens the segment [routingkey.LogicKeySegment] builds.
const logicKeyMark = "logic_"

// anonHubKey tokenises the part of a hub entity's key or id that a person can
// have chosen: the Logic key an openccu-lite object carries instead of a ReGa
// id, or the slug of the name, the form a key has until the id is known.
func anonHubKey(key, kind, name string) string {
	if at := strings.LastIndex(key, logicKeyMark); at >= 0 && routingkey.IsLogicKeySegment(key[at:]) {
		at += len(logicKeyMark)
		return key[:at] + anonToken("logic", key[at:])
	}
	slug := routingkey.HubSlug(name)
	if slug == "" || !strings.HasSuffix(key, "_"+slug) {
		return key
	}
	return strings.TrimSuffix(key, slug) + anonToken(kind, name)
}

// anonToken returns a stable 12-char SHA-256 prefix for value, scoped
// by kind so the same string in different fields yields different
// tokens. Empty inputs return an empty string so structurally-empty
// fields stay empty.
func anonToken(kind, value string) string {
	if value == "" {
		return ""
	}
	h := sha256.Sum256([]byte(kind + ":" + value))
	return kind + "_" + hex.EncodeToString(h[:6])
}

// snapshotDeviceChannels nests each device's channels (and, when
// withDataPoints is set, their data points) using the same projection
// helpers the per-channel REST endpoints use. devs is expected pre-sorted
// by the caller so the output ordering is deterministic.
func snapshotDeviceChannels(ctx context.Context, idx DeviceIndex, devs []*device.Device, labels ParameterLabeler, withDataPoints bool) []SnapshotDeviceChannels {
	out := make([]SnapshotDeviceChannels, 0, len(devs))
	for _, d := range devs {
		// Resolve the canonical-unique_id serial suffix once per device — all
		// its channels share the same owning central.
		serial := ""
		if idx != nil {
			serial = idx.SerialSuffix(idx.CentralOf(d.Address))
		}
		chans := d.Channels()
		entries := make([]SnapshotChannelEntry, 0, len(chans))
		for _, ch := range chans {
			// The snapshot spans every central and is never bound to one, so
			// the channel's central comes from the unbound address lookup.
			entry := SnapshotChannelEntry{ChannelSummary: toChannelSummary(ch, labels, serialSuffixForChannel(ctx, idx, ch))}
			if withDataPoints {
				dps := ch.DataPoints()
				entry.DataPoints = make([]DataPointSummary, 0, len(dps))
				for _, dp := range dps {
					entry.DataPoints = append(entry.DataPoints, toDataPointSummary(dp, labels, ch, serial))
				}
			}
			entries = append(entries, entry)
		}
		out = append(out, SnapshotDeviceChannels{DeviceAddress: d.Address, Channels: entries})
	}
	return out
}

// snapshotRooms mirrors ListRooms's aggregation. Kept inline rather
// than extracted to a shared helper because the list-endpoint and
// the snapshot may diverge later (e.g. snapshot wants device-address
// lists per room, while the list view stays at counts).
func snapshotRooms(idx DeviceIndex) []RoomEntry {
	counts := map[string]int{}
	for _, d := range idx.Devices() {
		for _, r := range d.Rooms() {
			counts[r]++
		}
	}
	out := make([]RoomEntry, 0, len(counts))
	for name, c := range counts {
		out = append(out, RoomEntry{Name: name, DeviceCount: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// snapshotFunctions is the function-side counterpart to
// snapshotRooms.
func snapshotFunctions(idx DeviceIndex) []FunctionEntry {
	counts := map[string]int{}
	for _, d := range idx.Devices() {
		for _, f := range d.Functions() {
			counts[f]++
		}
	}
	out := make([]FunctionEntry, 0, len(counts))
	for name, c := range counts {
		out = append(out, FunctionEntry{Name: name, DeviceCount: c})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// snapshotPrograms mirrors the list-programs filtering so
// SnapshotEnvelope.Programs and `/programs` cover the same set. It walks
// every central's hub: HubIndex.Hub() is the first central's hub alone,
// so reading it would drop every other CCU's programs from an export
// documented as self-contained — and return nothing at all for
// `?central=` naming any but the first.
func snapshotPrograms(idx HubIndex) []ProgramSummary {
	var out []ProgramSummary
	for _, nh := range idx.Hubs() {
		if nh.Hub == nil {
			continue
		}
		// The hub always holds internal programs; the snapshot mirrors the
		// list endpoint's default and omits them unless the central opted in
		// via include_internal_programs.
		includeInternal := nh.Hub.IncludeInternalProgramsDefault()
		serial := idx.SerialSuffix(nh.Central)
		for _, p := range nh.Hub.Programs() {
			if p.Internal() && !includeInternal {
				continue
			}
			active, observed := p.Active()
			entry := ProgramSummary{
				ID:          p.ID,
				Name:        p.LegacyName(),
				Description: p.Description,
				Central:     nh.Central,
				UniqueID:    p.CanonicalUniqueID(serial),
			}
			if observed {
				v := active
				entry.Active = &v
			}
			entry.ConditionSummary, entry.ActivitySummary = p.RuleSummary()
			out = append(out, entry)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// snapshotSysvars projects every central's sysvars into the wire
// summary. Mirrors what `GET /sysvars` returns — including its walk over
// all hubs, for the same reason [snapshotPrograms] does.
func snapshotSysvars(idx HubIndex) []SysvarSummary {
	var out []SysvarSummary
	for _, nh := range idx.Hubs() {
		if nh.Hub == nil {
			continue
		}
		serial := idx.SerialSuffix(nh.Central)
		for _, s := range nh.Hub.Sysvars() {
			sum := toSysvarSummary(s, serial)
			sum.Central = nh.Central
			out = append(out, sum)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// snapshotInterfaces drains the InterfaceIndex into the wire
// state used by the existing `/interfaces` handler.
func snapshotInterfaces(idx InterfaceIndex) []InterfaceState {
	out := idx.Interfaces()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
