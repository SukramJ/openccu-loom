# ADR 0094 — The CCU connection is owned by `go-hmrpc`

- **Status**: accepted (2026-12-03); implemented — step 1 and step 2 complete (2026-12-04, API 20.0.0)
- **Supersedes**: the "What stays in Loom" part of [ADR 0093](./0093-homematic-rpc-shared-module.md)
  (routing and policy); the rest of 0093 stands.
- **Related**: [ADR 0002 — multi-CCU first class](./0002-multi-ccu-first-class.md),
  [ADR 0050 — MQTT transport extracted into the shared `go-mqtt` module](./0050-mqtt-transport-shared-module.md),
  [ADR 0071 — south profiles](./0071-south-profiles.md)

## Context

ADR 0093 moved the Homematic RPC transports into go-hmrpc and kept three
things in Loom: callback routing, call policy (retry, breaker, how a lost
reply is reported) and connection supervision. The reason given was that
they "encode Loom's multi-CCU and operator decisions; another consumer makes
different ones."

An inventory of Loom's connection code (the
[go-hmrpc connection inventory](https://github.com/SukramJ/openccu-loom/blob/7dcfa385494154598f2c0f0a784fa8b3da09f520/notes/plans/go-hmrpc-connection-inventory.md))
shows that most of it is not a decision but protocol knowledge:
- the readiness marker `checkrega.cgi`;
- registration with `deinit` then `init`, on BIN-RPC for CUxD;
- ping with a caller id, and PONG correlation against PONGs meant for other
  clients;
- callback freshness;
- re-announcing the effective callback port on every reconnect;
- which methods may be resent after a lost reply.

These are spread over `internal/client`, `internal/client/reliability`,
`internal/client/backends`, `internal/central/rpcserver`,
`internal/central/coordinators` and about fifteen files of
`internal/central/adapter`. Every program that talks to a CCU needs the same
answers. The parts that are decisions are numbers (retry counts, thresholds,
intervals, a port range) and names (which central a callback belongs to),
and both can be passed in as configuration.

The owner's goal, stated on 2026-12-03: go-hmrpc covers every problem of the
CCU connection, and Loom does not know about them.

## Decision

go-hmrpc owns the connection from configuration to supervised operation. The
design is go-hmrpc's
[`docs/connection-design.md`](https://github.com/SukramJ/go-hmrpc/blob/main/docs/connection-design.md).
In short:

- **`ccu.Connection`**, one per CCU, openccu-lite box or Homegear instance.
  It covers:
  - the readiness gate;
  - registration of every interface on the right protocol;
  - supervision: callback freshness, ping/PONG with its own caller id,
    connectivity probe, ReGa liveness;
  - staged recovery with backoff;
  - deregistration at stop.
- **`receiver`**: the shared XML-RPC and BIN-RPC callback listeners. They
  route by `/RPC2/<name>` and by `interface_id`, bind a port or a port range,
  and report the effective port back.
- **`reliability`**: breaker, retrier, throttle and coalescer. Their
  decisions rest on the catalogue's `ResendSafe` and on transient fault codes.
- **`proc`, `rega`**: typed interface-process methods and `/tclrega.exe`.

Loom sees three things:
- a `callback.Handler` for what the CCU reports (no PONGs);
- a `Watcher` with typed state;
- two hooks: `BeforeRegister` (load names before devices arrive) and
  `AfterReconnect` (reseed values).

### What stays in Loom

- **The domain model** and everything that reads it: callback dispatch into
  the model, combined parameters, hot-plug ingest, reconcile.
- **Boot order**, expressed through the two hooks.
- **Presentation of state**: the `hmevent` types (mapped from the `Watcher` in
  one adapter), health, incidents and their store, `EvaluateCentralState`,
  MQTT availability, the REST reconnect verb.
- **Write confirmation**, keyed by data point: the command tracker, the
  in-flight tracker, and the wait for a written value's echo.
- **The configuration surface**: `callback.*`, `reliability.*` and
  `centrals[].*` are translated into `ccu.Config`. The keys and their
  meaning do not change for operators.
- **ReGa script content.**

### Order

go-hmrpc first: `proc` and `rega`, then `reliability`, `receiver` and
`ccu.Connection`, each proven against a test CCU with induced failures.

Loom then switches in two steps:
1. Transports to go-hmrpc, as ADR 0093 planned.
2. The connection to `ccu.Connection`.

In step 2, Loom's supervision, reliability primitives, `rpcserver` and
recovery stages are deleted. The pins that guard them (inventory §4) stay
green. Where a pin asserts an internal that moved, it is rewritten to assert
the same effect through the `Watcher`.

## Is this the best architecture?

**Better than the comparison targets.**
- aiohomematic keeps this loop inside its central, joined to its domain
  model and its asyncio runtime.
- go-hmccu has the bare loop (silence → ping → re-init), without a
  readiness gate, a multi-CCU receiver, a reliability layer, or context and
  timeouts on its calls.
- The CCU's WebUI is a consumer, not a library.
- `ccu.Connection` is a supervised multi-CCU connection with typed state.
  Every step is tied to a captured wire fact, and the whole is proven
  against induced failures.

**Better than before.**
- Loom drops several thousand lines of connection code and keeps adapters.
- The protocol knowledge is tested where its witnesses are: the golden
  corpus, and a test CCU where processes can be stopped at will.
- A duplicate disappears: `classifier.RepeatableAfterLostReply` and the
  catalogue's `ResendSafe` answer the same question.

**The right cut.**
- Below the line: knowing the CCU. That code never reads the model.
- Above it: knowing the devices and speaking to a person.
- The hooks are the only place Loom's order enters, and there are two.
- The same cut is already half-made for MQTT. go-mqtt owns the transport,
  the reconnect lifecycle and the breaker, while Loom still assembles them
  (`cmd/openccu-loom/daemon_north.go:883`, `:937`). A ready client with
  both built in is the matching follow-up.

## Alternatives considered

- **Keep ADR 0093's line.** Every consumer re-implements supervision. Loom's
  copy stays the only tested one, and it is tested only through the daemon.
- **Mechanism in go-hmrpc, policy and supervision in Loom.** This halves the
  move. Loom still knows when a registration is dead and what to do about
  it, which is exactly what the goal removes.
- **A separate module for the connection.** It would need every go-hmrpc
  package, and its tests need the same corpus. A second module adds a
  version boundary and no isolation.

## Consequences

- go-hmrpc's architecture page and its Non-Goals change: routing, policy and
  reconnect orchestration become the module's.
- go-hmrpc reaches v0.2.0 with the connection packages. Loom pins it exactly
  (ADR 0093).
- A connection problem found in Loom is fixed in go-hmrpc and released.
  Loom bumps the pin.
- The operator-facing configuration and the `hmevent` vocabulary do not
  change.

## Resolved questions

Accepted by the owner on 2026-12-03 without amendment, so the design's
proposals stand:

1. The package names are `ccu`, `receiver` and `reliability`.
2. Loom's current operating values become go-hmrpc's defaults. Loom passes
   only what an operator configured.
3. The go-mqtt follow-up stays open and is scheduled separately.
