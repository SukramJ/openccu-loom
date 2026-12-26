// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/webhook"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// planeLog is everything a run of the alarm system told the outside, one
// line per message and plane. Clock values are taken out; the rest of
// every message is kept, so two runs can be compared as a whole.
type planeLog struct {
	// events are the MQTT messages that pass once and are gone.
	events []string
	// retained is what the broker holds after each step. The planes fold
	// changes that follow each other closely into one message, so only the
	// settled state is the same in every run.
	retained []string
	// retainedAll is every retained message, the folded ones included.
	retainedAll       []string
	broadcasts, posts []string
	rest              []string
}

// withoutClock drops what differs between two identical runs: times and
// what is derived from them.
func withoutClock(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k := range v {
			switch k {
			case "ts", "lc", "at", "time", "date", "since", "when", "message":
				delete(v, k)
			default:
				if strings.HasSuffix(k, "_ms") || strings.HasSuffix(k, "_at") {
					delete(v, k)
					continue
				}
				v[k] = withoutClock(v[k])
			}
		}
	case []any:
		for i := range v {
			v[i] = withoutClock(v[i])
		}
	}
	return v
}

func (s *panicStack) line(head string, raw []byte) string {
	s.t.Helper()
	if len(raw) == 0 {
		return head
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		s.t.Fatalf("%s carries no JSON: %s", head, raw)
	}
	out, err := json.Marshal(withoutClock(v))
	if err != nil {
		s.t.Fatalf("encode %s: %v", head, err)
	}
	return head + " " + string(out)
}

// webhookSink connects an outbound webhook to both domains, as the daemon
// does, and returns the bodies it posted.
func (s *panicStack) webhookSink() func() []string {
	s.t.Helper()
	var mu sync.Mutex
	var bodies []string
	hook := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, string(raw))
	}))
	s.t.Cleanup(hook.Close)
	reg := central.NewRegistry()
	outbound := webhook.NewOutbound(reg, config.NorthWebhook{Enabled: true, URL: hook.URL}, discardTestLogger())
	wireWebhookAlarm(reg.Manifest(), outbound, s.alarmSvc)
	outbound.SetSecurityBus(s.svc.Bus())
	if err := outbound.Start(context.Background()); err != nil {
		s.t.Fatalf("start the webhook: %v", err)
	}
	s.t.Cleanup(func() { _ = outbound.Stop(context.Background()) })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := make([]string, 0, len(bodies))
		for _, b := range bodies {
			out = append(out, s.line("", []byte(b)))
		}
		return out
	}
}

// restState reads every alarm and security resource.
func (s *panicStack) restState(when string) []string {
	s.t.Helper()
	paths := []string{
		"/alarm/state", "/alarm/zones", "/alarm/incidents?zone_id=" + panicZone, "/alarm/journal", "/alarm/panels",
		"/security", "/security/sources",
	}
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		var v any
		s.get(path, &v)
		raw, err := json.Marshal(v)
		if err != nil {
			s.t.Fatalf("encode %s: %v", path, err)
		}
		out = append(out, s.line(when+" "+path, raw))
	}
	return out
}

type planeScenario struct {
	opts panicStackOptions
	// during fires while the entry delay runs.
	during func(s *panicStack)
	// triggers is how many incidents open in all.
	triggers int32
}

