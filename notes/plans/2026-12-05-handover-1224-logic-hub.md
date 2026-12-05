# Handover 2026-12-05 — #1224 Logic add-on → hub, after #1226

Working document for whoever continues on another machine. The assistant
memory of the machine this was written on does not travel; everything the
next session needs is here.

## State at handover

`main` = `0628d544`. Merged today:

| PR | What |
|---|---|
| #1227 | go-fabric v0.34.0, go-fabric-ui v0.18.1; fixes #1207, #1225; REST API 20.2.0 |
| #1228 | go-fabric-ui v0.18.2 (Origin refusal in its handler; dev-only minimatch bump) |
| #1229 | #1226 — hub keys hang on a persistent anchor serial, [ADR 0096](../../docs/adr/0096-key-anchor-serial.md); REST API 20.3.0 |

Nothing is tagged; all three sit under `## [Unreleased]` in `CHANGELOG.md`.
No local work is left over. This branch carries only this note and a
`.gitignore` line for `.lite.cred`.

### What #1226 / ADR 0096 delivered (relevant for #1224)

- A central's hub, `INT000*` and virtual-remote keys are built from its
  **key anchor** `KeySerial` (`centrals[].key_serial`, store column
  `key_serial`, migration 061), not from the live serial.
- The anchor is pinned once, at the first resolved serial, in
  `ccuGeneration.wireGeneration` (`internal/central/adapter/ccu_connection.go`),
  which runs for **both** south profiles (CCU and openccu-lite). It is kept
  across a move because both move paths edit the row in place.
- Units are constructed in two places, and both pass the anchor:
  `internal/central/bootstrap.go` (boot) and
  `cmd/openccu-loom/central_adopt.go` (`adoptCentralLocked`). The e2e test
  caught a missing bootstrap line, so keep both in mind.
- Key seams: `central.Registry.SerialSuffix` (REST/WS/event bridge) and
  `mqtt.HubInfo.KeySerial` (empty → falls back to `Serial`, the same rule
  `central.SystemInfo` applies while nothing is pinned).
- `/system/ccu` reports `serial` and `key_serial`; mDNS adds `keys=`.
- Lesson from CI: two centrals against one CCU pin the same anchor by
  themselves. The uniqueness check guards only an operator's change in the
  admin PUT (`writeCentralKeySerialRefusal`), never config load or a re-save.
- Tests to reuse: `tests/e2e/key_anchor_test.go` (harness option
  `harness.Options.KeySerial`), `internal/central/key_serial_test.go`.
- Open: no Fable read of ADR 0096 and of the comments that name consumers
  (CLAUDE.md, "Which model does which work"). Noted in #1229.

## Next: #1224 — Logic add-on devices as hub system variables and programs

Issue: <https://github.com/SukramJ/openccu-loom/issues/1224>. Read its body
and both comments first; they hold the scope, the findings from
`lite-addon-logic` and the occulited transport facts. **Start with an ADR**
(the owner's pattern for #1226: own slice, short ADR first, decisions via
the question wizard with a recommendation; the architecture section "better
than the comparison targets / better than before / the right cut" is
mandatory).

### The field format is now published (was the blocker)

