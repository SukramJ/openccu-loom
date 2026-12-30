// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package audit records user-initiated configuration changes so the SPA can
// render a change history. The in-memory [Buffer] is a bounded ring; the
// daemon additionally persists entries to SQLite and serves reads from
// there when a database is present. The Recorder interface is stable
// across both.
package audit

import (
	"sync"
	"time"
)

// Action is the kind of change being recorded. Stable strings so the
// SPA can localise / icon-map them.
type Action string

// Standard actions. New ones can be added without compat impact.
const (
	ActionParamsetWrite     Action = "paramset_write"
	ActionLinkParamsetWrite Action = "link_paramset_write"
	ActionLinkAdd           Action = "link_add"
	ActionLinkRemove        Action = "link_remove"
	ActionLinkUpdate        Action = "link_update"
	// ActionLinkActivate records a "test link at device" probe: the CCU is
	// asked to trigger the receiver as if the sender fired (short/long
	// keypress). It physically actuates the device. DeviceAddress = the
	// receiver device, Peer = the sender channel, Note = short|long.
	ActionLinkActivate  Action = "link_activate"
	ActionScheduleWrite Action = "schedule_write"
	// ActionScheduleEnabled records a channel taken into or out of its
	// device's week program. The Entry's Parameter carries the channel key,
	// empty for every channel of the device; the Note the new state.
	ActionScheduleEnabled Action = "schedule_enabled"
	// ActionCentralLinkAdd and ActionCentralLinkRemove record the click
	// events of a device's keys switched on or off at the system. The Note
	// counts the channels.
	ActionCentralLinkAdd    Action = "central_link_add"
	ActionCentralLinkRemove Action = "central_link_remove"
	ActionActiveProfile     Action = "active_profile"
	ActionDataPointWrite    Action = "data_point_write"

	// ActionDeviceInstallMode records a targeted pairing window opened
	// for one device. The Entry's DeviceAddress carries the target.
	ActionDeviceInstallMode Action = "device_install_mode"

	// ActionDeviceAssignment records a room / function (Gewerk)
	// assignment change on a device or a single channel. The Entry's
	// DeviceAddress carries the device or channel address; the Note the
	// assigned sets.
	ActionDeviceAssignment Action = "device_assignment"

	// ActionInstallMode records an interface-level pairing window
	// toggled on or off. The Note carries central, interface and
	// duration; DeviceAddress the optional targeted device.
	ActionInstallMode Action = "install_mode"

	// ActionInstallModeLocal records a keyserver-less HmIP LOCAL
	// teach-in (one-device SGTIN whitelist). DeviceAddress carries the
	// SGTIN; the device key is credential material and never recorded.
	ActionInstallModeLocal Action = "install_mode_local"

	// ActionDeviceDelete records a device removed from a system. The
	// Entry's DeviceAddress carries the device; the Note whether it was
	// reset and whether the removal was forced.
	ActionDeviceDelete Action = "device_delete"

	// ActionDeviceAccept records a device taken out of the inbox. The
	// Entry's DeviceAddress carries the device; the Note the first-time
	// configuration (name, rooms, functions) that came with it.
	ActionDeviceAccept Action = "device_accept"

	// ActionDeviceRelease records the end of a device's onboarding: the
	// daemon publishes it from then on.
	ActionDeviceRelease Action = "device_release"

	// ActionDeviceRename records a new name for a device or a channel.
	// The Entry's DeviceAddress carries the device or channel address.
	ActionDeviceRename Action = "device_rename"

	// ActionDeviceFirmwareUpdate records a firmware update ordered for
	// one device.
	ActionDeviceFirmwareUpdate Action = "device_firmware_update"

	// ActionDeviceConfigRestore records a re-transmit of the centrally
	// stored configuration to a device after a factory reset. The
	// Entry's DeviceAddress carries the target.
	ActionDeviceConfigRestore Action = "device_config_restore"

	// ActionDeviceConfigCacheClear records dropping the interface
	// process's cached configuration for a device (`clearConfigCache`),
	// so the next configuration read or transfer rebuilds it. The
	// Entry's DeviceAddress carries the target.
	ActionDeviceConfigCacheClear Action = "device_config_cache_clear"

	// ActionDeviceRFInterfaceAssign records assigning a BidCos-RF device
	// to an RF gateway (`setBidcosInterface`), or enabling roaming for it.
	// The Entry's DeviceAddress carries the target; Note names the
	// gateway serial and the roaming flag.
	ActionDeviceRFInterfaceAssign Action = "device_rf_interface_assign"

	// ActionDeviceReplace records a guided device replacement: the
	// Entry's DeviceAddress carries the old (replaced, now unpaired)
	// device; the Note the new device address.
	ActionDeviceReplace Action = "device_replace"

	// ActionDeviceSearch records a wired-bus device scan. The Note
	// carries the scanned interface.
	ActionDeviceSearch Action = "device_search"

	// ActionDeviceCommunicationTest records a per-device communication /
	// function test. The Entry's DeviceAddress carries the target.
	ActionDeviceCommunicationTest Action = "device_communication_test"

	// ActionDeviceTeamSet records a channel team assignment (or reset).
	// The Entry's DeviceAddress carries the channel address.
	ActionDeviceTeamSet Action = "device_team_set"

	// ActionRecordingToggle records an operator toggling per-datapoint
	// measurement recording (force on/off) or clearing the override back to
	// the glob policy. The Entry's DeviceAddress carries the channel and the
	// Note carries central/interface/parameter and the new state.
	ActionRecordingToggle Action = "recording_toggle"

	// ActionChannelFlags records an operator setting the per-channel
	// visibility / operation-lock overrides. The Note carries the
	// central, channel address, and the new hidden/locked state.
	ActionChannelFlags Action = "channel_flags"

	// ActionSystemCCUReboot records an operator-triggered reboot of a CCU
	// host. The Entry's Note carries the target central name.
	ActionSystemCCUReboot Action = "system_ccu_reboot"

	// ActionSystemCCUPosition records a change to a CCU's astro reference
	// position. Audited because it silently moves every sunrise/sunset
	// time the CCU computes.
	ActionSystemCCUPosition Action = "system_ccu_position"

	// ActionBackupUpload records an externally-supplied CCU backup being
	// taken into the daemon's store. Audited because that archive can
	// later overwrite a CCU's entire configuration.
	ActionBackupUpload Action = "backup_upload"

	// ActionBackupCreate records a CCU backup somebody asked for, once the
	// archive is there. The Note carries the archive's id where the daemon
	// keeps it.
	ActionBackupCreate Action = "backup_create"

	// ActionBackupRestore records a stored archive sent to a CCU, which
	// overwrites that CCU's whole configuration.
	ActionBackupRestore Action = "backup_restore"

	// ActionBackupDownload records a stored archive leaving the daemon in
	// full. The archive holds every credential of the CCU it came from.
	ActionBackupDownload Action = "backup_download"

	// ActionBackupPreUpdate records the safety backup taken before a CCU
	// firmware update, so the archive can be tied to the update that
	// prompted it.
	ActionBackupPreUpdate Action = "backup_pre_update"

	// ActionBackupDelete records a stored CCU archive being removed.
	// Audited because deleting a backup is unrecoverable and removes the
	// only copy of a CCU configuration the daemon holds.
	ActionBackupDelete Action = "backup_delete"

	// ActionSystemCCUPoweroff, ActionSystemCCUSafeMode and
	// ActionSystemCCURecoveryMode record the host-level power and
	// boot-mode actions. All three take the CCU out of normal service,
	// so who triggered them matters.
	ActionSystemCCUPoweroff     Action = "system_ccu_poweroff"
	ActionSystemCCUSafeMode     Action = "system_ccu_safe_mode"
	ActionSystemCCURecoveryMode Action = "system_ccu_recovery_mode"

	// ActionSystemFirmwareUpdate records the firmware update of a CCU being
	// started, which reboots it.
	ActionSystemFirmwareUpdate Action = "system_firmware_update"

	// ActionSystemFirmwareDownload records an operator-triggered CCU
	// firmware download: the CCU fetches a firmware image from a URL onto
	// the central so it can be staged for installation. The Entry's Note
	// carries the target central name and the source URL.
	ActionSystemFirmwareDownload Action = "system_firmware_download"

	// ActionRoomFunction records room / function (Gewerk) entity
	// lifecycle changes (create / rename / delete). The Note carries
	// the operation and target name.
	ActionRoomFunction Action = "room_function"

	// ActionDiagramConfig labels rows a daemon with named chart
	// definitions wrote. Nothing writes it any more; the constant stays so
	// those stored rows keep a known action when the log is read.
	ActionDiagramConfig Action = "diagram_config"

	// ActionAreaChange records create / rename / reorder / delete of an
	// operator-defined area (a room grouping such as a floor or a shed)
	// and full-set replacement of an area's room assignment. Distinct
	// from ActionAlarmConfigChange, which covers the alarm engine's
	// zones (notes/concepts/alarm-concept.md §14) — a different
	// concept from these room-grouping areas. The Note carries the operation
	// and the area id.
	ActionAreaChange Action = "area_change"

	// ActionGroupAdmin records create / update / delete of a heating group
	// through the CCU jpages proxy. The Note carries the operation,
	// the central, and the group name/id.
	ActionGroupAdmin Action = "group_admin"

	// ActionDeviceFirmwareFile records a device firmware file stored on or
	// removed from a CCU. The Note carries the operation, the device type,
	// the version and the CCU's id of the file.
	ActionDeviceFirmwareFile Action = "device_firmware_file"

	// ActionSysvarCreate, ActionSysvarUpdate and ActionSysvarDelete record a
	// system variable made, described anew or removed on the CCU. The Entry's
	// Parameter carries its name; the update's Note the fields that were sent.
	ActionSysvarCreate Action = "sysvar_create"
	ActionSysvarUpdate Action = "sysvar_update"
	ActionSysvarDelete Action = "sysvar_delete"

	// ActionSysvarWrite records a system variable's value set over the API.
	// The Changes carry it before and after. A value set over MQTT leaves no
	// entry: the broker names no person, and automations write there all day.
	ActionSysvarWrite Action = "sysvar_write"

	// ActionProgramActive records a CCU program switched active or inactive.
	ActionProgramActive Action = "program_active"

	// ActionMessageAcknowledge records an alarm or service message of the
	// CCU acknowledged, one or all of them at once; the Note says which.
	ActionMessageAcknowledge Action = "message_acknowledge"

	// ActionMessageSuppress records a channel's service messages switched
	// off for good, or on again.
	ActionMessageSuppress Action = "message_suppress"

	// ActionSetupComplete records the first setup: the first admin account,
	// and the CCU and broker that came with it.
	ActionSetupComplete Action = "setup_complete"

	// ActionWarningSilence records a standing warning silenced for one user,
	// or shown to them again.
	ActionWarningSilence Action = "warning_silence"

	// ActionEditSessionTakeOver records somebody taking the edit lock away
	// from another session, whose unsaved work is lost with it.
	ActionEditSessionTakeOver Action = "edit_session_take_over"

	// ActionDiscoveryIgnore records a discovered CCU hidden from the list of
	// new ones, or shown there again.
	ActionDiscoveryIgnore Action = "discovery_ignore"

	// ActionDiagnosticReport records a diagnostic report somebody asked for;
	// keeping it can push the oldest one out.
	ActionDiagnosticReport Action = "diagnostic_report"

	// ActionParameterDetermine records a device told to work out one of its
	// configuration parameters itself (a calibration run).
	ActionParameterDetermine Action = "parameter_determine"

	// ActionProgramDelete records deletion of a CCU program. The Note
	// carries the program name and id.
	ActionProgramDelete Action = "program_delete"

	// ActionProgramExecute records a CCU program run the daemon triggered,
	// whatever the route (REST, WebSocket, MQTT). The Note carries the
	// central, the trigger kind, and whether the CCU accepted the run.
	//
	// A program that fires twice is otherwise unattributable: the CCU
	// executes it either way, and without this entry there is no way to
	// tell a duplicate the daemon sent from one the CCU produced on its
	// own. That distinction decides which side to investigate.
	ActionProgramExecute Action = "program_execute"

	// ActionTLSCertUpload records a runtime replacement of the daemon's
	// TLS server certificate.
	ActionTLSCertUpload Action = "tls_cert_upload"

	// Matter bridge mutations (per notes/concepts/matter-ui-concept.md §6).
	ActionMatterExposureBulk Action = "matter_exposure_bulk"
	ActionMatterFabricRevoke Action = "matter_fabric_revoke"
	// ActionMatterForceSync records a re-assembly of the exposed
	// topology. Not destructive, but it changes what controllers see.
	ActionMatterForceSync Action = "matter_force_sync"
	// ActionMatterFactoryReset records the removal of every fabric: each
	// paired controller loses the bridge and there is no undo. It is written
	// also when there was no fabric to remove.
	ActionMatterFactoryReset Action = "matter_factory_reset"
	// ActionMatterErase records the bridge's whole Matter storage erased and
	// the node started anew.
	ActionMatterErase Action = "matter_erase"
	// ActionMatterCommissioning records a controller that joined the bridge.
	// The node reports it, so the entry names no person.
	ActionMatterCommissioning Action = "matter_commissioning"
	// ActionMatterShare records the pairing window opened or closed by an
	// operator. The window the node opens for itself leaves no entry.
	ActionMatterShare Action = "matter_share"

	// Visibility surface mutations (notes/concepts/ui/unignore-concept.md).
	ActionUnIgnoreUpdate Action = "un_ignore_update"

	// Auth-token lifecycle. The Entry's Note carries
	// `subject=<subject> role=<role> id=<token-id>` so the audit
	// view can render who created or revoked what without exposing
	// the raw bearer token.
	ActionTokenCreate Action = "token_create"
	ActionTokenRevoke Action = "token_revoke"
	// Pairing decisions (ADR 0076): an approval mints a token, so the
	// entry names the app, address and role the administrator vouched
	// for; a rejection (including a wrong typed code) is its own entry.
	ActionPairingApprove Action = "pairing_approve"
	ActionPairingReject  Action = "pairing_reject"

	// User-management surface. Note carries
	// `subject=<subject> role=<role>` so the audit view can render
	// who was created / updated / removed.
	ActionUserCreate Action = "user_create"
	ActionUserUpdate Action = "user_update"
	ActionUserDelete Action = "user_delete"

	// Live-edit config-section mutations. Note carries
	// `section=<section> version=<n>`. The Entry's Changes slice
	// captures per-field before/after when the section editor
	// supplies them; section-replace operations leave it empty.
	ActionConfigSectionUpdate Action = "config_section_update"
	ActionConfigSectionDelete Action = "config_section_delete"

	// Central (CCU) CRUD mutations. Note carries
	// `name=<central-name>`.
	ActionCentralCreate Action = "central_create"
	ActionCentralUpdate Action = "central_update"
	ActionCentralDelete Action = "central_delete"

	// ActionIncidentsClear records a bulk incident-store clear across
	// every registered central (DELETE /api/v1/incidents, the only clear
	// path).
	ActionIncidentsClear Action = "incidents_clear"

	// Alarm-system surface. Command actions (arm / disarm / silence /
	// acknowledge / walk test / output test) record who drove the panel
	// and from where; ActionAlarmConfigChange covers every zone / sensor
	// / output mutation (plus security-fault acknowledgement and
	// security-source edits), and ActionAlarmCodeChange every alarm-code
	// CRUD mutation (kept distinct so a code change is auditable apart
	// from ordinary config edits — codes are security material,
	// notes/concepts/alarm-concept.md §11 and §16).
	// The Entry's Note carries the target context (e.g.
	// `zone=<id> mode=<mode>` for arm, `zone_create=<id>` for a zone
	// edit, `code_update=<id>` for a code edit).
	ActionAlarmArm          Action = "alarm_arm"
	ActionAlarmDisarm       Action = "alarm_disarm"
	ActionAlarmSilence      Action = "alarm_silence"
	ActionAlarmAcknowledge  Action = "alarm_acknowledge"
	ActionAlarmConfigChange Action = "alarm_config_change"
	ActionAlarmCodeChange   Action = "alarm_code_change"
	ActionAlarmWalkTest     Action = "alarm_walk_test"
	ActionAlarmOutputTest   Action = "alarm_output_test"
	// ActionAlarmMotionReset records a RESET_MOTION write on enrolled
	// detectors — an actuation of somebody's hardware, so it is audited
	// like the other alarm verbs.
	ActionAlarmMotionReset Action = "alarm_motion_reset"

	// ActionAddonUpdateInstall records an operator-triggered install of
	// the CCU add-on's self-update (ADR 0057). The daemon restarts as
	// part of a successful install, so this entry is the durable trace
	// of who initiated it; the Note carries the target release version.
	ActionAddonUpdateInstall Action = "addon_update_install"

	// Operator diagnostics surface. These change what the daemon records
	// about itself rather than what it does to a CCU, which is why they
	// are audited: a log level lowered to debug on a busy install, or a
	// capture left running, is a change somebody has to be able to trace
	// back. The dotted strings are the values already written to the
	// audit store, kept verbatim so existing rows keep resolving.
	ActionLoggingOverrideSet      Action = "logging.override_set"
	ActionLoggingOverrideReset    Action = "logging.override_reset"
	ActionLoggingDefaultLevelSet  Action = "logging.default_level_set"
	ActionDiagnosticsCaptureStart Action = "diagnostics.capture_start"
	ActionDiagnosticsCaptureStop  Action = "diagnostics.capture_stop"

	// ActionSystemRestartRequested records an operator-triggered restart
	// of the daemon itself. It is the last row before the trail goes
	// quiet, which is what tells a reader that the gap was intended.
	ActionSystemRestartRequested Action = "system.restart_requested"

	// ActionCacheClear records an operator-triggered flush of the
	// daemon's caches. The Note carries which scopes were cleared; the
	// next reads go to the CCU, so it explains a burst of radio traffic
	// that has no other cause in the trail.
	ActionCacheClear Action = "cache_clear"

	// The logins, written by [LoginLog] only. ActionLoginFailed names an
	// account only if it exists, and one entry can stand for many attempts.
	ActionLogin       Action = "login"
	ActionLoginFailed Action = "login_failed"
	ActionLogout      Action = "logout"

	// ActionSessionsEnd records an administrator ending the sessions of one
	// principal. The Note names the principal.
	ActionSessionsEnd Action = "sessions_end"
)

