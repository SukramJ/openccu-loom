// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// fakeDwell is a [hubStatusGate.after] replacement that hands the pending
// callback to the test instead of to the clock.
//
// The dwell is fifteen real seconds. A test that waits it out is a test
// nobody runs; a test that shortens the production constant exercises a
// different debounce than the daemon ships. So the CLOCK is replaced and the
// constant is left alone: `armed` is what the gate would have waited for,
// and `fire` is the window elapsing.
type fakeDwell struct {
	mu      sync.Mutex
	pending []*fakeTimer
	waited  []time.Duration
}

type fakeTimer struct {
	fn      func()
	stopped bool
}

func (f *fakeTimer) Stop() bool {
	f.stopped = true
	return true
}

func (f *fakeDwell) after(d time.Duration, fn func()) hubStatusTimer {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &fakeTimer{fn: fn}
	f.pending = append(f.pending, t)
	f.waited = append(f.waited, d)
	return t
}

// fireAll runs every armed callback that was not stopped, in arm order.
func (f *fakeDwell) fireAll() {
	f.mu.Lock()
	pending := f.pending
	f.pending = nil
	f.mu.Unlock()
	for _, t := range pending {
		if !t.stopped {
			t.fn()
		}
	}
}

// arms is the TOTAL number of times the dwell was armed, live or stopped.
func (f *fakeDwell) arms() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waited)
}

func (f *fakeDwell) armed() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, t := range f.pending {
		if !t.stopped {
			n++
		}
	}
	return n
}

// writeLog records what reached the broker, in order.
//
// `err` is the broker refusing the write: when it is set the level is
// recorded as ATTEMPTED but reported as failed, which is what the gate has
// to treat as "the broker does not hold this".
type writeLog struct {
	mu       sync.Mutex
	levels   []bool
	attempts []bool
	err      error
}

func (w *writeLog) write(_ context.Context, _ string, online bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.attempts = append(w.attempts, online)
	if w.err != nil {
		return w.err
	}
	w.levels = append(w.levels, online)
	return nil
}

func (w *writeLog) fail(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.err = err
}

func (w *writeLog) seen() []bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]bool(nil), w.levels...)
}

func newFakeGate() (*hubStatusGate, *fakeDwell) {
	g := newHubStatusGate(hubStatusDwell)
	d := &fakeDwell{}
	g.after = d.after
	return g, d
}

// TestHubStatusGateSeedsTheFirstLevelImmediately pins the one write that is
// never debounced.
//
// Home Assistant holds an entity unavailable until EVERY topic in its
// `availability` list has reported a payload it recognises. Every CCU-scoped
// hub entity now lists this gate, so debouncing its first byte would grey
// out the whole hub plane for the dwell on every daemon start — against no
// previous level to flap with.
func TestHubStatusGateSeedsTheFirstLevelImmediately(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}

	if !g.observe(context.Background(), "ccu-01", true, log.write) {
		t.Fatal("the first observation did not write synchronously")
	}
	if got := log.seen(); len(got) != 1 || !got[0] {
		t.Fatalf("seeded %v, want exactly one online", got)
	}
	if dwell.armed() != 0 {
		t.Fatal("the seed armed the dwell — the first level must not wait")
	}
}

// TestHubStatusGateAbsorbsAFlapEntirely is the debounce's whole point: a
// level that does not survive the window is never written at all.
//
// The failure it prevents is not broker load. It is an operator watching
// Home Assistant while a radio module restarts and seeing every sysvar,
// program and system score of a working CCU blink out and come back — and
// every automation with an `unavailable` trigger firing on the blink.
func TestHubStatusGateAbsorbsAFlapEntirely(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write) // seed
	g.observe(ctx, "ccu-01", false, log.write)
	if dwell.armed() != 1 {
		t.Fatalf("armed %d dwells for the downward edge, want 1", dwell.armed())
	}
	// Back before the window elapses.
	g.observe(ctx, "ccu-01", true, log.write)
	dwell.fireAll()

	if got := log.seen(); len(got) != 1 || !got[0] {
		t.Fatalf("the flap reached the broker as %v, want only the seeded [true] — a level "+
			"that does not survive the dwell must not be written", got)
	}
}

