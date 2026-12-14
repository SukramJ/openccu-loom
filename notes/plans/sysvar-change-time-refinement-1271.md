# Sysvar change time: refinement for a change made while the daemon was down (#1271)

Status: planned 2026-12-14, owner chose "implement, CCU only". openccu-lite waits for
openccu-lite/lite-addon-logic#3.

## Measured (read-only, CCU .29, 2026-12-14)

- ReGaHss process start 2026-12-10 19:46:57; untouched variables carry the load re-stamp
  19:46:58–59; 17 of 73 report the epoch.
- No JSON-RPC method gives the ReGa start time (only `system.Exec`, unfit for production).
- `TimestampSeconds()` equals `Timestamp()` (local time) for all 65 variables read.
- `system.Date("%s")` works and equalled the host's `date +%s` (skew < 1 s).
- `SysVar.getAll` carries no timestamp (`OpenCCU-Base/www/api/methods/sysvar/getall.tcl`).
- Write test on .39 (#1264): `Timestamp()` moves on every write, same value or not.

## Skew (owner, 2026-12-14): age, not absolute

The script emits `last_write_age_seconds` = `system.Date("%s").ToInteger() - TimestampSeconds()`,
or -1 when the stamp is 0 (never written). Loom computes `writtenAt = receivedAt - age` on its
own clock, so CCU clock skew drops out and the result stays an upper bound (late by at most the
round-trip). Measured on .29: age arithmetic correct for all 65 variables.

## Rule

`TimestampSeconds()` is an upper bound of the true change time (a change is a write; later
writes and the load re-stamp only move it forward; a crash-revert is itself stamped by the
load). On the first observation of a generation, when the value differs from the recalled
record and `floor(recalled.LastSeenAt) <= writtenAt <= now`, `modifiedAt = writtenAt`;
otherwise today's behaviour. ALARM variables get no write time (state in `AlState()`,
unmeasured). Fires on every connection generation, not only daemon restarts.

## Data path

`get_system_variable_descriptions.fn` gains `last_write_age_seconds` (typed locals first) →
`rega.SystemVariableDescription.LastWriteAgeSeconds` (runner.go) → `writeByID` in `loadSysvars`
(hub_wiring.go, next to `alarmByID`) → `upsertSysvar` → `hub.SysvarObservation{Value,
ObservedAt, WrittenAt}` → `Sysvar.Observe` → new case in `onValue`. Push and lite paths keep
`OnValueObserved`. No extra round-trip; the script already runs on every `loadSysvars`.

## Tests

- e2e: rewrite `tests/e2e/sysvar_change_time_test.go` change-while-down case to assert the
  godevccu stamp exactly (1.1 s gap before `SetCCUReady(true)`). Bite: the new case in
  `onValue`; second bite: `WrittenAt:` in `upsertSysvar`.
- model table test (window, zero, future, before floor(LastSeenAt), equal value, no record,
  already observed); script body assertion; runner decode case; live read test.
- godevccu first: `last_write_age_seconds` in `handleGetSysvarDescriptions`
  (`internal/rega/engine.go:262-268`), release, bump loom `go.mod`.

## Docs

`last_changed_at` becomes "no later than" for this case: hub.go, sysvar.go, ws/hub_events.go,
openapi.yaml descriptions, CHANGELOG.