// runEntryAlarm arms the zone, opens the front door, does something while
// the entry delay runs, lets the delay elapse into an intrusion alarm, and
// disarms as a logged-in operator. It returns what each plane put out from
// the arming on.
func runEntryAlarm(t *testing.T, sc planeScenario) planeLog {
	t.Helper()
	sc.opts.button = true
	s := newPanicStack(t, sc.opts)
	posts := s.webhookSink()
	s.await("the boot state on the broker", func() bool {
		return len(s.securityPublishes("class/panic")) > 0 && len(s.securityPublishes("zone/"+panicZone)) > 0 &&
			s.alarmState() == "disarmed"
	})
	s.settle()
	published, seen := len(s.client.Published()), len(s.hub.Replay(0, func(string) bool { return true }).Events)
	eng := s.alarmSvc.Engine()
	var log planeLog
	step := func(name string) {
		s.settle()
		log.retained = append(log.retained, s.retainedNow(name)...)
	}

	if _, err := eng.Arm(context.Background(), panicZone, engine.ArmRequest{
		Mode: hmenum.AlarmModeFull, SkipDelay: true, By: "op", Source: engine.CodeSourceRESTOperator,
	}); err != nil {
		t.Fatalf("arm: %v", err)
	}
	step("armed")
	s.contact(doorChan, true)
	sc.during(s)
	step("entry delay")
	s.await("the intrusion alarm", func() bool { return s.triggers.Load() == sc.triggers })
	step("alarm")
	log.rest = s.restState("alarm")
	s.contact(doorChan, false)
	if err := eng.DisarmByOperator(context.Background(), panicZone, "op", engine.CodeSourceRESTOperator, "", true); err != nil {
		t.Fatalf("disarm: %v", err)
	}
	step("disarmed")
	log.rest = append(log.rest, s.restState("disarmed")...)
	s.flushPlane()
	s.await("the webhook to finish", func() bool {
		return slices.ContainsFunc(posts(), func(p string) bool { return strings.Contains(p, "health_changed") })
	})

	for _, p := range s.client.Published()[published:] {
		_, topic, _ := strings.Cut(p.Topic, "/status/")
		if !strings.HasPrefix(topic, "alarm/") && !strings.HasPrefix(topic, "security/") {
			continue
		}
		if p.Retain {
			log.retainedAll = append(log.retainedAll, s.line(topic, p.Payload))
		} else {
			log.events = append(log.events, s.line(topic, p.Payload))
		}
	}
	// Two workers write to the broker, one per plane, in no fixed order.
	slices.SortStableFunc(log.events, func(a, b string) int {
		ta, _, _ := strings.Cut(a, " ")
		tb, _, _ := strings.Cut(b, " ")
		return strings.Compare(ta, tb)
	})
	for _, e := range s.hub.Replay(0, func(topic string) bool {
		return strings.HasPrefix(topic, "alarm") || strings.HasPrefix(topic, "security.")
	}).Events {
		if e.Seq <= uint64(seen) {
			continue
		}
		raw, err := json.Marshal(e.Payload)
		if err != nil {
			t.Fatalf("encode the broadcast on %s: %v", e.Topic, err)
		}
		log.broadcasts = append(log.broadcasts, s.line(e.Topic+" "+e.Type, raw))
	}
	log.posts = posts()
	return log
}

// settle waits until the MQTT planes have worked off their queues.
func (s *panicStack) settle() {
	s.t.Helper()
	last, quietSince := -1, time.Now()
	s.await("the planes to settle", func() bool {
		if n := len(s.client.Published()); n != last {
			last, quietSince = n, time.Now()
		}
		return time.Since(quietSince) > 150*time.Millisecond
	})
}

// retainedNow lists what a client that connects now is told, by topic.
func (s *panicStack) retainedNow(step string) []string {
	s.t.Helper()
	held := map[string]string{}
	for _, p := range s.client.Published() {
		_, topic, _ := strings.Cut(p.Topic, "/status/")
		if p.Retain && (strings.HasPrefix(topic, "alarm/") || strings.HasPrefix(topic, "security/")) {
			held[topic] = s.line(step+": "+topic, p.Payload)
		}
	}
	return slices.Sorted(maps.Values(held))
}

// alarmState is the state the broker holds of the zone's alarm panel.
func (s *panicStack) alarmState() string {
	s.t.Helper()
	pubs := s.client.Published()
	for i := len(pubs) - 1; i >= 0; i-- {
		if strings.HasSuffix(pubs[i].Topic, "/alarm/"+panicZone+"/panel") {
			var st retainedStatus
			if err := json.Unmarshal(pubs[i].Payload, &st); err != nil {
				s.t.Fatalf("decode the alarm state: %v", err)
			}
			return fmt.Sprint(st.Val)
		}
	}
	return ""
}

// brief reduces message lines to what a reader of the plane learns: the
// verb or state, and which incident or source it is about.
func brief(lines []string, facts ...string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		head, _, _ := strings.Cut(l, " {")
		words := []string{strings.TrimSpace(head)}
		for _, f := range facts {
			if _, rest, ok := strings.Cut(l, `"`+f+`":`); ok {
				if strings.HasPrefix(rest, "{") {
					continue // last_alarm holds the whole report as its value
				}
				end := strings.IndexAny(rest, ",}]")
				words = append(words, strings.Trim(rest[:end], `"`))
			}
		}
		out = append(out, strings.TrimSpace(strings.Join(words, " ")))
	}
	return out
}