// TestHubStatusGateWritesALevelThatHoldsTheWindow is the other side of the
// same coin: absorbing a flap must not absorb a real outage.
func TestHubStatusGateWritesALevelThatHoldsTheWindow(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write)
	g.observe(ctx, "ccu-01", false, log.write)
	if waited := dwell.waited[0]; waited != hubStatusDwell {
		t.Fatalf("waited %v, want the shipped dwell %v", waited, hubStatusDwell)
	}
	dwell.fireAll()

	if got := log.seen(); len(got) != 2 || got[1] {
		t.Fatalf("wrote %v, want [true false]", got)
	}
	// And the written level is now the one the gate debounces against.
	g.observe(ctx, "ccu-01", false, log.write)
	if n := len(log.seen()); n != 2 {
		t.Fatalf("re-observing the written level wrote again (%d writes)", n)
	}
}

// TestHubStatusGateDoesNotRestartTheWindowOnRepeatedEdges pins that the
// window starts at the FIRST edge, not the last.
//
// A restarting window is a livelock: a CCU whose interfaces keep reporting
// the same new level faster than the dwell would never have the level
// written, so a genuinely dead CCU could stay `online` indefinitely.
func TestHubStatusGateDoesNotRestartTheWindowOnRepeatedEdges(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write)
	for range 5 {
		g.observe(ctx, "ccu-01", false, log.write)
	}
	// Total arms, not live ones: a restart stops the old timer and arms a
	// new one, which leaves the live count at 1 and says nothing.
	if n := dwell.arms(); n != 1 {
		t.Fatalf("armed the dwell %d times, want 1 — the window starts at the first edge, "+
			"not the last, or a CCU whose interfaces keep re-reporting the same new level "+
			"could stay `online` while it is dead", n)
	}
	dwell.fireAll()
	if got := log.seen(); len(got) != 2 || got[1] {
		t.Fatalf("wrote %v, want [true false]", got)
	}
}

// TestHubStatusGateIsPerCentral: two CCUs must not debounce against each
// other's level.
func TestHubStatusGateIsPerCentral(t *testing.T) {
	t.Parallel()
	g, _ := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	if !g.observe(ctx, "ccu-01", true, log.write) {
		t.Fatal("ccu-01 did not seed")
	}
	if !g.observe(ctx, "ccu-02", false, log.write) {
		t.Fatal("ccu-02 did not seed — it debounced against ccu-01's level")
	}
	if got := log.seen(); len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("wrote %v, want [true false]", got)
	}
}

// TestHubStatusGateForgetRestoresTheSeed pins the retraction path: after a
// removal the broker holds no byte, so the next level must be seeded rather
// than debounced against a level nothing remembers.
func TestHubStatusGateForgetRestoresTheSeed(t *testing.T) {
	t.Parallel()
	g, _ := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write)
	g.forget("ccu-01")
	if !g.observe(ctx, "ccu-01", false, log.write) {
		t.Fatal("after forget the gate still debounced — a retracted topic has no level to " +
			"debounce against")
	}
}

// TestHubStatusGateCancellationBeatsAFiringTimer covers the race
// [hubStatusGate.fire] re-checks for. [time.Timer.Stop] returns false for a
// timer whose callback has already started, so a cancelling observe in that
// window cannot stop the goroutine — only make its write a no-op.
func TestHubStatusGateCancellationBeatsAFiringTimer(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write)
	g.observe(ctx, "ccu-01", false, log.write)
	// The cancelling observe lands first; the timer's goroutine runs anyway.
	g.observe(ctx, "ccu-01", true, log.write)
	g.mu.Lock()
	g.entries["ccu-01"].timer = nil // Stop() already lost the race
	g.mu.Unlock()
	for _, ft := range dwell.pending {
		ft.fn()
	}

	if got := log.seen(); len(got) != 1 {
		t.Fatalf("wrote %v, want only the seed — a cancelled write must not land late", got)
	}
}

// TestPublishHubReachabilityWritesTheDocumentedTopicAtQoS1 reads the topic
// and the delivery level back off the transport.
//
// QoS 1 for the same reason PR #803 pinned it for every other availability
// flip and retraction: a level is written only on a transition, so a lost
// one is not repaired by a later publish. A lost `offline` here IS the
// defect this topic exists to fix, left unfixed.
func TestPublishHubReachabilityWritesTheDocumentedTopicAtQoS1(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })

	if err := b.PublishHubReachability(context.Background(), "ccu-01", true); err != nil {
		t.Fatalf("publish: %v", err)
	}
	got, ok := rec.findTopic("gh/status/ccu-01/online")
	if !ok {
		t.Fatalf("nothing published to gh/ccu-01/hub/status; got %v", rec.records())
	}
	if statusVal(got.payload) != "true" {
		t.Errorf("payload %q, want a status object with val true", got.payload)
	}
	if !got.retain {
		t.Error("not retained — Home Assistant reads this gate on every restart")
	}
	if got.qos != QoS1 {
		t.Errorf("QoS %v, want QoS1", got.qos)
	}
}

