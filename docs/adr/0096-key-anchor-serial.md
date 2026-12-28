# ADR 0096 — Keys hang on a persistent anchor serial, not on the box's hardware serial

- **Status**: accepted (2026-12-05)
- **Related**: [ADR 0002 — multi-CCU first-class](./0002-multi-ccu-first-class.md),
  [ADR 0058 — mDNS TXT carries the configured CCU serials](./0058-mdns-ccu-serials.md),
  [ADR 0071 — south profiles](./0071-south-profiles.md),
  [ADR 0077 — lite add-on token onboarding](./0077-lite-addon-token-onboarding.md);
  issue [#1226](https://github.com/SukramJ/openccu-loom/issues/1226),
  integration issues SukramJ/homematicip_local#1424 and #1427

## Context

Every key the daemon hands out for something that is not a physical device
carries a per-central discriminator: the last ten characters of the
central's serial, lower-cased (`routingkey.SerialSuffix`,
`internal/routingkey/canonical.go`). That covers the hub entities (system
variables, programs, service messages, install mode) and every address that
repeats across CCUs (hub roots, `INT000*`, virtual remotes;
`internal/routingkey/uniqueid.go`). Two seams feed it:

- `central.Registry.SerialSuffix` (`internal/central/central_registry.go`)
  — REST, WebSocket and the event bridge;
- the MQTT discovery builder's hub info, stamped by
  `EventBridge.stampHubSerial` (`internal/central/adapter/eventbridge.go`) and
  read by `DefaultDiscoveryBuilder.serialSuffix`
  (`internal/north/mqtt/discovery.go`).

Both read `SystemInformation.Serial`, the serial the live system reports:
ReGa `system.GetSerial` on a CCU (`hub_wiring.go`), the UPnP serial on an
openccu-lite box (`lite_hub.go`, `stampIdentity`).

