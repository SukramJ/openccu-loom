// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hub

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/model/naming"
	"github.com/SukramJ/openccu-loom/internal/model/taxonomy"
	"github.com/SukramJ/openccu-loom/internal/payload"
)

// RoomMutator is the optional CCU-side write-path for room
// assignments. Implementations dispatch a Rega script.
type RoomMutator interface {
	SetDeviceRooms(ctx context.Context, deviceAddress string, rooms []string) error
}

// FunctionMutator is the optional CCU-side write-path for function
// (Gewerk) assignments. Implementations dispatch a Rega script.
type FunctionMutator interface {
	SetDeviceFunctions(ctx context.Context, deviceAddress string, functions []string) error
}

// TaxonomyPathMutator is the optional write path that assigns an address
// to taxonomy nodes by reference rather than by name — the only way to
// name one of two nodes that share a display name. A system with nested
// taxonomies implements it on its room mutator; replacing an address's
// nodes of enum keeps its other enums' assignments.
type TaxonomyPathMutator interface {
	SetTaxonomyRefs(ctx context.Context, address string, enum taxonomy.EnumID, refs []taxonomy.Ref) error
}

// TaxonomyAdmin is the optional write path for taxonomy *nodes* of a
// system whose taxonomies nest (openccu-lite). Parent is a path inside
// the enum, empty for the root; position is the zero-based place among
// the siblings, nil to append.
type TaxonomyAdmin interface {
	CreateNode(ctx context.Context, enum taxonomy.EnumID, parent taxonomy.Path, name string) (taxonomy.Ref, error)
	RenameNode(ctx context.Context, r taxonomy.Ref, name string) error
	MoveNode(ctx context.Context, r taxonomy.Ref, parent taxonomy.Path, position *int) error
	DeleteNode(ctx context.Context, r taxonomy.Ref) error
}

// CreatedNode is a node a create made: the CCU's numeric object id where
// the system has one (0 otherwise), and the node's reference.
type CreatedNode struct {
	LegacyID int
	Ref      taxonomy.Ref
}

// RoomAdmin is the optional CCU-side write-path for room *entity*
// lifecycle (create / rename / delete), as opposed to per-device
// assignment. Implementations dispatch Rega scripts. The wired
// RoomMutator may also satisfy this; Hub type-asserts for it.
type RoomAdmin interface {
	// CreateRoom creates a room and returns its new CCU object ID.
	CreateRoom(ctx context.Context, name string) (int, error)
	RenameRoom(ctx context.Context, oldName, newName string) error
	DeleteRoom(ctx context.Context, name string) error
}

// FunctionAdmin is the subsection (Gewerk) counterpart of RoomAdmin.
type FunctionAdmin interface {
	CreateFunction(ctx context.Context, name string) (int, error)
	RenameFunction(ctx context.Context, oldName, newName string) error
	DeleteFunction(ctx context.Context, name string) error
}

// UserLevelReader reads a CCU user's permission level (UserLevel) via a
// privileged ReGa script. Used by the CCU authentication provider to map
// a CCU user to a Loom role. The wired RoomMutator may also satisfy it.
type UserLevelReader interface {
	// GetUserLevel returns the user's UserLevel (8/2/1/0) or -1 when the
	// user does not exist. username must be pre-sanitised by the caller.
	GetUserLevel(ctx context.Context, username string) (int, error)
}

// ErrNoUserLevelReader is returned by UserLevelRemote when no CCU-side
// reader is wired (e.g. the central has no JSON-RPC writer yet).
var ErrNoUserLevelReader = errors.New("hub: no user-level reader configured")

// ErrRoomExists / ErrFunctionExists signal a name collision on create.
var (
	ErrRoomExists     = errors.New("hub: room already exists")
	ErrFunctionExists = errors.New("hub: function already exists")
	// ErrRoomNotFound / ErrFunctionNotFound signal a missing target on
	// rename / delete.
	ErrRoomNotFound     = errors.New("hub: room not found")
	ErrFunctionNotFound = errors.New("hub: function not found")
	// ErrCentralAmbiguous / ErrCentralNotFound are raised by the
	// room/function admin path when a multi-CCU operation omits the
	// central name, or names an unknown one. They live here (not in the
	// adapter) so the REST handler can map them without importing the
	// adapter package (which would cycle through the ws bridge).
	ErrCentralAmbiguous = errors.New("hub: central name required (multiple CCUs)")
	ErrCentralNotFound  = errors.New("hub: central not found")
)

// SysvarCreateSpec carries every field `POST /sysvars` can set on a new
// CCU system variable. Empty string fields adopt the CCU default; the
// value-label fields (ValueName0/1) apply to binary (BOOL/ALARM)
// variables only and default to the CCU's own "false"/"true" text when
// left empty.
type SysvarCreateSpec struct {
	Name        string
	ValueType   string
	Unit        string
	Min         string
	Max         string
	Description string
	ValueList   []string
	ValueName0  string
	ValueName1  string
	// Channel optionally binds the new variable to a device channel
	// ("ADDR:idx", the CCU "Kanalzuordnung"). Empty leaves the variable
	// unassigned. The adapter resolves the address to the channel's ReGa
	// ise id before it reaches the CCU.
	Channel string
}