// TestAnnounceOfflineWritesTheCCUGatesBeforeTheBridgeMarker is the LWT
// ordering pin.
//
// MQTT allows one will per connection and this daemon's is spent on
// `<base>/connected`, so the per-CCU gate cannot have one. On a graceful stop
// the broker discards the will, and this is the only path that ever writes
// the counterpart. The gates go FIRST so no instant exists in which the
// daemon has declared itself gone while its CCU gates still claim
// reachability.
func TestAnnounceOfflineWritesTheCCUGatesBeforeTheBridgeMarker(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rec.clear()
	if err := b.AnnounceOffline(ctx); err != nil {
		t.Fatalf("announce offline: %v", err)
	}

	gate, bridge := -1, -1
	for i, r := range rec.records() {
		switch r.topic {
		case "gh/status/ccu-01/online":
			if statusVal(r.payload) != "false" {
				t.Errorf("gate payload %q, want a status object with val false", r.payload)
			}
			gate = i
		case "gh/connected":
			if r.payload != "0" {
				t.Errorf("instance level %q, want 0", r.payload)
			}
			bridge = i
		}
	}
	if gate < 0 {
		t.Fatalf("the per-CCU gate was never written offline; got %v", rec.records())
	}
	if bridge < 0 {
		t.Fatalf("the bridge marker was never written; got %v", rec.records())
	}
	if gate > bridge {
		t.Errorf("bridge marker at %d, CCU gate at %d — the gates must go first, so the "+
			"daemon never declares itself gone while a CCU gate still claims reachability",
			bridge, gate)
	}
}

// TestRetractHubStatusClearsTheTopicAndTheLevel pins the removal path: a
// removed CCU gets its claim deleted, not set to `offline`, and the gate
// forgets the level so a later re-wire seeds again.
func TestRetractHubStatusClearsTheTopicAndTheLevel(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rec.clear()
	if err := b.RetractHubStatus(ctx, "ccu-01"); err != nil {
		t.Fatalf("retract: %v", err)
	}
	got, ok := rec.findTopic("gh/status/ccu-01/online")
	if !ok {
		t.Fatalf("nothing published to the gate topic; got %v", rec.records())
	}
	if got.payload != "" {
		t.Errorf("payload %q, want empty — a removed CCU's claim is deleted, not set offline",
			got.payload)
	}
	if len(b.hubStatus.centrals()) != 0 {
		t.Error("the gate still remembers a level for a retracted topic")
	}
}

// TestTheShutdownCounterpartReachesAGateAReconnectReopened pins what
// [hubStatusGate.centrals] answers with: every CCU the gate has OBSERVED a
// level for, not every CCU whose level it has successfully written.
//
// The two sets differ for as long as a reconnect lasts.
// [Bridge.ResetRuntimeGates] clears the written flag of every entry on every
// reconnect, because the broker may have come back without the bytes — while
// the bytes may equally still be there, which is the case a broker that only
// dropped this daemon's socket produces. A shutdown in that window is a
// graceful stop, so the broker discards the will, and the per-CCU counterpart
// is the only thing that can say the CCU is no longer being reported on.
// Filtering `centrals` on `written` skips exactly those CCUs, and every
// CCU-scoped hub entity behind them stays `available` with its last value for
// as long as the daemon is down — the failure the counterpart exists to
// prevent, reintroduced on the one path where it is invisible.
func TestTheShutdownCounterpartReachesAGateAReconnectReopened(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// A reconnect: the gate is re-opened, so nothing is recorded as written
	// any more, while the broker may well still hold the `online`.
	b.ResetRuntimeGates()

	rec.clear()
	b.announceHubStatusOffline(ctx)

	got, ok := rec.findTopic("gh/status/ccu-01/online")
	if !ok {
		t.Fatalf("the shutdown counterpart never reached a CCU whose gate a reconnect had "+
			"re-opened, so its hub entities stay available with their last value for the whole "+
			"downtime; got %v", rec.records())
	}
	if statusVal(got.payload) != "false" {
		t.Errorf("shutdown counterpart payload %q, want a status object with val false", got.payload)
	}
}

// --- reconnect + failed-write regressions ---------------------------------

// errGateWriteRefused is the broker refusing a gate write.
var errGateWriteRefused = errors.New("test: broker refused the write")

