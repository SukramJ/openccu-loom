# Loom: inventory of CCU connection code

- **Status**: working inventory for [ADR 0094](../../docs/adr/0094-ccu-connection-owned-by-go-hmrpc.md), taken 2026-12-03 from `origin/main` (`89596443` and later). **Historical since 2026-12-04:** ADR 0094 step 2 is complete; every unit classed H or S below has moved to go-hmrpc or been deleted (the per-slice outcome is in [the step 2 plan](./go-hmrpc-step2-plan.md)). The `path:line` references describe the tree as it was then.
- **How it was made**: a read-only sweep of the tree; every claim cites `path:line`. The load-bearing claims were rechecked by hand: no `go-hmrpc` in `go.mod`; the transport copies under `internal/client/transport/`; `callbackFreshness` (`internal/client/interface_client.go:876`), `missedPongThreshold` (`:886`) and `DefaultMaxRecoveryAttempts` (`internal/central/coordinators/connection_recovery.go:46`); `DetectBackend` has no caller outside tests. Anything marked "inferred" was not traced.

Classes: **H** moves to go-hmrpc, **L** stays in Loom, **S** must be split. Line counts come from `wc -l`, not counting test files. Paths are relative to `/Users/markus/Documents/GitHub/openccu-loom` unless marked `hmrpc:`, which means `/Users/markus/Documents/GitHub/go-hmrpc`.