// SysvarUpdateSpec carries every field `PATCH /sysvars/{name}` can change
// on an existing variable without altering its type. Empty string fields
// leave the corresponding CCU metadata untouched; a non-empty NewName
// renames the variable. Visible and Logged are tri-state: nil leaves the
// flag as-is, a non-nil pointer sets it.
type SysvarUpdateSpec struct {
	Name    string // current (target) sysvar name
	NewName string
	Unit    string
	// Min / Max are the numeric-bound controls. An empty string leaves the
	// stored bound alone; a non-empty numeric string sets it. There is no
	// removal path — a numeric sysvar always carries both bounds.
	Min         string
	Max         string
	Description string
	ValueList   []string
	ValueName0  string
	ValueName1  string
	Visible     *bool
	Logged      *bool
	// Channel is the tri-state channel-assignment control ("Kanalzuordnung").
	// nil leaves the assignment untouched; a non-nil pointer sets it — an
	// empty string clears the assignment (ise id -1), a channel address
	// ("ADDR:idx") assigns it. The adapter resolves the address to the
	// channel's ReGa ise id before it reaches the CCU.
	Channel *string
}

// changedFields names the fields the update carries, for its audit entry.
func (s *SysvarUpdateSpec) changedFields() string {
	var fields []string
	if s.NewName != "" && s.NewName != s.Name {
		fields = append(fields, "name="+strconv.Quote(s.NewName))
	}
	for _, f := range []struct {
		name string
		set  bool
	}{
		{"unit", s.Unit != ""},
		{"min", s.Min != ""},
		{"max", s.Max != ""},
		{"description", s.Description != ""},
		{"value_list", len(s.ValueList) > 0},
		{"value_name_0", s.ValueName0 != ""},
		{"value_name_1", s.ValueName1 != ""},
		{"visible", s.Visible != nil},
		{"logged", s.Logged != nil},
		{"channel", s.Channel != nil},
	} {
		if f.set {
			fields = append(fields, f.name)
		}
	}
	return strings.Join(fields, " ")
}

// SysvarMutator is the optional CCU-side write-path for sysvars.
// Implementations dispatch ReGa scripts; nil leaves the hub in
// in-memory-only mode (Create/Delete return ErrNoSysvarMutator).
type SysvarMutator interface {
	CreateSysvar(ctx context.Context, spec SysvarCreateSpec) error
	UpdateSysvar(ctx context.Context, spec SysvarUpdateSpec) error
	DeleteSysvar(ctx context.Context, name string) error
}

// ErrNoSysvarMutator is returned by Hub.Create/DeleteSysvar when no
// CCU-side mutator is wired. The REST handler surfaces this as a
// 503 so the SPA can show "feature not configured" instead of a
// generic upstream error.
var ErrNoSysvarMutator = errors.New("hub: no sysvar mutator configured")

// ErrSysvarNotFound signals a PATCH/rename against a sysvar the CCU no longer
// has: the update ReGa script emits "" (rather than "ok") when the target name
// does not resolve. The REST handler maps it to 404 instead of a false 202.
var ErrSysvarNotFound = errors.New("hub: sysvar not found")

// ErrSysvarExists signals a create against a name the hub already mirrors: the
// create ReGa script silently no-ops on a collision (it writes the pre-existing
// object id and quits, indistinguishable on the wire from a fresh create), so
// the hub rejects a known-duplicate name up front. The REST handler maps it to
// 409 instead of a false 202.
var ErrSysvarExists = errors.New("hub: sysvar already exists")

// SysvarUsage is one CCU program that references a system variable.
type SysvarUsage struct {
	ID     string
	Name   string
	Active bool
}

// SysvarUsageReader is the optional CCU-side reader for the programs that
// reference a sysvar (resolved from the CCU's program rules).
// It is intentionally NOT part of [SysvarMutator] so in-memory Mutator
// fakes keep compiling; SetMutator wires it opportunistically.
type SysvarUsageReader interface {
	SysvarUsagePrograms(ctx context.Context, name string) ([]SysvarUsage, error)
}

// ErrNoSysvarUsageReader is returned by Hub.SysvarUsageRemote when no
// CCU-side usage reader is wired. The REST handler surfaces this as 503.
var ErrNoSysvarUsageReader = errors.New("hub: no sysvar usage reader configured")

// ErrSysvarChannelUnknown is returned when a sysvar create/patch carries a
// channel address that the CCU cannot resolve to a ReGa ise id. The REST
// handler surfaces it as a 422 (bad request field) rather than a 502, since
// the fault is the caller's channel address, not the upstream CCU.
var ErrSysvarChannelUnknown = errors.New("hub: sysvar channel address not resolvable")

// ErrNoRoomMutator is the room-side analogue.
var ErrNoRoomMutator = errors.New("hub: no room mutator configured")

// ErrNoFunctionMutator is the function-side analogue.
var ErrNoFunctionMutator = errors.New("hub: no function mutator configured")

// ErrNoBackupTrigger is returned by TriggerBackupRemote / RestoreBackupRemote
// when the CCU-side bridge is missing.
var ErrNoBackupTrigger = errors.New("hub: no backup trigger configured")

// ErrNoFirmwareUpdater is returned when global firmware-update
// orchestration was not wired.
var ErrNoFirmwareUpdater = errors.New("hub: no firmware updater configured")

// ErrNoInboxAccepter is returned when the CCU-side inbox path was
// not wired.
var ErrNoInboxAccepter = errors.New("hub: no inbox accepter configured")

