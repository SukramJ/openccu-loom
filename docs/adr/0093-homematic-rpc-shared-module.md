# ADR 0093 — The Homematic RPC transports move into the shared `go-hmrpc` module

- **Status**: accepted (2026-12-02). Slice 8 done 2026-12-04: godevccu
  runs on go-hmrpc 0.2.6 since v0.14.0.
- **Related**: [ADR 0050 — MQTT transport extracted into the shared `go-mqtt` module](./0050-mqtt-transport-shared-module.md),
  [ADR 0085 — Apache License 2.0 and a contributor licence agreement](./0085-apache-2-and-the-cla.md),
  [ADR 0071 — south profiles](./0071-south-profiles.md)

## Context

OpenCCU-Loom speaks four south-bound wire protocols, each in its own package,
plus the callback server the CCU pushes into:

| Package | Production LOC | Tests | Fuzz targets | Couples to Loom through |
| --- | ---: | ---: | ---: | --- |
| `internal/client/transport/xmlrpc` | 1882 | 161 | 3 | `pkg/hmerr`, `pkg/interfaces.TransportObserver`, `internal/httpx` |
| `internal/client/transport/binrpc` | 1041 | 129 | 2 | `xmlrpc` (value model), `hmerr`, `TransportObserver` |
| `internal/client/transport/jsonrpc` | 1597 | 157 | 2 | `hmerr`, `httpx`, `hmtypes`, `client/reliability.RepeatableAfterLostReply` |
| `internal/client/transport/occulited` | 3865 | 64 | 1 | `hmerr`, `xmlrpc` (lite-rpc proxy), `httpx`, `internal/pairingcode` |
| `internal/central/rpcserver` | 1478 | 114 | 0 | `xmlrpc`, `binrpc`, `hmerr`, `hmtypes.ValidateCentralName` |

The coupling is narrow and named: error sentinels (`hmerr.XMLRPCFault`,
`ErrAuthFailure` and `ErrNoConnection` carry most of it), one observer
interface, an injected HTTP client, one retry table and a central-name check.
None of the five packages reads the domain model. `occulited` states the same
of itself in its package documentation: it knows the wire contract and nothing
of Loom's domain.

Three facts make the current home wrong for this code:

1. **The protocols are implemented twice.** `godevccu`, the CCU simulator
   behind Loom's integration tests, carries its own `internal/xmlrpc`,
   `internal/binrpc` and `internal/jsonrpc` packages (1582, 896 and 2430
   production LOC, 226 tests and fuzz targets between them). A fault-code
   mapping, a Latin-1 edge case or a framing fix lands in one of the two and
   not the other.
2. **Nobody else can use them.** The packages are `internal/`, and the module
   around them is Apache-2.0 (ADR 0085) with a dependency graph that reaches
   go-fabric and the SPA toolchain. A Go program that wants to talk to a CCU
   has no small, permissively licensed library to import. The Python reference
   ships its transports inside its own package as well
   (`aiohomematic/client/`), so it does not fill that gap either.
3. **Transport tests and domain tests live in one tree.** 79 test files
   outside the five packages import them. A protocol defect is found through a
   domain symptom instead of a protocol test, and there is no conformance
   statement of what the transports implement.

## Decision

The Homematic RPC transports move into a standalone, MIT-licensed module,
**`sukramj.dev/go-hmrpc`**, in the GitHub repository `SukramJ/go-hmrpc`. It is
meant to be a complete implementation of the Homematic RPC interfaces, not an
extract of the subset Loom happens to call. Loom, `godevccu` and third-party
programs consume it.

### Scope: what the module is

go-hmrpc is a **Homematic** RPC library, not a generic XML-RPC library. Its
value is the behaviour the CCU daemons actually show on the wire, which a
generic library does not know: BIN-RPC framing, the Latin-1/UTF-8 split
between XML-RPC and JSON-RPC, the CCU fault codes (DutyCycle,
TransmissionPending, …), `system.multicall`, lost-reply semantics, and the
callback method set the CCU pushes. The module carries all of it, for every
interface process the CCU exposes over RPC (HmIP-RF, BidCos-RF, BidCos-Wired,
HmIP-Wired, VirtualDevices, CUxD), for Homegear, and for an openccu-lite box.

### Package layout