// without returns the lines that quiet does not have, and whether quiet is
// there as a whole and in its own order.
func without(lines, quiet []string) (extra []string, whole bool) {
	missing := slices.Clone(quiet)
	var rest []string
	for _, l := range lines {
		if i := slices.Index(missing, l); i >= 0 {
			missing = slices.Delete(missing, i, i+1)
			rest = append(rest, l)
			continue
		}
		extra = append(extra, l)
	}
	return extra, slices.Equal(rest, quiet)
}

// TestSilentPanicOnEveryPlane presses a silent panic button while the entry
// delay runs. The intruder is still caught, at every level. Below full, the
// run must read on every plane exactly like one without the button: same
// messages, same order, same content, no gap in an id. What is left over is
// the complete list of what the button may tell, and it differs by level.
func TestSilentPanicOnEveryPlane(t *testing.T) {
	t.Parallel()
	webhookCovert := []string{
		"alarm_panel.triggered panic -1", "alarm_panel.state_changed pending triggered -1",
		"alarm_panel.state_changed triggered disarmed -1",
	}
	const reported = "security.notification panic triggered -1"
	const cleared = "security.notification panic cleared -1"
	for _, tc := range []struct {
		visibility     hmenum.DuressVisibility
		reports, posts []string
	}{
		{hmenum.DuressVisibilityHidden, nil, webhookCovert},
		{
			hmenum.DuressVisibilityNotifyOnly,
			[]string{"security/event panic triggered -1", "security/event panic cleared -1"},
			append([]string{reported, cleared}, webhookCovert...),
		},
	} {
		t.Run(tc.visibility.String(), func(t *testing.T) {
			t.Parallel()
			opts := panicStackOptions{visibility: tc.visibility, silent: true}
			quiet := runEntryAlarm(t, planeScenario{opts: opts, during: func(*panicStack) {}, triggers: 1})
			got := runEntryAlarm(t, planeScenario{opts: opts, during: (*panicStack).press, triggers: 2})
			if !slices.ContainsFunc(quiet.events, func(l string) bool { return strings.Contains(l, `"val":"TRIGGER"`) }) {
				t.Fatalf("the run without a panic shows no intrusion alarm: %q", quiet.events)
			}
			for _, plane := range []struct {
				name       string
				got, quiet []string
			}{
				{"retained topics", got.retained, quiet.retained},
				{"broadcasts", got.broadcasts, quiet.broadcasts},
				{"REST", got.rest, quiet.rest},
			} {
				if extra, whole := without(plane.got, plane.quiet); !whole || len(extra) > 0 {
					t.Errorf("%s tell about the panic (rest unchanged %v): %q", plane.name, whole, extra)
				}
			}
			for _, l := range got.retainedAll {
				if strings.Contains(l, panicChannel) || strings.Contains(l, `"incident_id":-`) {
					t.Errorf("a retained message tells about the panic: %s", l)
				}
			}
			events, whole := without(got.events, quiet.events)
			if e := brief(events, "class", "event_type", "val", "incident_id"); !whole || !slices.Equal(e, tc.reports) {
				t.Errorf("MQTT events of the panic = %q (rest unchanged %v), want %q", e, whole, tc.reports)
			}
			posts, whole := without(got.posts, quiet.posts)
			p := webhookBrief(t, posts)
			slices.Sort(p)
			want := slices.Clone(tc.posts)
			slices.Sort(want)
			if !whole || !slices.Equal(p, want) {
				t.Errorf("webhook posts about the panic = %q (rest unchanged %v), want %q", p, whole, want)
			}
		})
	}
}