// ErrProgramNotFound is returned by [Hub.DeleteProgramRemote] when no
// program with the given ID exists in the hub cache, and by the writer
// when the CCU declines the delete (the id no longer resolves to a
// program object). The REST handler surfaces it as 404.
var ErrProgramNotFound = errors.New("hub: program not found")

// ErrProgramDeleteUnsupported is returned by [Program.Delete] when the
// wired [ProgramWriter] does not implement [ProgramDeleter] (execute-only
// mode). The REST handler surfaces it as 503.
var ErrProgramDeleteUnsupported = errors.New("hub: program deletion not supported by writer")

// BackupTrigger initiates a CCU backup. Implementations dispatch
// `create_backup_start` / `create_backup_status` Rega scripts.
type BackupTrigger interface {
	TriggerBackup(ctx context.Context) error
	BackupStatus(ctx context.Context) (string, error)
}

// FirmwareUpdater is the CCU-global update trigger. Per-device
// firmware updates run through the device backend.
type FirmwareUpdater interface {
	TriggerFirmwareUpdate(ctx context.Context) error
}

// InboxAccepter promotes an inbox device into the registry.
type InboxAccepter interface {
	AcceptDeviceInInbox(ctx context.Context, deviceAddress string) error
}

// DataFetcher is the interface for fetching hub-level data from the
// CCU backend, so the model layer stays backend-agnostic.
//
// No coordinator implements it today. The only implementation in the
// repository is a test stub (sysvar_program_dp_test.go), and its two
// consumers [Hub.FetchAlarmMessagesData] and [Hub.FetchInboxData] have
// no production caller either — the live path fills the alarm-message
// and inbox aggregates from the adapter instead.
type DataFetcher interface {
	// FetchAlarmMessages retrieves the current alarm message list.
	FetchAlarmMessages(ctx context.Context) ([]AlarmMessage, error)
	// FetchInboxDevices retrieves devices waiting in the inbox.
	FetchInboxDevices(ctx context.Context) ([]InboxDevice, error)
}

// Translation keys of the hub's counting aggregates. They are the entity
// identity every north plane publishes, so they live here as named constants
// rather than as literals inside each TranslationKey method — an adapter that
// needs the key by type reads the constant, and a rename moves both at once.
const (
	// AlarmMessagesKey names the alarm-message counter.
	AlarmMessagesKey = "alarm_messages"
	// ServiceMessagesKey names the service-message counter.
	ServiceMessagesKey = "service_messages"
	// InboxKey names the inbox counter.
	InboxKey = "inbox"
)

// Hub aggregates all CCU-level entities for one central: programs,
// system variables, messages, metrics, inbox, install-mode state,
// connectivity sensors, and update entities. The north-bound
// adapters read from Hub to present a unified "gateway" view.
type Hub struct {
	// ServiceRegistry implements the write-half of [payload.Source].
	// Hub is read-only from the Source perspective; write operations
	// delegate to sub-aggregates (Programs, Sysvars, Messages, …) or
	// to the mutator interfaces wired on the Hub itself.
	payload.ServiceRegistry

	CentralName     string
	Messages        *AlarmMessages
	ServiceMessages *ServiceMessages
	Metrics         *Metrics
	Inbox           *Inbox
	// Update holds firmware-update state for the central.
	Update *Update
	// SysvarMutator wires the CCU-side create/delete path. Optional;
	// the daemon assigns it after constructing the hub.
	SysvarMutator SysvarMutator
	// RoomMutator dispatches CCU-side room assignment writes.
	RoomMutator RoomMutator
	// FunctionMutator dispatches CCU-side function (Gewerk)
	// assignment writes.
	FunctionMutator FunctionMutator
	// BackupTrigger initiates a CCU backup; nil → "feature unavailable".
	BackupTrigger BackupTrigger
	// FirmwareUpdater triggers global OpenCCU firmware update flows.
	FirmwareUpdater FirmwareUpdater
	// InboxAccepter promotes an inbox device.
	InboxAccepter InboxAccepter

	// changes is the audit side of every write below; see [changeLog].
	changes *changeLog

	// sysvarUsageReader is an optional CCU-side reader for the programs
	// that reference a sysvar. Wired opportunistically by SetMutator when
	// the mutator also implements [SysvarUsageReader]; nil leaves
	// SysvarUsageRemote returning [ErrNoSysvarUsageReader].
	sysvarUsageReader SysvarUsageReader

	mu       sync.RWMutex
	programs map[string]*Program
	sysvars  map[string]*Sysvar
	// programsObserved / sysvarsObserved record that a complete fetch of the
	// class succeeded since the last clear: an empty class is then a fact
	// about the CCU, not a load that has not happened or failed. Guarded by
	// mu like the maps.
	programsObserved bool
	sysvarsObserved  bool
	installModeDPs   map[string]*InstallMode // keyed by InterfaceID
	// connectivity holds the per-interface reachability aggregate.
	// Populated via [Hub.SetConnectivity] once the adapter layer creates it.
	connectivity *Connectivity

	// includeInternalDefault is the per-central northbound default that
	// governs whether internal (Tmp_*, prgEnergyCounter_*) programs appear
	// in list responses that omit an explicit include_internal parameter.
	// The hub always holds the full program set (internal ones included);
	// this flag only steers the default delivery filter, mirroring the
	// CCU WebUI's footerBtnShowSystemPrograms default. Set during hub
	// wiring from the central's include_internal_programs config; read on
	// every programs-list request, so it is atomic for the lock-free read
	// path.
	includeInternalDefault atomic.Bool

	// Registration observers. The HubMQTTPublisher subscribes once at
	// daemon start and reacts to every later PutSysvar/PutProgram so
	// sysvars/programs loaded by the first ReGa refresh — which runs
	// AFTER the publisher's Start — still get discovery+state topics.
	// Slots are sparse: an unsubscribed entry is nil, the next
	// registration appends rather than reusing the slot.
	sysvarObservers []func(*Sysvar)

	// sysvarHistory carries sysvar records across restarts; nil keeps none.
	sysvarHistory    SysvarHistory
	programObservers []func(*Program)
}