## 0. Ground facts
- **Loom does not use go-hmrpc today.** `go.mod` has no go-hmrpc requirement, and no `.go` file outside tests imports it.
- **Loom carries its own transport packages** under `internal/client/transport/{binrpc,xmlrpc,jsonrpc,occulited}`. Several match go-hmrpc line for line in size:
  - `occulited/supervisor.go`: 238 vs 238 lines
  - `occulited/auth.go`: 190 vs 190
  - `occulited/sse.go`: 192 vs 192
  - `jsonrpc/client.go`: 863 vs 863
  - `binrpc/server.go` differs: 200 vs 474 (Loom's is smaller).
- **go-hmrpc's stated boundary** keeps the following outside the library: callback routing to one of several centrals, retry, circuit breaker, reconnect, and TLS/timeouts. It publishes only the protocol fact of which methods are idempotent after a lost reply (hmrpc:`docs/architecture.md`, table "What the module leaves to its consumers"). **The owner's decision reverses that boundary**, so go-hmrpc will need new packages.
  - Placeholder names used below: `hmrpc/reliability`, `hmrpc/session` (per-interface connection supervisor), `hmrpc/callbacksrv` (listener, port binding, multi-central routing).

## 1. Units

### 1a. internal/client/transport (whole tree) — H
| Path | Lines | What it does | Class | go-hmrpc today |
|---|---|---|---|---|
| `transport/binrpc/*` | 1041 | BIN-RPC codec, client and server | H | hmrpc:`binrpc/{client,server,encode,decode,wire}.go` already cover it. Delete Loom's copy and import go-hmrpc. |
| `transport/xmlrpc/*` | 1882 | XML-RPC codec, client, handler, mux | H | hmrpc:`xmlrpc/*`, `value/*`, `rpc.go` (Mux) |
| `transport/jsonrpc/*` | 1597 | CCU JSON-RPC client: session login, renew, logout, method table | H | hmrpc:`jsonrpc/client.go` and `methods.go` (login back-off and renew tests exist there) |
| `transport/occulited/*` | 3865 | openccu-lite HTTP API, SSE event and metadata streams, stream supervisor with backoff and watchdog (`supervisor.go:32,127,197`), auth | H | hmrpc:`occulited/*`, including `supervisor.go` and `version.go` (Detect, checkrega at :44) |

### 1b. internal/client (top level)
| Unit | Lines | What it does | Class | Split / destination |
|---|---|---|---|---|
| `interface_client.go` (`InterfaceClient`) | 1516 | One southbound channel per (central, interface). See detail below. | **S** | See detail below. |
| `interface_client_orchestration.go` | 1043 | `Reconnect` (:125), backoff with jitter (:77–:89), `ReinitProxy`; plus about 40 thin typed wrappers (install mode, rooms, links, firmware, and so on, :475–:692) and `CommandTracker` (:299) | **S** | `ReconnectConfig`, `reconnectDelay`, `applyReconnectJitter` and `Reconnect` (:36–:298) go to `hmrpc/session`. The typed operation wrappers, `ForcedAvailability` (:719) and `FetchParamsetDescriptions` stay in **L**. |
| `interface_client_metrics.go` | 122 | Counters and circuit state for Prometheus | S | Getters go to H (an observer surface). `MetricsClientProvider` (:72) stays L. |
| `interface_client_messages.go` | 41 | Acknowledges service messages | L | — |
| `state_machine.go` (`ClientStateMachine`) | 343 | Client connection state machine. `StateChangedPublisher` at :71. | H | Becomes `hmrpc/session` state. The `hmenum.ClientState` vocabulary must stay mappable for the UI (`device_availability.go:73`). |
| `backend_caller.go` | 99 | Binds a priority and a coalesce key per call (`coalesceKeyFor` :85) | H | `hmrpc/reliability` |
| `payload.go` | 93 | Info, Config and State payloads for REST | L | Reads state the observer will supply. |
| `state_change.go` | 189 | Waits until a written value echoes back (`WaitForStateChangeOrTimeout` :50) | L | Domain confirmation of a write. |
| `value_writer.go`, `write_options.go` | 178 + 300 | Routes SetValue/PutParamset to a backend and publishes on the bus | L | — |
| `observer/{health,logging,multi}.go` | 288 | TransportObserver implementations: health recording, slow-call logging, fan-out | S | `logging`/`multi` behave like hmrpc:`observer.go:18` (`Observer`). `Health` stays **L**, as a consumer of the observer. |
| `rega/*` | 879 | Runs embedded ReGa scripts through `ReGa.runScript` | L | Script content is domain. The transport is already hmrpc:`jsonrpc/rega.go`. |

**`interface_client.go` detail**
- **What it does:**
  - It builds the call pipeline circuit → retry → throttle → transport, with optional coalescing (`Call` :464–:553).
  - It owns ping/pong state: `RecordPing`/`RecordPong` :629/:637, `CheckConnectionAvailability` :1107, `missedPongThreshold = 3` :886.
  - It tracks callback liveness: `NotifyCallback` :891, `IsCallbackAlive` :930, `callbackFreshness = 180s` :876.
  - It feeds the probe verdict into connection state: `RecordConnectivityProbe` :1196, `connectivityErrorThreshold = 1` :1172.
  - It re-registers via `ReinitProxy` :1050 (Deinit then Init).
  - It publishes state changes on the bus: `SetStateChangedBus` :1452 publishes `ClientStateChangedEvent`.
  - Ping caller IDs: `FormatPingCallerID`/`ParsePingCallerID` :859/:866.
- **Split:**
  - **H → new `hmrpc/session`:** `Call`'s reliability stack, all ping/pong and liveness code, `ReinitProxy`, the state machine, the caller-ID format, and the throttle pools (`throttleForMethod` :756).
  - **L:** `Enabled`/`Disable`, version/model, `SetStateChangedBus` (it becomes an observer → bus adapter), and the session-recorder hook (:525). The recorder needs a go-hmrpc observer hook carrying the method, params and result.
  - **Already in go-hmrpc:** none of the supervision. Transports only.

### 1c. internal/client/reliability
| File | Lines | What it does | Class | Destination / go-hmrpc today |
|---|---|---|---|---|
| `circuit.go` | 476 | Circuit breaker; `isBypassOp` :102 lets `session.renew` through | H | `hmrpc/reliability` (new) |
| `retry.go` | 583 | Retrier with backoff and jitter. Fixed delays for DUTY_CYCLE and TRANSMISSION_PENDING faults (:98, :220). `RecoveryWaiter` :85. | H | new. Fault codes are already defined in hmrpc:`fault.go`. |
| `classifier.go` | 214 | `ClassifyMethod` :156; `RepeatableAfterLostReply` :179 = "read class only" | H | **Duplicates** hmrpc:`catalog.go:94-97` (`ResendSafe`) and hmrpc:`internal/sendtrack` (never-sent vs lost-reply). Replace with the catalogue. |
| `coalesce.go` | 318 | De-duplicates concurrent identical calls | H | new |
| `throttle.go` | 739 | Priority semaphore with burst limiting and inter-command delay | H | new |
| `pingpong.go` | 601 | `PingPongTracker`: pending/unknown tables and mismatch threshold (:47, :109) | H | new (`hmrpc/session`) |
| `incident.go` | 237 | `WireCircuitBus` :82 and `WireCoalesceBus` :55 publish hmevents; `IncidentRecorder` :105; `WirePingPongIncidents` :124 | S | The hooks become go-hmrpc observer callbacks (H). Publishing to `hmevent` and the incident store stays **L**. |
| `command_tracker.go` | 309 | Last value sent per `DataPointKey`, with TTL (:114–:122) | L | Domain: write/echo tracking keyed by data point. |
| `in_flight_tracker.go` | 77 | De-duplicates in-flight writes per `DataPointKey` (:12–:22) | L | Created only by `value_writer.go:81`. |
| `pkg/hmreliability/defaults.go` | — | Policy defaults: circuit 5 / 30s / 2; retry 2s–30s, jitter 0.2; duty-cycle 40s; pending 5s; recovery wait 120s; throttle 0ms / 5 / 500ms / ×4; PingPongTTL 300s (:31–:137) | H | Defaults move together with the primitives. |

### 1d. internal/client/backends
| File | Lines | What it does | Class | Split |
|---|---|---|---|---|
| `backend.go` | 517 | `LifecycleOps` (`Init`, `Deinit`, `Ping`, :31–:41) plus Device/Paramset/Value/Link/System ops interfaces | S | `LifecycleOps` → H. The rest stays L (operation contract). |
| `ccu.go` | 852 | `CcuBackend`. `Init`/`Deinit`/`Ping` at :177–:200 delegate to the `Announcer` or call `ping`. Also `SetHTTPTransport` and `SetSessionRenewer` :102/:112. | S | Init/Deinit/Ping and session renewer → H. Typed operations → L. |
| `cuxd.go` | 419 | `CuxdBackend` over BIN-RPC; `Init`/`Deinit`/`Ping` :39–:55 | S | Same split as `ccu.go` |
| `homegear.go` | 592 | `HomegearBackend`; `Init`/`Deinit`/`Ping` :71–:88 | S | Same split |
| `lite.go` | 779 | `LiteBackend` over the box's XML-RPC proxy; `Init` refused (:148); `liteFaultCaller` :114 | S | Fault mapping → H (hmrpc:`occulited/faults.go` already has it). The rest stays L. |
| `caller.go` | 57 | `Caller`, `Announcer` (Init/Deinit, :45), `ScriptRunner` | S | `Announcer` → H. `Caller` overlaps hmrpc:`rpc.go:20`. |
| `capabilities.go` | 299 | Capability matrix, including `RPCCallback` and `PingPong` flags (:41–:48) | S | The connection flags go to H. Feature flags stay L. |
| `detection.go` | 165 | `DetectBackend`: BIN-RPC `ping`, then sniffing (:84) | H | **No production caller** (only the definition shows up in grep). Probably dead code (inferred). go-hmrpc's equivalent is hmrpc:`occulited/version.go` Detect. |
| `wire_shared.go`, `convert.go`, `combined.go`, `ccu_extended.go`, `ccu_groups.go`, `factory.go`, `errors.go`, `master_poll.go` | 367 + 111 + 211 + 1162 + 366 + 69 + 15 + 166 | Typed wire calls → `hmproto`, combined parameters, extended CCU operations, heating groups (jpages), MASTER poll after a write | L | Operations and domain conversion |

### 1e. internal/central/rpcserver — H (`hmrpc/callbacksrv`)
| File | Lines | What it does | go-hmrpc today |
|---|---|---|---|
| `xmlrpc_server.go` | 511 | One XML-RPC callback listener per daemon; routes `/RPC2/<central>`; serves `/health` | hmrpc:`xmlrpc/server.go` (handler only). Routing and listener are missing. |
| `binrpc_server.go` | 580 | Shared BIN-RPC TCP listener, routed by the interface_id argument (:27) | hmrpc:`binrpc/server.go` has peer filter and max connections (:71, :80) but no routing. |
| `handlers.go` | 67 | `Handlers` interface for the callback methods | hmrpc:`callback/callback.go:33` (`Handler`) |
| `listener.go` | 169 | Accept backoff, connection limit, peer allow-list | partly hmrpc:`binrpc/server.go` |
| `portbind.go` | 67 | Port-range binding (`listenInRange` :50) | missing |
| `errorcode.go` | 26 | Decodes the `error()` code | hmrpc:`callback/callback.go:205` |
| `metrics.go` | 48 | `CallbackObserver` per route key | S: hook goes to H, metrics stay L |

### 1f. internal/central/adapter
| File | Lines | What it does | Class | Split / destination |
|---|---|---|---|---|
| `ccu_readiness.go` | 209 | Polls `/ise/checkrega.cgi` until the body is "OK" (`waitReady` :53, `probeCCUReady` :150). Reconnect readiness gate at :202. Defaults 120s / 3s / 5s (:44–:46). | H | `hmrpc/session`. hmrpc:`occulited/version.go:44,212` only does detection. |
| `rega_liveness.go` | 287 | Polls checkrega every 30s (:40); a tracker maps results to liveness state (:125) | S | Probe → H. The consumer that publishes hub availability over MQTT (`hub_mqtt_publisher.go:143,202`) stays L. |
| `connectivity_probe.go` | 104 | `Interface.listInterfaces` membership probe (:53–:75) for the Reconciler (`hub_wiring.go:205`) | S | The call is H (jsonrpc). Reachability rows for the hub model stay L. |
| `ccu_auth.go` | 141 | UI login against CCU users: one-off `jsonrpc.New`, then `Login`, then `Logout` (:72–:97), then the user level | L | Uses hmrpc:`jsonrpc` Login/Logout. Nothing to move except the endpoint and TLS construction (`hub_wiring.go:834,861`). |
| `binrpc_caller.go` | 73 | Adapts a BIN-RPC client to `Caller`; `binrpcAnnouncer` Init/Deinit (:45–:65) | H | hmrpc:`binrpc/client.go` |
| `xmlrpc_caller.go`, `ordered_caller.go`, `jsonrpc_caller.go` | 144 + 76 + 57 | Go ↔ wire value conversion | H | hmrpc:`value/` |
| `xmlrpc_announcer.go` | 61 | `init(url, id)` / `init(url)` (:32, :53) | H | new (registration) |
| `shutdown_deinit.go` | 47 | `deinit` with its own timeout at shutdown (:35) | H | `hmrpc/session` |
| `pingpong_wiring.go` | 134 | Publishes `PingPongMismatchEvent` (:48); gates on recovery (:60); routes PONG → `RecordPong` (:83–:92); RTT metric (:123) | S | PONG correlation → H. Bus, metric and incident publishing stay L. |
| `reliability_wiring.go` | 148 | Circuit and coalesce bus hooks, incident recorder, RPC outcome hook, `newClientRetrier` :137 | S | Retrier construction → H. Hooks into bus, metrics and store stay L. |
| `throttle_pools.go` | 49 | Read/write/control throttle pools (:29) | H | — |
| `interface_id.go` | 120 | `WireInterfaceID`, `InitInterfaceID` (daemon-unique registration ID, :54), `LegacyInitInterfaceID`, `CanonicalInterfaceID` | S | Init-ID format and canonicalisation → H (`callbacksrv`). `WireInterfaceID` as the model key stays L. |
| `callback_handlers.go` | 1058 | Maps callbacks onto the model. See detail below. | **S** | See detail below. |
| `central_bringup.go` | 725 | Per-central bring-up lifecycle: start, teardown, reinit, clearModel; `detectSystemType` probes with `occulited.Detect` (:683) | S | Detection loop → H. Lifecycle, model clearing and the deferred-creation policy stay L. |
| `ccu_wiring.go` | 1623 | Composition per central and interface. See detail below. | **S** | See detail below. |
| `cuxd_wiring.go` | 532 | Same as `ccu_wiring.go` for CUxD over BIN-RPC: BIN-RPC client, `announceCUxDCallback` :333, `wireCUxDRecovery` :465 (`ic.Reconnect` :487), `ingestBackoff` :384 | S | Announce and recovery → H. Ingest stays L. |
| `reconnector.go` | 64 | Bridges REST `POST /interfaces/{id}/reconnect` → `Recovery.Run` (:33) | S | Thin. It calls the go-hmrpc reconnect, and the REST verb stays L. |
| `south_profile.go`, `south_ccu.go`, `south_lite.go` | 228 + 79 + 249 | Per-system-type source of readiness, liveness and event ingress (`ReadinessProbe` :168, `LivenessProbe` :178, `EventIngress` :160) | S | Probes and ingress transport → H. The profile choice (hub, system services) stays L. |
| `lite_events.go` | 655 | **Consumer of the openccu-lite event stream.** See detail below. | **S** | See detail below. |
| `health_wiring.go` | 197 | Bus → health tracker; publishes `ConnectionHealthChangedEvent` (:63, :75) | L | — |
| `incident_publisher.go`, `incidents.go` | 72 + 172 | Persists incidents and publishes them on the bus | L | — |
| `recovery_load_data.go` | 54 | Recovery step: hub refresh, then value reseed | L | Domain step plugged into the reconnect pipeline. |
| `event_source_feed.go`, `eventbridge*.go`, `hotplug_wiring.go`, `relevant_init.go`, `device_availability.go`, `interfaces.go` | — | Model, bus and REST | L | `device_availability.go:73` reads `ClientStateReconnecting`. |

**`callback_handlers.go` detail**
- **What it does:** maps callbacks onto the model (Event :309, NewDevices :577, DeleteDevices, UpdateDevice, ReplaceDevice, ReaddedDevice, ListDevices :973, Error :986).
- **Connection parts in it:** liveness stamping and PONG routing (`noteCallbackAndRoutePong` :250, `noteAlive` :280), interface-ID canonicalisation (:166), and bounding of untrusted input (:177, :190).
- **Split:**
  - **H:** PONG routing, liveness stamping and canonicalisation. These are in neither hmrpc:`callback/callback.go` nor any other go-hmrpc package.
  - **L:** model dispatch, combined-parameter decomposition, `Error` → `SystemStatusChangedEvent` plus a `callback_timeout` incident (:1003, :1017).

**`ccu_wiring.go` detail**
- **What it does:**
  - `gatedCentralBringUp` :244 runs `waitReady` (`Timeout: -1`), then the hub ("names", via `BringUpHub` :465), then `wireInterface` :540 (devices).
  - `registerCentralCallbacks` :656 builds the callback URL `http://host:port/RPC2/<central>` and the BIN-RPC address.
  - `wireInterface` :718:
    - creates the XML-RPC client (:763), circuit, retrier and throttles (:848–:859);
    - builds the recovery pipeline (:933–:1002, `Reconnect` stage :970–:990);
    - activation: Deinit, then Init, then client state (:1213–:1318);
    - `ArmInterface` :1338 and `deinitOnShutdown` :1356.
  - `ConnectionLostEvent` is published at :1029; `CentralReadinessChangedEvent` at :369.
- **Split:**
  - **H:** client and reliability construction, Deinit/Init activation, the reconnect pipeline, callback URL construction, and `ensure*ClientState` (:1458, :1489).
  - **L:** boot order (hub names before devices), readiness/health recording (:312–:414), ingest and pipeline, backend registry, port overrides from config (:1524–:1617; these translate config into the go-hmrpc config).

**`lite_events.go` detail**
- **What it does:** reads `occulited.Events` (:176) and dispatches hello, event, interface, device, firmware, resync and closed messages (:188–:217). It stamps liveness through `NoteAlive` (:559). On interface down it marks the client disconnected and publishes `ConnectionLostEvent` (:264–:285, :519).
- **Split:**
  - **H:** stream liveness, interface up/down → connection state, and the `ConnectionLost` decision. Stream reconnect and backoff are **already** in hmrpc:`occulited/supervisor.go`.
  - **L:** event → model dispatch, reconcile, hot-plug ingest, firmware refresh.

### 1g. internal/central
| Unit | Lines | What it does | Class | Split |
|---|---|---|---|---|
| `coordinators/connection_recovery.go` | 1397 | Staged recovery per interface: maximum 8 attempts (:46), backoff (:316), heartbeat (:696), publishes Recovery* events (:1000–:1115), JSON-RPC session clear (:1331), hub refresh (:1358) | S | Attempts, backoff and stage machine → H (`hmrpc/session`). Events and history surface plus the hub refresh hook stay L (observer + step injection). |
| `coordinators/recovery_stages.go` | 126 | `DefaultRecoveryPipeline`: probe, cooldown, reconnect, load-data (:91) | S | Same split as above |
| `coordinators/client.go` | 403 | `ClientEntry` registry; `Connected()` :51, `IsAlive()` :201, `WaitForTCPReady` :296 | S | `WaitForTCPReady` → H. The registry stays L. |
| `coordinators/event.go` (connection parts only) | 546 | Per-interface event clocks (`lastEventStamp` :34, `MarkEvent`, `NewestEventAge`); PONG diversion hook `SetPingPongTracker` (:501, used at :469) | S | PONG diversion → H. Event-age metric and cache path stay L. |
| `jobs.go` `central.check_connection` | :490–:589 | Every 30s (`defaultCheckConnectionSlot` :200): `SweepPingPong`, `CheckConnectionAvailability`, `RecordConnectivityProbe`, then publishes `ConnectionLostEvent` (:578) | H | Becomes the go-hmrpc keepalive loop. Loom only subscribes. |
| `jobs.go` health heartbeat, `hasConnectionIssue`/`gatedRun` | :263–:297, :420–:488 | Records health samples per client state; skips jobs while a connection issue exists | L | Reads connection state from the observer. |
| `central.go` | 1514 | `Recovery` field (:95, :341); `HasPingPong` :657; `EvaluateCentralState` :1353 (RUNNING/DEGRADED from connected + callbacks alive + in recovery); publishes `SystemStatusChangedEvent` :1484; stop order (:767) | L | It consumes go-hmrpc state. Only the stop of the `Recovery` object moves with it. |

### 1h. cmd/openccu-loom (composition root)
- `daemon_helpers.go`:
  - `startCallbackServer` :78 → `rpcserver.NewXMLRPCServer` :105
  - callback allow-list with DNS refresh :152–:285
  - `callbackHostFor` / `egressHostToward` :287/:298: advertised host via `public_host` or the UDP egress trick
  - **Class S:** listener and advertising → H (`callbacksrv`); config wiring stays L.
- `daemon_boot.go` `wireBINRPCCallback` (→ `rpcserver.NewBINRPCServer` :479): S, same split.
- `daemon.go:657` `NewRecoveryReconnector`; `daemon_southbound.go:169` `WireHealth`; `ccu_auth_wiring.go`: L.

## 2. (a) Config knobs that govern connection behaviour
Struct references are in `internal/config/config.go`.

**`callback.*` (`CallbackConfig` :502)**
- `host` (:503)
- `port` (:504)
- `bin_port` (:505)
- `port_range` (:509; parsed by `portrange.go`)
- `public_host` (:510)
- `max_connections` (:511)
- `restrict_source_ips` (:512)

**`reliability.*` (`ReliabilityConfig` :406)**
- `command_retry_initial_delay` (:411)
- `command_throttle_inter_command_delay` (:418)

**`centrals[].*` (`CentralConfig` :1968)**
- `system_type`
- `host`
- `port`
- `ports` (per interface)
- `json_rpc_port`
- `username` / `password`
- `tls`
- `tls_insecure_skip_verify`
- `api_token`
- `api_token_file`
- `tls_fingerprint` (:1974–:2009)
- `check_connection_interval` (:2031)
- `interfaces[].port` (:71)
- `interfaces[].remote_path` (:81)

**Instance name**
- `north.discovery.mdns.instance_name` (:793, `NorthDiscoveryMDNS`). It feeds `central.Config.InstanceName`, which is used in the init interface_id (`central/central.go:45-53`). How the value flows was inferred from that comment; I did not trace the assignment.

**Hard-coded policy, not configurable**
- `callbackFreshness` 180s
- `missedPongThreshold` 3
- `connectivityErrorThreshold` 1
- `DefaultMaxRecoveryAttempts` 8
- `regaLivenessInterval` 30s
- readiness defaults 120s / 3s / 5s
- `ingestBackoff` (`cuxd_wiring.go:384`)
- everything in `pkg/hmreliability/defaults.go`

## 3. (b) Observer surface: events and incidents Loom publishes about connection state
Event types are defined in `pkg/hmevent/catalogue.go`.

| Event | Defined at | Published at |
|---|---|---|
| `ClientStateChangedEvent` | :221 | `client/interface_client.go:1469` |
| `CircuitBreakerStateChangedEvent` | :235 | `reliability/incident.go:87` |
| `ConnectionLostEvent` | :247 | `jobs.go:578`, `lite_events.go:280`, `ccu_wiring.go:1029` |
| `RequestCoalescedEvent` | :272 | `reliability/incident.go:64` |
| `PingPongMismatchEvent` | :287 | `pingpong_wiring.go:48` |
| `RecoveryStartedEvent` | :496 | `connection_recovery.go:1022` |
| `RecoveryStageChangedEvent` | :507 | `connection_recovery.go:1038` |
| `RecoveryCompletedEvent` | :551 | `connection_recovery.go:1115` |
| `RecoveryFailedEvent` | :563 | `connection_recovery.go:1000, 1069, 1090` |
| `RecoveryAttemptedEvent` | :971 | `connection_recovery.go:1059, 1106` |
| `CentralReadinessChangedEvent` | :187 | `ccu_wiring.go:369` |

**Loom-side derivations (stay L)**
- `ConnectionHealthChangedEvent` (:941): `health_wiring.go:63, 75`
- `SystemStatusChangedEvent` (:671): `central.go:1484`, `callback_handlers.go:1003`
- `IncidentRecordedEvent` (:738): `incident_publisher.go`

**Incident types actually emitted** (defined in `pkg/hmenum/incident.go`)
- `circuit_breaker_tripped` / `circuit_breaker_open` / `circuit_breaker_recovered` (`incident.go:215-225`)
- `pingpong_mismatch` (:145)
- `retry_exhausted` (:171)
- `callback_timeout` (`callback_handlers.go:1017`)

**Enums the observer must carry:** `ClientState`, `CircuitState`, `FailureReason`, `PingPongMismatchType`, `RecoveryStage`, `RecoveryResult`, `ReadinessPhase`.

**Extra hooks needed**
- RPC outcome + latency (`reliability_wiring.go:95`)
- session-recorder hook (method, params, result)
- PONG RTT (`pingpong_wiring.go:123`)
- callback observer per route (`rpcserver/metrics.go:24`)

## 4. (c) Tests that pin connection behaviour
**tests/contract**
- `callback_liveness_contract_test.go` (:88, :123)
- `connection_recovery_contract_test.go` (pins 8 attempts, 2s base, 120s maximum, stage enum values)
- `ping_pong_caller_id_contract_test.go:32`
- `reliability_constants_test.go` (circuit 2 successes; fault codes and whether they are retryable; retry default ↔ config schema)
- `reliability_layering_test.go:40` (primitives carry no transport dependency)
- `reliability_observability_test.go:23`
- `jsonrpc_session_contract_test.go` (exactly one session; logout)
- `system_ccu_readiness_wire_test.go`
- `is_operational_job_gate_test.go`
- `backend_capabilities_test.go` (`TestCUxDUsesBINRPCBackend` :16)
- `occulited_wire_contract_test.go` (lite init refused, 503 handling, stream resume/resync)
- `http_transport_ownership_test.go:71`
- `wire_methods_canonical_test.go`
- `multi_ccu_scope_test.go`

**tests/contract/wiring_pins**
- `ccu_wiring_test.go` (11 pins, including `wireCUxDInterface` and `ConfigureBackend`)
- `central_wiring_test.go` (`EvaluateCentralState`, `IsAlive`)
- `recovery_bringup_gate_test.go:28` (every recovery pipeline arms its interface)
- `south_profile_events_test.go:34` (callback route registration)
- `south_profile_readiness_test.go:31` (`WireCentrals` gates on readiness)
- `lite_stream_test.go` (7 tests: liveness heartbeat, interface down, resync)
- `cuxd_recorder_test.go`
- `daemon_wiring_test.go` (BIN-RPC callback server started and wired)

**tests/e2e**
- `boot_order_test.go:59` (CCU boots not-ready: 0 devices until ready)
- `cold_boot_test.go:29`
- `reconnect_test.go:37`
- `reconnect_reseed_test.go:37`
- `pong_liveness_test.go:34, :79`
- `callback_health_wiring_test.go:26`
- `degraded_state_test.go:35`
- `lite_stream_attach_test.go:30`
- `bringup_test.go:22`

**tests/integration**
- `reconnect_test.go:21`
- `ccu_readiness_gate_test.go:35`
- `cuxd_push_test.go` (:148, :187 deinit stops push)
- `binrpc_live_cuxd_test.go`
- `security_boot_order_test.go:55`
- `interface_ports_test.go:45`
- `xmlrpc_test.go`, `jsonrpc_test.go`

**Adapter unit tests** in `internal/central/adapter/*_test.go`:
- `ccu_readiness_*`
- `ccu_wiring_activat*`
- `ccu_wiring_failure_reason`
- `callback_handlers_liveness`
- `callback_url_routing`
- `connectivity_probe*`
- `cuxd_wiring`
- `central_bringup`