// TestShownAlarmOnEveryPlane is the counterpart: a panic that is not hidden,
// and a smoke alarm, in the middle of the entry delay. Each is announced
// once in its own class on every plane, and so is the intrusion beside it.
// The lists hold every message of the run.
func TestShownAlarmOnEveryPlane(t *testing.T) {
	t.Parallel()
	smoke := func(s *panicStack) { s.contact(motionChan, true) }
	for _, tc := range []struct {
		name   string
		opts   panicStackOptions
		during func(s *panicStack)
		want   string
	}{
		{"silent panic under full", panicStackOptions{visibility: hmenum.DuressVisibilityFull, silent: true}, (*panicStack).press, shownPanic},
		{"loud panic under hidden", panicStackOptions{visibility: hmenum.DuressVisibilityHidden}, (*panicStack).press, shownPanic},
		{"loud panic under notify_only", panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly}, (*panicStack).press, shownPanic},
		{"smoke under hidden", panicStackOptions{visibility: hmenum.DuressVisibilityHidden, smoke: true}, smoke, shownSmoke},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := runEntryAlarm(t, planeScenario{opts: tc.opts, during: tc.during, triggers: 2})
			var held []string
			for _, l := range log.retained {
				if strings.HasPrefix(l, "entry delay: ") || strings.HasPrefix(l, "disarmed: ") {
					held = append(held, l)
				}
			}
			got := slices.Concat(
				brief(log.events, "event_type", "val", "class", "incident_id"),
				brief(held, "val", "event_type", "zone_state", "class", "incident_id"),
				brief(log.broadcasts, "verb", "class", "event", "new_state", "state", "active", "severity", "incident_id"),
				webhookBrief(t, log.posts),
			)
			want := strings.Split(strings.TrimSpace(tc.want), "\n")
			if !slices.Equal(got, want) {
				missing, _ := without(want, got)
				extra, _ := without(got, want)
				t.Errorf("messages differ: missing %q, unexpected %q; all:\n%s", missing, extra, strings.Join(got, "\n"))
			}
			// Both incidents are in the history, with ids that leave no gap.
			rest := strings.Join(log.rest, "\n")
			for _, want := range []string{`"id":1,`, `"id":2,`} {
				if !strings.Contains(rest, want) {
					t.Errorf("REST lacks %s", want)
				}
			}
		})
	}
}

const shownPanic = `
alarm/eg/event ARMED
alarm/eg/event TRIGGER panic
alarm/eg/event TRIGGER intrusion
alarm/eg/event DISARMED
security/event triggered panic 1
security/event triggered intrusion 2
security/event cleared intrusion 0
security/event cleared panic 0
entry delay: alarm/eg/online true
entry delay: alarm/eg/panel triggered
entry delay: alarm/eg/triggered_motion 0
entry delay: security/alarm true intrusion
entry delay: security/class/intrusion true intrusion
entry delay: security/class/panic true panic
entry delay: security/health false
entry delay: security/last_alarm triggered panic 1
entry delay: security/online true
entry delay: security/problem false
entry delay: security/severity alarm
entry delay: security/zone/eg 1 triggered panic 1
disarmed: alarm/eg/online true
disarmed: alarm/eg/panel disarmed
disarmed: alarm/eg/triggered_motion 0
disarmed: security/alarm false
disarmed: security/class/intrusion false
disarmed: security/class/panic false
disarmed: security/health false
disarmed: security/last_alarm cleared panic 0
disarmed: security/online true
disarmed: security/problem false
disarmed: security/severity ok
disarmed: security/zone/eg 0 disarmed 0
alarm.panel alarm.journal_appended arm armed
alarm.panel alarm.state_changed armed
security.state security.zone_changed armed
security.state security.state_changed ok
alarm.panel alarm.panel_changed armed_away
alarm.panel alarm.journal_appended trigger pending_started
alarm.panel alarm.state_changed pending
security.state security.zone_changed pending
security.state security.state_changed ok
alarm.panel alarm.panel_changed pending
alarm.panel alarm.readiness_changed
security.state security.class_changed intrusion true
security.state security.state_changed alarm
alarm.panel alarm.journal_appended trigger triggered 1
alarm.panel alarm.triggered 1
security.state security.class_changed panic true
security.state security.zone_changed panic triggered 1
security.state security.state_changed alarm
security.notifications security.notification triggered panic alarm 1
alarm.panel alarm.state_changed triggered 1
security.state security.zone_changed panic triggered 1
security.state security.state_changed alarm
alarm.panel alarm.panel_changed triggered
alarm.panel alarm.journal_appended trigger triggered 2
alarm.panel alarm.triggered 2
security.state security.zone_changed panic triggered 2
security.state security.state_changed alarm
security.notifications security.notification triggered intrusion alarm 2
alarm.panel alarm.readiness_changed
security.state security.class_changed intrusion false
security.state security.state_changed alarm
alarm.panel alarm.journal_appended disarm disarmed
alarm.panel alarm.state_changed disarmed
security.state security.class_changed panic false
security.state security.zone_changed disarmed
security.state security.state_changed ok
security.notifications security.notification cleared intrusion ok
security.notifications security.notification cleared panic ok
alarm.panel alarm.panel_changed disarmed
alarm.panel alarm.health_changed
security.state security.state_changed warning
alarm_panel.journal_appended arm armed 0
alarm_panel.state_changed disarmed armed 0
alarm_panel.journal_appended trigger pending_started 0
alarm_panel.state_changed armed pending 0
alarm_panel.journal_appended trigger triggered 1
security.notification panic triggered 1
alarm_panel.triggered panic 1
alarm_panel.state_changed pending triggered 1
alarm_panel.journal_appended trigger triggered 2
security.notification intrusion triggered 2
alarm_panel.triggered pending_elapsed 2
alarm_panel.journal_appended disarm disarmed 0
security.notification intrusion cleared 0
security.notification panic cleared 0
alarm_panel.state_changed triggered disarmed 0
alarm_panel.health_changed 0
`