| Package | Content | Origin |
| --- | --- | --- |
| `hmrpc` (root) | error model (sentinels, `Fault`, transport context), `Observer`, the method catalogue | `pkg/hmerr` (transport subset), `pkg/interfaces/observer.go` |
| `value` | the shared value model of XML-RPC and BIN-RPC | today inside `xmlrpc` |
| `xmlrpc` | codec, client, server handler and mux | `client/transport/xmlrpc` |
| `binrpc` | codec, client, server | `client/transport/binrpc` |
| `jsonrpc` | CCU JSON-RPC client: session login, renewal, logout, method table | `client/transport/jsonrpc` |
| `callback` | the typed callback interface (`event`, `newDevices`, `deleteDevices`, `updateDevice`, `replaceDevice`, `readdedDevice`, `listDevices`, `error`, `system.listMethods`, `system.multicall`), served over XML-RPC and BIN-RPC | protocol part of `central/rpcserver` |
| `occulited` | openccu-lite HTTP API client, event and metadata streams, pairing code | `client/transport/occulited`, `internal/pairingcode` |
| `hmrpctest` | test doubles, the golden-fixture loader, the conformance suite | new |

Each package is importable alone. Consumers compile only what they import, so
one module costs nothing over several. They share the error model and the
observer, and they are released together. A split (for example `occulited`
into its own module) is reconsidered only when the release cadences visibly
diverge.

### What stays in Loom

- **Routing.** The `/RPC2/<central_name>` path, routing by `interface_id`,
  central-name validation and multi-CCU dispatch (ADR 0002). The module's
  server takes one `callback.Handler`; Loom's `rpcserver` becomes the mux that
  picks the central and calls it.
- **Policy.** *Which* call is retried, when a breaker opens, how a lost reply
  is reported to the operator. The module publishes the protocol fact (which
  methods are idempotent after a lost reply) as data; Loom decides.
- **Construction.** TLS, proxy and timeouts: the module takes a `*http.Client`
  or a dialer. `internal/httpx` stays in Loom.
- Everything above the wire: `InterfaceClient`, the backends, the ReGa script
  runner, the south profiles, `lite.go`, `auth/occulitebox`.

### The error model moves, and Loom keeps its names

The module defines the sentinels and the error context
(protocol, method, host, interface). `pkg/hmerr` re-exports them
(`var ErrNoConnection = hmrpc.ErrNoConnection`, `type XMLRPCFault = hmrpc.Fault`).
Every existing `errors.Is` / `errors.As` in Loom keeps working without an
edit, and no translation layer cuts the context off. Domain sentinels stay in
`hmerr`.

### Licence

The module is MIT. Every line moved into it was written by the owner; the
repository history has no other human author. The moved files take the MIT
header from the module and keep no Apache header. Loom stays Apache-2.0; an
MIT dependency is within the licence policy in `CLAUDE.md`.

Apache-2.0 was weighed and not chosen. ADR 0085 moved Loom to Apache-2.0 for
the patent grant of its §3, because Loom carries Matter code in a protocol
standardised by a consortium with patent pools. That reason does not reach
this module: it contains no Matter code, and the §3 grant covers only the
contributors' own patents. It would not cover a patent of the vendor whose
protocol the module implements. What decides is the family the module joins:
its consumers and neighbours are MIT (godevccu, go-mqtt, go-openccu-data and
the Python reference aiohomematic), and MIT is the licence a third party
adopts without review. Contributions come under the DCO, as in go-mqtt.
Should the module ever carry patent-relevant code from a contributor other
than the owner, a relicence to Apache-2.0 is the path ADR 0085 already walked.

### Provenance: every fact has a witness

The module's claims about CCU behaviour are only as good as their sources, and
for the closed parts of the firmware the source must be checkable from the
outside. The rule from Loom's `CLAUDE.md` ("Citing the CCU firmware") applies
unchanged and is enforced in the module by the same two guards
(`closed_firmware_citation_test.go` and the doc-purity rules, ported):

