// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
)

var updateAPISurface = flag.Bool("update-api-surface", false,
	"rewrite tests/contract/testdata/api_surface.json from the current spec")

// apiSurface is the committed inventory of everything a client can depend on.
// It is deliberately coarse: names and types, no descriptions, no examples —
// a description edit must not make this guard fire.
type apiSurface struct {
	APIVersion string              `json:"api_version"`
	Operations map[string]string   `json:"operations"` // "GET /path" -> operationId
	Schemas    map[string][]string `json:"schemas"`    // schema name -> ["field:type", …] sorted
}

// valueSemanticsChanges records contract changes no schema diff can see:
// the shape is identical on both sides, so the only honest mechanism is a
// list somebody writes by hand.
//
// Two kinds qualify, and an entry says which. A field whose *meaning*
// changed while its name and type stayed the same is the original case and
// a major bump. A field whose *vocabulary* grew — a new value in an
// open-ended set, a reference that became a declared type — is additive and
// a minor bump, but it belongs here for the same reason: a client that
// hardcoded the old set has no other way to learn it moved.
//
// The entry format is "<major-version-that-carried-it> <schema>.<field>: what
// changed". Entries are never deleted: the list is the answer to "why did this
// field stop meaning what my client assumed", asked by someone reading an old
// integration years later.
var valueSemanticsChanges = []string{
	"21.28.0 CustomDPSummary.state / CustomDataPointStateChangedPayload.state: meaning — the main value of a lock, siren, sound player, light, cover, blind, garage door and valve is null until the CCU has reported it, and for a lock or a garage door that reports its own position as unknown. The state is a free-form object, so no diff sees it",
	"21.27.0 POST /backups/upload: vocabulary — 409 (`conflict`) when ten uploaded archives are stored. Response statuses are not part of the surface this guard diffs, so no diff sees it",
	"21.26.0 WS backup.status, change_history.list and change_history.clear need the admin role, service_messages.suppressed the operator role, config.session.save of a MASTER paramset an `edit_token`: vocabulary — without it a caller gets `forbidden` or `locked`",
	"21.26.0 InterfaceState.host, also in the snapshot: meaning — absent for a caller that is not an administrator",
	"21.26.0 AlarmPanelEntity.code_disarm_required, also on AlarmPanelChangedPayload: meaning — `true` for a zone set to always require a code also while it has no valid pin code; MQTT, a CCU system variable and the MCP server cannot disarm it then",
	"21.26.0 subject of an OIDC identity: vocabulary — it reads `oidc:<name>`, where it was the bare name; preferences and audit entries of before stay under that",
	"21.26.0 POST /setup/probe, POST /setup/pairing, GET /auth/oidc/start, POST /backups/upload and POST /device-firmware/{central} answer 429, PUT of a new preference beyond 100 answers 409, new passwords shorter than 8 bytes are refused, a request through Home Assistant's ingress needs the CSRF token: vocabulary — response statuses are not part of the surface this guard diffs, so no diff sees it",
	"21.25.0 PUT /devices/{addr}/channels/{no}/data-points/{param}/value, PUT /devices/{addr}/paramsets/{key}, PUT /devices/{addr}/link-ps/{peer}, POST /devices/{addr}/cdps/{name}/{operation} and the WS commands that write to the CCU: vocabulary — a write that was not sent, with none of its parameters, because a newer one to one of them was answers 409 (title `Superseded by a newer write`), over WS `superseded`. Response statuses are not part of the surface diff",
	"21.25.0 capability `system.restart.supervised.v1`: meaning — systemd as the parent process no longer counts as a supervisor; the unit sets OPENCCU_LOOM_SUPERVISOR=1",
	"21.24.0 WS firmware.update: vocabulary — it needs the admin role, as POST /system/update/install does; an operator gets `forbidden`",
	"21.24.0 PATCH /auth/me/password and POST /auth/login: vocabulary — 429 joined the answers of the password change, and both answer it when an account had too many wrong passwords, whatever address they came from; an API token gets 409 for the password change",
	"21.24.0 DELETE /auth/tokens/v2/{fingerprint}, PUT and DELETE /centrals/{name}, PUT and DELETE /config/sections/{section}, DELETE /config/fields/{path}: vocabulary — a change after which nobody could log in any more answers 409 and changes nothing. Response statuses are not part of the surface this guard diffs, so no diff sees it",
	"21.23.0 CustomDPSummary.state / CustomDataPointStateChangedPayload.state: vocabulary — a `cover_blind` carries `operation_mode` (`SHUTTER` or `BLIND`) when the CCU has the setting for its channel. The state is a free-form object, so no diff sees it",
	"21.23.0 GET /devices/{addr}/channels/{no}/calc-dps and the WS commands calc_dp.list and calc_dp.get: vocabulary — combined data points the daemon keeps to itself (`COMBINED/LEVEL_COMBINED`, `COMBINED/HSCOLOR`) are no longer served; the by-name route could never be asked for one, because the name carries a slash. List entries are not part of the surface this guard diffs, so no diff sees it",
	"21.22.1 DataPointSummary.label_omitted: meaning — the description no longer says that MQTT discovery emits `name: null` for such a data point; MQTT names it after its channel too. REST sends what it sent before",
	"21.22.0 Warning.message_key and Warning.id: vocabulary — `warnings.device_firmware` (id `device-firmware:<central>`, args `central`, `count` and `firmware`) joined the operator warnings: newer device firmware the daily search at eQ-3 found, only while `device_firmware.daily_check` is on. The key is an open string, so no diff sees it",
	"21.19.0 GET and POST /install-mode/interfaces, POST /devices/{addr}/install-mode and the WS install-mode commands: vocabulary — BidCos-Wired has no pairing window, so the list leaves it out, and asking for one on it or for one of its devices answers 422 (WS `bad_request`) and names the bus search, where the list had an entry for it and the daemon passed the request on to the CCU. A client reads from InterfaceState.pairing which interface is searched. List entries, statuses and error codes are not part of the surface this guard diffs, so no diff sees it",
	"21.18.0 POST /devices/{addr}/channels/{no}/paramsets/{key}/determine and WS paramset.determine: meaning — it can start a calibration run on the device, so it needs the operator role; a viewer, who could call it before, gets 403. `value` is null when the CCU answers without one",
	"21.17.0 AlarmZoneStatus.incident / AlarmStateChangedPayload.incident_id: meaning — an intrusion and a hazard or panic incident run beside each other, the intrusion is the one named, and the id can change while the zone stays `triggered`. Same key, same type, so no diff sees it",
	"21.17.0 SecurityClassState.active for the class `panic`: meaning — it is active as long as the panic incident that is shown runs, with or without a source, where it followed the data point of the panic sensor",
	"21.17.0 AlarmZoneStatus.state, AlarmTriggeredPayload, GET /alarm/incidents and GET /alarm/journal: meaning — a silent panic appears there only under `alarm.duress_visibility: full`; below, the zone answers as a quiet one, and the rows an admin reads with `include_hidden` carry negative ids",
	"21.17.0 AlarmCodeRequest.duress: vocabulary — POST /alarm/codes and PUT /alarm/codes/{id} answer 422 when it is set for the kinds keypad_slot and remote_key, where it was stored without an effect",
	"21.17.0 AlarmPanelEntity.code_arm_required and code_disarm_required, also on AlarmPanelChangedPayload: meaning — the arm flag speaks of a disarmed zone; changing the mode of a zone that is not disarmed needs what the disarm flag says as well, for MQTT, a CCU system variable and the MCP server, which could do so without a code before",
	"21.16.0 POST /pairing, GET /pairing/{id}, POST /users and POST /setup: vocabulary — an ask without `application/json` answers 415 and one with an `Origin` header 403; a request whose nonce is not revealed within 30 s is `expired`; the subject of a paired token reads `paired:<app>@<instance>`; and a new local account whose name starts with `paired:` is refused with 400. Response statuses and the values of a string are not part of the surface this guard diffs, so no diff sees it; a client that sends JSON and polls right after its ask is unaffected",
	"21.15.0 CCUReport.topology.listeners[].refused: vocabulary — a listener of a CCU report lists the peers the allowed callback sources refused on it in the report's window (peer, count, last), and the probe `callback-source-allowed` reports pass or fail where it was always probe-not-run. The listener object is inline in the report schema, which the surface inventory does not diff by property, so no diff sees it; the field is optional",
	"21.11.0 CCUReport.trigger / CCUReportHead.trigger (CCUReportTrigger): vocabulary — `matter` joined the triggers: a `command` report the daemon cuts for the device behind a bridged Matter endpoint when the Matter bridge cuts its own command report, which refers to it. The trigger is an enum the surface inventory does not diff by value, so no diff sees it; a client that switched on the old set meets the new value",
	"21.2.0 ProjectionEntry.kind/key/identity: vocabulary — the device's \"last seen\" time joined the subjects of GET /devices/{addr}/projection: kind `last_seen` on `ha_discovery`, key `last_seen` on `mqtt_raw`, and on `rest` the first device-level entry, kind `device` with key `last_seen` and the identity keys `path` and `field`. Kind, key and identity are open strings either way, so no diff sees it; a client that switched on the old sets meets the new values",
	"20.0.0 GET /diagnostics/eventbus/tap RecoveryStageChanged.From/To, RecoveryAttempted.StageReached, RecoveryFailed.LastStageReached and the RecoveryStage enum: vocabulary — the stages of the daemon's own recovery pipeline (detecting, tcp_checking, rpc_checking, warming_up, stability_check, reconnecting, data_loading, sync_hub_data, recovered, failed, heartbeat) are removed together with that pipeline; go-hmrpc's ccu.Connection owns every recovery (ADR 0094), and the stages left are idle, readiness, probe, cooldown, register and after_reconnect. A client that matched a removed value never sees it again",
	"19.3.0 GET /diagnostics/eventbus/tap RecoveryStageChanged.From/To, RecoveryAttempted.StageReached, RecoveryFailed.LastStageReached and the RecoveryStage enum: vocabulary — readiness, probe, register and after_reconnect joined the recovery stages: the stages of go-hmrpc's ccu.Connection, under its names, which the connection reports once it owns the recovery (ADR 0094). The stages of the daemon's own recovery pipeline stay until that pipeline is removed; their removal is a major bump of its own",
	"19.2.1 GET /node/status surface.extensions and GET /node/surface extensions: meaning — the enabled ahead-of-matter.js register IDs without the retired ones, as go-fabric reports them since v0.29.0 (go-fabric-ui 0.16.1 contract); a retired ID a host still names (BD-chip-Thermostat-Schedules) is no longer listed. Same key, same type, so no diff sees it",
	"19.2.0 (wsapi) subscribe.since_epoch / hello / replay_done / replay_lost: vocabulary — every connection opens with `{op:\"hello\", epoch}`, the subscribe op accepts `since_epoch` beside `since`, and both replay control frames carry `epoch`. A resume whose `since_epoch` names another daemon lifetime is answered replay_lost even when `since` lies inside the new sequence; before, a restarted daemon that had already passed the old cursor replayed its own events and confirmed with replay_done. Control frames are not part of the command surface this guard diffs, so no diff sees it; a client that switched on a closed set of ops meets `hello` as its first frame",
	"19.1.0 AuditEntry.central: meaning — it is the central recorded with the row at write time (the request's central binding, or the central the daemon resolved the device on), where it was derived from the device address when the log was read; only rows older than the column are still derived. GET /devices/{addr}/audit?central= leaves out rows recorded on another CCU that repeats the address, which it listed before. Same key, same type, so no diff sees it",
	"19.1.0 DeviceSummary.released: meaning — on GET /devices/{addr}?central= and GET /devices?central= it is the named central's onboarding hold alone; it combined every central holding the address before, so a device released on one CCU read unreleased while a same-named device on another CCU was held back. GET /devices?central= also lists a device whose address another CCU repeats under its own CCU, where it was missing. Unbound reads are unchanged",
	"19.0.0 every /devices/{addr} route: meaning — `?central=` binds the request to that CCU: the address resolves on it alone, and a central that does not exist or does not hold the address answers 404 before the operation runs. These routes ignored the parameter before (only GET /devices and GET /devices/{addr}/replace-candidates read it), so a caller that sent a stale or wrong name was served from the first CCU holding the address and is now refused. The parameter is optional either way",
	"19.0.0 AuditEntry.user: meaning — rows written by a request now always carry the authenticated principal; the paramset, link, schedule, configuration-repair and custom-data-point writes recorded it empty before. Same key, same type, so no diff sees it",
	"19.0.0 every route: vocabulary — 400 joined the answers for a malformed `X-On-Behalf-Of` header (longer than 128 bytes, not UTF-8, a control character, empty, or sent twice) from an API token or a box API token. From any other credential the header is ignored. Response statuses are not part of the surface this guard diffs, so no diff sees it",
	"17.0.0 CustomDPInvokeRequest.params: meaning — every transition is named `transition`, in seconds (0 or absent is an instant change, a negative or non-numeric value is refused). The HmIP-MP3P status LED no longer reads `on_time` / `ramp_time` on `turn_on` and `set_level` (it takes `seconds` / `transition` like every light), and the sound player's `turn_on` no longer reads `ramp_time`. A light's `turn_on` and `set_level` take `transition` on a switch-on and on the switch-off `set_level {\"state\":\"OFF\"}`, exactly when its capabilities report `transition`; a light reporting false refuses it. The params object is free-form either way, so no diff sees it; a caller still sending the old keys gets a command without its timer",
	"17.0.0 CustomDPSummary.capabilities: meaning — a light's `transition` flag is read from its channel (a RAMP_TIME, or RAMP_TIME_VALUE/RAMP_TIME_UNIT) instead of the device profile, which set it for almost no light; it is true for most dimmers now and is the exact set of lights that accept `transition`. Same key, same type, so no diff sees it",
	"17.0.0 Info.capabilities: vocabulary — the always-on token `cdp.transition.v1` joined the open set: every custom-data-point transition is taken as `transition` — a light's `turn_on` and `set_level`, the sound player's `turn_on`. The field is an array of strings either way, so no diff sees it",
	"16.2.0 POST /system/firmware/download and PATCH /devices/{addr}, PATCH /devices/{addr}/channels/{no}: vocabulary — 409 joined the answers of the firmware download: a system that runs one system update at a time (openccu-lite) refuses a second one, and the problem's detail names the phase and file of the one in flight; it was 502 before. A rename to a name the system cannot store (openccu-lite keeps a name for every object, so an empty one) answers 422 instead of 502.",
	"15.5.0 Info.capabilities: vocabulary — the always-on token `cdp.bounded_on.v1` joined the open set: every custom-data-point switch-on that can be bounded takes its duration in the command as `seconds`. The field is an array of strings either way, so no diff sees it",
	"15.5.0 CustomDPInvokeRequest.params: vocabulary — the light operations `turn_on` and `set_level` accept `seconds` and write ON_TIME together with LEVEL; before, the light had only the separate `set_timer_on_time` stage, which its `set_level` never consumed. On the switch, `turn_on` / `turn_off` / `toggle` now go through the switch's own methods: a `turn_on` on an output already on is not written again, and `turn_off` drops a staged on-time. The params object is free-form either way, so no diff sees it",
	"15.6.0 WeekProfileResponse.unique_id: meaning — the climate schedule of a device that carries a second schedule (HmIP-WGT, HmIP-WGTC: switch schedule on channel 7, heating schedule on channel 8) is keyed `loom_climate_week_profile_<device>_week_profile` now; it was `loom_week_profile_<device>_week_profile`, the key of the switch schedule beside it. Both are device-level entities, so a key built from the device address alone gave the two schedules one id, and a client keying entities on it could hold only one. The new key is the reference stack's (notes/parity/by_design.md, \"Week schedules\"), so a consumer migrating its entities from there already holds it. A device with one schedule keeps its key, the switch schedule keeps its key, and the shape of the field is unchanged, so no schema diff sees it",
	"13.10.0 CustomDPSummary.capabilities: vocabulary — `button` joined the lock flags (`open`, `child_safe`) in the open CustomDPCapability set of assets/schemas/enums.json: the lock-category custom data point is a device's operating lock (GLOBAL_BUTTON_LOCK on channel 0 of the HmIP thermostats, the DLD / DLP keypads, FAL, WGT and ALPHA-IP-RBG), not a door. A missing key still means not applicable. A client that rendered every lock-category custom data point as a door lock can tell the operating lock apart now; the SPA draws no lock card for it, REST, MQTT and Matter keep it with its lock / unlock operations",
	"13.7.0 CentralBehavior.delay_new_device_creation: meaning — an absent value now resolves to true (was false): a newly paired device is held until it is accepted and released. A client that writes a central without the field, or renders the absent value as off, gets the opposite of what it had; existing devices are not affected.",
	"13.6.0 device-admin routes: vocabulary — 404 joined the answers of DELETE /devices/{addr}, PATCH /devices/{addr}, PATCH /devices/{addr}/channels/{no}, POST /devices/{addr}/firmware/update, /config/restore, /config/cache-clear, /test, /install-mode, GET /devices/{addr}/channels/{no}/team-candidates and PUT /devices/{addr}/channels/{no}/team (rf-interface and replace already declared it). An address no central's model holds — never paired, or already removed — reached no CCU yet was answered 502 upstream_unavailable; it is a not_found problem now, and the WebSocket device.* commands answer not_found instead of internal_error for it. Response statuses are not part of the surface this guard diffs, so no diff sees it; a client that retried on that 502 meets a 404 it should treat as \"the device is gone\"",
	"13.5.0 Info.capabilities: vocabulary — the login-path tokens `auth.basic.v1`, `auth.bearer.v1`, `auth.pairing.v1`, `auth.occulite_token.v1`, `auth.occulite_sso.v1` and `auth.ha_ingress.v1` joined `auth.oidc.v1` and `auth.ccu.v1` (ADR 0081). Basic, bearer and pairing are on by default, so a daemon that listed no `auth.*` token before lists three now; a client that read an empty auth set as \"no login needed\" must read the tokens instead.",
	"13.4.0 Backend: vocabulary — `PyDevCCU` renamed to `GoDevCCU` in assets/schemas/enums.json, following the simulator the project develops and tests against (godevccu reports `godevccu-<version>` from 0.8.0 on). No OpenAPI schema references the enum, so no payload carried the old value; a generated client that hardcoded `PyDevCCU` meets `GoDevCCU` instead",
	"13.3.0 SystemCCUEntry.serial / CentralRow.serial: meaning — visible from the operator role up instead of admin only (still empty/omitted for a viewer). The serial identifies the appliance without saying where it is reached; host, hostname, URL and ports stay admin-only. Paired credentials are never admin — the daemon's own pairing and a box token paired at an openccu-lite box alike — and the Home Assistant integration keys its setup on the serial. A client that read an empty serial as \"not an admin\" must ask /auth/me instead",
	"13.3.0 Identity.scheme: vocabulary — `occulite-token` added to the enum: a box API token the openccu-lite gate accepted for this add-on, live-verified against the box (ADR 0080). Its subject is `occulite-token:<token name>` and it carries no expiry. A client that switched on the old set of schemes meets a seventh value; like `occulite` it names a principal the box vouches for, so local-account controls (password change) do not apply to it",
	"13.2.0 (wsapi) addon_update.check / addon_update.install: meaning — outside the CCU add-on both commands answer not_implemented now instead of unknown_command. They are declared in the catalogue either way, so no schema diff sees it; before this the registration was skipped entirely without an updater, which made a declared command indistinguishable from a typo. Both are listed in optional_deployment_providers now and follow its contract (stay dispatchable, answer not_implemented while the provider is unwired) like every other optional-provider command. A client that probed for the updater by expecting unknown_command must read not_implemented as the same absence",
	"7.0.0 CaptureIndex: the diagnostics capture response became an array, having been declared an object",
	"7.1.0 DataPoint.value: unchanged, but display_value was added beside it — value stays the raw CCU wire value",
	"7.7.0 DataPointValueChangedPayload.display_value: documented, not introduced — the daemon has emitted it on the push since 7.2.0, so a client can observe the field from a 7.2.0..7.6.0 daemon whose spec does not declare it",
	"7.11.0 DataPointKey.interface/parameter/paramset_key: vocabulary — three properties in assets/schemas/types.json carried a $ref into #/definitions/ for targets the file never held, so no generator could resolve them; they are declared strings now, each naming the enum in enums.json that supplies its values",
	"7.12.0 Info.capabilities: vocabulary — four tokens added to the open set (mqtt.raw.v1, webhook.inbound.v1, diagrams.v1, admin.persistence.v1). The field is an array of strings either way, so no diff sees it; a client that hardcoded the token list learns of them only from here",
	"7.13.0 HubMetricsEntry.connection_latency_ms: meaning — the number is the same shape and unit but a different measurement. It was the duration of one JSON-RPC Interface.listInterfaces call on the reconciler's five-minute cadence, a one-way surface covering neither BIN-RPC nor the callback leg; it is now the matched PING→PONG round-trip over each interface's own transport on the 30-second connection-check cadence. A client that calibrated thresholds against the old figure will read higher values for a healthy CCU, because the old one omitted the reply path",
	"7.13.0 (wsapi 1.2) heartbeat.echo / heartbeat.rtt_ms: vocabulary — the server ping carries an optional opaque echo token, and reports the previous heartbeat's round-trip as rtt_ms once a client echoes it. Both are absent unless used and neither appears in the OpenAPI schema, so no diff sees them; a bare {op:\"pong\"} stays a valid heartbeat",
	"7.14.0 DeviceCreatedPayload (device.created broadcast): meaning — the broadcast stopped carrying the CCU's full inventory. The daemon answers listDevices with an empty array, so the CCU re-announces every device it has after each reconnect, and all of it was published as device.created; only an address the device registry does not already hold is announced now. The shape is identical either way, so no diff sees it, and it inverts what a subscriber should do: the frame is a genuine arrival to act on rather than a fleet-wide repeat to filter out. A client that rebuilt its model from that burst no longer receives one",
	"7.25.0 EventGroupSummary.unique_id: meaning — the key changed shape, from `loom_<channel>_event_group/<kind>` (channel first, a slash, the kind unshortened) to `loom_event_group_<kind>_<channel>`, which is the layout the reference stack and the Python client build. Same field, same type, so no schema diff sees it. Nothing consumed the old value: the client recomputes the reference spelling itself and never reads this field, which is why the divergence survived — the field's own description invited a client to key its registry on it, and doing so would have bound entities to a key nothing else uses. The central-id slot moved too, from in front of the whole key into the channel id, which matters only for the address families that carry one (virtual remotes)",
	"7.22.0 CustomDPSummary.kind / CustomDPSummary.capabilities: vocabulary — both token sets are now published in full as open vocabularies in assets/schemas/enums.json (CustomDPKind, CustomDPCapability). Neither field changed shape, so no schema diff sees it; the spec previously listed a partial \"e.g.\" set in prose, which is how a client came to hardcode a subset. Both stay open on purpose: kind has a reachable empty value, and an absent capability key means the flag does not apply to that category rather than that it is false",
	"7.22.0 (wsapi 1.8) envelope.kind: vocabulary — the initial|change|refresh set is a named type now (hmenum.WSEnvelopeKind) and ships in assets/schemas/enums.json like every other wire vocabulary. The wire is unchanged; before this the three literals existed only as prose in wsapi.json, so a generated client had to spell them itself",
	"10.0.0 (wsapi) links.test_profile -> links.apply_profile: the command was removed and replaced rather than renamed, because its behaviour changed as well. test_profile returned a profile's values under the field name applied_values and wrote nothing; apply_profile writes them to the LINK paramset and requires the per-link edit token. The name follows the firmware, which keeps writing (cmd_set_profile) and triggering (cmd_activateLinkParamset) apart and which this daemon already mirrors as links.activate_paramset; the CCU-side reference folds the write under the word test, and that divergence is recorded in notes/parity/by_design.md. The written set is the profile's fixed values plus the declared defaults of its loose constraints — a loose constraint with no default is left at the device's current value, so applying a profile does not guarantee that a later links.get_profiles reports it as active",
	"9.0.0 (wsapi) links.put_paramset.edit_token / paramset.put.paramset_key: meaning — links.put_paramset now REQUIRES an edit-lock token, and its lock key carries the peer (channel:{address}:LINK:{peer_address}), because two links on one channel are two resources. A client that wrote a link paramset without a session is refused with a locked error now; nothing in the OpenAPI schema moved, so no diff sees it. In the same change paramset.put stopped accepting LINK: a LINK paramset is addressed by its partner channel and that command has no partner argument, so the key reached the wire as the literal string \"LINK\" and addressed no link. Callers use links.put_paramset, which has always carried the peer",
	"7.28.0 SmokeDetectorAlarmStatus: vocabulary — the four SMOKE_DETECTOR_ALARM_STATUS wire labels (IDLE_OFF, PRIMARY_ALARM, INTRUSION_ALARM, SECONDARY_ALARM) are a named type now and ship in assets/schemas/enums.json like every other wire vocabulary. The wire is unchanged and no OpenAPI schema references the type, so no schema diff sees it. It exists because the set had been written out twice inside the domain — once for the derived SMOKE_ALARM binary sensor, once for the safety classifier — and INTRUSION_ALARM is the label that makes the set worth publishing: it is the installation reading back its own siren command, not a detection, so a client that treats every non-idle label as smoke is wrong about exactly one of the four",
	"10.3.0 SimpleScheduleEntry.duration / .ramp_time: vocabulary — the reserved word \"permanent\" joined the value set. Both fields are strings either way, so no schema diff sees it. It is the CCU's own encoding for a switch point that does not expire (DURATION_BASE 7, DURATION_FACTOR 31 — the pair its weekly-program editor writes for the first of its two options, labelled \"Dauerhaft\"), and until now this daemon decoded that pair to the empty string. A client therefore could not tell a slot the device holds forever from one carrying no duration at all, and had no way to set the former. The empty string keeps its own meaning — leave the device's duration untouched — so the two are distinct now rather than merged",
	"10.4.0 StartupCaptureConfig / ScheduleWriteResult / ScheduleTimeCorrection: meaning — all three stopped declaring additionalProperties: false. No property moved, so no schema diff sees it; what changed is how a generated client decodes them. The keyword became extra=\"forbid\" in openccu-loom-client's pydantic models, which made adding a field to any of the three a break for every installed client while every diff here called it additive. Strictness stays on the request side (StartupCaptureConfigWrite), where the daemon is the decoder and an unknown key is a caller's typo worth naming. A client generated before this still rejects unknown properties on the three, so the tolerance arrives with its next regeneration, not retroactively",
	"7.15.0 DeviceCreatedPayload.source: vocabulary — the documented value set was wrong rather than merely incomplete. It named NEW_DEVICE, which hmenum.SourceOfDeviceCreation has never had, so a client filtering on the documented token matched nothing, and the token reached generated client packages (openccu-loom-types) as their documentation. The real values are NEW (a pairing), REFRESH (a factory-reset re-pair), MANUAL (an operator accepting out of the deferred-creation inbox) and CACHE (a boot restore from the persisted description cache); INIT is defined by the enum but no producer sets it on this broadcast",
	"11.0.0 DownloadSystemFirmwareRequest.url: meaning — the field is accepted and ignored, and it stopped being required. The endpoint offered to fetch a caller-supplied image onto the CCU; no CCU call takes one. Its own entry point resolves the download from the box's version and board serial, so the URL had nowhere to go: the previous implementation POSTed an action the maintenance CGI does not define and read the resulting HTML error page, served under HTTP 200, as success — which is why every call answered 202 whatever the URL said. The field stays in the schema so a client written against the old contract keeps working rather than failing validation, and it is marked deprecated. What genuinely changes for that client is the answer: a 202 now means the CCU reported the download succeeded, and a 502 means it reported a failure. No property moved, so no schema diff sees any of it",
	"11.6.0 CreatedNamedResource.id: documented type corrected to the emitted type — the room and function create verbs have always sent the CCU's object id as a JSON integer while the spec declared a string. It is optional now (absent for an openccu-lite node, which has no numeric id) and path joins it",
	"11.5.0 Info.capabilities: vocabulary — two always-on tokens added to the open set: central.features.v1 (per-central features on GET /system/ccu and the feature_unavailable problem) and south.openccu_lite.v1 (a central may be an openccu-lite system). The field is an array of strings either way, so no diff sees it",
	"11.5.0 SurfaceInfo.gate: vocabulary — five feature:<key> gates joined matter and history (feature:hub.programs, feature:hub.sysvars, feature:hub.inbox, feature:heating_groups.read, feature:system.backup.create) on the programs, system-variables, inbox, heating-groups and backups views. The field is a string either way, so no schema diff sees it; a gate of this kind is open while at least one central offers the feature, which a client reads from the per-central features on GET /system/ccu",
	"11.1.0 config import (POST /devices/{addr}/channels/{no}/paramsets/{key}/config/import) and WS paramset.copy: meaning — a MASTER or LINK snapshot now passes the same per-resource edit lock as PUT /devices/{addr}/paramsets/{key} and is refused 423 without an X-Edit-Token; the request shape is unchanged, so no diff sees it. Alongside: oidcCallback answers 303 instead of 302 (same redirect, method-safe), PUT /devices/{addr}/paramsets/LINK is refused 400 before any CCU call (the LINK paramset is addressed per peer), the anonymous rate limit no longer covers /app/* and /health, three lenient handlers cap bodies at 1 MiB, and the WS subscribe ACK is unconditional",
}

