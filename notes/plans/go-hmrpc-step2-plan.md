# ADR 0094 step 2: Loom's connection onto `ccu.Connection`

- **Status**: done — S0–S6 merged; decisions taken by the owner on 2026-12-03.
- **Base**: Loom `f83411ce` (step 1 merged, go-hmrpc v0.2.2 pinned), go-hmrpc `b0df255`.
- **Inputs**: [ADR 0094](../../docs/adr/0094-ccu-connection-owned-by-go-hmrpc.md),
  the [connection inventory](./go-hmrpc-connection-inventory.md) (taken before
  step 1), go-hmrpc `docs/ccu.md`, `docs/receiver.md`, `docs/reliability.md`.
- **How it was made**: a read-only gap analysis (88 rows, Loom vs go-hmrpc,
  `file:line` on both sides). These load-bearing rows were rechecked by hand:
  - ingest before `init`: `internal/central/adapter/ccu_wiring.go:1131` calls
    `IngestFromBackend`, and `Init` comes at `:1261`;
  - an `init` timeout counts as success when a callback arrived: `:1262-1276`;
  - an open breaker triggers a recovery:
    `internal/central/coordinators/connection_recovery.go:584-590`;
  - `ccu/policy.go:166` fills only zero values, so a negative
    `CheckInterval` reaches `time.NewTicker` at `ccu/iface.go:137`.

  `hm:` below means the go-hmrpc tree.

## Owner decisions (2026-12-03)

| # | Question | Decision |
|---|---|---|
| D1 | When does Loom ingest devices? Today it pulls `listDevices` before `init`; `ccu.Connection` refuses calls until the interface is registered (`hm:ccu/iface.go:472-476`). | On the first `StateConnected`, on a goroutine of Loom's own (never inside `Watcher.Notify`). `BeforeRegister` loads the hub names, so names still arrive before devices. |
| D2 | Recovery stage vocabulary: go-hmrpc has 5 stages (`hm:ccu/watch.go:89-102`); Loom pins 8 `hmenum.RecoveryStage` values and their order (`tests/contract/connection_recovery_contract_test.go:78-99`, `:372-391`). | **Switch to go-hmrpc's vocabulary.** `hmenum.RecoveryStage` takes go-hmrpc's stages. This is a REST/WS contract change: `APIVersion` bump, `make export-schemas`, client and Node-RED follow-ups. |
| D3 | Should an open breaker, or a central evaluated FAILED, trigger a reconnect (`connection_recovery.go:584-646`)? | **Drop it.** Only PONG, freshness and ping decide that a registration is lost. |
| D4 | Coalescing of identical `setValue` writes (`internal/client/backend_caller.go:85-99`); go-hmrpc coalesces reads only (`hm:reliability/caller.go:100-101`). | **Drop it.** Before S1, a test shows what the in-flight tracker (`internal/client/reliability/in_flight_tracker.go`) covers. |
| D5 | PONG mismatch type `unknown` (foreign PONGs). | **No longer emitted.** The enum value stays. Foreign PONGs are a documented wire fact (`hm:docs/ccu.md`, "Wire facts"). |
| D6 | Read-through mode when no callback host resolves (`ccu_wiring.go:1316-1335`). | **Dropped.** The interface goes into recovery, and the host is looked up again on every attempt (`hm:ccu/iface.go:250-251`). |

## go-hmrpc v0.2.3 (slice S0)

Each addition comes with its bite proof:

1. **Typed cause.** An `Err` (or a cause enum) on `StateChanged` and
   `ConnectionLost`. Today `Reason` is a string (`hm:ccu/watch.go:165`,
   `:182`) and the ping error is flattened at `hm:ccu/iface.go:218`. Loom
   needs it to fill `hmenum.FailureReason`.
2. **`Config.CallbackObserver`.** `registerRoutes` would pass it to
   `receiver.WithObserver`; today it passes no options
   (`hm:ccu/connection.go:286`, `:298`). Loom's per-route callback metrics
   need it (`cmd/openccu-loom/callback_metrics.go:97`).
3. **PONG round-trip time.** `pong()` records no timing
   (`hm:ccu/iface.go:224-229`). Loom needs it for its RTT metric
   (`pingpong_wiring.go:63-65`).
