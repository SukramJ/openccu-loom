# ADR 0099 — Alarm incidents run side by side, and a silent panic hides

- **Status**: accepted (2026-12-25)
- **Related**: [ADR 0059 — the Security & Safety MQTT plane](./0059-security-safety-mqtt-plane.md);
  the working concepts
  [`notes/concepts/alarm-concept.md`](https://github.com/SukramJ/openccu-loom/blob/main/notes/concepts/alarm-concept.md)
  (§5 state machine, §7 outputs, §10.2 restart) and
  [`notes/concepts/security-safety-concept.md`](https://github.com/SukramJ/openccu-loom/blob/main/notes/concepts/security-safety-concept.md)
  (§10.1 `alarm.duress_visibility`)

## Context

An alarm zone is an arm-state machine: disarmed, arming, armed, pending,
triggered. Smoke, water, gas and panic sensors and panic keys work
independently of it, in every state. They still put the machine into
`triggered` and used the zone's one incident. That has three consequences:

- **An intrusion during such an alarm is lost.** The alarm replaces a
  running exit or entry delay. A door opened in that time is written to the
  journal. It gets no incident, no sirens of its own and no notification.
- **The end of one alarm is the end of everything.** Outputs are switched
  off per zone, whichever alarm turned them on.
- **A silent panic is not silent.** The zone shows `triggered`, the incident
  has the next visible number and the journal has an entry. The person the
  panic is raised against can be standing in front of that screen.

A zone state that means both "what the protection is doing" and "what is
alarming" cannot express a smoke alarm in a zone that keeps protecting.

## Decision

1. **A zone has up to three incidents at a time.** The *intrusion* incident
   belongs to the state machine. A *shown* always-on incident holds hazards
   and panics. A *hidden* always-on incident holds a silent panic that must
   not show. Each has its own trigger window, silence mark, acoustic account
   and restart counter. An always-on incident neither reads nor changes the
   machine: delays go on, and bypasses, the baseline of open contacts and a
   pending auto-rearm are kept.

2. **The displayed state is derived.** A zone shows `triggered` while the
   machine is triggered or a shown always-on incident is open, otherwise it
   shows the machine's state. Surfaces that have room for one incident name
   the intrusion first. The state vocabulary does not change.

3. **Outputs belong to the incident that fired them.** Each successful fire
   is a claim of its incident on the output, for the time it was fired. The
   end of an incident releases its claims, and an output is switched off
   when nobody claims it any more. The time an output stays on is never
   longer than what one incident has paid for on its acoustic account. *Silence* and *disarm* stay zone-wide: they
   stop every output, claimed or not. Claims are kept in memory. After a
   restart an output is claimed once its incident has fired again. A stop
   then goes through for everything unclaimed. The exception is an alarm that
   goes on without firing again, because the clock cannot be right: nothing
   tells which outputs are its own, so another incident's stop waits for its
   end.

4. **A silent panic only notifies.** It fires the notification outputs and
   no other class, at every visibility level and also when it is resumed
   after a restart. A silent sensor is always an always-on sensor,
   whatever its stored configuration says.

5. **Below `alarm.duress_visibility: full` a silent panic is hidden.** Its
   events are published on a **bus of their own**, not on the ordinary alarm
   bus with a flag. The bus has two subscribers: the outbound webhook, which
   forwards at every level, and the Security & Safety domain, which makes one
   non-retained report of it under `notify_only`. A surface added later does
   not see a hidden panic unless somebody subscribes it to that bus.

6. **Hidden rows have negative ids.** Incidents and journal entries of a
   hidden panic take the next number below zero, computed inside the insert.
   The visible numbers continue without a gap, the sign says which kind a
   row is, and no migration is needed.

7. **Who may end a hidden panic.** A disarm ends it when it comes with a
   personal login or from an enrolled keypad slot or remote key, without a
   duress mark. Personal are a password, a session, single sign-on, Home
   Assistant ingress and a box-shell session. The list says what counts, so
   an API token, a box token, a scheme nobody has decided about and a daemon
   without login do not. A token identifies the program or the wall panel it
   is stored in, not the person in front of it: the alarm panel of the
   Homematic(IP) Local integration and `hmcli` with a token disarm the zone
   and leave the panic running. A right code alone, as sent over MQTT, does
   not end it either: somebody at the panel can be forced to enter it. Every
   such disarm works as in a quiet zone, gets the same answer, and the panic
   runs until its trigger window ends. The REST and the WebSocket surface
   hand the engine this one property next to the source label, and one
   function decides for every path.

8. **A restart restores each incident on its own.** The machine and the
   always-on incidents are restored by separate rules. A hidden incident
   stays hidden whatever the setting is by then. A state row an earlier
   version wrote while an always-on alarm had interrupted the machine is
   translated into this form when it is read. An incident the start itself
   opens, because an entry delay ran out while the daemon was down, is
   reported like any other; a resumed one is not reported again.

9. **The Security class `panic` follows the incident**, not the data point:
   it is active as long as a shown panic runs. A panic key has no data point
   at all, and a button never reports that it was released.

## Is this the best architecture?

- **Better than the comparison targets.** aiohomematic has no alarm engine;
  its source says the same of the CCU (`aiohomematic/const.py:959-960` at
  `8643b78b`). The CCU's start script creates one alarm variable for "Alarm
  zone 1" with the values "not triggered" and "triggered"
  (`src/webui/rega/bin/hm_startup:140-146` in OpenCCU-Base at `ced2a13b`);
  what the rest of the WebUI does with it was not read. homematicip_local
  has alarm panels with this daemon only and shows the daemon's
  (`custom_components/homematicip_local/alarm_control_panel.py:3-11` at
  `b0a1bec6`). Home Assistant's own manual panel keeps one state, and a
  trigger while it is triggered returns without an effect
  (`homeassistant/components/manual/alarm_control_panel.py:368-374` at
  `357c709e39a`). None of these can report an intrusion during a smoke alarm
  as an alarm of its own.
- **Better than before.** An intrusion is always an alarm. The end of one
  alarm leaves the other alone. A silent panic changes nothing on a surface
  that the people on site can see. The state machine is smaller: it no
  longer remembers which state an interruption came from.
- **The right cut.** The engine owns incidents and decides what is hidden.
  The output layer owns the claims and knows nothing of hazards or panics.
  The alarm service routes to one of two buses, so visibility is a property
  of the wiring and not a check in each adapter. Security & Safety decides
  on the report, as it does for a duress code. REST, WebSocket and MQTT keep
  their shapes, and clients, the SPA and go-fabric need no change. The
  weakness is the raw device plane: the data point of the panic button is
  still published like any other, see below.

## Alternatives considered

- **One incident with a list of causes.** It keeps one state and one
  number. It cannot end one alarm and leave the other running, and it
  cannot hide one cause of a shown incident.
- **A free list of parallel incidents per zone.** Two detectors of one fire
  would become two alarms with two rounds of sirens. The three places match
  the three things that have to be told apart: what the machine reacts to,
  what bypasses it, and what must not be seen.
- **A second zone state for hazards.** It would put a new vocabulary into
  REST, MQTT and Home Assistant, whose alarm panel has one state.
- **A `covert` flag on the ordinary bus.** Every consumer would have to check
  it, and the one that forgets shows the panic. The events carry the flag
  too, as a second safeguard, but the routing does not rely on it.
- **A column for hidden rows.** It needs a migration, and the numbering of
  the visible rows would still have a gap where the hidden one is.
- **Letting any valid code end a hidden panic.** It is what a user at a
  panel expects. It also hands the all-clear to whoever forces the code out
  of them.

## Consequences

- Below `full`, an automation that waits for the zone to become `triggered`
  does not run for a silent panic. The Security event on MQTT or the webhook
  replaces it. The operator guide says how.
- Whoever disarms with a code over MQTT gets no sign that a hidden panic is
  still running. That is intended: the sign would be the leak.
- The raw data point of a panic sensor stays visible on REST, WebSocket and
  MQTT. The raw plane mirrors the CCU; hiding a value there would make it
  unreliable for every other use.
- The incident id of a zone can change while it stays `triggered`.
- Opening a window during a smoke alarm in an armed zone is an intrusion.
- A build without this change that opens the database while an always-on
  incident is open closes that incident as left over. It also lists the
  hidden incidents, because it does not know what a negative id means.
- Guards: `cmd/openccu-loom/silent_panic_planes_test.go` drives a silent and
  a shown alarm at each visibility level through the composed daemon and
  checks every plane; `cmd/openccu-loom/covert_bus_wiring_test.go` pins the
  consumers of the second bus; `internal/alarm/engine/side_incident_test.go`
  and `side_restore_test.go` cover the incidents beside each machine state,
  live and across a restart; `internal/alarm/outputs/claims_test.go` covers
  the claims.