const shownSmoke = `
alarm/eg/event ARMED
alarm/eg/event TRIGGER
alarm/eg/event TRIGGER intrusion
alarm/eg/event DISARMED
security/event triggered smoke 0
security/event triggered intrusion 2
security/event cleared intrusion 0
entry delay: alarm/eg/online true
entry delay: alarm/eg/panel triggered
entry delay: alarm/eg/triggered_motion 0
entry delay: security/alarm true smoke
entry delay: security/class/intrusion true intrusion
entry delay: security/class/panic false
entry delay: security/class/smoke true smoke
entry delay: security/health false
entry delay: security/last_alarm triggered smoke 0
entry delay: security/online true
entry delay: security/problem false
entry delay: security/severity critical
entry delay: security/zone/eg 1 triggered smoke 1
disarmed: alarm/eg/online true
disarmed: alarm/eg/panel disarmed
disarmed: alarm/eg/triggered_motion 0
disarmed: security/alarm true smoke
disarmed: security/class/intrusion false
disarmed: security/class/panic false
disarmed: security/class/smoke true smoke
disarmed: security/health false
disarmed: security/last_alarm cleared intrusion 0
disarmed: security/online true
disarmed: security/problem false
disarmed: security/severity critical
disarmed: security/zone/eg 0 disarmed 0
alarm.panel alarm.journal_appended arm armed
alarm.panel alarm.state_changed armed
security.state security.zone_changed armed
security.state security.state_changed ok
alarm.panel alarm.panel_changed armed_away
alarm.panel alarm.journal_appended trigger pending_started
alarm.panel alarm.state_changed pending
security.state security.zone_changed pending
security.state security.state_changed ok
alarm.panel alarm.panel_changed pending
alarm.panel alarm.readiness_changed
security.state security.class_changed intrusion true
security.state security.state_changed alarm
alarm.panel alarm.journal_appended trigger triggered 1
alarm.panel alarm.triggered 1
security.state security.zone_changed smoke triggered 1
security.state security.state_changed alarm
alarm.panel alarm.state_changed triggered 1
security.state security.zone_changed smoke triggered 1
security.state security.state_changed alarm
alarm.panel alarm.panel_changed triggered
security.state security.class_changed smoke true
security.state security.state_changed critical
security.notifications security.notification triggered smoke critical
alarm.panel alarm.journal_appended trigger triggered 2
alarm.panel alarm.triggered 2
security.state security.zone_changed smoke triggered 2
security.state security.state_changed critical
security.notifications security.notification triggered intrusion alarm 2
alarm.panel alarm.readiness_changed
security.state security.class_changed intrusion false
security.state security.state_changed critical
alarm.panel alarm.journal_appended disarm disarmed
alarm.panel alarm.state_changed disarmed
security.state security.zone_changed disarmed
security.state security.state_changed critical
security.notifications security.notification cleared intrusion ok
alarm.panel alarm.panel_changed disarmed
alarm.panel alarm.health_changed
security.state security.state_changed critical
alarm_panel.journal_appended arm armed 0
alarm_panel.state_changed disarmed armed 0
alarm_panel.journal_appended trigger pending_started 0
alarm_panel.state_changed armed pending 0
alarm_panel.journal_appended trigger triggered 1
alarm_panel.triggered hazard 1
alarm_panel.state_changed pending triggered 1
security.notification smoke triggered 0
alarm_panel.journal_appended trigger triggered 2
security.notification intrusion triggered 2
alarm_panel.triggered pending_elapsed 2
alarm_panel.journal_appended disarm disarmed 0
security.notification intrusion cleared 0
alarm_panel.state_changed triggered disarmed 0
alarm_panel.health_changed 0
`