4. **Call statistics and an exhausted-retry signal.** A per-interface
   `CallStats` plus an exhausted-retry hook or event. Loom needs them for the
   `retry_exhausted` incident and the interface-client metrics. Today only
   the counter `RetryStats.Exhausted` exists (`hm:reliability/retry.go:28-40`),
   and the caller is unexported.
5. **Negative `CheckInterval`.** Either validate it in `New`, or define a
   negative value as "supervision off". Loom's
   `check_connection_interval < 0` means "disabled"
   (`internal/config/config.go:2037-2042`).
6. **An `init` timeout with a callback for its id counts as registered.**
   Loom does this today (`ccu_wiring.go:1262-1276`; seen with
   VirtualDevices). Without it, such an interface cycles through recovery
   and can end `Failed` while its events still flow.

## Slices (one green PR each)

- **S0 — go-hmrpc v0.2.3.** The six additions above; tag; proxy check.
- **S1 — Loom: pin bump and call path.**
  - `InterfaceClient.Call` runs through `reliability`, with a policy built
    from `reliability.DefaultPolicy()`. A partial `Policy.Calls` is not
    merged field by field (`hm:ccu/policy.go:163-165`).
  - `CommandPriority` is mapped by name: Loom's numbering is inverted
    (`pkg/hmenum/command.go:14-16` vs `hm:reliability/policy.go:20-30`).
  - Deleted: `internal/client/reliability/{circuit,retry,throttle,coalesce,classifier}.go`,
    `adapter/throttle_pools.go`, `coalesceKeyFor`, `newClientRetrier`, and the
    circuit and coalesce parts of `incident.go`.
  - Kept: `command_tracker`, `in_flight_tracker`, `pingpong`.
  - Pins: `reliability_constants`, `reliability_layering` (deleted),
    `reliability_observability`, and the `pkg/hmreliability` drift test
    (compared against `reliability.DefaultPolicy()`).
- **S2 — `receiver` replaces `rpcserver`.**
  - Covers: `daemon_helpers.go` and `daemon_boot.go`, `/health` via
    `receiver.Config.Fallback`, the allow-list func (Loom keeps its DNS
    refresh), the legacy init id as an extra BIN-RPC route, and the route
    observer.
  - `max_connections` now also caps the BIN-RPC listener.
  - Unverified: whether every allowed central name passes
    `receiver.ValidName`. Check it in S2.
  - Pins: `south_profile_events`, `daemon_wiring`, `callback_url_routing`.
- **S3 — Watcher→`hmevent` adapter package.**
  - State mapping: Idle→created, WaitingForCCU→initializing,
    Registering→connecting, Connected, Reconnecting, Failed, Stopped.
  - The new stage vocabulary (D2), including the API bump.
  - `RecoveryFailed` per attempt, built from `RecoveryAttempted`, and a
    recovery history rebuilt from the events.
  - `PingPongMismatch` from `PongMissed`.
  - A REST-reconnect waiter (`Connection.Reconnect` is asynchronous).
  - A `Caller` wrapper for the session recorder and the RPC outcome.
  - Unit-tested with synthetic events; nothing is deleted yet.
  - **Done** (branch `claude/s3-watcher-adapter`): package
    `internal/central/connwatch` (`Watcher`, `Watcher.Reconnect`, the
    recovery bookkeeping) and `client.WireMarkObserver`. Cuts made here:
    - D2 is additive in S3: the four go-hmrpc stages joined
      `hmenum.RecoveryStage` (API 19.3.0); `cooldown` and `idle` are
      shared. The old pipeline's stages go with that pipeline in S6, and
      that removal is the major bump with the client and Node-RED
      follow-ups.
    - The session recorder keeps running in `InterfaceClient.Call`. Under
      `ccu.Connection` Loom cannot put `MarkWire` beneath the stack, so
      `client.WireMarkObserver` sets the same flag from the transports'
      observer (`ccu.Config.Observer`). S4 adds it to the observer chain
      and drops the `cfg.Reliability == nil` short cut in `Call`, or every
      coalesced read is recorded again.
    - `PongMissed` maps to a pending `PingPongMismatchEvent` on every
      miss: go-hmrpc decides the loss with `MissedPongs`. A PONG that
      followed misses gives no RTT sample (lower bound only).
    - Central-level signals (readiness, ReGa liveness, RTT, breaker and
      coalesce counters, retry-exhausted incidents) are hooks on
      `connwatch.Config`; S4 points them at the code that today sits in
      `reliability_wiring.go`, `pingpong_wiring.go` and `rega_liveness.go`.
    - The new exports are unreachable until S4 wires them; the
      dead-code baseline was raised by exactly those ten, not annotated.
    - "In recovery" is read from the interface state (reconnecting or
      failed), not from the recovery events: the openccu-lite connection
      runs recovery stages and reports failed attempts for its boot
      read-back and for a read-back while connected, without
      `RecoveryStarted`/`RecoveryCompleted` (go-hmrpc v0.2.4
      `ccu/lite.go` `liteSettle`, `liteReadBack`, `liteConnected`).
      Outside a recovery no stage, start or failed-run event is
      published; a failed read-back keeps only its
      `RecoveryAttemptedEvent`.
    - `RecoveryStartedEvent` is published per attempt, as the old
      pipeline did per run: the health tracker sets its recovery flag on
      it and clears it on every `RecoveryFailedEvent`
      (`internal/central/adapter/health_wiring.go`), while go-hmrpc reports
      `RecoveryStarted` once per recovery.
    - `Watcher.Reconnect` waits for ctx when an openccu-lite interface is
      down on the box (go-hmrpc reports nothing until it comes back); the
      REST handler in S4 needs a deadline.
