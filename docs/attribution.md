# Credits

OpenCCU-Loom is licensed under the Apache License 2.0 (see
[`LICENSE`](https://github.com/SukramJ/openccu-loom/blob/main/LICENSE)
and [`NOTICE`](https://github.com/SukramJ/openccu-loom/blob/main/NOTICE);
0.91.0 and earlier were MIT).
This page records the external projects we have read and learned from,
and credits the people and licences behind them. OpenCCU-Loom as a whole
is a semantic port of aiohomematic; that is stated here and in the notices,
not in the single files. A file with portions of another project names it in
the second line of its head, except the JSON file
`notes/parity/matter/matter-schema-snapshot.json`, which has no head, and the
[list of these works](https://github.com/SukramJ/openccu-loom/blob/main/THIRD-PARTY-NOTICES.md#works-with-portions-in-this-tree)
gives source, copyright, licence and files.

The license obligations and verbatim copyright notices for every upstream
project live in
[`THIRD-PARTY-NOTICES.md`](https://github.com/SukramJ/openccu-loom/blob/main/THIRD-PARTY-NOTICES.md);
full license texts are under
[`licenses/`](https://github.com/SukramJ/openccu-loom/blob/main/licenses),
those of the Go modules and npm packages in the binaries in
[`THIRD-PARTY-LICENSES.txt`](https://github.com/SukramJ/openccu-loom/blob/main/licenses/THIRD-PARTY-LICENSES.txt).
This page is the narrative companion to that
machine-oriented list.

## aiohomematic — MIT

- Source: <https://github.com/SukramJ/aiohomematic> (local mirror
  `../aiohomematic/`)
- Copyright (c) 2021-2026 SukramJ, Daniel Perna. Thanks to **Daniel Perna**
  for his part in aiohomematic.
- Used as: the reference implementation OpenCCU-Loom as a whole is a semantic port of —
  transports, devices, paramsets, custom-DP composition, enumerations and
  their string values, interface classification, paramset normalization and
  patches, and the device-profile registration shape. The device-profile
  catalogue was *derived* from the aiohomematic registry and, since
  [ADR 0063](adr/0063-self-maintained-device-profiles.md), is maintained in
  this repository rather than regenerated.

Compliance: MIT, compatible with OpenCCU-Loom's Apache-2.0. One ReGa script
(`fetch_all_device_data.fn`, below its head), the funding and sponsoring files
and the lock workflow under `.github/` are taken over as they are; the rules of
the documentation's `extra.css` are the same. aiohomematic is the reference for
the CCU side of the project (see CLAUDE.md §"References").

## aiohomematic-config — MIT

- Source: <https://github.com/SukramJ/aiohomematic-config> (local mirror
  `../aiohomematic-config/`)
- Copyright (c) 2026 SukramJ.
- Used as: reference for the configuration-panel logic ported into
  `internal/configui` — form schemas, parameter grouping, label resolution,
  visibility filters, preset selection.

Compliance: MIT. Same provenance rules as aiohomematic above.

## pydevccu / godevccu — MIT

- Sources: <https://github.com/SukramJ/pydevccu> (Copyright (c) 2019-2026
  Daniel Perna, SukramJ and the pydevccu contributors) and the Go port
  <https://github.com/SukramJ/godevccu> (Copyright (c) 2026 SukramJ), consumed as a regular module
  dependency for the integration tests.
- Used as: the in-process HomeMatic CCU simulator that the hermetic
  `tests/integration/` suite runs against — `godevccu` started as a pure-Go
  port of `pydevccu` (retired) and is maintained on its own, so no Python
  toolchain is needed.

Compliance: both MIT.

## Home Assistant Frontend — Apache-2.0

- Source: <https://github.com/home-assistant/frontend> (local mirror
  `../frontend/`)
- Used as: visual + structural reference for the `assets/ui/src/lib/control/`
  primitive set (`ControlSlider`, `ControlButton`, `ControlButtonGroup`,
  `ControlNumberButtons`, `ControlTile`, `ControlTileIcon`,
  `ControlTileInfo`) and the feature-stack pattern under
  `card-features/`.
- Specifically referenced:
  - `frontend/src/components/ha-control-slider.ts` — slider thickness,
    track structure, gradient fill, keyboard a11y
  - `frontend/src/components/ha-control-button.ts` — pill button shape
    and the background-opacity active/inactive treatment
  - `frontend/src/components/ha-control-button-group.ts` — segmented
    button container, 12 px spacing, 40 px thickness
  - `frontend/src/components/ha-control-circular-slider.ts` — arc-based
    target-value selector for thermostats
  - `frontend/src/components/tile/ha-tile-icon.ts` and siblings —
    `--tile-color`-driven state colouring
  - `frontend/src/panels/lovelace/cards/hui-tile-card.ts` — tile-card
    layout: hero icon + info + features stack
  - `frontend/src/panels/lovelace/card-features/hui-*-card-feature.ts`
    — per-slot interaction surfaces (toggle, numeric input, target
    temperature, HVAC modes, preset modes, cover open/close, lock
    commands, light color temp, etc.)
  - `frontend/src/resources/theme/color/color.globals.ts` — the
    `--state-*-color` token namespace (state-coloured tiles)
  - `frontend/src/common/entity/state_color.ts` and
    `state_active.ts` — the entity→state→CSS variable mapping logic

Compliance: Apache-2.0, as OpenCCU-Loom; copyright The Home Assistant Authors,
as its `pyproject.toml` names them. The primitives are Svelte 5 and
Tailwind 4 components; those that mirror an HA file say so in a comment, and
those with portions of one have its notice in their head.

## Home Assistant — Apache-2.0

- Source: <https://github.com/home-assistant/core> (local mirror `../core/`)
- Used as: the reference for what the MQTT plane announces — the states of the
  alarm control panel, device classes, state classes — and for how Home
  Assistant reads it.

Compliance: Apache-2.0, as OpenCCU-Loom; copyright The Home Assistant Authors,
as its `pyproject.toml` names them. The files with portions of it have its
notice in their head.

## Alarmo — Apache-2.0

- Source: <https://github.com/nielsfaber/alarmo>
- Used as: the model for the options of an alarm sensor.

Compliance: Apache-2.0, as OpenCCU-Loom; its `LICENSE` names no holder. The
file with a portion of it has its notice in its head.

## EQ-3 OCCU — HMSL

- Source: <https://github.com/eq-3/occu> (local mirror `../occu/`)
- Used as: factual API-inventory source for the CCU `CONTROL` attribute.
  The 84 family names and their slot suffixes are interface metadata
  the CCU XML-RPC API speaks; `notes/reference/control-inventory.md` lists
  them.
- Specifically: `occu/firmware/rftypes/*.xml` (`grep`ed for `control="…"`
  attributes) and the existence of `occu/WebUI/www/rega/esp/controls/*.fn`
  filenames as a hint of which families have a per-family rendering
  template upstream.

Compliance: we do not reproduce any
software of this repository (no ReGa code, no `.fn` files, no images) in
OpenCCU-Loom; what files here have of the WebUI is from OpenCCU-Base, below.
The CCU data archives that DO ship in the
binary are addressed separately by ADR 0003 and the `NOTICE.md` of the
`sukramj.dev/go-openccu-data` module they come from.

## OpenCCU-Base, `src/webui` — Apache-2.0

- Source: <https://github.com/OpenCCU/OpenCCU-Base>, the directory `src/webui`,
  which its `licenses/licenses.md` places under the Apache License 2.0; it names
  no copyright holder.
- Used as: the reference for what the CCU's own web interface shows and writes —
  labels, preset lists, the weekly program, the teach-in code and the steps of
  its ReGa scripts.

Compliance: Apache-2.0, as OpenCCU-Loom. The files with portions of it have its
notice in their head.

## homematicip-local-frontend — MIT

- Source: <https://github.com/SukramJ/homematicip-local-frontend> (local
  mirror `../homematicip-local-frontend/`)
- Used as: structural reference for the HA-panel-context (how an
  in-HA-panel SPA composes its tiles, how it pulls entity state via
  the WS API).

Compliance: MIT; OpenCCU-Loom is under Apache-2.0.

## matter.js — Apache-2.0

- Source: <https://github.com/matter-js/matter.js> (local mirror
  `../matter.js/`)