// TestHubStatusIsReseededAfterABrokerReconnect is the reconnect pin, and it
// is the whole reason [hubStatusGate.Reset] exists.
//
// A broker restarted without a persistent retained store holds no byte on
// this topic while the daemon stays up. Nothing rebuilds the gate on that
// path — the bridge is only rebuilt on a config reload — so the re-seed that
// [HubMQTTPublisher.Start] queues on every connect folds to the SAME level
// the gate already remembers. Before the fix that wrote nothing at all,
// while the hub discovery configs naming this topic were republished beside
// it: every sysvar, program, system-score, message-aggregate, install-mode
// and hub-update entity of that CCU sat `unavailable` under
// `availability_mode: "all"`, with nothing on the wire naming the cause,
// until that CCU's reachability changed — on a healthy CCU, never.
//
// Falsifiability: drop `b.hubStatus` from [NewBridge]'s gate list, or make
// [hubStatusGate.Reset] a no-op, and the reseed assertion fails.
func TestHubStatusIsReseededAfterABrokerReconnect(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if _, ok := rec.findTopic("gh/status/ccu-01/online"); !ok {
		t.Fatalf("the seed never reached the broker; got %v", rec.records())
	}

	// The broker restarts and loses its retained store. The daemon's
	// reconnect hooks run, then the hub publisher re-seeds the unchanged fold.
	rec.clear()
	b.ResetRuntimeGates()
	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("reseed: %v", err)
	}

	got, ok := rec.findTopic("gh/status/ccu-01/online")
	if !ok {
		t.Fatalf("the gate was not republished after the reconnect, so the broker holds "+
			"no byte and every CCU-scoped hub entity stays unavailable; got %v", rec.records())
	}
	if statusVal(got.payload) != "true" {
		t.Errorf("payload %q, want a status object with val true", got.payload)
	}
	if !got.retain {
		t.Error("the reseed is not retained — HA reads this gate on every restart")
	}
}

// gateShape reports whether a [Bridge] field is a dedup gate, and under which
// type [NewBridge] has to register it in `b.gates`.
//
// It asks the pointer type as well as the field type, and that is not a
// formality. A gate has to mutate itself to reset, so its `Reset` carries a
// pointer receiver; a field holding such a gate BY VALUE therefore does not
// satisfy [runtimeGate] itself, and registering it means writing `&b.field`
// — the one extra character a developer forgets. Asking only the field type
// made the audit blind to exactly the mistake it exists to catch: a
// value-held gate passed it while never being reset, and after a broker
// restart without a persistent retained store an unreset gate answers
// "already published" for bytes nothing holds.
//
// Recognition is still by the `Reset()` method, i.e. by name. There is no
// reflective handle on "this field memoizes what was last published" — a
// bare map is the counter-example, and the reason [Bridge.configCache] needs
// a [configCacheGate] field beside it to be visible here at all.
func gateShape(ft reflect.Type) (reflect.Type, bool) {
	gateIface := reflect.TypeFor[runtimeGate]()
	switch {
	case ft.Implements(gateIface):
		return ft, true
	case reflect.PointerTo(ft).Implements(gateIface):
		return reflect.PointerTo(ft), true
	default:
		return nil, false
	}
}

// TestAValueHeldGateIsStillAGate pins [gateShape] against the shape that
// slipped past its predecessor.
//
// The audit below is only structural for the gates it can recognise. It used
// to recognise a gate as "a field whose own type has Reset()", which is true
// of every gate the bridge happens to hold by pointer today and false of any
// gate held by value — a one-character difference at the field declaration,
// and a silently unreset gate in production.
func TestAValueHeldGateIsStillAGate(t *testing.T) {
	t.Parallel()
	byPointer, ok := gateShape(reflect.TypeFor[*valueHeldGate]())
	if !ok {
		t.Fatal("a pointer-held gate is not recognised as a gate at all")
	}
	if byPointer != reflect.TypeFor[*valueHeldGate]() {
		t.Errorf("a pointer-held gate must register as %v, got %v", reflect.TypeFor[*valueHeldGate](), byPointer)
	}
	byValue, ok := gateShape(reflect.TypeFor[valueHeldGate]())
	if !ok {
		t.Fatal("a gate held by value is not recognised as a gate, so a bridge field holding one " +
			"passes the registration audit while ResetRuntimeGates never reaches it")
	}
	if byValue != reflect.TypeFor[*valueHeldGate]() {
		t.Errorf("a value-held gate must register as %v — `&b.field`, the step that gets "+
			"forgotten — got %v", reflect.TypeFor[*valueHeldGate](), byValue)
	}
	if _, ok := gateShape(reflect.TypeFor[map[string][]byte]()); ok {
		t.Error("a bare map is reported as a gate; recognition is by the Reset method, and a " +
			"map has none — which is why a map-shaped dedup cache needs a gate field beside it")
	}
}