// Entry is one recorded change. The producer (adapter / handler) fills it;
// [RecordFrom] adds the request's actor where the producer left User empty,
// OnBehalfOf always, and the request's central where Central is empty.
type Entry struct {
	// ID identifies the entry within the source that served it. Producers
	// leave it zero: the durable store's primary key fills it on the SQL
	// read path, [Buffer] stamps its own sequence on the in-memory one. It
	// is the only field guaranteed to differ between two entries — a single
	// operator action can emit several rows that agree on every other
	// column, including the second-resolution timestamp — so consumers that
	// need a stable per-row identity (list keys, expansion state) must key
	// on it rather than on a field tuple.
	ID        int64     `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	// User is the authenticated principal that made the change.
	User string `json:"user,omitempty"`
	// OnBehalfOf is who that principal asserted it acted for (the
	// X-On-Behalf-Of header of an entry credential); see [Actor]. Recorded,
	// never checked or used for authorization. Producers do not set it:
	// [RecordFrom] takes it from the request.
	OnBehalfOf string `json:"on_behalf_of,omitempty"`
	Action     Action `json:"action"`
	// Central is the CCU the change was made on, recorded with the row.
	// Device addresses repeat across CCUs (virtual remotes, internal
	// devices, CUxD devices), so the address alone cannot say which CCU's
	// device a row is about. A producer that resolved the device on a
	// central sets it from that central; [RecordFrom] fills it from the
	// request's binding when the producer left it empty. Empty for a
	// daemon-wide change and for every row recorded before the column
	// existed.
	Central       string `json:"central,omitempty"`
	DeviceAddress string `json:"device_address,omitempty"`
	ChannelNo     int    `json:"channel_no,omitempty"`
	Paramset      string `json:"paramset,omitempty"`
	Peer          string `json:"peer,omitempty"`
	Parameter     string `json:"parameter,omitempty"`
	// Changes lists per-parameter before/after pairs for paramset
	// writes. Empty for boolean actions like link_remove.
	Changes []Change `json:"changes,omitempty"`
	// Note carries free-form context (e.g. profile id when an
	// active_profile change happened).
	Note string `json:"note,omitempty"`
}

// Query is a filtered, paginated audit read request used by the
// durable read path (SQLite). Zero-value time bounds mean "unbounded";
// Limit <= 0 lets the store apply its own cap. Offset enables
// page-by-page retrieval over the full history rather than a fixed
// in-memory window.
type Query struct {
	Device string // device-address prefix (case-insensitive)
	// DeviceExact, when set, keeps only the rows of exactly this device and
	// its channels (`ADDR` and `ADDR:n`), unlike the prefix match of Device,
	// which also returns every other address starting with the same
	// characters. A read scoped to one device for a non-admin uses it.
	DeviceExact string
	Since       time.Time // inclusive lower bound (zero = no bound)
	Until       time.Time // exclusive upper bound (zero = no bound)
	Limit       int
	Offset      int
}

// Change is one parameter delta within an Entry.
type Change struct {
	Parameter string `json:"parameter"`
	Before    any    `json:"before,omitempty"`
	After     any    `json:"after,omitempty"`
}

// Recorder is the interface domain code uses to push entries. With a
// database the daemon wires a [PersistedRecorder] (the [Buffer] plus a
// durable sink); without one it wires the bare buffer. Tests substitute
// a noop.
type Recorder interface {
	Record(entry Entry)
	List(limit int) []Entry
}

// Buffer is a thread-safe ring buffer of Entry. Head is most-recent.
// [NewBuffer] falls back to a capacity of 500 when given less than 1.
type Buffer struct {
	mu      sync.RWMutex
	entries []Entry
	cap     int
	// seq is the highest [Entry.ID] this buffer has handed out or seen.
	// Guarded by mu — Record already takes the write lock to push, so no
	// separate atomic is needed.
	seq int64
}

// NewBuffer returns a buffer with the given capacity (>= 1; smaller
// values fall back to 500). [Buffer.Record] stamps entries that carry no
// timestamp with the current time.
func NewBuffer(capacity int) *Buffer {
	if capacity < 1 {
		capacity = 500
	}
	return &Buffer{cap: capacity}
}

// Record stores e. The newest entry is at index 0; older entries are
// pushed back; entries beyond capacity are dropped.
//
// An entry that arrives without an [Entry.ID] is stamped with the next
// buffer sequence number, so the buffer read path can hand consumers a
// unique per-entry identity even when no durable store is wired. An entry
// that already carries an ID keeps it — replaying persisted history into
// the buffer preserves the store's primary keys — and lifts the sequence
// past it so a later live entry cannot reuse a replayed ID.
func (b *Buffer) Record(e Entry) {
	if e.Timestamp.IsZero() {
		e.Timestamp = time.Now().UTC()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case e.ID == 0:
		b.seq++
		e.ID = b.seq
	case e.ID > b.seq:
		b.seq = e.ID
	}
	b.entries = append([]Entry{e}, b.entries...)
	if len(b.entries) > b.cap {
		b.entries = b.entries[:b.cap]
	}
}

// Replay puts a row the durable store already holds back into the buffer,
// verbatim — its principal and its "on behalf of" assertion included. It is
// the boot-time hydration path, not a producer: a new row goes through
// [RecordFrom], which takes the assertion from the request and would erase
// the stored one, since a replay has no request.
func (b *Buffer) Replay(e Entry) {
	b.Record(e)
}

// List returns up to `limit` most-recent entries (or all when limit
// <= 0). The result is a snapshot — safe to mutate.
func (b *Buffer) List(limit int) []Entry {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if limit <= 0 || limit > len(b.entries) {
		limit = len(b.entries)
	}
	out := make([]Entry, limit)
	copy(out, b.entries[:limit])
	return out
}

// Len reports the current entry count.
func (b *Buffer) Len() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return len(b.entries)
}

// noopRecorder swallows entries — useful as a default when audit is
// disabled, so call sites can stay nil-safe.
type noopRecorder struct{}

// NoopRecorder returns a Recorder that drops every entry.
func NoopRecorder() Recorder { return noopRecorder{} }

func (noopRecorder) Record(Entry)     {}
func (noopRecorder) List(int) []Entry { return nil }
