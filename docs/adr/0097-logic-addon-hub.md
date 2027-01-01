# ADR 0097 — openccu-lite's Logic add-on serves the hub, keyed as on the CCU it replaced

- **Status**: accepted (2026-12-05)
- **Related**: [ADR 0068 — unique-ID stability per plane](./0068-unique-id-stability-per-plane.md),
  [ADR 0071 — south profiles](./0071-south-profiles.md),
  [ADR 0096 — keys hang on a persistent anchor serial](./0096-key-anchor-serial.md);
  issue [#1224](https://github.com/SukramJ/openccu-loom/issues/1224),
  integration discussion SukramJ/homematicip_local#1424

## Context

openccu-lite has no ReGa, so a Loom central on it has no system variables
and no programs: `FeatureHubSysvars` and `FeatureHubPrograms` are `never`
on lite (`internal/central/adapter/lite_features.go`). The box's Logic
add-on takes them over. Its import reads a CCU's ReGa database and turns
every variable and program into an object with a stable key. It serves
those objects as devices on its own XML-RPC interface `Logic`:

- addresses `var-<key>` and `prg-<key>`; device types `LOGIC-VARIABLE` and
  `LOGIC-PROGRAM`; values on channel `:1` (lite-addon-logic
  `internal/rpciface/devices.go:161-170,276`, at `0581dfb`,
  v1.0.0-beta.7-1);
- variables: `VALUE` (BOOL, FLOAT with unit and limits, ENUM by index,
  STRING), read-only for system values. Alarm variables add `ACKNOWLEDGE`,
  `COUNT`, `FIRST` and `LAST`. Programs: `ACTIVE`, `RUN`, `RUN_THEN` and
  `LAST_RUN` (`devices.go:179-231`). `RUN` runs a program with its
  conditions, `RUN_THEN` its first THEN without them
  (`internal/rpciface/backend.go:73-79`, `server.go:841`). The visible and internal flags are
  FLAGS bits on channel `:1` (`devices.go:247-257`);
- on every **imported** object, on the device description only:
  `LOGIC_REGA_ID` (the old ReGa id, an integer), `LOGIC_REGA_SERIAL` (the
  source CCU's serial; left out when the import did not know it) and
  `LOGIC_DESCRIPTION` (`devices.go:54-62,263-269`). An object created in
  Logic carries none of them;
- names come through occulited's meta API under the refs `Logic.var-<key>`,
  not through `NAME` (`internal/rpciface/names.go:22-47`);
- a change of origin or description arrives as `updateDevice`, a change of
  shape as `deleteDevices` + `newDevices`, a value change as `event`
  (`internal/rpciface/server.go:265-357`).

Each import source keeps its own ledger. A second source creates new
objects with new keys, and when two ledgers name the same key the first
source by name wins (`internal/importer/origin.go:37-39`). The CCU's
counters do not become variables: ReGa ids 40 and 41 and OpenCCU's
`DutyCycle` map onto the built-in system values `alarm-messages`,
`service-messages` and `duty-cycle`, which carry no ReGa id
(`internal/importer/variables.go:163-175`). Logic adds `sun-azimuth` and
`sun-elevation` (`internal/model/set.go:16-34`).

occulited lists the interface in `GET /api/rpc/v1/interfaces` with
`addon: "logic"`, its "not a radio" marker (occulited
`internal/literpc/literpc.go:221-259`, at `818ea22`). It re-reads the list
when an add-on is installed or removed, and publishes `interface`
`added` / `removed` on its event stream (`internal/rpcsub/rpcsub.go:433-479`,
`internal/literpc/stream.go:308-309`). Its subscriber inits the add-on
interface like the radio daemons and forwards `event`, `newDevices`,
`deleteDevices` and `updateDevice` unfiltered
(`internal/rpcsub/listener.go:143-198`, `internal/literpc/stream.go:63-89`).
On the test box (172.18.4.39, 2026-12-05) `listDevices` on the interface
returned five `LOGIC-VARIABLE` devices, all built-in system values, and no
`LOGIC_*` field, because nothing there was imported.

Loom cannot use any of this today:

- Config validation allows only the four radio interfaces on lite
  (`liteInterfaces`, `internal/config/config.go`).
- go-hmrpc's `occulited.RPCInterface` has no `addon` field
  (`occulited/events.go:563-570`, v0.2.7).
- Unknown description keys are dropped: `DeviceDescription.Extra` is
  `json:"-"` (`pkg/hmproto/device.go`), and `toDeviceDescription` decodes
  through a marshal round trip (`internal/client/backends/convert.go`).

A CCU→lite move therefore loses every system variable and program entity.
ADR 0068 requires that a key, once handed out, does not move.

## Decision

1. **Add-on interfaces come from the box, not from the config.** A lite
   central attaches every interface that `GET /api/rpc/v1/interfaces`
   reports with `addon`, running or not (amended 2026-12-05, see below). It
   does this at bring-up and again whenever the stream reports an interface
   added or removed. An interface the box no longer reports stays attached. `centrals[].interfaces`
   keeps naming only radio interfaces, and the validation does not change.
   `Logic` gets the hub mapping below. Any other add-on interface passes
   through as ordinary devices. Radio-only paths skip every add-on
   interface: duty cycle, pairing and install mode, firmware, reachability,
   service messages. Prerequisite: go-hmrpc carries `addon` on
   `RPCInterface` (an issue there, implemented there).
   *Amendment (2026-12-05).* The first version attached only running
   add-on interfaces and removed one the box dropped. Both were changed
   before the slice shipped. occulited lists an interface it has just
   added as not running until the add-on's init (occulited
   `internal/rpcsub/rpcsub.go:432-479,699-718`, at `818ea22`), and the
   connection reports an interface up only while it carries it. So the
   central attaches every add-on interface and the connection waits for
   its `up`. A never-running one has a failed first registration and does
   not hold the central's readiness (go-hmrpc 0.2.11). An add-on update
   arrives as `removed`, then `added`. If the interface were detached in
   between, its devices and hub objects would be torn down and rebuilt,
   and Home Assistant and MQTT would churn their entities. Instead, the
   interface goes down and its objects become unavailable with their keys
   kept, and the re-add brings it back. The cost is that an uninstalled
   add-on stays visible as down until the central's next bring-up. An
   add-on installed between the bring-up's interface read and the stream's
   first `hello` is not reported by the connection, which takes that
   `hello` as its baseline. It is picked up at the next bring-up.
2. **The description keeps what Loom does not model.** The decode keeps
   unknown keys in `DeviceDescription.Extra` instead of dropping them. The
   three `LOGIC_*` fields are read from there into typed fields of the
   Logic mapping, not into `hmproto`.
3. **The key is the central's anchor, checked against the device.** An
   imported sysvar keys as `loom_<anchor10>_sysvar_<LOGIC_REGA_ID>`, a
   program as `loom_<anchor10>_program_<LOGIC_REGA_ID>`. That is the CCU's
   rule (`internal/model/hub/payload.go`, `Sysvar.CanonicalUniqueID`,
   `Program.CanonicalUniqueID`), with ADR 0096's anchor. The ReGa id counts
   only when `LOGIC_REGA_SERIAL` is absent or equals the anchor
   (`routingkey.CanonicalSerial`, case-insensitive). In every other case the
   object keys as one created in Logic (point 4). A central moved from the
   CCU the objects came from keeps every key. An import from another CCU
   cannot borrow ids that mean different objects under this anchor.
4. **Objects without a usable ReGa id key on their Logic key.** These are
   objects created in Logic, objects whose source serial does not match,
   and the system values. They key as `loom_<anchor10>_sysvar_logic_<key>`
   or `…_program_logic_<key>`, where `<key>` is the address without its
   `var-` / `prg-` prefix. Logic keeps that key stable after creation
   (lite-addon-logic `internal/model/model.go:192-193`). The `logic_`
   segment keeps the key apart from numeric ReGa ids, even for an object
   named "1234".
5. **Counters Loom already has are not repeated.** `alarm-messages`,
   `service-messages` and `duty-cycle` are not mapped. On a CCU, Loom shows
   neither ReGa 40 nor 41 as a system variable (measured on the developer
   CCU, 2026-12-05). On lite, service messages and duty cycle come from the
   radio interfaces. `sun-azimuth` and `sun-elevation` become read-only
   sysvars (degrees) under point 4's key.
   *Amendment (2026-12-16).* From lite-addon-logic v1.0.0-beta.8, a
   system value carries `VALUE_KNOWN` beside `VALUE`
   (`internal/rpciface/devices.go:221`), read as whether the value is set
   (`server.go:801`). A change arrives as `VALUE` then `VALUE_KNOWN` in one
   multicall (`server.go:290-293`). Loom holds the `VALUE` event until the
   `VALUE_KNOWN` that follows it. If `VALUE_KNOWN` is false, the hub
   variable drops its value instead of keeping the last one as current, and
   a full read does the same. The variable then reports the state it has
   before its first observation: REST gives `observed: false` and no
   `value`, the WebSocket change event gives `value: null`, and no record
   is kept for a later daemon run. On MQTT the raw state topic is
   evicted, because a retained publish cannot carry "no value" and Home
   Assistant reads an empty state as unknown. The eviction also runs when
   the variable is wired while still unknown, so a value a previous run
   left retained does not come back. When the value is known again, it
   counts as a first observation. A variable without `VALUE_KNOWN` keeps
   the behaviour before this amendment. This is a better fit than an
   event type of its own: "unknown" is a state of the variable, and each
   plane expresses it in its own terms through the existing change path.
   aiohomematic has no such state.
6. **The hub features follow the interface.** `FeatureHubSysvars` and
   `FeatureHubPrograms` change from `never` to "granted while a `Logic`
   interface is attached and running". The scope rule for device control
   applies on top. `FeatureHubAlarmMessages` stays `never`.
   *Amendment (2026-12-06).* The reason says which of the three it is: a
   box that does not list the interface does not offer the features
   (`not_supported_by_system`); a credential without the scope lacks it
   (`missing_scope`), whatever the add-on does; a listed interface that is
   not connected answers `addon_not_running` with `addon: "Logic"`. An
   interface stays attached when the box stops listing it (an add-on
   update), so it reads as not running until the next generation.
7. **The raw devices are hidden.** `Logic` devices do not appear on the
   device plane, in device discovery or in the device lists. They exist
   only as the hub entities built from them.
8. **Reads and writes go through Logic, names through the meta API.** A
   sysvar's value, unit, limits, enum list and type come from `VALUE`'s
   paramset description. Its alarm state comes from `COUNT`, `FIRST`,
   `LAST`, and it is acknowledged by `ACKNOWLEDGE`. A program's active flag
   is `ACTIVE` (read and write), and the hub's program start sends
   `RUN_THEN`. That this matches a program start on a CCU rests on a
   recording: the CCU's program start calls `ProgramExecute()`
   (OpenCCU-Base `www/api/methods/program/execute.tcl:13-14`), and
   lite-addon-logic's differential harness recorded on a stock ReGaHss
   that `ProgramExecute()` runs the first DANN without its conditions,
   also of an inactive program (scenario `q08-a-manual-start-checks-nothing`,
   `internal/harness/testdata/q08-a-manual-start-checks-nothing/rega.trace`),
   which the add-on's `RUN_THEN` reproduces (`internal/engine/programs.go:408-410`,
   compared against the recording on every commit). On the test box
   (2026-12-06) a start through the hub sent `RUN_THEN` to an imported,
   inactive program, and the add-on logged a run of block 1 by `outside`
   in mode `then`. Visibility and the internal flag come from channel `:1`'s
   FLAGS. The description is `LOGIC_DESCRIPTION`. The name comes from the
   meta mirror at `Logic.var-<key>` / `Logic.prg-<key>`. Value events
   arrive on the lite event stream like any other, and `updateDevice`
   re-reads the description fields.
   *Amendment (2027-01-01).* `LOGIC_CHANNEL` (lite-addon-logic
   v1.0.0-beta.11, `internal/rpciface/devices.go:62-65`) is the variable's
   explicit channel assignment, the counterpart of the CCU WebUI's
   "Kanalzuordnung", and for a device helper's variable the helper's
   channel. Loom takes it with every read and resolves it by the rule of a
   CCU variable: the explicit channel when the central has it, else a device
   identifier in the name. The link is resolved after every read and rename
   of the Logic objects as well as after every device ingest, because the
   interfaces load independently and either side can be there first.
   *Amendment (2026-12-06, as implemented).* An alarm variable's state is
   its `VALUE`, as on a CCU, where the hub variable carries only the
   triggered flag. `COUNT`, `FIRST` and `LAST` have no field on the hub
   variable and are not mapped; they belong to alarm messages, which stay
   out of scope (Consequences). Writing false to an alarm sends
   `ACKNOWLEDGE`, which is what writing false to an alarm does on the CCU
   (lite-addon-logic `internal/engine/variables.go:282-301`). `LAST_RUN`
   names the block that ran, not a time. Its event records the run's time
   the way a CCU program run the daemon did not start is recorded, without
   an execution event. A start with conditions sends `RUN`. The add-on
   does not answer whether the conditions held, so the start reports
   executed once `RUN` was accepted. "Running" in point 6 is the Logic
   interface's connected state. The whole object set is read again on
   `newDevices`, `deleteDevices`, `updateDevice`, a reconnect and the hub's
   periodic refresh; the push events carry the values between those reads.