// TestAPISurfaceChangesCarryTheRightBump pins the two halves of this project's
// versioning policy to each other: what [handlers.APIVersion] claims about a
// change, and what the specification actually did.
//
// The policy is written on APIVersion itself — "addition of capabilities is a
// minor bump, removal or rename of an existing capability or payload field is
// a major bump" — and until this guard nothing enforced it. Two payload fields
// had already changed value semantics under a minor and a patch bump, and the
// nearest thing to a check was a test pinning the version string to itself.
//
// What this catches:
//   - a removed or renamed operation or field under anything less than a major
//     bump: a generated client stops compiling, or silently reads a zero;
//   - a retyped field under anything less than a major bump: the same, with the
//     failure moved to runtime;
//   - an added operation or field with no bump at all: a client has no way to
//     detect the capability it could now use.
//
// What it cannot catch, by construction: a field that keeps its name and type
// and changes what it *means*. That is what [valueSemanticsChanges] is for, and
// why the review rule matters more than the guard.
func TestAPISurfaceChangesCarryTheRightBump(t *testing.T) {
	spec := loadOpenAPISpec(t)
	current := buildAPISurface(spec)
	addCompanionSchemas(t, &current)

	path := apiSurfacePath(t)
	if *updateAPISurface {
		writeAPISurface(t, path, current)
		t.Logf("rewrote %s at api_version %s", path, current.APIVersion)
		return
	}

	raw, err := os.ReadFile(path) //nolint:gosec // fixed testdata path
	if err != nil {
		t.Fatalf("read %s: %v (regenerate with -update-api-surface)", path, err)
	}
	var baseline apiSurface
	if err := json.Unmarshal(raw, &baseline); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}

	var breaking, additive []string

	for key, id := range baseline.Operations {
		cur, ok := current.Operations[key]
		switch {
		case !ok:
			breaking = append(breaking, "operation removed: "+key)
		case id == unnamedOperation && cur != unnamedOperation:
			// Naming a previously bare route is an addition, not a rename.
			// operationId is optional, and a generator keyed on it never
			// emitted an entry for the route at all — openapi-typescript
			// leaves such a route out of its `operations` table entirely, so
			// there is no symbol a client could have bound to and none can
			// break. The reverse direction stays below: dropping a name does
			// remove a symbol.
			additive = append(additive, fmt.Sprintf("operationId named on %s: %q", key, cur))
		case cur != id:
			breaking = append(breaking, fmt.Sprintf("operationId renamed on %s: %q -> %q", key, id, cur))
		}
	}
	for key := range current.Operations {
		if _, ok := baseline.Operations[key]; !ok {
			additive = append(additive, "operation added: "+key)
		}
	}

	for name, oldFields := range baseline.Schemas {
		newFields, ok := current.Schemas[name]
		if !ok {
			breaking = append(breaking, "schema removed: "+name)
			continue
		}
		oldSet := map[string]string{}
		for _, f := range oldFields {
			n, typ := splitField(f)
			oldSet[n] = typ
		}
		newSet := map[string]string{}
		for _, f := range newFields {
			n, typ := splitField(f)
			newSet[n] = typ
		}
		for n, oldType := range oldSet {
			newType, ok := newSet[n]
			switch {
			case !ok:
				breaking = append(breaking, fmt.Sprintf("field removed: %s.%s", name, n))
			case newType != oldType:
				breaking = append(breaking, fmt.Sprintf("field retyped: %s.%s %s -> %s", name, n, oldType, newType))
			}
		}
		for n := range newSet {
			if _, ok := oldSet[n]; !ok {
				additive = append(additive, fmt.Sprintf("field added: %s.%s", name, n))
			}
		}
	}
	for name := range current.Schemas {
		if _, ok := baseline.Schemas[name]; !ok {
			additive = append(additive, "schema added: "+name)
		}
	}

	if len(breaking) == 0 && len(additive) == 0 {
		if baseline.APIVersion != current.APIVersion {
			t.Errorf("APIVersion moved %s -> %s with no surface change recorded.\n"+
				"If the change is a value-semantics one, add it to valueSemanticsChanges\n"+
				"and refresh the baseline; a schema diff cannot see it.",
				baseline.APIVersion, current.APIVersion)
		}
		return
	}

	oldMajor, oldMinor := majorMinor(t, baseline.APIVersion)
	newMajor, newMinor := majorMinor(t, current.APIVersion)

	sort.Strings(breaking)
	sort.Strings(additive)

	switch {
	case len(breaking) > 0 && newMajor <= oldMajor:
		t.Errorf("the specification lost or reshaped %d thing(s) while APIVersion went %s -> %s.\n"+
			"A removal, rename or retype is a MAJOR bump — a generated client either stops\n"+
			"compiling or silently reads a zero.\n\n  %s\n\n"+
			"Either restore the field additively (new name alongside the old one, old one\n"+
			"deprecated for a release), or bump the major and refresh the baseline with:\n"+
			"  GOMAXPROCS=2 go test -p 2 -run TestAPISurfaceChangesCarryTheRightBump ./tests/contract/ -update-api-surface",
			len(breaking), baseline.APIVersion, current.APIVersion, strings.Join(breaking, "\n  "))
	case len(additive) > 0 && newMajor == oldMajor && newMinor <= oldMinor:
		t.Errorf("the specification gained %d thing(s) while APIVersion stayed at %s.\n"+
			"An addition is a MINOR bump — without one a client has no way to detect the\n"+
			"capability it could now use.\n\n  %s\n\n"+
			"Bump the minor, then refresh the baseline with:\n"+
			"  GOMAXPROCS=2 go test -p 2 -run TestAPISurfaceChangesCarryTheRightBump ./tests/contract/ -update-api-surface",
			len(additive), baseline.APIVersion, strings.Join(additive, "\n  "))
	default:
		// The bump matches what the surface did. The baseline is simply stale;
		// say so rather than passing silently, so it is refreshed in the same
		// commit as the change it describes and never drifts a release behind.
		t.Errorf("the surface changed and APIVersion moved %s -> %s correctly, but the\n"+
			"committed baseline is stale. Refresh it in this same commit:\n"+
			"  GOMAXPROCS=2 go test -p 2 -run TestAPISurfaceChangesCarryTheRightBump ./tests/contract/ -update-api-surface\n\n"+
			"breaking (%d):\n  %s\nadditive (%d):\n  %s",
			baseline.APIVersion, current.APIVersion,
			len(breaking), strings.Join(breaking, "\n  "),
			len(additive), strings.Join(additive, "\n  "))
	}
}