// NewHub constructs a Hub keyed by centralName. Aggregates are
// initialised empty; callers wire acknowledgers by assigning
// `Messages.Ack` / `ServiceMessages.Ack` after construction.
func NewHub(centralName string) *Hub {
	h := &Hub{
		changes:         &changeLog{centralName: centralName},
		CentralName:     centralName,
		Messages:        NewAlarmMessages(nil),
		ServiceMessages: NewServiceMessages(nil),
		Metrics:         NewMetrics(),
		Inbox:           NewInbox(),
		Update:          NewUpdate(),
		programs:        make(map[string]*Program),
		sysvars:         make(map[string]*Sysvar),
		installModeDPs:  make(map[string]*InstallMode),
	}
	h.Messages.changes.Store(h.changes)
	h.ServiceMessages.changes.Store(h.changes)
	h.Update.changes.Store(h.changes)
	return h
}

// SetIncludeInternalProgramsDefault records the per-central northbound
// default for internal-program visibility. The hub keeps every program;
// this only governs list responses that omit an explicit override.
func (h *Hub) SetIncludeInternalProgramsDefault(v bool) {
	h.includeInternalDefault.Store(v)
}

// IncludeInternalProgramsDefault reports whether internal programs are
// exposed by default in list responses that omit an explicit
// include_internal parameter (default false, matching the CCU WebUI).
func (h *Hub) IncludeInternalProgramsDefault() bool {
	return h.includeInternalDefault.Load()
}

// --- Programs ---

// PutProgram registers (or replaces) a program under its ID. Fires
// every observer registered via [Hub.OnProgramRegistered] after the
// insert so late-bound consumers (MQTT publisher, UI cache) can wire
// per-program subscriptions.
func (h *Hub) PutProgram(p *Program) {
	if p == nil || p.ID == "" {
		return
	}
	p.changes.Store(h.changes)
	h.mu.Lock()
	h.programs[p.ID] = p
	observers := append([]func(*Program){}, h.programObservers...)
	h.mu.Unlock()
	for _, cb := range observers {
		if cb != nil {
			cb(p)
		}
	}
}

// OnProgramRegistered subscribes cb to every [Hub.PutProgram] call.
// Returns an idempotent unsubscribe closure. The hook does NOT fire
// retroactively for programs already present — callers that need the
// existing set must read [Hub.Programs] themselves once after
// registering.
func (h *Hub) OnProgramRegistered(cb func(*Program)) func() {
	if cb == nil {
		return func() {}
	}
	h.mu.Lock()
	h.programObservers = append(h.programObservers, cb)
	idx := len(h.programObservers) - 1
	h.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if idx < len(h.programObservers) {
				h.programObservers[idx] = nil
			}
		})
	}
}

// Program returns a program by ID.
func (h *Hub) Program(id string) (*Program, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	p, ok := h.programs[id]
	return p, ok
}

// Programs returns every registered program sorted by ID.
func (h *Hub) Programs() []*Program {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Program, 0, len(h.programs))
	for _, p := range h.programs {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ClearPrograms drops all registered programs atomically. Used by
// [HubCoordinator.Clear] on stop / reconnect to reset hub state.
func (h *Hub) ClearPrograms() {
	h.mu.Lock()
	h.programs = make(map[string]*Program)
	h.programsObserved = false
	h.mu.Unlock()
}

// MarkProgramsObserved records that a complete fetch of the CCU's programs
// succeeded and the registered set is what the CCU has.
func (h *Hub) MarkProgramsObserved() {
	h.mu.Lock()
	h.programsObserved = true
	h.mu.Unlock()
}

// ProgramsObserved reports whether a complete program fetch succeeded since
// the last [Hub.ClearPrograms]. An empty set is only a statement about the
// CCU when this is true.
func (h *Hub) ProgramsObserved() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.programsObserved
}

// RemoveProgram drops the program and reports whether one existed. Fires the
// program's [Program.NotifyRemoved] hooks before the entry is deleted so
// subscribers (MQTT discovery, UI state) can clean up.
func (h *Hub) RemoveProgram(id string) bool {
	h.mu.Lock()
	prog, ok := h.programs[id]
	if !ok {
		h.mu.Unlock()
		return false
	}
	delete(h.programs, id)
	h.mu.Unlock()
	if prog != nil {
		prog.NotifyRemoved()
	}
	return true
}