- **S4 — CCU and CUxD onto `ccu.Connection`.**
  - Wiring:
    - `BeforeRegister` runs the hub loop; it retries inside itself until the
      hub loads or ctx ends.
    - Ingest on the first Connected (D1).
    - `AfterReconnect` runs `recovery_load_data`.
    - The hub uses `Connection.JSONRPC()`, which keeps the
      exactly-one-session pin.
    - `system_type: auto` is detected before `ccu.New`.
    - `Config.InterfaceID` is set to `InitInterfaceID`.
    - `Interface.URL` comes from `ports` and `remote_path`.
    - `TLS` is passed non-nil even when an `HTTPClient` is set.
  - Deleted:
    - the probe goroutine (`ccu_wiring.go:1008-1100`) and the body of the
      `check_connection` job;
    - `pingpong_wiring.go`, `reliability_wiring.go`, `ccu_readiness.go`, the
      `rega_liveness` probe, `shutdown_deinit.go`, `xmlrpc_announcer.go`, the
      `binrpc_caller` announcer, `connectivity_probe.go`;
    - the per-interface pipelines;
    - the supervision parts of `InterfaceClient`, and the backends'
      `LifecycleOps`;
    - `client/reliability/pingpong.go`.
  - `EvaluateCentralState`: IsAlive := Connected. The "connected but stale"
    DEGRADED branch (`central.go:1380-1386`) becomes unreachable. Check
    `tests/e2e/degraded_state_test.go` against this.
  - Pins: `callback_liveness`, `ping_pong_caller_id`,
    `recovery_bringup_gate`, `central_wiring`, `south_profile_readiness`,
    `cuxd_recorder`, `connection_recovery`.
  - **S4 outcome (2026-12-03, branch `claude/s4-ccu-connection`):**
    - `adapter/ccu_connection.go` runs one generation per bring-up: watcher
      hooks, `BeforeRegister` (hub loop, then pipeline and per-interface
      wiring), first-Connected ingest on a tracked goroutine, readiness
      latch once every interface settled, `AfterReconnect` =
      `recovery_load_data`. The recovery coordinator reads the watcher
      through `SetSupervised` (pin `supervised_recovery_test.go`); the IC
      follows the connection's state (`FollowConnectionState`) and reads
      breaker/counters through `Config.Supervision`.
    - Deviations: the keep-alive is at least every 15 s (the old probe's
      cadence) and a negative `check_connection_interval` no longer turns
      it off — `pong_liveness_test.go` stays unchanged that way; the
      connection's ReGa probe is off (`hub_mqtt_publisher` keeps its own);
      an interface whose listener did not bind is left out of the
      connection (go-hmrpc's `New` refuses the whole config otherwise,
      `ccu/config.go:353-367`); `connectivity_probe.go` stays (a data
      feature: interface reconciler, not supervision).
    - Found on the way: the inventory baseline survived a re-init, and with
      the ingest after `init` the CCU's re-announcement parked the fleet;
      `clearModel` now forgets the baselines.
    - Deleted in S4: `cuxd_wiring.go`, the `binrpc` announcer,
      `registerCentralCallbacks`, the BIN-RPC handler adoption, the CUxD
      branch of the generic `wireInterface`. Still on disk because the
      generic path lite uses until S5 calls them: `pingpong_wiring.go`,
      `reliability_wiring.go`, `ccu_readiness.go`, `shutdown_deinit.go`,
      `xmlrpc_announcer.go` (and `ccuTransports.Announcer`/`Endpoint`/
      `ReconnectGate`/`WrapCaller`, `ccuProfile.Readiness`), the
      per-interface pipelines, IC supervision parts, `LifecycleOps`,
      `client/reliability/pingpong.go`. They go in S5/S6.
    - Live .39 (OpenCCU + CUxD): 4 interfaces connected and ingested in
      seconds, no warning; REST reconnect 202 in 3.7 s with reseed; a
      deinit sent to HmIP-RF from outside was noticed after 37 s (3 missed
      PONGs at 10 s) and re-registered 3 s later; clean shutdown.