// valueHeldGate is a dedup gate with the receiver every gate needs — a gate
// that cannot mutate itself cannot open — declared here so the audit's own
// recognition rule can be stated on a type the bridge does not hold.
type valueHeldGate struct{ open bool }

func (g *valueHeldGate) Reset() { g.open = true }

// TestEveryBridgeDedupGateIsRegisteredForReset is the structural half of the
// same defect.
//
// The per-CCU reachability gate was added as a third dedup gate on the
// bridge and none of the four call sites of [Bridge.ResetRuntimeGates]
// learned about it, because that method named its gates one by one. It now
// walks [Bridge.gates] instead, and this test is what makes the list
// complete: any field of [Bridge] whose type can be reset is a gate the
// reconnect path must reach, so a fourth one added without registration
// fails here rather than silently in production.
//
// Falsifiability: remove any entry from the gate list in [NewBridge] and
// this test names the field that is missing.
func TestEveryBridgeDedupGateIsRegisteredForReset(t *testing.T) {
	t.Parallel()
	b := newDeepBridge(t, &recordingPublisher{})

	// Registration is checked by identity, not by type: since ADR 0083 the
	// state plane and the `online` plane are both a
	// [hapublisher.StatePublisher], so two gate fields share one type and a
	// type set would let either go unregistered behind the other.
	registered := map[uintptr]bool{}
	for i, g := range b.gates {
		if g == nil {
			t.Fatalf("gate %d is nil — a nil gate is a gate that is never reset", i)
		}
		registered[reflect.ValueOf(g).Pointer()] = true
	}

	bv := reflect.ValueOf(b).Elem()
	rt := bv.Type()
	found := 0
	for i := range rt.NumField() {
		f := rt.Field(i)
		want, isGate := gateShape(f.Type)
		if !isGate {
			continue
		}
		found++
		fv := bv.Field(i)
		var ptr uintptr
		if f.Type.Kind() == reflect.Pointer {
			ptr = fv.Pointer()
		} else {
			ptr = fv.Addr().Pointer()
		}
		if !registered[ptr] {
			t.Errorf("Bridge.%s (%v) is a dedup gate that NewBridge never appends to b.gates, "+
				"so ResetRuntimeGates does not reach it: after a broker restart without a "+
				"retained store it keeps answering \"already published\" for bytes nothing holds "+
				"(register it as %v)",
				f.Name, f.Type, want)
		}
	}
	if found == 0 {
		t.Fatal("no gate-shaped field found on Bridge — this guard has stopped guarding anything")
	}
	if len(registered) != found {
		t.Errorf("b.gates holds %d distinct gates but Bridge has %d gate fields",
			len(registered), found)
	}
}

// TestHubStatusGateDoesNotRecordALevelTheBrokerRefused pins the rule
// go-hamqtt's own state gate states: a level is remembered only once the
// broker has taken it.
//
// A gate that records first publishes the level exactly once ever. The next
// identical observation hits the dedup and writes nothing, so a single
// failed seed leaves this topic empty for the life of the process — and an
// empty availability topic under `availability_mode: "all"` is a
// permanently unavailable entity, not a degraded one.
//
// Falsifiability: record the level before the write instead of rolling it
// back (`e.written, e.level = true, online` with no [hubStatusGate.settle])
// and the retry assertion fails.
func TestHubStatusGateDoesNotRecordALevelTheBrokerRefused(t *testing.T) {
	t.Parallel()
	g, _ := newFakeGate()
	log := &writeLog{}
	log.fail(errGateWriteRefused)

	g.observe(context.Background(), "ccu-01", true, log.write)
	if got := log.seen(); len(got) != 0 {
		t.Fatalf("the refused write is logged as landed: %v", got)
	}

	log.fail(nil) // the broker is healthy again
	g.observe(context.Background(), "ccu-01", true, log.write)

	got := log.seen()
	if len(got) != 1 || !got[0] {
		t.Fatalf("after a refused seed the level was never retried; landed %v — "+
			"the gate topic stays empty and every CCU-scoped hub entity stays unavailable", got)
	}
}