// TestAPIVersionMatchesTheSpecDocument keeps the constant and the document
// from drifting: they are two spellings of one number, and a bump applied to
// only one of them makes every other check here meaningless.
func TestAPIVersionMatchesTheSpecDocument(t *testing.T) {
	spec := loadOpenAPISpec(t)
	if spec.Info == nil {
		t.Fatal("openapi.yaml has no info block")
	}
	if spec.Info.Version != handlers.APIVersion {
		t.Errorf("openapi.yaml info.version = %q but handlers.APIVersion = %q",
			spec.Info.Version, handlers.APIVersion)
	}
}

// unnamedOperation is the sentinel the surface records for a route that
// carries no operationId. It is not a name: the diff above treats a move
// away from it as additive rather than as a rename.
const unnamedOperation = "(unnamed)"

func buildAPISurface(spec *openapi3.T) apiSurface {
	out := apiSurface{
		APIVersion: handlers.APIVersion,
		Operations: map[string]string{},
		Schemas:    map[string][]string{},
	}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			id := op.OperationID
			if id == "" {
				id = unnamedOperation
			}
			out.Operations[method+" "+path] = id
		}
	}
	for name, ref := range spec.Components.Schemas {
		if ref == nil || ref.Value == nil {
			continue
		}
		fields := make([]string, 0, len(ref.Value.Properties))
		for prop, pref := range ref.Value.Properties {
			fields = append(fields, prop+":"+schemaTypeOf(pref))
		}
		sort.Strings(fields)
		out.Schemas[name] = fields
	}
	return out
}

