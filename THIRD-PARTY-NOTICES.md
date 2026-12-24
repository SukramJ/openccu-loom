# Third-Party Notices

OpenCCU-Loom is licensed under the Apache License 2.0 (see [`LICENSE`](./LICENSE)
and [`NOTICE`](./NOTICE); 0.91.0 and earlier were MIT). It is built on the
prior art of several other projects — it is a Go port of `aiohomematic` for the
CCU side and a semantic port of `matter.js` for the Matter side, and it learns
from a handful of further reference implementations. None of their source is
copied verbatim into the OpenCCU-Loom tree; the Go and Svelte code is written
from scratch and cites the upstream file + function it mirrors in a file-top or
inline comment so the lineage stays auditable.

This file records the upstream projects, their licenses, and the verbatim
copyright notices they carry, so that the people behind them are credited and
the license obligations travel with any redistribution. Two further notices
cover content that actually ships inside the binary:

- Embedded CCU metadata (eQ-3 HomeMatic Software License) →
  [the go-openccu-data module's `NOTICE.md`](https://github.com/SukramJ/go-openccu-data/blob/main/NOTICE.md)
  and [ADR 0003](./docs/adr/0003-embed-occu-extracts.md).
- The narrative credits / acknowledgements →
  [`docs/attribution.md`](./docs/attribution.md).

Full license texts referenced below live under [`licenses/`](./licenses/):
[`MIT.txt`](./licenses/MIT.txt), [`Apache-2.0.txt`](./licenses/Apache-2.0.txt),
[`LICENSE-filippo.io-nistec.txt`](./licenses/LICENSE-filippo.io-nistec.txt) and
the licences of what go-fabric is in part derived from
([thingfabric.dev/go-fabric](#thingfabricdevgo-fabric--apache-20)), alongside
the reproduced upstream
[`NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt),
[`NOTICE-connectedhomeip.txt`](./licenses/NOTICE-connectedhomeip.txt) and
[`NOTICE-go-fabric.txt`](./licenses/NOTICE-go-fabric.txt).

---

## Reference projects (prior art the port is built on)

### aiohomematic — MIT

The reference implementation this project is a Go port of: transports, devices,
paramsets, custom-DP composition, enumerations, the device-profile catalogue.

- Source: <https://github.com/SukramJ/aiohomematic>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2021-2026 SukramJ, Daniel Perna
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### aiohomematic-config — MIT

Reference for the configuration-panel logic ported into `internal/configui`:
form schemas, parameter grouping, label resolution, preset selection.

- Source: <https://github.com/SukramJ/aiohomematic-config>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2021-2026 SukramJ, Daniel Perna
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### pydevccu — MIT

The Python HomeMatic CCU simulator that `godevccu` (the in-process test
simulator used by `tests/integration/`) is a pure-Go port of.

- Source: <https://github.com/danielperna84/pydevccu>
- Authors (verbatim from upstream `pyproject.toml`): Daniel Perna, SukramJ
- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### godevccu — MIT

Pure-Go HomeMatic CCU simulator, consumed as a regular Go module dependency
for the integration tests.

- Source: <https://github.com/SukramJ/godevccu>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2026 SukramJ
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### openccu-data — MIT

Single source of truth for the HomeMatic CCU metadata extracts consumed by the
ecosystem. The *curated* MIT-licensed files (alias table, translation
overrides) ship in the binary; the eQ-3-derived extracts are governed
separately — see [the go-openccu-data module's `NOTICE.md`](https://github.com/SukramJ/go-openccu-data/blob/main/NOTICE.md).

- Source: <https://github.com/SukramJ/openccu-data>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2026 SukramJ
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### homematicip-local-frontend — MIT

Reference for the Config-UI interaction patterns (session-based MASTER editing,
undo/redo, dirty tracking, preset selection) re-implemented in the Svelte SPA.

- Source: <https://github.com/SukramJ/homematicip-local-frontend>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2026 SukramJ
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### matter.js — Apache-2.0

The Matter-side gold standard. Everything under `internal/north/matter/` is a
semantic port of matter.js HEAD: cluster IDs, revisions, attribute IDs,
constraints, defaults, and wire shape are mirrored from it. 170+ Go files cite
the matter.js `path:function` they mirror.

- Source: <https://github.com/matter-js/matter.js>
- Copyright: Copyright 2022-2026 Matter.js Authors (`LICENSE:189`).
  The project began under the Connectivity Standards Alliance organisation
  (`project-chip`, which still redirects) and now lives in its own
  `matter-js` organisation, self-described as an unofficial implementation
  of the Matter protocol. It is not a CSA project and is not certified.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).
- Upstream `NOTICE`, reproduced verbatim as required by its own final line:
  [`licenses/NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt).
- No matter.js source code is reproduced verbatim. What does ship inside every
  binary is the parity schema snapshot — the matter.js element model extracted
  from HEAD. Since the Matter wire stack moved out in 0.74.0 it is embedded by
  the [go-fabric](https://github.com/thingfabric/go-fabric) module rather than by
  this repository: `parity/schema.json` (3,893,121 bytes at v0.47.0), embedded by the
  `//go:embed` in go-fabric's `parity/parity.go` and reaching every binary
  built here through the module dependency in `go.mod`.
  The master copy it is kept in sync with stays in this repository, at
  `notes/parity/matter/matter-schema-snapshot.json`, because the licence pin
  travels with it; the two are byte-identical (verified 2026-12-24).

### home-assistant-matter-bridge — Apache-2.0

Supplementary reference for end-to-end bridge composition (Aggregator + bridged
devices). Not a gold standard — carries Home-Assistant-specific shims — but read
when wiring the bridge.

- Source: <https://github.com/SukramJ/home-assistant-matter-bridge>, a fork of
  <https://github.com/t0bst4r/home-assistant-matter-hub> (both archived).
- Copyright: © t0bst4r and the home-assistant-matter-hub contributors;
  fork modifications © SukramJ.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).

### Home Assistant Frontend — Apache-2.0

Visual + structural reference for the `assets/ui/src/lib/control/` primitive set
and the card-feature pattern. Each mirroring Svelte file names the HA file it
mirrors at the top; no Lit/TypeScript is reproduced verbatim. The specific files
read are catalogued in [`docs/attribution.md`](./docs/attribution.md).

- Source: <https://github.com/home-assistant/frontend>
- Copyright: © Home Assistant / Open Home Foundation contributors.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).

### eQ-3 OCCU — HomeMatic Software License (non-commercial)

Used as a factual API-inventory source for CCU `CONTROL` attribute names. No
OCCU software (ReGa code, `.fn` files, images) is reproduced. The CCU data
archives that *do* ship in the binary are addressed by
[the go-openccu-data module's `NOTICE.md`](https://github.com/SukramJ/go-openccu-data/blob/main/NOTICE.md) and
[ADR 0003](./docs/adr/0003-embed-occu-extracts.md).

- Source: <https://github.com/eq-3/occu>
- License: eQ-3 HomeMatic Software License — free for private, non-commercial
  use; commercial redistribution requires written permission from eQ-3 AG.

"Homematic" and "HomematicIP" are trademarks of eQ-3 AG. OpenCCU-Loom is not
affiliated with or endorsed by eQ-3.

---

## Go module dependencies

The Go dependency graph is entirely permissive (MIT / BSD-2/3-Clause /
Apache-2.0); there is no copyleft (GPL / LGPL / MPL / AGPL) dependency. See
[ADR 0085](./docs/adr/0085-apache-2-and-the-cla.md) for the licensing decision
(ADR 0001 for the MIT years). The
direct dependencies declared in [`go.mod`](./go.mod) include:

| Module | License (family) |
| --- | --- |
| `filippo.io/nistec` | BSD-3-Clause |
| `thingfabric.dev/go-fabric` | MIT up to v0.4.0; Apache-2.0 from v0.5.0 — its `NOTICE` applies, see [below](#thingfabricdevgo-fabric--apache-20) |
| `thingfabric.dev/go-fabric-ui` | Apache-2.0 — the node page family's HTTP handlers (`fabricui`), mounted under `/api/v1/node`; the module also carries its built standalone bundle, which this daemon does not serve |
| `sukramj.dev/go-hamqtt` | MIT |
| `sukramj.dev/go-ha-catalog` | MIT |
| `sukramj.dev/godevccu` | MIT |
| `github.com/getkin/kin-openapi` | MIT |
| `github.com/go-chi/chi/v5` | MIT |
| `github.com/google/uuid` | BSD-3-Clause |
| `github.com/grandcat/zeroconf` | MIT |
| `github.com/lmittmann/tint` | MIT |
| `github.com/mattn/go-isatty` | MIT |
| `github.com/miekg/dns` | BSD-3-Clause |
| `github.com/mochi-mqtt/server/v2` | MIT |
| `github.com/modelcontextprotocol/go-sdk` | MIT |
| `github.com/pressly/goose/v3` | MIT |
| `github.com/sasha-s/go-deadlock` | Apache-2.0 |
| `go.uber.org/goleak` | MIT |
| `golang.org/x/*` | BSD-3-Clause |
| `gopkg.in/yaml.v3` | MIT / Apache-2.0 |
| `modernc.org/sqlite` | BSD-3-Clause |

This table covers the direct requirements; the full transitive set (including
the indirect dependencies in `go.mod`) is permissive on the same basis. To
regenerate an exhaustive, machine-verified list, run a tool such as
`go-licenses report ./...` against the module graph.

Two of these carry a per-module notice obligation and are therefore recorded
in full below.

### thingfabric.dev/go-fabric — Apache-2.0

The Matter stack, linked into the binary. Its `NOTICE`, reproduced in
[`licenses/NOTICE-go-fabric.txt`](./licenses/NOTICE-go-fabric.txt), names the
projects it is in part derived from; the module's own `THIRD-PARTY-NOTICES.md`
lists the files.

- matter.js, connectedhomeip and matterjs-server, Apache-2.0: the first two
  have a `NOTICE` of their own, reproduced in
  [`licenses/NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt) and
  [`licenses/NOTICE-connectedhomeip.txt`](./licenses/NOTICE-connectedhomeip.txt).
- zigbee-herdsman-converters, Copyright (c) 2018 Koen Kanters, MIT:
  [`licenses/LICENSE-zigbee-herdsman-converters.txt`](./licenses/LICENSE-zigbee-herdsman-converters.txt).
- cie-rgb-converter, Copyright (c) 2017 www.usolved.net, MIT:
  [`licenses/LICENSE-cie-rgb-converter.txt`](./licenses/LICENSE-cie-rgb-converter.txt).
- grandcat/zeroconf, Copyright (c) 2016 Stefan Smarzly, Copyright (c) 2014
  Oleksandr Lobunets, MIT:
  [`licenses/LICENSE-grandcat-zeroconf.txt`](./licenses/LICENSE-grandcat-zeroconf.txt).

### filippo.io/nistec — BSD-3-Clause

An exported build of the standard library's internal NIST P-curve
implementation. Linked into the binary and used for the P-256 point arithmetic
of the Matter SPAKE2+ handshake
(`internal/north/matter/secure/spake2/spake2.go`); the stdlib exposes no
public API for the operations that handshake needs.

- Source: <https://filippo.io/nistec>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright 2009 The Go Authors.
  ```

- License: BSD-3-Clause — the upstream text is reproduced at
  [`licenses/LICENSE-filippo.io-nistec.txt`](./licenses/LICENSE-filippo.io-nistec.txt),
  and its third clause names Google LLC and its contributors.

---

## SPA npm dependencies bundled into the binary

The Svelte SPA under [`assets/ui/`](./assets/ui/) is built by Vite and
embedded into the binary, so the npm packages its bundle compiles in are
redistributed with it. Their licenses are permissive (MIT / ISC /
Apache-2.0). The packages below are listed because they came in with the
Matter pages; the exact versions are pinned in
[`assets/ui/package-lock.json`](./assets/ui/package-lock.json).

| Package | License (family) |
| --- | --- |
| `@thingfabric/fabric-ui` | Apache-2.0 — the Matter node pages (status, pairing, fabrics, selection, endpoints and the endpoint page, surface, diagnostics), their UI kit, the `--ha-*` design tokens and the theme helpers; shipped as Svelte / TypeScript sources and compiled by the SPA build |
| `@lucide/svelte` | ISC — `@thingfabric/fabric-ui` pins its own copy alongside the SPA's |
| `clsx` | MIT |
| `qrcode` | MIT — draws the pairing QR code |
| `tailwind-merge` | MIT |

- `@thingfabric/fabric-ui` source: <https://github.com/thingfabric/go-fabric-ui>
  (`ui/`), Copyright 2026 The go-fabric-ui Authors; license text at
  [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt). It has portions of
  other projects; the package's own `THIRD-PARTY-NOTICES.md` lists the files:
  - matter.js, Copyright 2022-2026 Matter.js Authors (its notice:
    [`licenses/NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt)),
    matterjs-server, Copyright 2025-2026 Open Home Foundation, Home Assistant
    frontend, Copyright The Home Assistant Authors, and
    [home-assistant-matter-hub](https://github.com/RiDDiX/home-assistant-matter-hub)
    (its licence file names no holder), all Apache-2.0. The Go module has
    portions of the first two as well.
  - shadcn/ui, Copyright 2023 shadcn, MIT:
    [`licenses/LICENSE-shadcn-ui.txt`](./licenses/LICENSE-shadcn-ui.txt).
  - qrcode, Copyright 2012 Ryan Day, MIT:
    [`licenses/LICENSE-qrcode.txt`](./licenses/LICENSE-qrcode.txt).
  - Tailwind CSS, Copyright Tailwind Labs, Inc., MIT:
    [`licenses/LICENSE-tailwindcss.txt`](./licenses/LICENSE-tailwindcss.txt).
- The MIT texts are covered by [`licenses/MIT.txt`](./licenses/MIT.txt); the
  ISC license of `@lucide/svelte` travels in its package's `LICENSE` file.