- Copyright: Copyright 2022-2026 Matter.js Authors. The project started under
  the Connectivity Standards Alliance organisation (`project-chip`, which
  still redirects) and now lives in its own `matter-js` organisation. It is
  not a CSA project and is not certified by the Alliance.
- Used as: the gold standard for the entire Matter side. The Matter stack is
  not part of this repository — it lives in the
  [go-fabric](https://github.com/thingfabric/go-fabric) module, which OpenCCU-Loom
  embeds as a library, and which is a semantic port of matter.js HEAD: cluster
  IDs, revisions, attribute IDs, constraints, defaults and wire shape are
  mirrored from it, and its Go files cite the matter.js path they mirror. The host side that stays here
  (`internal/north/matteradapter/`, `internal/store/matterendpoint/`, the
  per-device projections under `internal/model/custom/`) mirrors matter.js
  only where it names a Matter constant. See CLAUDE.md §"matter.js HEAD is the
  Matter gold standard".

Compliance: Apache-2.0, as OpenCCU-Loom. The files here with portions of it
have its notice in their head. The Apache-2.0 license text is
kept at [`licenses/Apache-2.0.txt`](https://github.com/SukramJ/openccu-loom/blob/main/licenses/Apache-2.0.txt) and the
matter.js schema pin used for parity at
`notes/parity/matter/matter-schema-snapshot.json`.

## home-assistant-matter-bridge — Apache-2.0

- Source: <https://github.com/SukramJ/home-assistant-matter-bridge> (local
  mirror `../home-assistant-matter-bridge/`), a fork of
  [home-assistant-matter-hub](https://github.com/t0bst4r/home-assistant-matter-hub)
  by t0bst4r. Both repositories are archived.
- Its `LICENSE` names no copyright holder.
- Used as: a supplementary reference for end-to-end bridge composition
  (Aggregator + bridged devices). Not a gold standard — it carries
  Home-Assistant-specific shims — but useful when wiring the bridge.

Compliance: Apache-2.0, see [`licenses/Apache-2.0.txt`](https://github.com/SukramJ/openccu-loom/blob/main/licenses/Apache-2.0.txt).
No source is reproduced verbatim.

## Reverse direction

OpenCCU-Loom itself is licensed under the Apache License 2.0 (since
0.91.1; earlier releases stay MIT). Anyone reading this list to learn
from us is welcome to do the same — the LICENSE file applies.
