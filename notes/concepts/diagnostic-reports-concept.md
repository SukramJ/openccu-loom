# Diagnostic reports for the CCU domain — working concept

**Status:** proposed, 2026-12-16. The decision is
[ADR 0098](../../docs/adr/0098-ccu-diagnostic-reports.md). This document
carries the detail the ADR only names. Where the two disagree, the ADR wins.
Sources:
- issue [#1285](https://github.com/SukramJ/openccu-loom/issues/1285): the
  owner's decisions and the first Fable fact note. Citations marked "note"
  point there.
- the Fable review of the plan (2026-12-16): its settled facts are folded
  into §6 and §9.

Pins of the reads:
- loom `cf77e404`
- go-hmrpc v0.2.13
- go-fabric v0.41.1
- HEAD trees:
  - aiohomematic `c7158ebe`
  - homematicip_local `f8f8de6`
  - openccu-loom-client `617364c`
  - openccu-data `e3d2992`

**Architecture section:** the three questions of the architecture standard
are answered in ADR 0098 §"Is this the best architecture?". This concept
does not change the cut, so it defers to that section.

**Normative home of the shared contracts:** the catalogue schema, the
fixture format and the redaction rule list become a JSON Schema plus a
README in openccu-data, delivered in its slice (§8, step 1). §3 to §5 below
are sketches for that work, not the contract.

---

## 1. Report frame (`openccu-loom.report/v1`, DTO in `pkg/hmapi`)

| Field | Content |
|---|---|
| `schema`, `id`, `kind`, `variant` | `full` or `public`; the schema id is checked on parse |
| `scope` | `{central, interface_id?, device?}`, the multi-CCU dimension (ADR 0002) |
| `trigger` | `on-demand`, `offline`, `start`, `recovered` |
| `start`, `end`, `outcome` | — |
| `module` | Loom version, Go version, OS/arch |
| `backend` | `system_type` (CCU or openccu-lite), product, firmware, `interfaces[{id, type, transport, tls}]` |
| `topology` | bound XML-RPC / BIN-RPC listeners with effective ports or bind error; advertised host and how it was chosen (override or egress); allow-list on/off; deployment form (container, Kubernetes, HA add-on host network) |
| `steps[]` | number, name, start, duration, result, error |
| `calls[]` | RPC method, interface, duration, outcome, fault code. Never parameters |
| `log[]` | debug-level capture for the window, whatever the host's log level |
| `diagnosis` | `{code, parent[], responsibility, shared, likely, summary, steps[{id, text}], evidence[], placeholders}` |
| `findings[]` | `{probe, ok, diagnosis}`; `probe-not-run` carries its reason and never counts as a pass |
| `truncated[]` | what the 2 MiB cap cut, by name |
| `salt` | public variant only |

Renderings:
- JSON, for machines and download.
- Markdown, for an issue: diagnosis, steps and evidence first, the log
  folded.

The issue link's title is kind + code only, and its body is the public
Markdown, length-capped. This is go-fabric-ui's `report.ts` pattern.

## 2. Kind `ccu-reachability`

### 2.1 Signals Loom has today

These are from note §5.1.
- boot marker probe with four outcomes (`rega_liveness.go:246-274`)
- readiness phase (`pkg/hmenum/readiness.go:14-25`)
- failure reason from the error chain (`pkg/hmerr/errors.go:487-514`)
- connection lost with cause (`connwatch/watcher.go:274-284`)
- PONG overdue with the miss count (`watcher.go:286-301`)
- PING→PONG round trip (`pingpong_wiring.go:14-48`)
- per-listener bind error (`cmd/openccu-loom/callback_receiver.go:89-122`)
- advertised host, `""` when undetermined (`daemon_helpers.go:222-247`)
- CCU `error` callback (`callback_handlers.go:964-999`)
- breaker transitions and retry exhausted (`reliability_wiring.go:119-131`,
  `ccu_connection.go:1082`)

### 2.2 Probes

| Probe | Status |
|---|---|
| `rega-ready` | exists (`rega_liveness.go`) |
| `callback-listeners-bound` | exists as state |
| `advertised-host-local` | new: compare the announced host with the local interfaces (`internal/north/discovery/hostsuggest.go:44-58`) |
| `advertised-host-route` | new: compare it with the egress address toward this CCU (the function exists in `daemon_helpers.go:233-247`) |
| `container-network` | marker read exists (`daemon_helpers.go:317-320`) |
| `ping-pong-round-trip` | signal exists; an on-demand single round trip is an open check (§9) |
| `ccu-auth` | open check: reuse of the credential check for the central's own account |
| `callback-source-allowed` | exists since slice 9: reads the receiver's refusal log passively, names no code (§9.3) |

### 2.3 First-wave codes

These codes have a proven signal. They enter the catalogue with fixtures.

| Code | Resp. | Origin | Proving signal |
|---|---|---|---|
| `ccu-booting` | none / ccu | both | boot marker answers, not `OK` |
| `ccu-unreachable` | environment | both | no answer to the marker + failure reason `network` |
| `ccu-not-answering` | ccu / environment | both | failure reason `timeout` (checked before `network`) |
| `ccu-auth-refused` | user | both | failure reason `auth`; catalogue `action: reauth` |
| `ccu-internal-error` | ccu | both | failure reason `internal` |
| `callback-port-unavailable` | environment / user | both | a listener did not bind |
| `callback-host-undetermined` | environment | loom | the egress detection gave `""` and the registration answered `ErrNoCallbackHost` |
| `callback-unreachable-from-ccu` | environment, *likely* | both | init accepted, PONGs overdue |
| `ccu-reported-error` | ccu | both | CCU `error(code, msg)` callback; today it is filed as `callback_timeout` whatever the code |
| `circuit-open` | none / environment | both | breaker open; a consequence code whose evidence carries the first cause |
| `recovery-exhausted` | open | both | retry budget consumed |
| `cancelled` | none | both | operator stop or central removed |
| `internal` | loom | both | anything else |

An `origin` of `both` needs a confirmed aiohomematic producer before it
merges into openccu-data. If aiohomematic cannot prove a code in its
part-1 slice, that code enters as `loom` and is widened later.

### 2.4 Candidates

These have no signal yet. They stay out of the catalogue.

| Candidate | Blocked on |
|---|---|
| `callback-host-not-local` | child of `callback-unreachable-from-ccu`, origin `loom`. Raised only together with overdue PONGs, otherwise a finding, because NAT makes it legitimate. Needs the new probe |
| `callback-source-refused` | in the catalogue since openccu-data 2026.12.7 and classified, but loom never fills `callback_refused` (§9.3) |
| `interface-not-running` | the JSON-RPC fields behind `connectivity_probe.go:76` are not read |
| `tls-failed` | no TLS class in the error chain; today it folds into `ccu-unreachable` |

## 3. Catalogue sketch (`diagnosis_catalog.json`, openccu-data, MIT)

```json
{
  "_comment": "Curated CCU diagnosis catalogue (MIT, own work).",
  "schema_version": 1,
  "codes": {
    "callback-unreachable-from-ccu": {
      "kinds": ["ccu-reachability"],
      "responsibility": "environment",
      "shared": [],
      "likely": true,
      "severity": "error",
      "action": null,
      "learn_more_url": null,
      "parent": null,
      "origin": "both",
      "summary": {"en": "…", "de": "…"},
      "steps": [{"id": "check-firewall", "text": {"en": "…", "de": "…"}}],
      "placeholders": ["central", "interface_id", "advertised_host"]
    }
  },
  "fallback": {"summary": {"en": "Diagnosis {code}", "de": "Diagnose {code}"}}
}
```

Rules:
- Step ids are stable. A text change keeps the id; a new step gets a new id.
- `severity` uses HA's levels: `warning`, `error`, `critical`.
- A step text may use only the code's declared `placeholders`.

## 4. Fixture sketch (`diagnosis_fixtures/<kind>/*.json`)

```json
{
  "name": "pong overdue after accepted init",
  "signals": {
    "failure_reason": null,
    "rega_marker": "serving",
    "init": "accepted",
    "pong_missed": 3,
    "listener_bound": true,
    "advertised_host": "192.0.2.10"
  },
  "expect": {"code": "callback-unreachable-from-ccu", "responsibility": "environment"}
}
```

The signal record is normalised: names and values are defined in the
schema, not taken from either implementation. Each side maps its own
observations onto it. The mapping is the part each CI tests against the
shared expectations.

## 5. Redaction rule sketch

Identifier classes:
- host / IP
- CCU serial
- device address
- sysvar name
- program name
- central name
- proposed, not taken from either note: interface id, URL, and a pattern
  for device addresses (go-fabric's hex pattern does not match a
  14-digit address)

The public variant replaces each identifier with a per-report HMAC token
that keeps its class, such as `device#a1b2`.

The allow-list default works as in go-fabric's `redact.go`. An attribute
value stays readable only if its key is a known descriptive key or the
value is a number, bool or duration. A key added later is hidden until it
is classified.

The free-text scrubber runs in this order:
1. known identifiers, longest first, case-insensitive
2. URIs
3. long hex runs
4. MACs
5. IPs

Secrets are removed at the source, in both variants.

In Loom this redactor replaces the dump anonymiser
(`internal/north/rest/handlers/diagnostics.go:279-304`).

## 6. Diagnosis object and the HA path

```text
{key, code, parent[], kind, severity, responsibility, shared, likely,
 scope{central, interface_id?, device?}, placeholders, report_id?,
 state: open|cleared, since}
```

`key` = `(central, kind, scope)`. At most one primary code per key: a code
change on the same scope replaces the code on the condition.

### 6.1 Loom
- REST `GET /api/v1/diagnoses` returns the open set.
- WS broadcasts `diagnosis.changed` with the object. There is no WS list
  command (`ws-rest-split`).

### 6.2 openccu-loom-client
The compat adapter:
- loads the open set at connect and after every reconnect;
- applies the broadcasts;
- hands homematicip_local the same object aiohomematic publishes in
  process.

### 6.3 homematicip_local
- **Reconcile against the open set:**
  - create `issue_id = <entry>_<code>_<scope>`,
    `translation_key = <nearest known code in [code] + parent[]>`, else
    `diagnosis_unknown`;
  - delete every issue of the entry whose key is not in the open set.
- **Reauth:** triggered by the catalogue `action`.
- **Strings:**
  - a generator writes the `issues` block of `strings.json` and
    `translations/{en,de}.json` from the pinned openccu-data;
  - a CI check compares them;
  - `script/check_flow_translations.py:179-215` is extended.
- **Why generation:** HA's `async_create_issue` takes only a
  `translation_key` and placeholders (core
  `homeassistant/helpers/issue_registry.py:657-673`). The frontend resolves
  `component.<domain>.issues.<key>` (frontend
  `dialog-repairs-issue.ts:72-73`). Read at a local core checkout, not the
  pinned HA version.
- **Existing issue ids:** `central_failed*`, `connection_failed`,
  `client_failed`, `callback_server_failed` and `central_degraded` are
  deleted once on upgrade. Today all seven CCU-health creates are reached
  only from `_on_system_status` (`control_unit.py:941-1138`, dispatch
  `:1444-1452`). `_on_central_state_changed` creates none (`:1184-1192`).
  So on the Loom backend no CCU-health issue is created; this is a static
  read.

## 7. Incident migration

| Consumer | Location | Move |
|---|---|---|
| store + table | `internal/store/sqlite/incidents.go:41-47`, `migrations/001_initial.sql:43` | add `code`, `report_id` (migration) |
| recorders | `callback_handlers.go:992`, `reliability_wiring.go:116`, `ccu_connection.go:1079`; wiring `cmd/openccu-loom/audit_wiring.go:134-158` | replaced by the report recorder writing timeline rows |
| REST `GET` / `DELETE /incidents` | `router.go:1120`, `:1127`; `handlers/incidents.go:126`, `:157-174` | kept; `Incident` gains optional `code`, `report_id` |
| WS `incidents.list/get/clear` | `assets/wsapi.json:59-61`; stubs `commands_extended.go:448-462` | removed (dormant) — contract-rule check §9 |
| diagnostics dump | `handlers/diagnostics.go:232-237` | kept; shared redactor |
| MCP `list_incidents` | `internal/north/mcp/tools.go:465-501` | kept; new report tools beside it |
| warnings aggregator | `internal/warnings/warnings.go:265-290` | reads open diagnoses instead of incident severity |
| box-notice nudge | `cmd/openccu-loom/box_notice_wiring.go:199` | follows the diagnosis event |
| webhook `incident.recorded` | `internal/north/webhook/outbound.go:224`, `pkg/hmevent/catalogue.go:93` | kept; payload gains `code` |
| SPA | `routes/Diagnostics.svelte:216-223`, `:1362-1373` | timeline links to the report view |
| client shim | `openccu_loom_client/compat/aiohomematic/central/adapter.py:626-725` | unchanged shape; homematicip_local `websocket_api.py:1651-1709` keeps working |
| `IntegrationIssueType` | `pkg/hmenum/incident.go:85-93`; `issues` on `system.status_changed` (`internal/north/rest/ws/system_status.go:34,117`), REST (`internal/north/rest/handlers/system_status.go:131`), MQTT (`internal/north/mqtt/system_status_publisher.go:94`) | folded into diagnoses; the field is deprecated first if the contract counts its removal as breaking |
| alarm incidents | `internal/store/sqlite/alarm_incidents.go` | out of scope, a separate store |

The 12 producer-less `IncidentType` values are dropped, unless a kind
gives them a producer.

## 8. Slices

| # | Repo | Content | Gate |
|---|---|---|---|
| 1 | openccu-data | schema + README, catalogue with §2.3 codes, fixtures, redaction list; go-openccu-data tag | fixture-per-code check |
| 2 | loom | classifier, diagnosis store, `diagnosis.changed`, `GET /diagnoses` (API minor) | fixture run, emitted-code guard, not-ready lifecycle test, sink fan-out |
| 3 | openccu-loom-client | regenerated types, compat diagnosis object | — |
| 4 | aiohomematic | publishes the object for the codes it proves | fixture run (proved subset) |
| 5 | homematicip_local | Repairs + download from the object, strings generator + check | — |
| 6 | loom | report frame, keeper, probes, report REST/MCP, SPA page, navigation surface; then #1282 | — |
| 7 | loom | incident timeline migration (§7) | — |
| 8 | aiohomematic | full classifier on the fixtures | — |
| 9 | go-hmrpc | refused-peer observer; unasked-PONG event; then the two codes | — |

Notes on the order:
- Loom's frame, keeper and recorder may start alongside slice 1.
- Slice 2 uses a go-openccu-data pseudo-version in the pull request, and a
  tag before the release.
- Issues are opened per repo after the ADR is accepted.

## 9. Open checks

| Item | Settling check |
|---|---|
| Contract rule for dropping never-produced enum values and WS stubs | `tests/contract/testdata/api_surface.json`, `ws_surface.json`, the version rule behind `openapi.yaml` 21.6.0. If breaking: deprecate first, drop at the next major |
| Writers of `SystemStatusChangedEvent.Issues` in Loom | read the publishers; `handlers/diagnostics.go:317` is the dump anonymiser, not a writer |
| Bind error errno class (in use vs denied) | read go-hmrpc `receiver` bind path |
| TLS failure distinguishable | read go-hmrpc transport error wrapping |
| On-demand single PING round trip | read go-hmrpc `ccu` API |
| `ccu-auth` probe: reuse of the login credential check (`ccu_auth.go:73`, `:106`) for the central's own account | read the check's callers |
| Firmware and product for `backend` | locate where Loom reads them |
| Fields behind `connectivity_probe.go:76` | read it |
| aiohomematic `central/health.py`, CCU WebUI boot page | read |
| Sibling trees at the versions homematicip_local pins | re-read at the pins before slices 4/5 |

### 9.1 Settled in slice 6 (loom #1288)

Read at go-hmrpc v0.2.13 and loom `6c314b25`.

| Item | Finding | Consequence |
|---|---|---|
| On-demand single PING round trip | go-hmrpc exports `(*proc.Client).Ping` (`proc/client.go:103`), but the PONG surfaces only as `ccu.PongReceived` (`ccu/watch.go:279`), emitted only while a keep-alive ping is owed and clearing it (`ccu/iface.go:258-268`). An extra ping's PONG is credited to the keep-alive or not reported | `ping-pong-round-trip` reads the keep-alive signal passively: fail on overdue PONGs, pass with the last round trip, else `probe-not-run`. An on-demand round trip needs a go-hmrpc API |
| `ccu-auth` probe | `ValidateCredentials` (`internal/central/adapter/ccu_auth.go:73`) logs in and always logs out (`:80-96`); the firmware answers 501 "invalid credentials or too many sessions" (`OpenCCU-Base/www/api/methods/session/login.tcl:55`), which go-hmrpc maps to one `ErrAuthFailure` (`jsonrpc/client.go:507-518`) | No active login: it would take a CCU session and cannot tell a full session pool from wrong credentials. The probe reads the window passively: fail on failure reason `auth`, pass when calls succeeded, else `probe-not-run` |
| Firmware and product for `backend` | `(*central.Unit).SystemInformation()` `.Model` / `.Version` (`central.go:856`), set once at bring-up from `get_backend_info` or the lite health release | Used as is; Model is "CCU", "OpenCCU" or "openccu-lite" only |
| Fields behind `connectivity_probe.go:76` | `Interface.listInterfaces` lists the configured `INTERFACE_LIST` (`listinterfaces.tcl:18-27`), not process state | `interface-not-running` stays a candidate without a signal |
| TLS failure distinguishable | go-hmrpc wraps transport errors as `ErrNoConnection` + the original (`internal/sendtrack/sendtrack.go:53-58`) and keeps the chain (`context.go:67`); whether `errors.As` reaches the stdlib TLS types is unverified (no sentinel, no test); `hmerr.ExceptionToFailureReason` has no TLS branch | `tls-failed` stays a candidate; a TLS failure classifies as `network` (or `timeout`) |
| Advertised host source | Only the resolved string was recorded (`ccu_connection.go:231-233`) | The report derives `override` from `callback.public_host` and `egress` otherwise; the egress function moved to `internal/netroute`, shared by the callback host and the probe |

### 9.2 Settled in slice 7 (loom #1289)

Read at loom `dc206f55`; decided by the owner on 2026-12-19.

| Item | Finding | Consequence |
|---|---|---|
| Contract rule for the incident migration | `TestWSSurfaceChangesCarryTheRightBump` counts a removed command as breaking (`tests/contract/ws_surface_bump_test.go:71`); oasdiff v1.18.6 rates the removed `issues` property of `GET /system/status` as a warning (`response-optional-property-removed`), not an error; `assets/schemas/enums.json` has no classifier (`script/check_api_version_bump.sh:15-17`) | Dropped at once, no deprecation: wsapi 3.0, REST minor 21.14.0. None of it was ever filled on the loom backend (`incidents.*` had no provider, `issues` no producer) |
| Producers of the journal | Five types had a producer: the breaker's three, `retry_exhausted`, and `callback_timeout`, which recorded the CCU's `error` callback | The breaker and the callback map onto `circuit-open` and `ccu-reported-error`; `retry_exhausted` got its own code first, `call-retry-exhausted` (openccu-data#69, signal `retry_exhausted_method`) |

### 9.3 Settled in slice 9

Read at go-hmrpc v0.2.14, go-openccu-data v0.6.3 and loom `9a3d2ca1`;
decided by the owner on 2026-12-19.

| Item | Finding | Consequence |
|---|---|---|
| Producer of `callback_refused` | The allow-list is loopback plus the resolved hosts of every central (`cmd/openccu-loom/daemon_helpers.go`, `callbackAllowlist.resolve`). A peer it refuses is therefore never the CCU host of the same resolution; a match against the CCU host could only happen in the up to 30 s before a refresh (a moved DNS record, a central adopted at runtime) | loom classifies `callback-source-refused` (the shared fixtures) but never fills the field. Every refusal goes into a daemon-wide log (`diagnosis.RefusalLog`, newest 256); a report's listeners list the refused peers of its window and the probe `callback-source-allowed` fails on them without naming a code, since a CCU sending from another address than its host (NAT, a second interface) cannot be told from any other peer |
| `callback-shared-registration` | `ccu.PongUnasked` arrives through the connection watcher's `Observe` like every event; `UnaskedForeignID` is normal with any second client (go-hmrpc `ccu/watch.go`) | Count `UnaskedNotOwed` per interface, reset on every registration (`StateConnected`), raise at 2 as the catalogue's signal states |
| Step text `check-callback-allowlist` | It asks to add the CCU's address to a list; loom has only the switch `callback.restrict_source_ips` | Raised as openccu-data#73 for a wording that fits a switch |

### 9.4 Settled by the live check (#1285)

Run on 2026-12-20 against the test CCU `.39` with homematicip_local
2.14.0b7; the result is recorded in #1285.

| Item | Finding | Consequence |
|---|---|---|
| Runtime HA gap | HA keeps only one homematicip_local entry per CCU (Loom or direct), so the check ran in two passes. The outage came from `monit stop HMIPServer`; a plain init-script stop is restarted by monit within one cycle (OpenCCU `buildroot-external/overlay/base-openccu/etc/monitrc:315-320`). Loom entry (add-on 0.121.0): `diagnosis_ccu_internal_error` for HmIP-RF and VirtualDevices, no `connection_failed`. Direct entry: `connection_failed` and `client_failed` for both interfaces. Every issue cleared itself after recovery | The expectation holds: `connection_failed` on the direct entry only, the Loom entry reports the outage through the daemon's diagnosis. `client_failed` on the direct entry was not predicted and needs no change |