- **S5 — openccu-lite onto `SystemLite`.**
  - Deleted: the connection parts of `lite_events.go`, `liteAnnouncer`, and
    the `south_lite` readiness and liveness probes.
  - Firmware goes through `FirmwareStateHandler`.
  - Avoid a double inventory ingest: the connection runs
    `ListDevices`/`NewDevices` on every connect.
  - Pins: the 7 tests of `lite_stream_test`.
  - **S5 outcome (2026-12-03, branch `claude/s5-lite-connection`):**
    - Owner decisions: delete in S5 everything the move leaves
      unreachable, the client package's supervision parts included; keep
      the lite liveness probe (the hub plane's reachability sensor, like
      the CCU's checkrega poll); prune unlisted devices after a reconnect
      for CCU and lite; the owner switches .39 to lite for the live run.
    - One generation for every system: `ccuGeneration` (the name follows
      go-hmrpc's `ccu.Connection`, which serves lite too) asks the south
      profile for the system's part of the connection config
      (`configureConnection`, `connectionStarted`). `SouthProfile` lost
      `Readiness` and `Events`; `InterfaceTransports` lost `Endpoint`,
      `Announcer`, `ReconnectGate` and `WrapCaller`; the handler is built
      by `newCentralHandlers`.
    - lite (`lite_connection.go`): `SystemLite` with the box client,
      `TypeValue` from the paramset registry (no request to the box), and
      a handler that adds `FirmwareUpdateStateChanged` (the coalesced
      description refresh of the old stream). The connection's inventory
      exchange replaces the old reconcile; its newDevices go through the
      same handler path as rfd's after init, so there is no second
      hydration.
    - Prune: `afterReconnect` deletes devices the system no longer lists,
      before the hub refresh and the reseed. An empty listing while
      devices are held prunes nothing (`wire.reconnect.empty_listing`).
      rfd names a removed device with deleteDevices only when the
      listDevices answer still contains it (`HSSManager.cpp:283-343`), and
      Loom answers with an empty list; the old lite reconcile pruned.
    - go-hmrpc gap found and closed in v0.2.5 (go-hmrpc #33): the box
      proxy's tier refusal is fault -1, transient, so it was retried
      through the whole backoff since S1 (Loom's `WrapCaller` classified
      it beneath the stack, but the classified error still carried the
      fault). The lite connection now classifies beneath its reliability
      layer, and `retryable` stops on `ErrPermissionDenied`.
    - Pins: the seven lite wiring pins run unchanged through the new path
      except `TestLiteStreamStampsLivenessOnHeartbeat`, now
      `TestLiteQuietInterfaceStaysConnected` (liveness is the connection
      state; no stamping). Deleted with the code they pinned:
      `recovery_bringup_gate`, the ping/pong bus pins, the generic
      reliability-wrapper pin half, `callback_liveness_contract_test.go`.
      `TestWireInterfaceReportsStaleHmIPParamsetDescriptors` became
      `TestIngestReportsStaleHmIPParamsetDescriptors` on the generation's
      ingest.
    - Also deleted in S5 (owner decision 2026-12-04): the
      `central.check_connection` job; `check_connection_interval` stays and
      shortens a CCU's keep-alive.
    - Live on 172.18.4.39: lite bring-up, box reboot → reconnect after
      ~35 s, stream events, no false prune. The reboot showed firmware
      messages dropped while the interface recovered (fixed: the refresher
      waits for `connected`). OpenCCU: bring-up green (HmIP-RF, BidCos-RF, CUxD). Prune against rfd /
      HmIPServer is not live-verified (guards only); a CUxD run showed it for
      CUxD alone, which is no evidence for the CCU's interface processes.
      BidCos-RF run: `KEQ0843929` deleted (flags 0) while the daemon was
      SIGSTOPped; rfd delivered `deleteDevices` once it resumed, so the
      callback path removed it (the control). Second run, registration
      dropped at rfd (`init(url, "")`) before the deletion: no callback,
      `wire.reconnect.prune devices=1`, device gone — the prune is
      live-verified against rfd. HmIPServer not run live.
    - Open (CUxD only): a CUxD device created at runtime is not announced (neither at
      creation nor after a reconnect); `setValue` on an unreachable HmIP
      device retries the transient fault -1 three times.
- **S6 — cleanup.**
  - Deleted: `coordinators/connection_recovery.go`, `recovery_stages.go`,
    `client/state_machine.go`, `backends/detection.go`, the
    `pkg/hmreliability` defaults, and the duplicates left in `observer/`.
  - Docs: ADR 0094 status, the inventory, `docs/caching.md` where it
    mentions the recovery.
  - **S6 outcome (2026-12-04, branch `claude/s6-cleanup`):**
    - Owner decisions: `CentralUnit.Recovery` becomes a
      `connwatch.Recovery` view (the source of the generation that serves
      the central; set per bring-up, cleared on teardown); the hub refresh
      after a reconnect moves into the generation's `afterReconnect`.
      Client and Node-RED follow API 20.0.0 through issues in a fresh
      session.
    - Deleted: `ConnectionRecoveryCoordinator` (with
      `connection_recovery_supervised.go`, `recovery_stages.go` and their
      ~25 test files), `client/state_machine.go` (the client records the
      state `FollowConnectionState` reports), `backends/detection.go` with
      the never-filled `Config.Version`/`GetVersion`/`SetVersion`,
      `pkg/hmreliability` (replaced by `TestReliabilityDefaultsInForce`
      on go-hmrpc's `DefaultPolicy`, bite measured), the producer-less
      `HeartbeatTimerFiredEvent`, and the pipeline's eleven
      `RecoveryStage` values (API 20.0.0).
    - `observer/`: no duplicate left. `pkg/interfaces.TransportObserver`
      is an alias of `hmrpc.Observer`, and go-hmrpc has no multi, logging
      or health observer; Loom's three are adapters onto its own health
      tracker and logging.
    - Left as is: `RecoveryResult` keeps `partial`, `max_retries` and
      `cancelled`, which the watcher no longer publishes (the owner
      decided the stage vocabulary only); `docs/caching.md` names no
      recovery internals.

The e2e and integration tests (`boot_order`, `reconnect*`, `pong_liveness`,
`degraded_state`, `cuxd_push`, `security_boot_order`, `interface_ports`,
`ccu_readiness_gate`) assert effects and stay unchanged throughout. Live
runs against .39 belong to S4 and S5.

## Rows that stay Loom adapter work (summary)

- **Observer mapping:** state mapping, `FailureReason` (once S0/1 lands),
  the `DurationInOldStageMs` bookkeeping, the readiness phases
  `loading_hub` and `loading_devices`, the RPC outcome classification
  (`reliability.IsWireFailure`, `ErrCircuitOpen`, `ErrQueueFull`), and the
  session recorder (go-hmrpc's Observer carries neither params nor result).
- **Translating config into `ccu.Config`:** inter-command delay and initial
  retry delay; the priority mapping.
- **Receiver:** the legacy BIN-RPC route registered by Loom; closing the old
  Connection before a new `Start` on re-adopt (`ErrRouteExists`).
- **Lifecycle:** the CUxD ingest backoff stays in Loom; HmIP-Wired URLs
  come from Loom's port table; `device_availability` and `jobs.gatedRun`
  read `States()`.
