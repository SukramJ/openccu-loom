# ADR 0095 — System variable values by the CCU's ValueChange long polling

- **Status**: accepted (2026-12-04); implemented, opt-in and experimental (API 20.1.0)
- **Related**: [ADR 0093 — the Homematic RPC transports in `go-hmrpc`](./0093-homematic-rpc-shared-module.md),
  [ADR 0094 — the CCU connection is owned by `go-hmrpc`](./0094-ccu-connection-owned-by-go-hmrpc.md)

## Context

Device values reach the daemon by push: every interface process calls back
(XML-RPC, BIN-RPC) or streams (occulited). System variables have no such
path. ReGaHss holds them, and the daemon reads all of them with
`SysVar.getAll` on a timer, 30 s by default (`centrals[].behavior.sysvar_scan_interval`).
A variable changed by a program or in the WebUI therefore reaches MQTT, the
SPA and the Matter bridge up to half a minute late, and every refresh runs
a description script on ReGaHss's single-threaded interpreter.

OpenCCU-Base added four JSON-RPC methods for this (commit `29a8db15`, PR
#456; ReGaHss R1.00.0388.0279 via PR #461): `ValueChange.subscribe`,
`.poll`, `.getValues` and `.unsubscribe`. A client subscribes, then calls
`poll`, which waits on the CCU until a value changes or its maximum wait
ends. The methods are in no OpenCCU release yet (latest release
3.89.14.20261121). The sources are `src/webui/www/api/methods/valuechange/*.tcl`
and the API page next to them.

Measured on the nightly 3.89.14.20261204 (the developer's test CCU,
2026-12-04; the last three points are recorded in issue #1222):

- `getValues` returns one entry per system variable, 39 of 39, and its
  values are typed by ReGa value type: a logic value as a JSON bool, a
  number and a list index as a JSON number, a string as a string. Their
  content matches `SysVar.getAll`, which returns every value as a string.
- For an alarm variable the value is `Value()`, not the alarm state
  `AlState()`: for the CCU's own 24 alarm variables both `getAll` and
  `getValues` report `""`. On an alarm variable created by script for the
  measurement, `AlState()` was 1 right after creation while `Value()` was
  false.
- A poll that was aborted or timed out still consumes the changes, and
  reports `lost` = 0.
- Renaming or deleting a variable is not signalled.
- ReGaHss has 16 clients in total, shared by every integration; a client
  is bound to the session that registered it.

## Decision

1. **The wire calls live in `go-hmrpc`** (v0.2.7, `jsonrpc/valuechange.go`):
   typed subscribe, poll, getValues and unsubscribe with sentinels for the
   codes 404 (unknown client) and 409 (no free client). A poll is a
   `LongPoll` call: it takes none of the client's three in-flight slots, an
   observer sees it marked, it has a deadline of its maximum wait plus 10 s
   and it is never resent. The method catalogue does not list the methods
   until a release carries them, because it follows OpenCCU-Base's released
   `www/` tree; a guard test asks to move them when it does.
2. **Loom runs one listener per hub generation**
   (`internal/central/adapter/sysvar_value_change.go`), on the generation's
   JSON-RPC session, which is the CCU connection's own. It starts after the
   first full refresh and is stopped, with an unsubscribe, before the
   session ends.
3. **The periodic refresh stays.** It carries the structure (new, renamed
   and deleted variables), the descriptions and the alarm states. Pushed
   values fill the time between refreshes.
4. **Order between the two sources:** a value is recorded with the time the
   CCU held it, the start of the request that read it
   (`hub.Sysvar.OnValueObserved`). A refresh whose request started before a
   pushed change does not put the older value back.
5. **Resync instead of trust:** after every subscribe, after `lost > 0` and
   after any failed poll the listener reads all values again with
   `getValues`, since a failed poll may have consumed changes. 404:
   subscribe again at once. 409: warn once, try again after 5 minutes. A CCU
   without the methods (code 401 on subscribe) leaves the listener off.
6. **Alarm variables are not applied from the push.** Their push starts a
   full refresh, which reads `AlState()` as before, so an alarm variable
   means the same with and without the option.
7. **An unknown ID** (a variable created after the last refresh) starts a
   full refresh, at most one per 10 s. An ID the refresh does not turn into
   a hub variable (excluded, internal) starts no further refresh.
8. **Opt-in per central**: `centrals[].behavior.sysvar_value_change`,
   default false, expert, marked experimental in the SPA. The API carries
   it on `CentralBehavior` (20.1.0).
9. **Poll timing:** maximum wait 20 s, minimum wait 250 ms. A poll the CCU
   answers after 20 s stays inside the 30 s HTTP timeout of go-hmrpc's
   JSON-RPC client (`jsonrpc.DefaultTimeout`); 250 ms collects a burst of
   changes into one answer.

### "No polling path" is unchanged

The project's rule that there is no polling or JSON-RPC-only code path is
about devices and interfaces: they push, and they keep pushing. The long
poll replaces nothing there. It makes the one value source that was
already polled — the system variables — arrive as pushes, and it reduces
the CCU's work rather than adding to it.

## Is this the best architecture?

- **Better than the comparison targets.** aiohomematic is adding the same
  API as an opt-in, experimental feature (issue #1222 names its branch).
  Loom goes further in two places: the wire calls are typed once in the
  shared module, where godevccu can take them over, and alarm variables
  keep their alarm-state meaning instead of taking the `Value()` the push
  carries — a difference the measurement above showed. How the CCU's own
  WebUI refreshes system variables was not examined for this decision.
- **Better than before.** A changed variable reaches every north-bound
  plane within about a second instead of up to 30 s, without a shorter
  scan interval and its script cost.
- **The right cut.** Protocol facts (methods, codes, deadline, resend
  rules, the in-flight bound) are go-hmrpc's; policy (when to resync, which
  variable to apply, the alarm rule, the order of observations) is Loom's,
  because it depends on Loom's hub model. The SPA only carries the switch.
  The simulator emulates the methods (godevccu v0.15.0) and a CCU without
  them (`DisableValueChange`), so both paths are tested end to end.

## Alternatives considered

- **A JSON-RPC client of its own for the listener.** It isolates the poll
  without a module change, but costs a second CCU session from the pool
  the WebUI shares, and the wire format would live in Loom.
- **The poll on the shared client as it was.** It holds one of three slots
  for its whole wait and is reported as a slow call on every poll.
- **Apply the alarm push.** Not sound: for the CCU's own alarm variables
  it is empty, and where it is not, it differs from the alarm state.
- **On by default when the CCU offers the methods.** The methods are
  unreleased and the 16 clients are shared by all integrations; an opt-in
  lets the operator decide which integration holds one.

## Consequences

- A central with the option on holds one ValueChange client while its hub
  session is up.
- REST/WS API 20.1.0 (additive): `CentralBehavior.sysvar_value_change`.
- When an OpenCCU release ships the methods, the go-hmrpc catalogue picks
  them up and the "uncatalogued" guard asks to move the wrappers; the
  option can then lose its experimental mark.