// addCompanionSchemas folds assets/schemas/types.json into the same inventory
// under a prefixed key.
//
// It is here because the two halves of this project's versioning policy
// disagreed without it. script/check_api_version_bump.sh treats four files as
// contract assets — openapi.yaml, wsapi.json, enums.json and types.json — and
// demands a bump when any of them changes. This guard read only openapi.yaml,
// so a bump earned by one of the other three arrived here as a version that
// moved for no visible reason, and the only way past was to refresh the
// baseline: the version change recorded, the change that caused it not.
//
// That happened the first time a types.json-only fix needed a release. Three
// DataPointKey properties carried a `$ref` into `#/definitions/` for targets
// that were never in the file, so no generator could resolve them; replacing
// them with declared strings is a real contract change to a published asset,
// and this guard had no way to say what it was.
//
// enums.json stays out: its entries are value lists rather than typed fields,
// so this diff would report every added wire value as a schema change. CI
// regenerates it and fails on a diff, which is the check that fits its shape.
func addCompanionSchemas(t *testing.T, out *apiSurface) {
	t.Helper()

	const asset = "assets/schemas/types.json"

	raw, err := os.ReadFile(filepath.Join(repoRoot(t), asset)) //nolint:gosec // fixed repo-relative asset
	if err != nil {
		t.Fatalf("read %s: %v", asset, err)
	}
	var doc struct {
		Definitions map[string]struct {
			Properties map[string]struct {
				Type string `json:"type"`
				Ref  string `json:"$ref"`
			} `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse %s: %v", asset, err)
	}
	if len(doc.Definitions) == 0 {
		t.Fatalf("%s declares no definitions — the parse is wrong, and an inventory "+
			"that reads nothing reports every later change as an addition", asset)
	}

	for name, def := range doc.Definitions {
		fields := make([]string, 0, len(def.Properties))
		for prop, spec := range def.Properties {
			typ := spec.Type
			if spec.Ref != "" {
				typ = "$ref:" + spec.Ref[strings.LastIndex(spec.Ref, "/")+1:]
			}
			if typ == "" {
				typ = "unknown"
			}
			fields = append(fields, prop+":"+typ)
		}
		sort.Strings(fields)
		out.Schemas["types.json:"+name] = fields
	}
}

// schemaTypeOf reduces a property to the coarse shape a client's generated
// type depends on. A $ref is reported by target name, so re-pointing a field
// at a different schema reads as a retype — which for a client it is.
func schemaTypeOf(ref *openapi3.SchemaRef) string {
	if ref == nil {
		return "unknown"
	}
	if ref.Ref != "" {
		return "$ref:" + ref.Ref[strings.LastIndex(ref.Ref, "/")+1:]
	}
	if ref.Value == nil {
		return "unknown"
	}
	v := ref.Value
	if v.Type == nil || len(*v.Type) == 0 {
		switch {
		case len(v.OneOf) > 0:
			return "oneOf"
		case len(v.AnyOf) > 0:
			return "anyOf"
		case len(v.AllOf) > 0:
			return "allOf"
		}
		return "unknown"
	}
	types := append([]string(nil), (*v.Type)...)
	sort.Strings(types)
	base := strings.Join(types, "|")
	if base == "array" {
		return "array<" + schemaTypeOf(v.Items) + ">"
	}
	return base
}

func splitField(f string) (name, typ string) {
	i := strings.Index(f, ":")
	if i < 0 {
		return f, "unknown"
	}
	return f[:i], f[i+1:]
}

func majorMinor(t *testing.T, v string) (major, minor int) {
	t.Helper()
	parts := strings.SplitN(v, ".", 3)
	if len(parts) < 2 {
		t.Fatalf("APIVersion %q is not semver", v)
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		t.Fatalf("APIVersion %q has a non-numeric major: %v", v, err)
	}
	minor, err = strconv.Atoi(parts[1])
	if err != nil {
		t.Fatalf("APIVersion %q has a non-numeric minor: %v", v, err)
	}
	return major, minor
}

func apiSurfacePath(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the test file")
	}
	return filepath.Join(filepath.Dir(thisFile), "testdata", "api_surface.json")
}

func writeAPISurface(t *testing.T, path string, s apiSurface) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("mkdir testdata: %v", err)
	}
	blob, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		t.Fatalf("marshal surface: %v", err)
	}
	if err := os.WriteFile(path, append(blob, '\n'), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestValueSemanticsChangesAreWellFormed keeps [valueSemanticsChanges] a
// register rather than a comment block.
//
// The list is the only record of a change no schema diff can see: a field that
// keeps its name and its type and starts meaning something else. Nothing can
// verify such an entry mechanically — that is the whole reason the list exists
// — so what this checks is the two things that would make the register useless
// to the person reading it years later: an entry that names no version, and an
// entry that names a version the API has not reached.
func TestValueSemanticsChangesAreWellFormed(t *testing.T) {
	currentMajor, currentMinor := majorMinor(t, handlers.APIVersion)

	for _, entry := range valueSemanticsChanges {
		version, rest, ok := strings.Cut(entry, " ")
		if !ok || rest == "" {
			t.Errorf("value-semantics entry %q does not start with the version that carried "+
				"it followed by a description", entry)
			continue
		}
		// Compared as a pair. Comparing majors alone let the guard miss
		// every case the register can actually produce: its entries are
		// minor-level ("7.0.0", "7.1.0", "7.7.0") and the API has stayed
		// inside major 7 since the register was introduced, so `major >
		// currentMajor` was false for any entry anyone would plausibly
		// write. A "7.99.0" line against APIVersion 7.11.0 passed — the
		// exact promise-not-a-record case the error text below describes.
		major, minor := majorMinor(t, version)
		if major > currentMajor || (major == currentMajor && minor > currentMinor) {
			t.Errorf("value-semantics entry %q names API %d.%d, but the API is only at %s. "+
				"An entry recorded before the bump that carries it is a promise, not a record.",
				entry, major, minor, handlers.APIVersion)
		}
		if !strings.Contains(rest, ":") {
			t.Errorf("value-semantics entry %q does not say WHICH field changed meaning; the "+
				"format is \"<version> <schema>.<field>: what changed\"", entry)
		}
	}
}