## Is this the best architecture?

- **Better than the comparison targets.** aiohomematic and the CCU's WebUI
  know system variables and programs only through ReGa. On lite they have
  nothing, and Home Assistant re-keys every hub entity after a move. Here
  the key a consumer holds from the CCU survives the move. Objects created
  later on the box get keys that are just as stable.
- **Better than before.** Before, a lite central had no hub, and Logic's
  objects would have appeared as devices of an unknown, rejected interface.
  Now they are the same kind of entity as on a CCU, in REST, WebSocket,
  MQTT, MCP and the SPA. Add-on interfaces in general are no longer a
  config error but follow the box.
- **The right cut.** Logic owns the objects and their provenance. It
  publishes the facts (ReGa id, source serial, description) and makes no
  Loom decision. Loom owns the key and decides with ADR 0096's single
  anchor; no second identity mechanism is added. occulited stays the
  transport and the marker of what is a radio. go-hmrpc gains only the
  field the wire already carries. The integration needs no change, because
  the keys are the ones it already stores.

## Alternatives considered

- **The source serial per device decides the key.** This keeps old keys
  even for objects imported from several CCUs. But while the old CCU and
  the new box both run as centrals in Loom (the usual migration window),
  their hub keys collide unchecked. With the anchor, ADR 0096's uniqueness
  check refuses that state. An operator who wants the old keys on a
  freshly created lite central sets the anchor.