- Open firmware parts are cited as `path:line` in OpenCCU-Base (rfd, hs485d,
  libhsscomm, the WebUI's JSON-RPC API).
- A fact about a closed component is stated as **behaviour**, and it enters
  the module only together with a **witness** a reader can rerun: a golden
  wire fixture captured from a real CCU, a fault observed on the wire, a log
  line, or a test against the live CCU.
- No internal class or method names, offsets or tool output of a closed
  component appear anywhere in the repository: code, comments, docs, issues,
  pull requests, commit messages. How a behaviour was first understood is not
  part of the repository; the witness is.

### Test strategy

The target is that a defect in a wire protocol is found by go-hmrpc's own
suite, never first through a Loom domain symptom.

1. **Port everything that exists.** The 625 tests and 8 fuzz targets of the
   five Loom packages, and godevccu's protocol tests where they cover a case
   Loom's do not. A Loom test file is deleted only in the slice whose module
   release carries its replacement; the slice's pull request lists the mapping.
   The 79 test files outside the packages stay in Loom; they test Loom's use
   of the transports.
2. **Golden wire fixtures are the oracle.** If the client and the simulator
   share a codec, a round trip cannot see a symmetric defect: encoder and
   decoder are wrong in the same way and the test stays green. So the
   authority is a corpus of request/response byte captures from a real CCU
   (read calls only, recorded by a capture proxy in `cmd/hmrpc-capture`,
   anonymised: serials, addresses, names), and from Homegear, CUxD and an
   openccu-lite box. Every decoder is tested against it byte for byte; every
   encoder must reproduce it.
3. **Fuzzing** for every decoder (XML-RPC, BIN-RPC, JSON-RPC answers, the SSE
   stream), with a checked-in corpus seeded from the fixtures, a 10-second
   smoke per target in CI and a long run on demand (`make fuzz`), as in
   go-mqtt.
4. **Table tests per fault code and per HTTP status** — every code the
   catalogue names, with its mapped sentinel.
5. **Failure injection**: truncated frames, slow and reset connections,
   oversized responses, nesting limits, context cancellation in every phase,
   lost replies.
6. **Concurrency**: `-race` on the whole suite, goroutine-leak checks around
   every client and server lifecycle.
7. **Conformance suite** (`hmrpctest/conformance`): one suite, three targets —
   the module's own server, godevccu (in godevccu's CI), and a live CCU
   (opt-in through environment variables, read calls only; a write case runs
   only with an explicitly named device, the rule of Loom's `CLAUDE.md`).
8. **Coverage gate** of 90 % per package (`make cover-check`, as in go-mqtt).
9. **Guards bite.** Every regression guard comes with its bite proof:
   production line removed, test red with its message, restored.

The module's CI does not depend on godevccu. godevccu will depend on go-hmrpc,
and a test-time dependency back would close a cycle. Interop with godevccu is
exercised in godevccu's and Loom's CI.

### Method catalogue

`hmrpc` carries a catalogue of every method of the RPC interfaces: name,
parameters, return shape, which interface process serves it, whether it
writes, whether it is idempotent after a lost reply, and its source (an
OpenCCU-Base `path:line` or a witness). The catalogue drives typed client
methods, the documentation and a test that every catalogued method has a
fixture or a stated reason for its absence. Loom's current calls are its
first rows; the rest are filled from the sources until the catalogue is
complete.

### Repository setup

The repository mirrors go-mqtt, which already carries the family's shape, and
takes the contribution rules from Loom:

- **Files**: `LICENSE` (MIT), `README.md`, `CHANGELOG.md` (Keep a Changelog),
  `CLAUDE.md`, `AI_POLICY.md`, `MIGRATION.md`, `.golangci.yaml` (v2),
  `.githooks/pre-commit`, `.claude/agents/` (`guard`, `hunt`, `impl`,
  `sweep`), and the `.github/` set: `FUNDING.yml`, `SPONSORING.md`,
  `dependabot.yml`, workflows `ci`, `codeql`, `dependabot-auto-merge`,
  `release-on-tag`.
- **Make targets** as in go-mqtt: `setup`, `hooks`, `test`, `test-cover`,
  `vet`, `fmt`, `fmt-check`, `lint`, `vuln`, `tidy`, `check`, `fuzz-smoke`,
  `fuzz`, `cover-check`; plus `conformance-live` for the opt-in CCU run.
- **CI jobs**: lint (vet, gofumpt, golangci-lint), test matrix with `-race`,
  fuzz smoke, coverage gate, govulncheck, CodeQL.
- **From Loom**: DCO sign-off, conventional commits, protected `main`, the
  doc-purity and markdown-link guards, the closed-firmware citation guard.
- **Dependencies**: standard library only. A third-party dependency needs a
  decision.
- No CGo; the minimum Go version follows Loom's.

### Developer documentation

The module documents what a developer needs to implement against a CCU, not
only its own API:

- `docs/architecture.md`: package map, layering, what the module deliberately
  leaves to its consumers.
- One reference per protocol: `docs/xmlrpc.md` (including the CCU's
  deviations from the XML-RPC specification), `docs/binrpc.md` (frame and
  type layout byte by byte), `docs/jsonrpc.md` (session lifecycle, method
  table), `docs/callback.md` (the `init` → `listDevices` → `newDevices` →
  `event` sequence, re-init on reconnect, `system.multicall`),
  `docs/occulited.md`.
- `docs/errors.md`: every fault code, its meaning and its sentinel.
- `docs/methods.md`, generated from the catalogue.
- `docs/testing.md`: how to capture a fixture, anonymise it, and run the
  conformance suite against one's own CCU.
- `docs/provenance.md`: the citation rule above.
- Runnable godoc examples (`example_test.go`) for each client and server.

### Cut plan

Each slice is one pull request in go-hmrpc and, where Loom changes, one in
Loom that pins the released version. Versions stay `v0.x` until slice 9.

| # | Slice | go-hmrpc | Loom |
| --- | --- | --- | --- |
| 0 | Bootstrap | repository set up as above, CI green on an empty module, guards with bite proof | this ADR accepted |
| 1 | Error model and observer | `hmrpc` sentinels, `Fault`, context, `Observer`; `value` package | `hmerr` and `pkg/interfaces` re-export; no behaviour change |
| 2 | XML-RPC and BIN-RPC | codecs, clients, tests, fuzz targets | imports switch; ported tests deleted against the mapping |
| 3 | JSON-RPC | client, session handling, method table, idempotency data | `jsonrpc` callers and `reliability` read the module's table |
| 4 | Callback servers | `callback.Handler`, XML-RPC and BIN-RPC servers | `rpcserver` keeps only routing |
| 5 | openccu-lite | `occulited` with the pairing code | `lite.go`, `auth/occulitebox` and pairing import the module |
| 6 | Fixtures and conformance | `cmd/hmrpc-capture`, the golden corpus, `hmrpctest/conformance` | — |
| 7 | Completeness | the full method catalogue with fixtures, typed methods beyond Loom's use, documentation complete | — |
| 8 | godevccu | — (handed over as a godevccu issue) | — |
| 9 | v1.0.0 | API frozen once Loom and godevccu both consume it | pin `v1` |

Slice 6 comes before slice 8 on purpose. godevccu gives up its own codecs
only once the golden fixtures replace the independence that two
implementations gave by accident.

## Is this the best architecture?

**Better than the comparison targets.** aiohomematic keeps its transports in
`aiohomematic/client/`, tied to its central and its asyncio runtime; nobody
uses them without the whole library. The CCU's own WebUI is a consumer, not a
library. go-hmrpc is a library with a stated conformance target: a complete
method catalogue with a source for every row, and a fixture corpus that
anyone can rerun against their own CCU. No reference implementation offers
that.

**Better than before.** The two copies of each codec become one. The
protocol gets its own test suite, measured against real wire captures instead
of against itself. The licence stops blocking reuse. Loom's south side shrinks
to what is Loom's: routing, policy and the domain.

**The right cut.** The line runs where the coupling is already narrow (errors,
observer, HTTP client, retry data) and where the code does not read the model.
Routing and policy stay with the consumer, because they encode Loom's
multi-CCU and operator decisions; another consumer makes different ones. ReGa
stays in Loom because its scripts carry domain knowledge (open question 1).
The paramset metadata stays in `go-openccu-data`; go-hmrpc transports values
and does not interpret them.

## Alternatives considered

- **Export from Loom's `pkg/`.** Rejected: Apache-2.0 instead of MIT, and
  importing a package pulls Loom's whole module graph into the consumer's
  `go.sum`.
- **A generic XML-RPC library plus a Homematic layer.** Rejected: BIN-RPC has
  no generic counterpart, and the CCU's deviations are the hard part. A
  generic library would push them back into every consumer.
- **Separate modules per protocol.** Rejected for now: they share the error
  model, the value model and the observer, and they release together.
  Packages give the same import granularity.
- **Move the code into godevccu and import it from there.** Rejected: the
  simulator would become the authority on the protocol it simulates.

## Consequences

- A transport fix now takes two repositories: a module release, then a
  version bump in Loom with its CHANGELOG entry (the dependency rule). This
  is the cost ADR 0050 accepted for go-mqtt.
- Loom gets a new direct dependency, `sukramj.dev/go-hmrpc`, MIT, no CGo,
  pinned exactly.
- `pkg/hmerr` and `pkg/interfaces` become partly re-exports. Their public
  names stay.
- godevccu loses its protocol packages in slice 8 and gains the conformance
  suite.
- The CCU fixture corpus becomes a maintained artefact. A firmware update
  that changes wire behaviour shows up as a fixture diff.

## Open questions

1. **ReGa script runner.** It runs over JSON-RPC but carries Loom's scripts.
   One option is a generic `rega` runner in the module, with the scripts
   staying in Loom. Decided in slice 3.
2. **Homegear depth.** Loom treats Homegear as post-0.1.0. The catalogue
   records Homegear rows; how far its typed methods go is decided in slice 7.
3. **Live fixture capture.** Read calls are free under Loom's rules. Write
   fixtures need a named device per capture session.