// DeleteProgramRemote removes a program on the CCU and drops it from the
// in-memory cache once the call succeeded. Returns [ErrProgramNotFound]
// when no program with the given ID is registered. The cache entry is
// removed (firing [Program.NotifyRemoved]) only after the CCU round-trip
// succeeds, so a failed delete leaves the mirror intact. Mirrors
// [Hub.DeleteSysvarRemote].
func (h *Hub) DeleteProgramRemote(ctx context.Context, id string) error {
	p, ok := h.Program(id)
	if !ok {
		return ErrProgramNotFound
	}
	if err := p.Delete(ctx); err != nil {
		return err
	}
	name := p.LegacyName()
	h.RemoveProgram(id)
	h.changes.record(ctx, audit.Entry{
		Action: audit.ActionProgramDelete, Note: "delete program " + name + " (" + id + ")",
	})
	return nil
}

// --- System variables ---

// PutSysvar registers (or replaces) a sysvar under its Name. Fires
// every observer registered via [Hub.OnSysvarRegistered] after the
// insert so late-bound consumers (MQTT publisher, UI cache) can wire
// per-sysvar subscriptions.
func (h *Hub) PutSysvar(s *Sysvar) {
	if s == nil {
		return
	}
	s.changes.Store(h.changes)
	// The map key is the current name, read through the data point's own
	// lock — a rename may be rewriting it from another goroutine.
	name := s.LegacyName()
	if name == "" {
		return
	}
	h.mu.Lock()
	h.sysvars[name] = s
	observers := append([]func(*Sysvar){}, h.sysvarObservers...)
	h.mu.Unlock()
	for _, cb := range observers {
		if cb != nil {
			cb(s)
		}
	}
}

// OnSysvarRegistered subscribes cb to every [Hub.PutSysvar] call.
// Returns an idempotent unsubscribe closure. The hook does NOT fire
// retroactively for sysvars already present — callers that need the
// existing set must read [Hub.Sysvars] themselves once after
// registering.
func (h *Hub) OnSysvarRegistered(cb func(*Sysvar)) func() {
	if cb == nil {
		return func() {}
	}
	h.mu.Lock()
	h.sysvarObservers = append(h.sysvarObservers, cb)
	idx := len(h.sysvarObservers) - 1
	h.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if idx < len(h.sysvarObservers) {
				h.sysvarObservers[idx] = nil
			}
		})
	}
}

// Sysvar returns a sysvar by Name.
func (h *Hub) Sysvar(name string) (*Sysvar, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s, ok := h.sysvars[name]
	return s, ok
}

// SysvarByTopicSegment resolves the `<name>` segment of a sysvar MQTT
// topic back to the sysvar it was built from.
//
// The topic segment is [naming.TopicSafe]d, so a CCU sysvar named
// `Außen Temperatur` is declared — and therefore written to — as
// `Außen_Temperatur`. An exact map lookup on that segment misses, and
// every command published to the topic the discovery payload itself
// advertised was dropped as "unknown sysvar".
//
// The exact name is tried first (the common case, and the shape every
// non-MQTT caller passes), then the unique sysvar whose escaped name
// equals the segment. Two names that collapse onto the same segment
// resolve to nothing: refusing an ambiguous write is safer than
// picking one of the two at random.
func (h *Hub) SysvarByTopicSegment(seg string) (*Sysvar, bool) {
	if seg == "" {
		return nil, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	if s, ok := h.sysvars[seg]; ok {
		return s, true
	}
	var (
		found   *Sysvar
		matches int
	)
	for name, s := range h.sysvars {
		if naming.TopicSafe(name) == seg {
			found = s
			matches++
		}
	}
	if matches != 1 {
		return nil, false
	}
	return found, true
}

// Sysvars returns every registered sysvar sorted by Name.
func (h *Hub) Sysvars() []*Sysvar {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*Sysvar, 0, len(h.sysvars))
	for _, s := range h.sysvars {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LegacyName() < out[j].LegacyName() })
	return out
}

// ClearSysvars drops all registered sysvars atomically. Used by
// [HubCoordinator.Clear] on stop / reconnect to reset hub state.
func (h *Hub) ClearSysvars() {
	h.mu.Lock()
	h.sysvars = make(map[string]*Sysvar)
	h.sysvarsObserved = false
	h.mu.Unlock()
}

// MarkSysvarsObserved records that a complete fetch of the CCU's system
// variables succeeded and the registered set is what the CCU has.
func (h *Hub) MarkSysvarsObserved() {
	h.mu.Lock()
	h.sysvarsObserved = true
	h.mu.Unlock()
}

// SysvarsObserved reports whether a complete system-variable fetch
// succeeded since the last [Hub.ClearSysvars]. An empty set is only a
// statement about the CCU when this is true.
func (h *Hub) SysvarsObserved() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sysvarsObserved
}

// RemoveSysvar drops a sysvar from the in-memory cache and reports
// whether one existed. Use DeleteSysvarRemote for full CCU-side
// removal — this method is the local-only path used during
// re-snapshots. Fires the sysvar's [Sysvar.NotifyRemoved] hooks after
// the entry is dropped so subscribers (MQTT discovery, UI state) can
// clean up. Mirrors [Hub.RemoveProgram].
func (h *Hub) RemoveSysvar(name string) bool {
	h.mu.Lock()
	sv, ok := h.sysvars[name]
	if !ok {
		h.mu.Unlock()
		return false
	}
	delete(h.sysvars, name)
	h.mu.Unlock()
	if sv != nil {
		sv.NotifyRemoved()
	}
	return true
}