- **Always anchor + ReGa id, the source serial ignored.** This is simpler,
  but an import from another CCU than the anchor's maps ids onto entities
  that meant other objects. That is a wrong key, which is worse than a new
  one.
- **Add-on interfaces listed in the config.** The validation cannot check
  a name the box reports only at runtime. A newly installed add-on would
  stay invisible until the config is edited.
- **Only `Logic`, on a static list.** This is smaller, but every further
  add-on would need a Loom release, and the radio-only paths would still
  need an add-on test.
- **All five system values as sysvars.** Service messages and duty cycle
  would appear twice beside their dedicated entities.

## Consequences

- Slices: the go-hmrpc issue (`RPCInterface.Addon`) first; then keeping
  description extras; add-on attach and radio-path skip; the Logic hub
  mapping with keys, reads, writes and features; hiding from the device
  plane.
- A contract test pins the key rule with the four cases: id with a
  matching serial, id without a serial, id with a foreign serial, no id.
  A lifecycle test boots a lite central with an anchor and imported
  objects and asserts the REST, WebSocket and MQTT hub keys. The plane
  round-trip tests cover the hidden Logic devices.
- The import path was exercised on the test box (2026-12-06): the box's
  kept database of the CCU it was, imported into Logic, gave 41 variables
  and 3 programs keyed on their ReGa ids (`loom_5a4993d993_sysvar_950`,
  `…_program_3105`); the source serial was the anchor. Logic's own
  `sun-*` values kept their `logic_<key>` keys. A foreign source is
  covered by the contract test only.
- The import's names exposed a defect of the metadata mirror. Logic
  writes the names in one bulk: one revision of 132 events. The box
  drops what a subscriber's queue of 64 cannot take
  (occulited `internal/meta/store.go:66`, `:141-147`), and what arrives
  carries the same revision, so no gap shows; 21 objects kept their key
  as name. The mirror now re-reads the snapshot after any revision that
  brought more than one event.
- Alarm messages on lite (Logic's alarm variables with `ACKNOWLEDGE`)
  could later back `FeatureHubAlarmMessages`. That is out of scope here.
- `docs/external-clients/ha-unique-id-migration.md` gains the Logic key
  rule.
