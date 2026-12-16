# ADR 0098 — Diagnostic reports for the CCU domain, one catalogue across backends

- **Status**: proposed (2026-12-16)
- **Related**: [ADR 0002 — multi-CCU first-class](./0002-multi-ccu-first-class.md),
  [ADR 0094 — the CCU connection is owned by go-hmrpc](./0094-ccu-connection-owned-by-go-hmrpc.md);
  issue [#1285](https://github.com/SukramJ/openccu-loom/issues/1285) (owner
  decisions and the fact note this ADR rests on); follow-ups
  [#1282](https://github.com/SukramJ/openccu-loom/issues/1282),
  [#1283](https://github.com/SukramJ/openccu-loom/issues/1283),
  [#1284](https://github.com/SukramJ/openccu-loom/issues/1284);
  the working concept
  [`notes/concepts/diagnostic-reports-concept.md`](https://github.com/SukramJ/openccu-loom/blob/main/notes/concepts/diagnostic-reports-concept.md)

## Context

When a CCU stops delivering events, Loom knows a lot about why: the boot
marker `GET /ise/checkrega.cgi` and its four outcomes
(`internal/central/adapter/rega_liveness.go`), the failure reason taken from
the error chain (auth, timeout, network, circuit breaker, internal;
`pkg/hmerr/errors.go`), overdue PONGs with their count
(`internal/central/connwatch/watcher.go`), the bind result of each callback
listener (`cmd/openccu-loom/callback_receiver.go`), and how the advertised
callback host was chosen (`cmd/openccu-loom/daemon_helpers.go`). None of it
reaches the operator as an answer. What does reach them is the incident
journal: entries of `{when, component, severity, summary, detail, type,
interface_id}` (`pkg/hmapi/rest_contract.go`). An entry has no code a UI can
translate by, no responsibility, no steps and no shareable form. Of the 17
`IncidentType` constants, 5 have a producer (`pkg/hmenum/incident.go`; the
count is in the fact note on #1285).

Home Assistant is the larger audience, and there the gap is worse. The
homematicip_local integration runs on two backends: aiohomematic in process,
or Loom through openccu-loom-client. It raises its CCU-health Repairs
issues (`callback_server_failed`, `connection_failed`, `client_failed`,
`central_failed*`, reauth) only from aiohomematic's
`SystemStatusChangedEvent`. The client's compat adapter never builds that
event, so on the Loom backend the same CCU fault produces a Repairs issue on
one backend and nothing on the other. This was read statically, not
reproduced in a running HA instance.

go-fabric already has a mature answer for Matter: `diagreport`, with one
versioned record per operation, a stable code with a responsibility and
guided steps, a classifier that reads recorded signals, active probes,
"likely" verdicts, a public variant with per-report hashed identifiers, and
an issue link. Its method is domain-neutral. Its frame is not. The types are
Matter-shaped (role, IPv6/mDNS/BLE environment, message headers), and the
catalogue, classifiers and keeper are unexported at v0.41.1. go-fabric has
one consumer, while the CCU requirement has a second one in Python.

The owner set three requirements on #1285. First, Matter and CCU reports
need not be one frame, and each is read uniformly within its own domain.
Second, homematicip_local is the frame that aiohomematic and Loom share:
the same CCU cause gives the same code, responsibility and steps on either
backend. Third, Loom may add depth beyond that core.

## Decision

1. **Loom's own frame, go-fabric's method.** CCU reports use schema
   `openccu-loom.report/v1`, defined in `pkg/hmapi`. Loom takes go-fabric's
   method: code catalogue, responsibility, guided steps with stable ids,
   evidence, "likely" verdicts, probes as findings where `probe-not-run` is
   never a pass, triggers, two variants, size cap with named truncation,
   retention, and a debug log capture. Loom does not import go-fabric's code.
   Matter reports stay go-fabric's, unchanged. A report is scoped by
   `central` and, where it applies, `interface_id` and device, never by a
   single implicit CCU (ADR 0002). Instead of Matter's message headers it
   carries a backend block (system type, product, firmware, interfaces with
   transport and TLS), the callback topology (bound ports, advertised host
   and how it was chosen, allow-list state, deployment form) and an RPC
   call table (method, interface, duration, outcome, fault code, never
   parameters).

2. **A report and a diagnosis are two things.** A *report* is an immutable
   record of one operation or rolling window, kept for reading and sharing.
   A *diagnosis* is a condition with a lifecycle, keyed `(central, kind,
   scope)`. It has at most one primary code, a `state` of `open` or
   `cleared`, `since`, and the id of the report that proves it. Loom serves
   the set of open diagnoses as a snapshot and broadcasts every change.
   Consumers reconcile against the snapshot. They do not read a `resolved`
   flag off a broadcast that a reconnect may have missed.

3. **The first kind is `ccu-reachability`.** It is a rolling record per
   central and interface. A report is cut on demand, when an interface
   loses its registration, and when the first bring-up does not reach
   ready. It is classified again on recovery and kept in compact form. Its
   codes cover CCU booting, unreachable, not answering, credentials refused,
   CCU internal error, callback port not bound, callback host undetermined,
   callback not reachable from the CCU (a *likely* verdict: the daemon
   cannot see why a push did not arrive, and the evidence says what it could
   not tell apart), a CCU-reported error, breaker open, recovery exhausted,
   cancelled, and internal. Further candidates (an interface reported down,
   a TLS failure, a non-local advertised host) enter under point 5's rule. The kinds `command`
   (#1283, #1284) and `startup` (#1282) follow on the same frame.

4. **The CCU diagnosis catalogue lives in openccu-data.** It is a curated,
   MIT-licensed file next to `feature_catalog.json`. Per code it holds:
   kinds, responsibility (`user`, `environment`, `ccu`, `device`, `loom`,
   `open`, `none`) and `shared`, `likely`, severity, an optional action
   (such as `reauth`), an optional learn-more URL, a summary in en and de,
   ordered steps with stable ids and en/de text, `parent`, and `origin`
   (`both`, `loom`, `direct`). A producer emits a code, evidence and
   placeholders. Texts always come from the catalogue, so two producers
   cannot drift. Loom reads it through go-openccu-data, and aiohomematic and
   homematicip_local read it through the Python package. The normative
   schema, fixture format and redaction rule list are a JSON Schema and
   README in openccu-data. The Loom concept only sketches them.

5. **A code enters the catalogue only with a fixture and a producer.**
   Shared fixtures in openccu-data map a normalised signal record to the
   expected code and responsibility. Loom's Go classifier and aiohomematic's
   Python classifier each run them in their own CI. The catalogue holds no
   reserved codes: a code needs at least one fixture, and a producer on each
   side its `origin` names. Three guards hold this. In openccu-data, every
   code has a fixture. In Loom, every `loom` or `both` code is emitted by a
   classifier test. aiohomematic carries the same check for its side. A
   candidate whose signal does not exist yet stays in the concept's open
   checks until it does. Two such candidates need go-hmrpc first: a
   callback peer refused by the source allow-list, and a PONG that this
   connection did not ask for (a second client registered under the same
   id). go-hmrpc v0.2.13 drops both without an observer.

6. **Equivalence is on code, responsibility and steps; depth is free.**
   For a cause both backends detect, both emit the same code. Loom may
   refine a shared code only into a child that declares the shared code as
   its `parent`. aiohomematic, which cannot run the probe that tells the
   child, emits the parent. Every diagnosis carries its ancestor chain
   (`parent[]`) on the wire, because catalogue versions skew between Loom
   and HA as a matter of course. A consumer that does not know a code shows
   its nearest known ancestor. When it knows none, it falls back to one
   static `diagnosis_unknown` text with the code as placeholder. Not
   allowed: Loom-only text for a shared code, a different responsibility for
   a shared code, or a Loom code for a cause aiohomematic detects under
   another name.

7. **Redaction rules are part of the shared specification.** They define
   the identifier classes (host, CCU serial, device address, sysvar and
   program name, central name), a per-report salt, and an allow-list
   default, where a value stays readable only if its key is known to be
   descriptive. Each language implements them. Loom's implementation cites
   go-fabric's `diagreport/redact.go` as the method source. It replaces the
   anonymiser of the diagnostics dump
   (`internal/north/rest/handlers/diagnostics.go`), so Loom keeps one
   redactor.

8. **homematicip_local reads one backend-neutral diagnosis object.** The
   object is `{key, code, parent[], kind, severity, responsibility, shared,
   likely, scope, placeholders, report_id?, state, since}`. aiohomematic
   publishes it in process. On the Loom backend, openccu-loom-client's
   compat adapter builds it from Loom's broadcast and the open-set
   snapshot. homematicip_local creates and deletes Repairs issues by
   reconciling against the open set, using `translation_key = code` and
   `issue_id = <entry>_<code>_<scope>`. Reauth is triggered by the catalogue
   `action`, not by a hard-coded code. The diagnostics download carries the
   open diagnoses for both backends, and on Loom also the public report
   variant. HA resolves an issue's text by its translation key (read at a
   local core checkout). homematicip_local generates its `issues` strings
   from the pinned catalogue, so they render in the user's language, and a
   CI check fails when
   `strings.json` or `translations/` differ from the generator's output.
   This closes the Repairs gap on the Loom backend without an interim
   bridge for `SystemStatusChangedEvent`.

9. **Loom's surfaces.** REST serves the report list (filter by central,
   kind, code), a report by id in the full or public variant as JSON or
   Markdown, an on-demand cut, and the open-diagnoses snapshot. WebSocket
   carries a `diagnosis.changed` broadcast only. Lists and snapshots go
   through REST, as everywhere in Loom (`notes/parity/by_design.md`, anchor
   `ws-rest-split`). MCP gets read, explain and cut tools. The SPA gets one
   diagnostics page that lists Matter reports (go-fabric's) and CCU reports
   side by side. Each list is read through its own catalogue. Each report
   shows its diagnosis with the steps on top and offers copy and download of the public variant and a prefilled issue
   link. The page is a registered navigation surface. Reports are kept in
   SQLite, newest N per `(central, kind, scope)`, and the report behind
   every open diagnosis is pinned.

10. **Incidents become a timeline that points at reports.** The
    reliability incident journal stays as the timeline behind
    `GET /incidents`. An entry gains optional `code` and `report_id`, and
    its recorders are replaced by the report recorder writing timeline rows.
    The `IncidentType` values without a producer are dropped, unless a kind
    gives them a producer in the same move. Loom's own
    `IntegrationIssueType` and the `issues` list on `system.status_changed`
    fold into diagnoses; that `issues` list is also emitted by REST and the
    MQTT system-status publisher. The timeline keeps its readers: the dump,
    MCP, the outbound webhook `incident.recorded`, the SPA and the client's
    `incident_store` shim. The warnings aggregator and the box-notice nudge
    move to diagnoses. The dormant WS `incidents.*` stubs are removed. If
    the contract surface counts dropping never-produced enum values, those
    stubs or the `issues` field as breaking, they are deprecated first and dropped at the
    next major. Alarm incidents (`alarm_incidents`) are a different store
    and are not touched.

## Is this the best architecture?

- **Better than the comparison targets.** By Loom's own comment
  (`internal/central/adapter/checkrega.go`; the WebUI source was not read),
  the CCU's WebUI boot page shows a splash. It has no view of a client's
  callback path. The aiohomematic
  family records incidents without codes or steps, and its Repairs texts
  list generic checks. Its diagnostics download redacts config keys and the serial only,
  with no public variant. A report here can say: "the CCU answers, init
  was accepted, PONGs do not come back, the advertised address is not on
  this host". It marks what it cannot see as *likely*, and it can be shared
  without leaking addresses. go-fabric has one consumer. This design serves three (SPA, MCP, Home Assistant on either
  backend) from one catalogue.
- **Better than before.** Before, Loom had 5 of 17 incident types with a
  producer and no code, responsibility or steps anywhere. Home Assistant on
  the Loom backend had no CCU-health Repairs issue at all (a static read). Now one coded
  diagnosis reaches the SPA, MCP and HA, and in HA it reads the same as on
  aiohomematic.
- **The right cut.** openccu-data holds data only: the catalogue, the
  fixtures and the redaction rule list. go-hmrpc supplies wire signals it
  alone can see, a refused peer and an unasked PONG, one issue each. Loom
  owns the recorder, probes, classifier, keeper, renderings and surfaces,
  with the frame DTO in `pkg/hmapi`. aiohomematic owns its own classifier,
  which emits catalogue codes, and folds its `IntegrationIssueType` in.
  openccu-loom-client carries generated wire types and the compat mapping,
  and no texts. homematicip_local renders Repairs and the download from the
  neutral object, with no backend branch on that path. go-fabric does not
  change. The SPA shows one page with two lists and shares no schema
  with go-fabric. The Node-RED contrib follows the contract like any client. The honest weakness is that there are two classifiers. One would
  mean aiohomematic calling a daemon, or Loom embedding Python. The shared
  fixtures are what make two implementations one behaviour.

## Alternatives considered

- **go-fabric's `diagreport.Report` as the carrier.** The CCU facts would
  become untyped section attributes. The environment block would report
  BLE and mDNS for a CCU problem, the role would have to be controller or
  device, and the schema would name go-fabric for a kind it does not
  define. Its redaction classes do not know a Homematic address. Python
  cannot use it.
- **A neutral core split out of go-fabric.** This breaks go-fabric's JSON
  unless the old shape is kept under a facade. It puts a Go module in front
  of a requirement whose second consumer is Python, and it still does not
  carry the CCU catalogue.
- **The catalogue owned by aiohomematic, by Loom, or by the client
  types.** With aiohomematic, Loom's codes wait for a Python release. With
  Loom, aiohomematic depends on a daemon's repo. With the client types,
  only the Loom path is reached.
- **Reserved codes without a producer.** This is the defect of the dropped
  incident types again, in a file three repos read, with texts that
  homematicip_local would ship for codes nobody emits.
- **A `resolved` flag on the broadcast instead of a condition with a
  snapshot.** It leaves a stale Repairs issue after a missed broadcast or a
  code change on the same scope.
- **One static HA issue key with the text in placeholders.** It works, but
  it renders in the server's language instead of the user's, and it
  bypasses HA's translation model.
- **Codes added to incidents, no reports.** An incident has no evidence,
  probes, timeline or public form. Adding them rebuilds the report frame
  inside a journal.
- **An interim bridge from `system.status_changed` to
  `SystemStatusChangedEvent` in the client.** Declined by the owner. It
  would carry aiohomematic's state tuples into the client only to be
  replaced by the diagnosis object.

## Consequences

- **Order across repos.**
  1. **openccu-data**: catalogue schema, fixtures, redaction rule list, and
     the codes with a proven signal (the concept's first wave). A code
     enters as `both` only once aiohomematic's producer is confirmed,
     otherwise as `loom`. Then a
     go-openccu-data release.
  2. **Loom, part 1**: classifier, diagnosis store, `diagnosis.changed`
     and the REST open set. The classifier and its fixture CI read
     openccu-data through go-openccu-data. A pseudo-version pin is enough
     for the pull request. The tag comes before the Loom release.
  3. **openccu-loom-client**: regenerated types and the compat adapter
     that builds the diagnosis object.
  4. **aiohomematic, part 1**: publishes the same object for the codes it
     proves today, mapped from its existing state and `IntegrationIssue`.
  5. **homematicip_local**: Repairs and the diagnostics download from the
     object, and generated strings with a CI check.
  6. **Loom, part 2**: report frame, keeper, probes, REST and MCP, the SPA
     page and the navigation surface.
  7. **Loom, part 3**: the incident timeline migration.
  8. **aiohomematic, part 2**: the full classifier with the fixtures.
  9. **go-hmrpc**: the refused-peer and unasked-PONG signals, after which
     their codes enter the catalogue.

  Steps 1 to 5 close the present Repairs gap first. Loom's frame, keeper
  and recorder do not depend on openccu-data and may start alongside step 1.
- **#1282 waits for Loom part 2**, not for the `startup` kind's own slice.
  The startup report then lands on the final page. #1283 and #1284 build
  the `command` kind on this frame.
- **homematicip_local changes its existing issue ids**
  (`<entry>_central_failed` and so on). Each is deleted once on upgrade,
  and an operator's "ignored" state on those issues is lost.
- **Guards.**
  - The three catalogue guards of point 5.
  - A Loom test that every `loom` or `both` code is emitted by the
    classifier.
  - The fixture run in Loom's CI.
  - A lifecycle test that boots the simulated CCU not ready, breaks the
    callback path, and asserts the open diagnosis on REST and the
    broadcast (CLAUDE.md, wiring rule 3).
  - A fan-out test on the `diagnosis.changed` sink.
- **Parity record.** Loom's child codes go ahead of aiohomematic. Each one
  gets a `notes/parity/by_design.md` entry when it enters the catalogue.
- **API.** `assets/openapi.yaml`, `assets/wsapi.json` and `pkg/hmapi` gain
  the report and diagnosis contract, a minor bump. Point 10 decides whether
  the incident cleanup is a minor or waits for the next major. The Node-RED
  contrib and the client follow the release as usual.
- **Open checks** are listed with their settling check in the concept: the
  errno class of a bind error, a distinguishable TLS failure, an on-demand
  single PING round trip, the source of firmware and product for the
  backend block, the writers of `system.status_changed.issues`, and a
  runtime confirmation of the HA gap.