// RenameSysvar re-keys a cached sysvar from oldName to newName and updates the
// entry's Name field, preserving the same pointer so subscribers wired via
// OnSysvarRegistered stay valid. It reports whether an entry existed under
// oldName. Local-only: the CCU-side rename runs through UpdateSysvarRemote. A
// no-op when the names match, oldName is unknown, or newName is already taken
// (the periodic refresh reconciles any residual state).
//
// A rename changes the entity's north-bound identity, so it must retract the
// old identity and announce the new one: MQTT topics are derived from the live
// name on every publish, so without this the old retained HA discovery config
// is never retracted (the entity freezes at its last pre-rename value) and the
// new name's discovery is never published. RenameSysvar therefore fires the
// removal hook (NotifyRemoved) for the old name — while the live name still
// reads oldName, so the retract targets the old topic — and then fires the
// registration observers for the new name, exactly as PutSysvar does, so the
// MQTT publisher retracts and re-publishes. The removal hook clears the
// per-entity subscriptions the registration observer then re-installs, so no
// consumer is left double-registered.
func (h *Hub) RenameSysvar(oldName, newName string) bool {
	if oldName == newName || newName == "" {
		return false
	}
	h.mu.Lock()
	s, ok := h.sysvars[oldName]
	if !ok {
		h.mu.Unlock()
		return false
	}
	if _, taken := h.sysvars[newName]; taken {
		h.mu.Unlock()
		return false
	}
	observers := append([]func(*Sysvar){}, h.sysvarObservers...)
	h.mu.Unlock()

	// Retract the old identity's north-bound footprint FIRST, while the live
	// name still reads oldName: the removal hooks build their retract topic
	// from the sysvar's current name, so firing after the rename would retract
	// the NEW name and strand the pre-rename entity for the life of the broker.
	s.NotifyRemoved()

	h.mu.Lock()
	delete(h.sysvars, oldName)
	// The name belongs to the embedded data point and is read through its own
	// lock by every north-bound reader; the hub mutex held here guards the map.
	s.SetName(newName)
	h.sysvars[newName] = s
	h.mu.Unlock()

	// Announce the new identity so late-bound consumers (the MQTT publisher)
	// publish discovery + state under the new name and re-install the
	// per-entity hooks NotifyRemoved just released. Mirrors PutSysvar; fired
	// outside the hub lock because the observers call back into the model.
	for _, cb := range observers {
		if cb != nil {
			cb(s)
		}
	}
	return true
}

// Mutator bundles every CCU-side write interface the hub exposes. The
// hub-wiring adapter wires a single object (the JSON-RPC writer) that
// implements all of them via [Hub.SetMutator].
type Mutator interface {
	SysvarMutator
	RoomMutator
	FunctionMutator
	BackupTrigger
	FirmwareUpdater
	InboxAccepter
}

// SetMutator wires (or re-wires) every CCU-side mutator under the hub mutex.
// Use this instead of assigning the exported fields directly whenever the
// wiring can run concurrently with a reader — specifically the background
// WireHub recovery, which re-applies the mutators after a transient boot-time
// hub failure while the daemon may already be servicing a hub write. The
// guarded reader methods below (and SetMutator) serialise through h.mu, so a
// recovery write never races a concurrent remote operation.
func (h *Hub) SetMutator(m Mutator) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.SysvarMutator = m
	h.RoomMutator = m
	h.FunctionMutator = m
	h.BackupTrigger = m
	h.FirmwareUpdater = m
	h.InboxAccepter = m
	// Opportunistic: the JSON-RPC writer also reads sysvar usage. An
	// in-memory fake that doesn't implement it leaves the reader nil.
	if r, ok := m.(SysvarUsageReader); ok {
		h.sysvarUsageReader = r
	}
}

func (h *Hub) sysvarMut() SysvarMutator { h.mu.RLock(); defer h.mu.RUnlock(); return h.SysvarMutator }

func (h *Hub) roomMut() RoomMutator { h.mu.RLock(); defer h.mu.RUnlock(); return h.RoomMutator }

func (h *Hub) funcMut() FunctionMutator { h.mu.RLock(); defer h.mu.RUnlock(); return h.FunctionMutator }

func (h *Hub) backupMut() BackupTrigger { h.mu.RLock(); defer h.mu.RUnlock(); return h.BackupTrigger }

func (h *Hub) firmwareMut() FirmwareUpdater {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.FirmwareUpdater
}

func (h *Hub) inboxMut() InboxAccepter { h.mu.RLock(); defer h.mu.RUnlock(); return h.InboxAccepter }

func (h *Hub) sysvarUsageRdr() SysvarUsageReader {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.sysvarUsageReader
}

// SysvarUsageRemote lists the CCU programs that reference the named
// system variable. Returns [ErrNoSysvarUsageReader] when no CCU-side
// reader is wired (the REST handler maps that to 503).
func (h *Hub) SysvarUsageRemote(ctx context.Context, name string) ([]SysvarUsage, error) {
	r := h.sysvarUsageRdr()
	if r == nil {
		return nil, ErrNoSysvarUsageReader
	}
	return r.SysvarUsagePrograms(ctx, name)
}

