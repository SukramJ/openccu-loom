# Wire Snapshots

## Ground-truth workflow

This directory contains two independent snapshot layers:

| Layer | Location | Ground truth | Purpose |
|---|---|---|---|
| Self-capture (regression lock) | `snapshots/` | Current Go implementation | Detect unintended changes to the wire encoding |
| aiohomematic reference | `aiohomematic_reference/` | aiohomematic Python | Detect drift between Go and the reference implementation |

**For these setters the reference layer decides.** A green self-capture
test combined with a red reference test means the Go implementation
has a wire drift against the recorded aiohomematic calls; it is fixed in
the production code, not by editing the reference snapshot.

## Self-capture snapshots (`snapshots/`)

Every file under `snapshots/` is a golden JSON record of the exact
`SetValue` / `PutParamset` calls a Custom-DP setter emits when it
runs against a fake backend. The pin test (`snapshot_pin_test.go`)
re-runs each setter and compares the live output against the stored
record — a mismatch means the wire encoding has changed.

This catches encoding regressions like:

- A parameter value type changing (e.g. string vs. integer for an
  ENUM selector).
- An extra or missing parameter in a `put_paramset` batch.
- A `SetValue` being silently replaced by a no-op due to a broken
  state-change gate.

### Regenerate self-capture snapshots

After an intentional production-code change that alters the wire
encoding, regenerate all baselines in one shot:

```sh
make wire-snapshots
# or directly:
go test -tags=snapshot_gen ./tests/contract/wire_snapshots/
```

The generator overwrites every file under `snapshots/`. Commit the
updated snapshot files alongside the production change so the pin
test stays green.

## aiohomematic reference snapshots (`aiohomematic_reference/`)

Files under `aiohomematic_reference/` are ground-truth records produced
from the aiohomematic Python library. They hold the calls it makes for
each setter; the `aiohomematic_version` field names the version.
`ClimateIP__SetAway.json` is written by hand: the script does not
generate it.

### Regenerate reference snapshots

```sh
make wire-reference
# or directly:
python3 script/aiohomematic_wire_snapshots.py
```

Requires aiohomematic to be importable (the script auto-discovers the
sibling-repo venv at `../aiohomematic/.venv/`).

### Compare Go against aiohomematic reference

```sh
make wire-compare
# or directly:
go test -tags=wire_reference ./tests/contract/wire_snapshots/ -run TestReferenceCompare -v
```

This test runs under the `wire_reference` build tag, so `make test` and
`make contract` do not run it.

**Do not skip or xfail failing cases in `reference_compare_test.go`.**
A failing case is the record of a drift. Fix the production code, then
re-run.

### Current status

Every case registered in `reference_compare_test.go` matches its
reference file. `Hood__SetFanSpeed.json` has a reference file but no
case in the test.

## How do I review a wire drift?

1. Run the pin test:

   ```sh
   go test ./tests/contract/wire_snapshots/
   ```

2. A failure prints the differing call(s) in a structured format:

   ```
   [label] call[0] mismatch:
     want: {"method":"SetValue","address":"VCU0001:3","parameter":"STATE","value":true}
     got:  {"method":"SetValue","address":"VCU0001:3","parameter":"STATE","value":1}
   ```

3. Decide: is the change intentional (update snapshot + document)
   or a regression (fix production code)?

4. For reference drift (aiohomematic mismatch), always fix the
   production code — do not change the reference file.

## Known limitations

- The fake backend implements `generic.Writer` + the optional
  `generic.ParamsetWriter` extension. Setters that require a
  more complex backend surface (e.g. direct CCU JSON-RPC calls
  outside the Writer interface) are not covered here.

- The climate setters are recorded for the IP and the RF kind, not for
  SimpleRF thermostats.

- Setter invocations that are suppressed by a state-change gate
  (e.g. `Switch.TurnOn` when the switch is already on) produce an
  empty `calls` array in the snapshot. This is intentional: the
  snapshot documents the suppression.