From the Logic author in
[homematicip_local discussion #1424](https://github.com/SukramJ/homematicip_local/discussions/1424),
comment of 2026-12-05 14:23 UTC. Logic **1.0.0-beta.7**; documented at
<https://github.com/openccu-lite/lite-addon-logic/blob/main/docs/de/handbuch.md#interface-origin>.

On every **imported** `var-` / `prg-` device, in the device description
(`listDevices`, `getDeviceDescription`; on the device only, not on its
channels):

| Field | Meaning |
|---|---|
| `LOGIC_REGA_ID` | the old ReGa ID, integer |
| `LOGIC_REGA_SERIAL` | the source CCU's serial, **unshortened** (SGTIN or board serial, what `get_serial.fn` returned). Absent when the import did not know it (a bare `homematic.regadom`, imports by older Logic versions) — then use the system's serial |
| `LOGIC_DESCRIPTION` | the variable's / program's description as it is now in Logic |

Objects created in Logic carry none of the three. The fields are not part of
`FIRMWARE`; a change arrives as `updateDevice`. Example:

```json
{"ADDRESS":"var-hausmodus","TYPE":"LOGIC-VARIABLE","LOGIC_REGA_ID":1467,"LOGIC_REGA_SERIAL":"3014F711A0001F5F298D97AF","LOGIC_DESCRIPTION":"Tag, Nacht oder abwesend"}
```

Loom today drops unknown description keys: `DeviceDescription.Extra` is
`json:"-"` (`pkg/hmproto/device.go`), decoded through a marshal round trip
(`internal/client/backends/convert.go`). That is the first thing to change.

### Measured on the test box (read-only, 2026-12-05)

openccu-lite at `172.18.4.39`, HTTPS with a self-signed certificate, Bearer
token. **The token is not in the repository**: it lives in `.lite.cred` in the
repo root of the original machine — copy it over by hand (now gitignored).

- `GET /api/rpc/v1/interfaces` lists
  `{"name":"Logic","protocol":"xmlrpc","url_path":"/api/rpc/v1/xmlrpc/Logic","running":true,"addon":"logic"}`
  beside `BidCos-RF`, `HmIP-RF`, `VirtualDevices` (no `addon` key on those).
- XML-RPC `listDevices` against `/api/rpc/v1/xmlrpc/Logic`: 5 devices, all
  `TYPE: LOGIC-VARIABLE`, `FIRMWARE: 1.353176710`, `PARAMSETS: [MASTER]`:
  `var-alarm-messages`, `var-duty-cycle`, `var-service-messages`,
  `var-sun-azimuth`, `var-sun-elevation`. Children `:0` (`MAINTENANCE`) and
  `:1` (`VARIABLE`, `PARAMSETS: [MASTER, VALUES]`). No `prg-` devices.
- **No `LOGIC_*` field anywhere.** Nothing on the box was imported from a CCU,
  which matches the author's statement. Testing the import path needs a CCU
  import into Logic on the box — find out whether Loom's session can trigger
  it, otherwise ask the owner to run one.

Reproduce (token from the file, never printed):

```sh
H="Authorization: Bearer $(tr -d '\n' < .lite.cred)"
curl -sk -H "$H" https://172.18.4.39/api/rpc/v1/interfaces
curl -sk -H "$H" -H 'Content-Type: text/xml' \
  --data '<?xml version="1.0"?><methodCall><methodName>listDevices</methodName><params></params></methodCall>' \
  https://172.18.4.39/api/rpc/v1/xmlrpc/Logic
```

### Owner approval for the test box

On 2026-12-05 the owner approved, for #1224 testing on `172.18.4.39`:
creating, changing and deleting system variables, programs and the like
freely. Writes to real devices still follow CLAUDE.md ("Live-CCU writes need
explicit user approval — including device selection"); the developer CCU
`172.18.4.29` is unaffected by this approval.

### Points the ADR has to decide

1. **Addon interfaces on lite.** Config validation allows only the four radio
   interfaces for `system_type: openccu-lite` (`internal/config/config.go`,
   `ValidateCentralSystemToken` and the interface rule). Proposed in the
   issue: take the entries with `addon` from `/api/rpc/v1/interfaces` instead
   of adding `Logic` to a static list; `Logic` gets the hub mapping, other
   addon interfaces pass through as ordinary devices; radio-only paths (duty
   cycle, pairing, firmware, reachability) skip addon interfaces.
2. **Key.** A CCU keys a sysvar `loom_<serial10>_sysvar_<rega id>` and a
   program `loom_<serial10>_program_<rega id>`
   (`internal/model/hub/payload.go`). After ADR 0096 `<serial10>` is the
   central's **anchor**. For a moved central the anchor is the old CCU's
   serial, which normally equals `LOGIC_REGA_SERIAL`. Decide what wins when
   they differ (several import sources; an import from another CCU than the
   one the central moved from) and whether `LOGIC_REGA_SERIAL` scopes the key
   per device (issue comment, finding 3: the pair (serial, ReGa ID) must come
   per device).
3. **Objects created in Logic** have no ReGa ID: fallback key, e.g. by the
   `var-<key>` slug (stable after creation per the issue), analogous to the
   `vid=0` name fallback on a CCU.
4. **CCU counters** imported as system values — alarm messages, service
   messages, duty cycle (`var-alarm-messages`, `var-service-messages`,
   `var-duty-cycle` above) — map to their dedicated hub entities, not to plain
   sysvars, or they appear twice.
5. **Features.** `FeatureHubSysvars` / `FeatureHubPrograms` are `never` on lite
   (`internal/central/adapter/lite_features.go`); they become conditional on a
   running Logic interface.
6. **Device plane.** The raw Logic devices are hidden from it.
7. **Writes.** Value writes and program start go through Logic (data points
   `VALUE`; alarm variables `ACKNOWLEDGE`, `COUNT`, `FIRST`, `LAST`; programs
   `ACTIVE`, `RUN`, `RUN_THEN`, `LAST_RUN` per the issue). Names come through
   the meta API, not `NAME`.
8. **Change propagation.** `updateDevice` for field changes; occulited's event
   subscriber inits addon interfaces too (issue comment, inferred there, not
   traced).

### Separate open point from discussion #1424

The Logic author reported (2026-12-05 11:19 UTC): a fresh Home Assistant
entry for a daemon found by mDNS (integration 2.12.4b9, Loom 0.107.1) paired
daemon → box over plain HTTP with `"tls": false`, although HTTPS was
available. #1225 fixed the lite-move dialog; check whether that pairing path
(the integration's flow / the onboarding routes) is covered by #1225 or #1426,
otherwise open an issue.

## Working environment notes

- Gates before a push: `make test`, `make contract`, `golangci-lint run`
  repo-wide (v2, in `~/go/bin`), `go run mvdan.cc/gofumpt@v0.10.0 -l .` (CI
  pins v0.10.0), and for SPA changes `npm run check`, `npm run typecheck`,
  `npm run test` under `assets/ui/`. Black-box e2e: `make build-all` then
  `go test -tags=e2e ./tests/e2e/...`. The e2e job is a required check and is
  where #1229 failed first.
- Generated artefacts after an API change: `npm run gen:types` (assets/ui),
  `make export-schemas` (schema digest), `go test ./tests/contract/ -run
  TestAPISurface -update-api-surface`, `go run ./script/gen_docs_reference.go`;
  a new ADR needs a row in `docs/developer/adr-index.md` and a nav entry in
  `mkdocs.yml`.
- `make licenses` fails locally ("io/ioutil does not have module info"), CI
  runs it. `npx prettier` is not this repo's formatter.
- A full vitest run took about 25 minutes under load on a 5-core box; run the
  affected directory locally and let CI run the rest.
- Bite proofs: mutate one line, run, restore **from a copy** (never
  `git checkout` a mutated file during a slice).
- Commits: `git commit -s`, no co-author trailer; after `gh pr create`,
  `gh pr merge --auto --squash` and watch the checks.
- Status messages to the owner are short, outcome first, in German; questions
  go through the wizard with the recommendation first.