// CreateSysvarRemote provisions a sysvar on the CCU. The hub mirror
// is updated lazily by the periodic sysvar refresh; the REST handler
// returns 202 once the call lands.
func (h *Hub) CreateSysvarRemote(ctx context.Context, spec SysvarCreateSpec) error {
	m := h.sysvarMut()
	if m == nil {
		return ErrNoSysvarMutator
	}
	// The create ReGa script no-ops on a name collision — it writes the
	// existing object's id and quits, which is indistinguishable on the wire
	// from a fresh create, so the writer cannot tell the two apart. Reject a
	// name the hub already mirrors here so a duplicate never answers a false
	// 202. A genuine dom.CreateObject failure is still caught by the writer's
	// empty-output check.
	if _, exists := h.Sysvar(spec.Name); exists {
		return fmt.Errorf("create sysvar %q: %w", spec.Name, ErrSysvarExists)
	}
	if err := m.CreateSysvar(ctx, spec); err != nil {
		return err
	}
	h.changes.record(ctx, audit.Entry{
		Action: audit.ActionSysvarCreate, Parameter: spec.Name, Note: "type=" + spec.ValueType,
	})
	return nil
}

// DeleteSysvarRemote removes a sysvar on the CCU and drops it from
// the in-memory cache once the call succeeded.
func (h *Hub) DeleteSysvarRemote(ctx context.Context, name string) error {
	m := h.sysvarMut()
	if m == nil {
		return ErrNoSysvarMutator
	}
	if err := m.DeleteSysvar(ctx, name); err != nil {
		return err
	}
	h.RemoveSysvar(name)
	h.changes.record(ctx, audit.Entry{Action: audit.ActionSysvarDelete, Parameter: name})
	return nil
}

// UpdateSysvarRemote patches a sysvar's metadata (name, unit, bounds,
// value list, description, value labels, visibility and archive flags)
// without changing its type. A non-empty NewName that differs from Name
// renames the variable; the local cache is re-keyed once the CCU call
// lands so the new name is visible before the next periodic refresh
// reconciles it. Type changes are unsafe at the CCU level — callers
// wanting that must delete + recreate.
func (h *Hub) UpdateSysvarRemote(ctx context.Context, spec SysvarUpdateSpec) error {
	m := h.sysvarMut()
	if m == nil {
		return ErrNoSysvarMutator
	}
	if err := m.UpdateSysvar(ctx, spec); err != nil {
		return err
	}
	if spec.NewName != "" && spec.NewName != spec.Name {
		h.RenameSysvar(spec.Name, spec.NewName)
	}
	h.changes.record(ctx, audit.Entry{
		Action: audit.ActionSysvarUpdate, Parameter: spec.Name, Note: spec.changedFields(),
	})
	return nil
}

// SetDeviceRoomsRemote replaces the device's room assignments via
// the wired RoomMutator. The hub mirror picks up the new state on
// the next device-list refresh.
func (h *Hub) SetDeviceRoomsRemote(
	ctx context.Context, deviceAddress string, rooms []string,
) error {
	m := h.roomMut()
	if m == nil {
		return ErrNoRoomMutator
	}
	return m.SetDeviceRooms(ctx, deviceAddress, rooms)
}

// SetDeviceFunctionsRemote replaces the device's function
// assignments via the wired FunctionMutator.
func (h *Hub) SetDeviceFunctionsRemote(
	ctx context.Context, deviceAddress string, functions []string,
) error {
	m := h.funcMut()
	if m == nil {
		return ErrNoFunctionMutator
	}
	return m.SetDeviceFunctions(ctx, deviceAddress, functions)
}

// TaxonomyAdminRemote returns the wired taxonomy node admin, when the
// system has one.
func (h *Hub) TaxonomyAdminRemote() (TaxonomyAdmin, bool) {
	a, ok := h.roomMut().(TaxonomyAdmin)
	return a, ok
}

// SetTaxonomyRefsRemote assigns address to refs of enum when the wired
// room mutator supports assignment by reference; ok is false when it
// does not, and the caller assigns by name.
func (h *Hub) SetTaxonomyRefsRemote(ctx context.Context, address string, enum taxonomy.EnumID, refs []taxonomy.Ref) (bool, error) {
	m, ok := h.roomMut().(TaxonomyPathMutator)
	if !ok {
		return false, nil
	}
	return true, m.SetTaxonomyRefs(ctx, address, enum, refs)
}

// CreateRoomRemote creates a room entity on the CCU and returns its new
// object ID. Requires the wired RoomMutator to also satisfy RoomAdmin.
func (h *Hub) CreateRoomRemote(ctx context.Context, name string) (int, error) {
	a, ok := h.roomMut().(RoomAdmin)
	if !ok {
		return 0, ErrNoRoomMutator
	}
	return a.CreateRoom(ctx, name)
}

// RenameRoomRemote renames a room entity on the CCU.
func (h *Hub) RenameRoomRemote(ctx context.Context, oldName, newName string) error {
	a, ok := h.roomMut().(RoomAdmin)
	if !ok {
		return ErrNoRoomMutator
	}
	return a.RenameRoom(ctx, oldName, newName)
}

// DeleteRoomRemote deletes a room entity on the CCU.
func (h *Hub) DeleteRoomRemote(ctx context.Context, name string) error {
	a, ok := h.roomMut().(RoomAdmin)
	if !ok {
		return ErrNoRoomMutator
	}
	return a.DeleteRoom(ctx, name)
}

// CreateFunctionRemote creates a function (Gewerk) entity on the CCU.
func (h *Hub) CreateFunctionRemote(ctx context.Context, name string) (int, error) {
	a, ok := h.funcMut().(FunctionAdmin)
	if !ok {
		return 0, ErrNoFunctionMutator
	}
	return a.CreateFunction(ctx, name)
}