// webhookBrief names the event and the subject of each posted body.
func webhookBrief(t *testing.T, posts []string) []string {
	t.Helper()
	out := make([]string, 0, len(posts))
	for _, p := range posts {
		var body struct {
			Event string `json:"event"`
			Alarm struct {
				Class        string `json:"class"`
				JournalEvent string `json:"journal_event"`
				Cause        string `json:"cause"`
				From         string `json:"from_state"`
				To           string `json:"to_state"`
				IncidentID   int64  `json:"incident_id"`
			} `json:"alarm"`
		}
		if err := json.Unmarshal([]byte(p), &body); err != nil {
			t.Fatalf("decode the post %s: %v", p, err)
		}
		a := body.Alarm
		words := []string{body.Event, a.Class, a.JournalEvent, a.Cause, a.From, a.To}
		words = slices.DeleteFunc(words, func(w string) bool { return w == "" })
		out = append(out, fmt.Sprintf("%s %d", strings.Join(words, " "), a.IncidentID))
	}
	return out
}

// TestHiddenPanicReachesTheWebhookWithoutTheAlarmEngine raises a silent
// panic under hidden with the alarm engine switched off. With the engine on
// the webhook is what still reports it, so it has to do so here as well,
// and no other plane may move.
func TestHiddenPanicReachesTheWebhookWithoutTheAlarmEngine(t *testing.T) {
	t.Parallel()
	for _, button := range []bool{true, false} {
		t.Run(fmt.Sprintf("button %v", button), func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{
				visibility: hmenum.DuressVisibilityHidden, silent: true, button: button, alarmOff: true,
			})
			posts := s.webhookSink()
			s.await("the boot state on the broker", func() bool { return len(s.securityPublishes("class/panic")) > 0 })
			s.settle()
			published, broadcasts := len(s.client.Published()), len(s.securityBroadcasts())
			if button {
				s.press()
			} else {
				s.contact(panicChannel, true)
				s.contact(panicChannel, false)
			}
			s.await("the post", func() bool { return len(posts()) > 0 })
			s.settle()
			got := posts()
			if b := webhookBrief(t, got); !slices.Equal(b, []string{"alarm_panel.triggered panic 0"}) {
				t.Fatalf("posts = %q, want one panic", b)
			}
			for _, want := range []string{`"zone_id":"eg"`, `"zone_name":"Erdgeschoss"`, panicChannel} {
				if !strings.Contains(got[0], want) {
					t.Errorf("the post lacks %s: %s", want, got[0])
				}
			}
			if extra := s.client.Published()[published:]; len(extra) != 0 {
				t.Errorf("the panic shows over MQTT: %s %s", extra[0].Topic, extra[0].Payload)
			}
			if n := len(s.securityBroadcasts()); n != broadcasts {
				t.Errorf("the panic shows on the WebSocket: %d broadcasts", n-broadcasts)
			}
		})
	}
}

// TestPanicIsReportedWithTheAlarmEngineSwitchedOff turns the alarm engine
// off in the configuration. It opens no incident then, so the security
// domain has to report the panic itself, and must not show a silent one.
func TestPanicIsReportedWithTheAlarmEngineSwitchedOff(t *testing.T) {
	t.Parallel()
	for _, button := range []bool{true, false} {
		t.Run(fmt.Sprintf("button %v", button), func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{
				visibility: hmenum.DuressVisibilityNotifyOnly, silent: true, button: button, alarmOff: true,
			})
			s.settle()
			if button {
				s.press()
			} else {
				s.contact(panicChannel, true)
			}
			s.await("the report", func() bool { return len(s.securityPublishes("event")) > 0 })
			s.settle()
			lines := make([]string, 0, 1)
			for _, p := range s.securityPublishes("event") {
				lines = append(lines, s.line("event", p.Payload))
			}
			if got := brief(lines, "event_type", "val", "class"); !slices.Equal(got, []string{"event triggered panic"}) {
				t.Errorf("reports = %q, want one panic", got)
			}
			if n := s.triggers.Load(); n != 0 {
				t.Fatalf("the engine opened %d incidents although it is off", n)
			}
			if st := s.retained("class/panic"); st.Val != false || len(s.securityPublishes("last_alarm")) != 0 {
				t.Errorf("the silent panic is retained: class %+v", st)
			}
		})
	}
}