// TestHubStatusGateDoesNotRecordAFailedDebouncedWrite is the same rule on
// the dwell's own goroutine, which is where it actually bites.
//
// Production trigger: a CCU flips unreachable and arms the fifteen-second
// dwell, capturing the hub publisher's worker context. Inside that window a
// reconnect or a ready-driven re-wire calls Start, which Stops the previous
// worker first and cancels that context. The dwell fires, the publish fails
// on the cancelled context — and a gate that had already recorded `offline`
// then treats the re-assert that follows as a no-op, leaving a retained
// `online` on the broker for a CCU that is gone. That is exactly the defect
// this topic was added to fix.
//
// Falsifiability: drop the [hubStatusGate.settle] call from
// [hubStatusGate.fire] and the re-assert assertion fails.
func TestHubStatusGateDoesNotRecordAFailedDebouncedWrite(t *testing.T) {
	t.Parallel()
	g, dwell := newFakeGate()
	log := &writeLog{}
	ctx := context.Background()

	g.observe(ctx, "ccu-01", true, log.write)
	g.observe(ctx, "ccu-01", false, log.write)
	if dwell.armed() != 1 {
		t.Fatalf("the dwell was not armed: %d", dwell.armed())
	}

	log.fail(errGateWriteRefused)
	dwell.fireAll()
	log.fail(nil)

	// The CCU is still gone, and the next fold says so.
	g.observe(ctx, "ccu-01", false, log.write)
	if dwell.armed() != 1 {
		t.Fatalf("the re-assert did not arm a new dwell (%d armed) — the gate still "+
			"believes the failed `offline` reached the broker", dwell.armed())
	}
	dwell.fireAll()

	got := log.seen()
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("landed %v, want [online offline] — `offline` never reached the broker "+
			"after the failed debounced write, so the retained `online` stands for a CCU "+
			"that is gone", got)
	}
}

// TestHubStatusFailedSeedIsRetriedThroughTheBridge is the bridge-level
// counterpart: the gate, the shared availability publisher and the error
// path of [Bridge.PublishHubReachability] together.
//
// Falsifiability: return nil from the publish closure in
// [Bridge.PublishHubReachability] regardless of the publisher's error, and
// the gate records the refused level again.
func TestHubStatusFailedSeedIsRetriedThroughTheBridge(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()

	rec.err = errGateWriteRefused
	if err := b.PublishHubReachability(ctx, "ccu-01", true); err == nil {
		t.Fatal("the refused seed was reported as successful")
	}
	rec.err = nil
	rec.clear()

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("retry: %v", err)
	}
	got, ok := rec.findTopic("gh/status/ccu-01/online")
	if !ok {
		t.Fatalf("the gate topic was never written after a refused seed; got %v", rec.records())
	}
	if statusVal(got.payload) != "true" {
		t.Errorf("payload %q, want a status object with val true", got.payload)
	}
}

// TestHubReachabilityDrivesTheConnectedLevel pins the daemon-wide half of
// availability under ADR 0083: `<base>/connected` is 1 while no central is
// reachable and 2 while at least one is, and it follows the per-CCU gates —
// the seed, a second central, and a removal.
//
// Falsifiability: drop [Bridge.syncConnected] from the gate's write and the
// level never leaves 1; compute it from the last write only and the
// second-central arm drops it back to 1 while ccu-01 is still reachable.
func TestHubReachabilityDrivesTheConnectedLevel(t *testing.T) {
	t.Parallel()
	rec := &recordingPublisher{}
	b := newDeepBridge(t, rec, func(c *BridgeConfig) { c.Base = "gh" })
	ctx := context.Background()
	level := func() string {
		got := ""
		for _, r := range rec.records() {
			if r.topic == "gh/connected" {
				got = r.payload
			}
		}
		return got
	}

	if err := b.PublishHubReachability(ctx, "ccu-01", true); err != nil {
		t.Fatalf("seed ccu-01: %v", err)
	}
	if got := level(); got != "2" {
		t.Fatalf("connected after a reachable central = %q, want 2", got)
	}
	if err := b.PublishHubReachability(ctx, "ccu-02", false); err != nil {
		t.Fatalf("seed ccu-02: %v", err)
	}
	if got := level(); got != "2" {
		t.Fatalf("connected with one of two centrals reachable = %q, want 2", got)
	}
	if err := b.RetractHubStatus(ctx, "ccu-01"); err != nil {
		t.Fatalf("retract ccu-01: %v", err)
	}
	if got := level(); got != "1" {
		t.Fatalf("connected with no central reachable = %q, want 1", got)
	}
}
