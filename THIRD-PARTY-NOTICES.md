# Third-Party Notices

OpenCCU-Loom is licensed under the Apache License 2.0 (see [`LICENSE`](./LICENSE)
and [`NOTICE`](./NOTICE); 0.91.0 and earlier were MIT). It is built on the
prior art of several other projects: as a whole it is a semantic port of
`aiohomematic`, its Matter side is a semantic port of `matter.js`, and it learns
from a handful of further reference implementations. The port of `aiohomematic`
is stated here and in [`NOTICE`](./NOTICE), not in the single files. A file with
portions of another project names it in the second line of its head, except
`notes/parity/matter/matter-schema-snapshot.json`, a JSON file, which has no
head; the works are listed under
[Works with portions in this tree](#works-with-portions-in-this-tree).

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
the licences of the
[works with portions in this tree](#works-with-portions-in-this-tree), the
reproduced upstream
[`NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt) and
[`NOTICE-connectedhomeip.txt`](./licenses/NOTICE-connectedhomeip.txt), and
[`THIRD-PARTY-LICENSES.txt`](./licenses/THIRD-PARTY-LICENSES.txt) with the texts
of every Go module and npm package in the binaries.

---

## Reference projects (prior art the port is built on)

### aiohomematic — MIT

The reference implementation OpenCCU-Loom as a whole is a semantic port of:
transports, devices, paramsets, custom-DP composition, enumerations, the
device-profile catalogue.

- Source: <https://github.com/SukramJ/aiohomematic>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2021-2026 SukramJ, Daniel Perna
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).
- Taken over as they are: `.github/FUNDING.yml`, `.github/SPONSORING.md`,
  `.github/workflows/lock.yml`, and, below its head,
  `internal/client/rega/scripts/fetch_all_device_data.fn`. The rules of
  `docs/stylesheets/extra.css` are its rules too.

### aiohomematic-config — MIT

Reference for the configuration-panel logic ported into `internal/configui`:
form schemas, parameter grouping, label resolution, preset selection.

- Source: <https://github.com/SukramJ/aiohomematic-config>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2026 SukramJ
  ```

- License: MIT — see [`licenses/MIT.txt`](./licenses/MIT.txt).

### pydevccu — MIT

The Python HomeMatic CCU simulator that `godevccu` (the in-process test
simulator used by `tests/integration/`) is a pure-Go port of.

- Source: <https://github.com/SukramJ/pydevccu>
- Copyright notice (verbatim from upstream `LICENSE`):

  ```
  Copyright (c) 2019-2026 Daniel Perna, SukramJ and the pydevccu contributors
  ```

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

The Matter-side gold standard. The Matter stack is the
[go-fabric](https://github.com/thingfabric/go-fabric) module, a semantic port of
matter.js HEAD: cluster IDs, revisions, attribute IDs, constraints, defaults, and
wire shape are mirrored from it. What this repository maps onto that stack
follows matter.js too, and the files that do cite it. The files with portions of
it are listed [below](#works-with-portions-in-this-tree).

- Source: <https://github.com/matter-js/matter.js>
- Copyright: Copyright 2022-2026 Matter.js Authors (`LICENSE:189`).
  The project began under the Connectivity Standards Alliance organisation
  (`project-chip`, which still redirects) and now lives in its own
  `matter-js` organisation, self-described as an unofficial implementation
  of the Matter protocol. It is not a CSA project and is not certified.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).
- Upstream `NOTICE`, reproduced verbatim as required by its own final line:
  [`licenses/NOTICE-matter.js.txt`](./licenses/NOTICE-matter.js.txt).
- What ships inside every binary is the parity schema snapshot — the matter.js
  element model extracted from HEAD. Since the Matter wire stack moved out in 0.74.0 it is embedded by
  the [go-fabric](https://github.com/thingfabric/go-fabric) module rather than by
  this repository: `parity/schema.json` (3,893,121 bytes at v0.48.0), embedded by the
  `//go:embed` in go-fabric's `parity/parity.go` and reaching every binary
  built here through the module dependency in `go.mod`.
  The master copy it is kept in sync with stays in this repository, at
  `notes/parity/matter/matter-schema-snapshot.json`, because the licence pin
  travels with it; the two are byte-identical (verified 2026-12-26).

### home-assistant-matter-bridge — Apache-2.0

Supplementary reference for end-to-end bridge composition (Aggregator + bridged
devices). Not a gold standard — carries Home-Assistant-specific shims — but read
when wiring the bridge.

- Source: <https://github.com/SukramJ/home-assistant-matter-bridge>, a fork of
  <https://github.com/t0bst4r/home-assistant-matter-hub> (both archived).
- Its `LICENSE` names no copyright holder.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).

### Home Assistant Frontend — Apache-2.0

Visual + structural reference for the `assets/ui/src/lib/control/` primitive set
and the card-feature pattern. The specific files read are catalogued in
[`docs/attribution.md`](./docs/attribution.md); the files with portions of it
are listed [below](#works-with-portions-in-this-tree).

- Source: <https://github.com/home-assistant/frontend>
- Copyright: The Home Assistant Authors, as its `pyproject.toml` names them; its
  `LICENSE.md` names no holder.
- License: Apache License 2.0 — see [`licenses/Apache-2.0.txt`](./licenses/Apache-2.0.txt).

### eQ-3 OCCU — HomeMatic Software License

Used as a factual API-inventory source for CCU `CONTROL` attribute names. No
software of this repository (ReGa code, `.fn` files, images) is reproduced; what
files here have of the WebUI is from [OpenCCU-Base](#openccu-base--apache-20).
The CCU data
archives that *do* ship in the binary are from OpenCCU-Base, under version 2.0 of
the license ([text](licenses/HMSL-2.0.txt), unchanged from its
`licenses/HMSL2.txt`);
[the go-openccu-data module's `NOTICE.md`](https://github.com/SukramJ/go-openccu-data/blob/main/NOTICE.md)
names the files, and [ADR 0003](./docs/adr/0003-embed-occu-extracts.md) has the
decision.

- Source: <https://github.com/eq-3/occu>
- License: eQ-3 HomeMatic Software License, the `LicenseDE.txt` of that
  repository.

"Homematic" and "HomematicIP" are trademarks of eQ-3 AG. OpenCCU-Loom is not
affiliated with or endorsed by eQ-3.

---

## Works with portions in this tree

These files name the work in the second line of their head (a ReGa script in
its third). `notes/parity/matter/matter-schema-snapshot.json` is a JSON file and
has no head; it is named here only. [`script/headercheck`](./script/headercheck/headercheck_test.go)
holds this list to the heads; the rules are in
[`notes/contributor/provenance.md`](./notes/contributor/provenance.md).

### matter.js — Apache-2.0

matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0
([text](LICENSE), [notice](licenses/NOTICE-matter.js.txt)).

- Source: <https://github.com/matter-js/matter.js>, its model at `effbe2151`.
- Copyright line of its `LICENSE`:

  ```
  Copyright 2022-2026 Matter.js Authors
  ```

- Portions: identifiers, features, conformances, constraints and behaviours its
  model and its servers define, as the values and cases of tests; and its data
  model as a file, the pinned copy of the snapshot go-fabric extracts.
- Files: `cmd/openccu-loom/daemon_matter_groups_test.go`,
  `cmd/openccu-loom/daemon_matter_nodelabel_test.go`,
  `cmd/openccu-loom/daemon_matter_window_cluster_wiring_test.go`,
  `internal/model/custom/climate/matter_test.go`,
  `internal/model/custom/climate/parity_matterjs_test.go`,
  `internal/model/custom/cover/cover_functions_test.go`,
  `internal/model/custom/cover/matter_closure_command_priority_test.go`,
  `internal/model/custom/cover/matter_debounce_test.go`,
  `internal/model/custom/cover/matter_target_position_test.go`,
  `internal/model/custom/cover/matter_test.go`,
  `internal/model/custom/cover/parity_matterjs_test.go`,
  `internal/model/custom/light/onoff_matterjs_parity_test.go`,
  `internal/model/custom/light/light_behavior_test.go`,
  `internal/model/custom/light/matter_color_temperature_test.go`,
  `internal/model/custom/light/matter_color_test.go`,
  `internal/model/custom/light/matter_dataversion_test.go`,
  `internal/model/custom/light/matter_level_options_test.go`,
  `internal/model/custom/light/matter_level_test.go`,
  `internal/model/custom/light/matter_test.go`,
  `internal/model/custom/light/matter_timed_onoff_test.go`,
  `internal/model/custom/light/matter_timed_onoff_wire_test.go`,
  `internal/model/custom/light/parity_matterjs_test.go`,
  `internal/model/custom/lock/matter_dataversion_test.go`,
  `internal/model/custom/lock/matter_test.go`,
  `internal/model/custom/lock/parity_matterjs_test.go`,
  `internal/model/custom/siren/matter_intrusion_test.go`,
  `internal/model/custom/siren/matter_lighting_gated_test.go`,
  `internal/model/custom/siren/matter_test.go`,
  `internal/model/custom/siren/matter_toggle_test.go`,
  `internal/model/custom/siren/parity_matterjs_test.go`,
  `internal/model/custom/siren/sound_matter_test.go`,
  `internal/model/custom/switch/onoff_matterjs_parity_test.go`,
  `internal/model/custom/switch/matter_dataversion_test.go`,
  `internal/model/custom/switch/matter_parity_test.go`,
  `internal/model/custom/switch/parity_matterjs_test.go`,
  `internal/model/generic/button_action_matter_test.go`,
  `internal/model/generic/matter_test.go`,
  `internal/model/generic/select_matter_test.go`,
  `internal/model/generic/parity_matterjs_onoff_test.go`,
  `internal/north/matteradapter/assembler_dataversion_test.go`,
  `internal/north/matteradapter/assembler_identify_test.go`,
  `internal/north/matteradapter/assembler_test.go`,
  `internal/north/matteradapter/parity_matterjs_test.go`,
  `internal/store/matterendpoint/endpoints_parity_test.go`,
  `notes/parity/matter/matter-schema-snapshot.json`,
  `pkg/interfaces/matter_funcs_test.go`, `tests/chiptool/descriptor_test.go`,
  `tests/chiptool/diagnostics_test.go`,
  `tests/chiptool/receive_smokecoalarm_test.go`,
  `tests/chiptool/send_receive_colorcontrol_test.go`,
  `tests/chiptool/send_receive_groups_scenes_test.go`,
  `tests/chiptool/send_receive_levelcontrol_test.go`,
  `tests/chiptool/send_receive_onoff_test.go`,
  `tests/chiptool/send_receive_windowcovering_test.go`,
  `tests/chiptool/wire_truth_test.go`,
  `tests/contract/matter_measurement_devicetype_conformance_test.go`,
  `tests/contract/subscribe_initial_wire_truth_test.go`,
  `tests/contract/matter_device_type_name_coverage_test.go`,
  `tests/contract/wiring_pins/matter_concentration_revision_test.go`,
  `tests/contract/wiring_pins/matter_min_setpoint_deadband_test.go`,
  `tests/contract/wiring_pins/matter_switch_press_wiring_test.go`,
  `tests/integration/matter_bridge_category_smoke_test.go`,
  `tests/integration/matter_bridge_smoke_test.go`,
  `tests/integration/matter_cluster_conformance_test.go`,
  `tests/integration/matter_endpoint_cluster_conformance_test.go`,
  `tests/scenario/scenario_harness_test.go`,
  `tests/scenario/scenario_topologies_test.go`.

### connectedhomeip — Apache-2.0

connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0
([text](LICENSE), [notice](licenses/NOTICE-connectedhomeip.txt)).

- Source: <https://github.com/project-chip/connectedhomeip>.
- Its `LICENSE` names no holder. The source files do, each with years between
  2020 and 2026; `src/controller/CHIPDeviceController.cpp` has two lines:

  ```
  Copyright (c) 2020-2024 Project CHIP Authors
  Copyright (c) 2013-2017 Nest Labs, Inc.
  ```

- Portions: log lines, the argument order and the life cycle of chip-tool, the
  shape of the bridge example, in the harness and in tests.
- Files: `internal/model/custom/cover/matter_test.go`,
  `internal/model/custom/light/parity_matterjs_test.go`,
  `internal/model/custom/switch/matter_parity_test.go`,
  `internal/model/custom/switch/parity_matterjs_test.go`,
  `internal/north/matteradapter/assembler_test.go`,
  `tests/chiptool/commissioning_test.go`,
  `tests/chiptool/events_genericswitch_test.go`,
  `tests/chiptool/harness/chiptool.go`, `tests/chiptool/harness/parser.go`,
  `tests/chiptool/harness/parser_test.go`, `tests/chiptool/mdns_test.go`,
  `tests/chiptool/receive_electrical_test.go`,
  `tests/chiptool/send_stub_reject_test.go`,
  `tests/chiptool/thermostat_schedules_test.go`,
  `tests/contract/subscribe_initial_wire_truth_test.go`,
  `tests/integration/matter_bridge_smoke_test.go`.

### OpenCCU-Base — Apache-2.0

OpenCCU-Base (src/webui), Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/OpenCCU/OpenCCU-Base>, the directory `src/webui`
  only, which its `licenses/licenses.md` places under the Apache License 2.0.
  That page and the files name no copyright holder and no years.
- Portions: labels of the configuration pages, names of effects, preset lists,
  the channel lists and the bit order of the weekly program, the encoding of the
  teach-in code, the steps of ReGa scripts, the parsing of the upload form in a
  test.
- Files: `assets/ui/src/lib/i18n.ts`,
  `internal/central/adapter/backup_restorer_fileupload_test.go`,
  `internal/central/adapter/link_param_metadata.go`,
  `internal/client/rega/scripts/create_function.fn`,
  `internal/client/rega/scripts/create_room.fn`,
  `internal/client/rega/scripts/create_system_variable.fn`,
  `internal/client/rega/scripts/get_program_descriptions.fn`,
  `internal/client/rega/scripts/usage_by_sysvar.fn`,
  `internal/model/custom/light/effect.go`,
  `internal/model/weekprofile/channel_keys.go`,
  `internal/model/weekprofile/target_bit_order_test.go`,
  `pkg/hmproto/hmip_teachin.go`.

### Home Assistant frontend — Apache-2.0

Home Assistant frontend, Copyright The Home Assistant Authors, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant/frontend>, read at `209c848`. Its
  `LICENSE.md` names no holder and no years; its `pyproject.toml` names the
  authors.
- Portions: properties and styles of the button group, the tile container and
  the tile icon.
- Files: `assets/ui/src/lib/control/controls/ControlButtonGroup.svelte`,
  `assets/ui/src/lib/control/tile/ControlTile.svelte`,
  `assets/ui/src/lib/control/tile/ControlTileIcon.svelte`.

### Home Assistant — Apache-2.0

Home Assistant, Copyright The Home Assistant Authors, Apache-2.0
([text](LICENSE)).

- Source: <https://github.com/home-assistant/core>, read at `357c709e39a`
  (2026.12.3). Its `LICENSE.md` names no holder and no years; its
  `pyproject.toml` names the authors.
- Portions: the states of `alarm_control_panel`, the device classes and state
  classes of `sensor`, `binary_sensor`, `switch`, `button` and `cover`, and the
  wording and behaviour of the template functions `int` and `float` in a test
  helper. `assets/schemas/enums.json` is written from these files.
- Files: `assets/openapi.yaml`, `assets/ui/src/lib/api/types.generated.ts`,
  `internal/model/alarmpanel/statemap.go`,
  `internal/model/custom/cover/cover.go`,
  `internal/north/mqtt/discovery_metadata.go`,
  `internal/north/mqtt/discovery_template_roundtrip_test.go`,
  `internal/testsupport/hajinja/hajinja.go`, `pkg/hmenum/alarm.go`,
  `pkg/hmenum/quantity.go`.

### Alarmo — Apache-2.0

Alarmo, Apache-2.0 ([text](LICENSE)).

- Source: <https://github.com/nielsfaber/alarmo>, read at `183f4e9b8`. Its
  `LICENSE` names no holder and no years, and it has no `NOTICE` file.
- Portions: the options of a sensor, from `SensorEntry` in
  `custom_components/alarmo/store.py`.
- Files: `internal/alarm/engine/config.go`.

### shadcn-svelte — MIT

shadcn-svelte, Copyright 2023 Hunter Johnston, 2023 CokaKoala, 2023 shadcn, MIT
([text](licenses/LICENSE-shadcn-svelte.txt)).

- Source: <https://github.com/huntabyte/shadcn-svelte>, read at `bca34ee`.
- Copyright lines of its `LICENSE.md`:

  ```
  Copyright (c) 2023 Hunter Johnston <https://github.com/huntabyte>
  Copyright (c) 2023 CokaKoala <https://github.com/adriangonz97>
  Copyright (c) 2023 shadcn
  ```

- Portions: the arrangement and class runs of UI primitives and of the footer of
  a dialog, and `cn()`.
- Files: `assets/ui/src/lib/components/channel/WritePreviewDialog.svelte`,
  `assets/ui/src/lib/components/device/AddDeviceDialog.svelte`,
  `assets/ui/src/lib/components/ui/Button.svelte`,
  `assets/ui/src/lib/components/ui/Card.svelte`,
  `assets/ui/src/lib/components/ui/ConfirmDialog.svelte`,
  `assets/ui/src/lib/components/ui/DialogFrame.svelte`,
  `assets/ui/src/lib/components/ui/Input.svelte`,
  `assets/ui/src/lib/components/ui/Select.svelte`,
  `assets/ui/src/lib/components/ui/Switch.svelte`, `assets/ui/src/lib/utils.ts`,
  `assets/ui/src/routes/DeviceDetail.svelte`,
  `assets/ui/src/routes/Inbox.svelte`.

### Tailwind CSS — MIT

Tailwind CSS, Copyright Tailwind Labs, Inc., MIT
([text](licenses/LICENSE-tailwindcss.txt)).

- Source: <https://github.com/tailwindlabs/tailwindcss>, `theme.css` of 4.3.5.
- Copyright line of its `LICENSE`:

  ```
  Copyright (c) Tailwind Labs, Inc.
  ```

- Portions: the values of the teal scale.
- Files: `assets/ui/src/app.css`.

### chi — MIT

chi, Copyright 2015-present Peter Kieltyka, Google Inc., MIT
([text](licenses/LICENSE-chi.txt)).

- Source: <https://github.com/go-chi/chi>, read at v5.5.0.
- Copyright line of its `LICENSE`:

  ```
  Copyright (c) 2015-present Peter Kieltyka (https://github.com/pkieltyka), Google Inc.
  ```

- Portions: parts of the request middlewares.
- Files: `internal/north/rest/middleware/middleware.go`.

### ioBroker.hm-rega — MIT

ioBroker.hm-rega, Copyright 2014-2026 bluefox, 2014 hobbyquaker, MIT
([text](licenses/LICENSE-ioBroker.hm-rega.txt)).

- Source: <https://github.com/ioBroker/ioBroker.hm-rega>,
  `regascripts/datapoints.fn`.
- Copyright lines of its `LICENSE`:

  ```
  Copyright (c) 2014-2026 bluefox <dogafox@gmail.com>
  Copyright (c) 2014 hobbyquaker
  ```

- Portions: the walk over devices, channels and data points.
- Files: `internal/client/rega/scripts/fetch_all_device_data.fn`.

### thermal_comfort — MIT

thermal_comfort, Copyright 2019 dolezsa, 2019-2020 Federico Tartarini, MIT
([text](licenses/LICENSE-thermal_comfort.txt)).

- Source: <https://github.com/dolezsa/thermal_comfort>, `sensor.py` at
  `43b5d731`.
- Copyright lines of its `LICENSE`:

  ```
  Copyright (c) 2019 dolezsa
  Copyright (c) 2019-2020 Federico Tartarini
  ```

- Portions: the formulas of dew point, frost point and absolute humidity.
- Files: `internal/model/calculated/formulas.go`.

---

## Go module dependencies

[`licenses/THIRD-PARTY-LICENSES.txt`](./licenses/THIRD-PARTY-LICENSES.txt)
lists every Go module linked into a shipped binary, and the Go standard library,
each with its version, its source, its licence and the unchanged text of its
licence and notice files. `make third-party-licenses` writes it from what the
linker gets for each release target, not from `go.mod`; a test fails when the
two differ.

The modules are under the MIT, ISC, BSD-2-Clause, BSD-3-Clause and Apache-2.0
licences, some with parts under a second one, which the file names; SQLite,
inside `modernc.org/sqlite`, is in the public domain. None is under GPL, LGPL, AGPL or MPL. The CCU data archives inside
`sukramj.dev/go-openccu-data` are under the eQ-3 HomeMatic Software License, see
[the module's `NOTICE.md`](https://github.com/SukramJ/go-openccu-data/blob/main/NOTICE.md)
and [ADR 0003](./docs/adr/0003-embed-occu-extracts.md). See
[ADR 0085](./docs/adr/0085-apache-2-and-the-cla.md) for the licensing decision
(ADR 0001 for the MIT years).

---

## SPA npm dependencies bundled into the binary

The Svelte SPA under [`assets/ui/`](./assets/ui/) is built by Vite and embedded
into the binary. The same file lists every npm package with code in that bundle,
indirect ones, the Svelte runtime, the Tailwind stylesheet and the helpers of the
bundler among them; the list is the bundler's own. The packages are under the MIT,
ISC and Apache-2.0 licences. The file also names the packages that
[`assets/ui/package-lock.json`](./assets/ui/package-lock.json) installs for the
SPA and that leave nothing in the bundle.