The serial therefore names the hardware, and the keys follow the hardware.
Moving an installation to new hardware re-keys every hub entity and every
central-prefixed address: a CCU→openccu-lite move (on the box itself,
`cmd/openccu-loom/lite_addon_onboard.go`, or from the SPA's move dialog),
and a CCU replaced by another CCU with the backup restored. The devices, the
system variables and the programs are the same; only the box changed. Every
consumer that keys on them (Home Assistant's entity registry, MQTT
discovery, Node-RED flows, stored per-entity settings) sees new entities
and orphans the old ones.

The store already keeps a serial per central (`centrals.serial`,
`internal/store/sqlite/centrals_store.go`), written once when it is empty
(`BackfillSerial`). Both move paths edit the row in place, so after a move
that column still holds the old CCU's serial. It is the wrong place for the
anchor anyway: SSDP discovery matches a discovered system against it to
mark it as already configured (`internal/north/rest/handlers/discovery.go`),
and that match needs the **live** serial. After a move today the column is
stale, and the box shows up in discovery as a new system.

## Decision

1. **Two serials per central.** `SystemInformation` gains `KeySerial`
   beside `Serial`. `Serial` stays the live hardware serial: identification,
   display, discovery matching. `KeySerial` is the anchor: every key is
   built from it, and from nothing else.
2. **The anchor is pinned once.** The central's row gains `key_serial`
   (migration, `centrals_store.go`), exposed in the config as
   `centrals[].key_serial` (`cfg:"expert"`). When a central resolves its
   serial and the stored anchor is empty, the canonical live serial
   (`routingkey.CanonicalSerial`) is written as the anchor — on a CCU and on
   an openccu-lite box alike. After that the anchor never changes by
   itself. An installation that upgrades pins its current serial on the
   first connect, so no existing key moves.
3. **The anchor is known before the first key.** It is read from the row
   when the central is constructed and stamped into `SystemInformation`
   before bring-up; only an empty anchor waits for the live serial, as the
   serial does today. `Registry.SerialSuffix` and the MQTT hub info read
   `KeySerial`, which stands for the live serial only while no anchor is
   pinned (the same rule for `mqtt.HubInfo`).
4. **Moves need no special code.** Both move paths keep the row, so they
   keep the anchor: after a CCU→lite move or a hardware replacement the
   keys stay what they were. The admin `PUT` keeps a stored anchor when the
   body omits it (`overlayOmittedCentralFields`), like `serial`.
5. **The operator can set it.** An operator who re-creates a central for
   a replaced system enters the old serial as the anchor; clearing the
   field pins the live serial again on the next connect. Setting an anchor
   another central holds (canonical, case-insensitive) is refused, since
   their hub keys would collide. Two centrals that reach the same system
   pin the same serial by themselves; that state predates anchors (their
   keys coincided on the shared serial), so it is neither refused at load
   nor on re-saving the stored value.
6. **The stored live serial follows the hardware.** `BackfillSerial`
   becomes an update whenever the resolved serial differs, so discovery
   recognises a moved or replaced box as configured. It still touches no
   other column.
7. **Both serials go north-bound.** `GET /api/v1/system/ccu` carries
   `key_serial` beside `serial` (canonical, case-preserved, blanked by the
   same rule as `serial`); the admin centrals API carries the editable
   field. The WebSocket API and the MCP surface carry no serial today
   (`assets/wsapi.json`, `get_system_info`) and gain none: a client
   resolves a central by serial over REST or mDNS, then scopes everything
   else by its name. mDNS keeps `ccus=` as the live
   serials (ADR 0058 unchanged) and adds `keys=`: the anchors, in the same
   form and with the same 255-byte rule, listed for every central whose
   anchor differs from its live serial. A consumer that keyed an entry on
   the old serial finds it in `keys=` and recognises the moved daemon
   (homematicip_local#1427). REST API minor bump (20.3.0).

### Amendment (2026-12-28): a provisional serial is not pinned

An openccu-lite box reports its host name as the serial until the radio
detection has written the board serial, and a daemon starting beside it could
pin that name. The UPnP description names the host in its friendly name, so a
serial equal to it is recognised as provisional
(`internal/central/adapter/lite_hub.go`, `awaitFinalSerial`). A central without
an anchor is held back in that state until occulited has run for five minutes;
a container without a radio module keeps the host name as its serial and
comes up after that. A central that has an anchor does not wait, and an anchor
that already holds a host name is not changed, because that would move its keys
(issue [#1365](https://github.com/SukramJ/openccu-loom/issues/1365)).

## Is this the best architecture?

- **Better than the comparison targets.** Per homematicip_local#1427 the
  integration switches a config entry to another system only when the
  serial matches, and re-keys hub IDs through its serial-change path; a new
  serial creates a new entry whose keys collide with the old ones. With the
  anchor in the daemon, the key a consumer stores is stable across hardware
  by construction, and the consumer only has to match an entry, not migrate
  its entities. How the CCU's own WebUI behaves after a backup restore on
  new hardware was not examined for this decision.
- **Better than before.** A move or a hardware replacement no longer
  orphans hub entities; discovery no longer shows a moved box as new; the
  one column that tried to be both a match key and a stable identity is
  split into two with one meaning each.
- **The right cut.** The anchor is the daemon's: it owns the keys, and it is
  the only party that sees both the old and the new system. openccu-lite and
  the CCU go on reporting their hardware serial, unchanged. The integration
  matches on the published anchor instead of computing one. The SPA shows
  the field and needs no move-specific code, because the move keeps the row.

## Alternatives considered

- **Default = live serial at runtime, set explicitly only on a move.** Covers
  the move paths that know about it, but a CCU→CCU replacement with a
  restored backup still re-keys unless the operator enters the old serial by
  hand. Pinning once covers every path that keeps the row, including ones
  added later.
- **Reuse `centrals.serial` as the anchor.** It already survives a move, but
  discovery matches on it and needs the live serial; one column cannot carry
  both.
- **Mix the anchors into `ccus=`.** The current integration would recognise
  the moved daemon without a change, but `ccus=` would then list serials no
  hardware carries, breaking ADR 0058's meaning for every other reader.
- **Derive keys from something other than the serial** (a generated UUID
  per central). Re-keys every existing installation once and gives
  consumers an identifier nobody can read off the box. The anchor keeps
  today's keys and stays a serial the operator recognises.

## Consequences

- No key changes on upgrade: the first connect pins the serial in use.
- A central pointed at a different system keeps its anchor, so hub keys
  carry over to the new system. That is the intent for a replacement; an
  operator who wants fresh keys clears the field.
- On a first boot before the central's row exists, the anchor falls back to
  the live serial and is pinned on the next connect, with the same value.
- A wiring pin under `tests/contract/wiring_pins/` boots a central whose row
  holds an anchor different from the simulator's serial and asserts that the
  REST, WebSocket and MQTT hub keys carry the anchor; a lifecycle test moves
  a central (row kept, serial changed) and asserts that no hub key changes.
- `docs/external-clients/ha-unique-id-migration.md` and the mDNS
  documentation describe `key_serial` and `keys=`.