// RenameFunctionRemote renames a function entity on the CCU.
func (h *Hub) RenameFunctionRemote(ctx context.Context, oldName, newName string) error {
	a, ok := h.funcMut().(FunctionAdmin)
	if !ok {
		return ErrNoFunctionMutator
	}
	return a.RenameFunction(ctx, oldName, newName)
}

// DeleteFunctionRemote deletes a function entity on the CCU.
func (h *Hub) DeleteFunctionRemote(ctx context.Context, name string) error {
	a, ok := h.funcMut().(FunctionAdmin)
	if !ok {
		return ErrNoFunctionMutator
	}
	return a.DeleteFunction(ctx, name)
}

// UserLevelRemote reads a CCU user's permission level via the wired
// RoomMutator when it also satisfies UserLevelReader. Requires the
// privileged service session (the mutator's JSON-RPC client).
func (h *Hub) UserLevelRemote(ctx context.Context, username string) (int, error) {
	r, ok := h.roomMut().(UserLevelReader)
	if !ok {
		return -1, ErrNoUserLevelReader
	}
	return r.GetUserLevel(ctx, username)
}

// TriggerBackupRemote runs the CCU backup script.
func (h *Hub) TriggerBackupRemote(ctx context.Context) error {
	m := h.backupMut()
	if m == nil {
		return ErrNoBackupTrigger
	}
	if err := m.TriggerBackup(ctx); err != nil {
		return err
	}
	h.changes.record(ctx, audit.Entry{Action: audit.ActionBackupCreate, Note: "kept on the system"})
	return nil
}

// BackupStatusRemote polls the CCU backup script status.
func (h *Hub) BackupStatusRemote(ctx context.Context) (string, error) {
	m := h.backupMut()
	if m == nil {
		return "", ErrNoBackupTrigger
	}
	return m.BackupStatus(ctx)
}

// TriggerFirmwareUpdateRemote kicks off the global CCU firmware
// update flow.
func (h *Hub) TriggerFirmwareUpdateRemote(ctx context.Context) error {
	m := h.firmwareMut()
	if m == nil {
		return ErrNoFirmwareUpdater
	}
	if err := m.TriggerFirmwareUpdate(ctx); err != nil {
		return err
	}
	h.changes.record(ctx, audit.Entry{Action: audit.ActionSystemFirmwareUpdate})
	return nil
}

// AcceptInboxDeviceRemote flips the device's ReadyConfig flag.
func (h *Hub) AcceptInboxDeviceRemote(
	ctx context.Context, deviceAddress string,
) error {
	m := h.inboxMut()
	if m == nil {
		return ErrNoInboxAccepter
	}
	return m.AcceptDeviceInInbox(ctx, deviceAddress)
}

// --- InstallMode data points ---

// PutInstallMode registers (or replaces) an InstallMode keyed by its
// InterfaceID.
func (h *Hub) PutInstallMode(m *InstallMode) {
	if m == nil || m.InterfaceID == "" {
		return
	}
	m.changes.Store(h.changes)
	h.mu.Lock()
	h.installModeDPs[m.InterfaceID] = m
	h.mu.Unlock()
}

// InstallModeDP returns the InstallMode for a given interfaceID.
func (h *Hub) InstallModeDP(interfaceID string) (*InstallMode, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	m, ok := h.installModeDPs[interfaceID]
	return m, ok
}

// InstallModeDPs returns all registered install-mode data points. Returns a
// snapshot slice; the caller must not modify the elements.
func (h *Hub) InstallModeDPs() []*InstallMode {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]*InstallMode, 0, len(h.installModeDPs))
	for _, m := range h.installModeDPs {
		out = append(out, m)
	}
	return out
}

// --- Connectivity ---

// SetConnectivity wires the per-interface reachability tracker to the Hub.
// Called by the adapter layer once the connectivity aggregate is initialised.
// Nil detaches. Returns the Hub for chaining.
func (h *Hub) SetConnectivity(c *Connectivity) *Hub {
	h.mu.Lock()
	h.connectivity = c
	h.mu.Unlock()
	return h
}

// ConnectivityDataPoints returns the connectivity aggregate or nil when it
// has not been wired via [Hub.SetConnectivity].
func (h *Hub) ConnectivityDataPoints() *Connectivity {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.connectivity
}

// --- Hub-level data fetch delegates ---

// FetchAlarmMessagesData retrieves alarm messages from the backend via the
// supplied [DataFetcher] and updates the hub's [Messages] aggregate. Returns
// an error only when the fetcher call fails.
func (h *Hub) FetchAlarmMessagesData(ctx context.Context, fetcher DataFetcher) error {
	if fetcher == nil {
		return errors.New("hub: nil data fetcher")
	}
	msgs, err := fetcher.FetchAlarmMessages(ctx)
	if err != nil {
		return err
	}
	h.Messages.Replace(msgs)
	return nil
}

// FetchInboxData retrieves inbox devices from the backend via the supplied
// [DataFetcher] and updates the hub's [Inbox] aggregate. Returns an error
// only when the fetcher call fails.
func (h *Hub) FetchInboxData(ctx context.Context, fetcher DataFetcher) error {
	if fetcher == nil {
		return errors.New("hub: nil data fetcher")
	}
	devices, err := fetcher.FetchInboxDevices(ctx)
	if err != nil {
		return err
	}
	h.Inbox.Replace(devices)
	return nil
}
