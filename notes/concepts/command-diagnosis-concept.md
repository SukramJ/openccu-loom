# The `command` diagnosis kind and the Matter host section — working concept

**Status:** proposed, 2026-12-17. It extends
[ADR 0098](../../docs/adr/0098-ccu-diagnostic-reports.md) and the
[diagnostic-reports concept](diagnostic-reports-concept.md) with the `command` kind
that ADR 0098 point 3 announces. Issues: loom
[#1283](https://github.com/SukramJ/openccu-loom/issues/1283) (this concept),
[#1284](https://github.com/SukramJ/openccu-loom/issues/1284) (same section shape for
composition and reachability).

Pins of the reads:
- loom `8758d297`
- go-fabric v0.41.1
- OpenCCU-Base HEAD as checked out on 2026-12-17

Two read-only fact notes back every statement below. Their load-bearing lines
were re-read by the coordinating session.

**Owner decisions (2026-12-17):**
- **Full path.** First openccu-data gets the `command` codes. Then loom gets
  a write-outcome ring and a `command` kind for every north-bound surface.
  Last, the Matter section refers to that kind. There is no Matter-only cause
  logic.
- **The cover write deferred by the GoTo debouncer is recorded like any other
  write.**
- **A go-fabric issue asks for a typed host-report reference on a `Section`.**
  Until then the section carries the loom code as Attr `code`.
- **What the public variant shows and hides.** It keeps model, channel, code,
  readiness phase and the device flags. It hashes the central name and the
  device address.

## 1. What is measured today

### 1.1 What go-fabric makes of a loom write

**Loom returns a failed write as an error to go-fabric, synchronously, inside
the invoke.** OnOff shows the path:
- the handler returns the write's error (`internal/model/custom/switch/matter.go:89-92`);
- the data point's `sendAndObserve` rolls back and returns the error;
- the write goes through `ValueWriter.SetValueWithOptions` (`internal/client/write_options.go:105`).

**go-fabric classifies that error as `host-error`**
(go-fabric `diagreport/classify_command.go:143-147`). It reports
`device-unreachable-command` instead when the entry's `Reachable` is false
(`:114`). It reports `host-slow` only for a write that succeeds but takes
longer than the controller's budget (`:104`).

**One exception: the cover GoTo to an intermediate position.** The invoke
returns nil (`internal/model/custom/cover/matter.go:281-283`). The write runs
150–400 ms later, and its failure is only logged
(`internal/model/custom/cover/matter_debounce.go:152-157`).

**Loom's 30 s optimistic rollback never reaches Matter.** It fires
`DataPointOptimisticRolledBackEvent` with reason `timeout` or `send_error`.
Its only consumer is the WebSocket plane. So "the CCU accepted the write, the
device never confirmed it" ends as `applied` in go-fabric's report.

### 1.2 What the CCU tells about a failed write

The CCU does not say *why* a write failed.

**The fault codes from rfd, the BidCos-RF daemon:**
- **Specific faults exist only for addressing errors:**
  - -2 unknown device (`src/rfd/RFManager.cpp:169`);
  - -3 unknown paramset (`src/rfd/RFChannel.cpp:159`);
  - -5 unknown parameter (`:163`, `setValue` only).
- **-1 "Failure" covers every other cause:** a wrong type, a missing ACK, the
  duty cycle, a busy radio, and the 5 s lockout after two failures. During that
  lockout rfd answers without sending (`src/rfd/RFDevice.cpp:86-88`). The
  internal reason never reaches the wire.

**Writes rfd answers "ok" without doing them:**
- **`putParamset` skips a parameter that is not writable**
  (`src/libhsscomm/HSSParamset.cpp:187-194`).
- **A `MASTER` write the device does not take sets `CONFIG_PENDING` instead of
  faulting** (`src/rfd/RFChannel.cpp:79-84`).
- **A wake-up device's write is queued** (`RFPhysicalDataInterfaceCommand.cpp:235-237`).

**HmIP-RF:** no capture of a failed write exists. Whether a write to an
unreachable or sleeping HmIP device faults or is answered ok is
**unverified**. Settling it needs a capture on a lab device the owner names.

**Loom keeps what the CCU does tell:**
- **The fault itself:** `errors.As(*hmrpc.Fault)` yields the fault code and
  string at the data point.
- **Failures of the connection:** loom can tell apart a timeout, a lost reply,
  no connection and an open breaker.
- **Writes that never went out:** loom can tell apart a superseded write, a
  full queue and a closed throttle.

### 1.3 What loom can attribute today

Loom keeps no per-device record of write outcomes. The diagnosis call ring
leaves the device address out on purpose.

There is no index from a Matter endpoint number to a CCU device. The
endpoint store can be listed per central
(`internal/store/matterendpoint/endpoints.go:38`), and the key it rebuilds
names the device.

## 2. Design

### 2.1 Write-outcome ring (`internal/diagnosis`)

**One entry per write attempt:**
- central, interface id, address, channel;
- paramset key or parameter name;
- the surface;
- start time and duration;
- the outcome: `ok`, a fault code with its string, or an error class.

The ring holds a fixed number of entries per central. The bound is chosen when
it is implemented.

**Where the entries come from** (as implemented; the first draft named
`ValueWriter`, which six adapter paths bypass: paramset writes, schedules,
config repair, the schedule switch, the lite logic hub and the bound writer):
- **The interface client's write hook** (`client.Config.WriteHook`). Every
  backend writes through `setValue` / `putParamset` on the interface
  client, so the hook sees every write of every surface once, a write the
  client refuses before the wire (circuit open, shed) included. The
  composition root installs it per interface client
  (`newWriteHook` in `internal/central/adapter/reliability_wiring.go`).
- **The surface** is a typed field, `hmreqctx.RequestContext.Surface`,
  stamped at each ingress: the REST request context middleware, the WS
  command router, the MQTT command routes and the MCP handler. A write
  whose context carries none is recorded as `unknown`, never guessed.
  Matter writes are stamped once, through go-fabric's
  `node.Config.HandlerContext` hook (go-fabric #810, v0.44.0): loom has no
  single Matter write entry (each profile declares its own sinks), and
  go-fabric's handler context does not derive from the node's start
  context. The daemon's own writes (the alarm system) start from
  `hmreqctx.Daemon()` (#1302).
- **An entry's confirmation** comes from `DataPointOptimisticSettledEvent`,
  which a VALUES or MASTER data point publishes when a CCU event settles a
  pending optimistic send (matched or not), and its rollback from
  `DataPointOptimisticRolledBackEvent`. Measured against godevccu: the
  event a write causes can arrive before the write's reply, so before the
  hook reports the write. The ring keeps such a settle for up to a minute
  and hands it to the next matching write sent before it.

### 2.2 Classifier and codes (openccu-data, kind `command`)

Only codes with a detectable signal enter the catalogue. Every code keeps its
detection line in `origin`.

| Code | Signal |
|---|---|
| `command-target-unknown` | fault -2 (rfd `RFManager.cpp:169`; hs485d `HS485Manager.cpp:217`) |
| `command-paramset-unknown` | fault -3 (rfd `RFChannel.cpp:159`) |
| `command-parameter-unknown` | fault -5 (rfd `setValue`, `RFChannel.cpp:163`) |
| `command-device-not-answering` | fault -1 on a BidCos write **and** `UNREACH` true on `:0` in the window |
| `command-config-pending` | a `MASTER` write answered ok **and** `CONFIG_PENDING` true |
| `command-queued-for-wakeup` | ok **and** the device's `RX_MODE` has the wake-up bit |
| `command-unconfirmed` | rollback reason `timeout` |
| `command-ccu-reported-error` | any other fault; the cause is unknown |
| `command-ccu-unreachable` | no connection, no reply |
| `command-reply-lost` | `ErrReplyLost` |
| `command-timeout` | timeout without lost reply |
| `command-circuit-open` | `ErrCircuitBreakerOpen` |
| `command-shed` | `ErrSuperseded`, `ErrQueueFull`, `ErrThrottleClosed` |
| `command-permission-denied` | `ErrPermissionDenied` |

**Left out, with no wire signal:**
- **duty-cycle limited:** the reason stays inside rfd, and `UNREACH` is a
  boolean.
- **radio busy.**
- **value invalid:** rfd clamps or coerces silently.
- **HmIP fault -10:** its meaning is disputed and no capture exists.

These go to the "Candidates" section of the catalogue concept. The
`command-shed` and `command-ccu-unreachable` codes may later get a `parent`
from the open `ccu-reachability` diagnosis.

### 2.3 The `command` kind on the report frame

A `command` report is cut for one target in a time window, from the ring:
- the target is central + address, or central + address + channel;
- the window defaults to the last 10 minutes.

It is cut on demand over REST and MCP, and by every section source that asks
for one. A report holds:
- the entries;
- each entry's code;
- the device's `UNREACH`, `CONFIG_PENDING` and `DUTY_CYCLE` flags at cut time;
- the central's readiness phase.

**Open for the owner:** whether a run of failures to one device also opens a
device-scoped diagnosis in `GET /diagnoses`. The recommendation is not in
this slice. It changes the diagnosis scope (today `interface_id` or central),
and it needs its own catalogue rule for when such a diagnosis closes.

### 2.4 Matter host section

The composition root registers a source for every node it starts:
`node.AddDiagnosticSection(diagreport.KindCommand, src)`. When a node is
replaced, its remove function runs.

**What the source does:**
1. Map the report's endpoint to (central, address, channel). This is a new
   lookup over the endpoint store, kept in loom; go-fabric needs no seam for it.
2. Read the model from the device registry.
3. Cut the `command` view for that target over the report's window, plus a
   small slack on both sides.
4. Return one `Section`: Source `openccu-loom`, Title `CCU`.

**The section's Attrs:**

| Key | Value | Public variant |
|---|---|---|
| `central` | central name | hashed (go-fabric class `addr`, `redact.go:484`) |
| `device` | device address | hashed (class `id`, `:482`) |
| `channel` | number | kept (plain value) |
| `model` | device model | **hashed today**: not a public key (`redact.go:315-322`). The go-fabric issue asks for it |
| `code` | loom `command` code | kept (public key) |
| `outcome`, `error` | write outcome, fault string | kept, then go-fabric's text scrubber runs |
| `duration` | Go duration | kept (plain value) |
| `unreach`, `config_pending`, `duty_cycle` | bool | kept |
| `phase` | central readiness phase | kept |

No address goes into `Text`: go-fabric's scrubber has no pattern for a CCU
address.

The same source shape serves `KindComposition` and `KindReachability`
(#1284).

### 2.5 go-fabric issue

1. **A typed reference from a `Section` to the host's own report:** a report
   id plus a family-relative path, which the public variant keeps.
2. **`model` (and `paramset`, `parameter`) as public attribute keys.**

Both are additive. Loom uses Attr `code` until they land.

## 3. Is this the best architecture?

- **Better than the comparison targets?**
  - The CCU WebUI: what it shows for a failed write was not read for this
    concept (**unverified**).
  - aiohomematic retries a fixed fault set (`client/command_retry.py:50-57`).
    It keeps only "unauthorized" and "internal" apart and turns every other
    fault into `ClientException` (`client/_rpc_errors.py:138-147`). It does
    not classify the cause of a write.
  - Here one ring sees every surface. The cause is a catalogue code whose
    signal is named, and a code with no signal is not invented.
- **Better than before?**
  - Today a Matter `host-error` report ends at "the host failed".
  - With the section, it names the device, the CCU's answer and the flags
    that explain it.
  - The cover's deferred failure and the 30 s rollback become visible for
    the first time.
- **Is the split right?**
  - The codes and their texts live in openccu-data, shared with the HA path.
  - The CCU knowledge, the ring and the endpoint mapping stay in loom.
  - go-fabric gets only two generic, host-neutral additions.
  - The SPA shows the `command` kind through the existing Reports view.

## 4. Slices

1. **openccu-data:** the `command` codes with en/de steps and fixtures, then
   a release. go-openccu-data is regenerated after it.
2. **go-fabric:** the issue of §2.5, implemented there.
3. **loom #1283:**
   - the ring and the interface client's write hook;
   - the classifier and the `command` kind (REST, MCP);
   - the endpoint lookup and the Matter section source.
   - **Acceptance:** a wiring pin through the composition root shows the
     section in a report a real node cuts, with its bite proof, and the
     public-variant redaction is tested.
4. **loom #1284:** the same source for composition and reachability.

## 5. Open checks

- **HmIP:** fault or silent ok for a write to an unreachable or sleeping
  device. This needs a lab capture on a device the owner names.
- **rfd's interface-level `DUTY_CYCLE` push:** whether loom ingests it. The
  event's address is the gateway serial, without `:`.
- **The settle bridge** (`bridgeSettlesToBus`) uses one slot per data
  point, so a second wiring replaces the first instead of doubling it.
- **Rollback listeners:** whether `bridgeDataPointRollbacksToBus` registers
  twice on a device reused by hot-plug ingest. That would duplicate WS frames.
- **A BidCos `setValue` with an unchanged value:** whether it still produces a
  confirming event. If it does not, the write ends as a false
  `command-unconfirmed`.
