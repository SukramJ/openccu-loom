// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// TestCCUReachableConjoinsTheInterfaceFoldWithRegaLiveness is the defect in
// one table: the gate protects ReGa-scoped entities, so an interface fold
// alone cannot decide them.
//
// The load-bearing row is "interfaces up, ReGa down" — a ReGaHss that died
// or hung while `rfd`/`HMIPServer` keep serving. Before the conjunction it
// folded to `online`, and every sysvar, program and system score of that CCU
// kept showing its last value as current, indefinitely.
//
// The other two ReGa states are pinned here as well because they are
// decisions, not defaults: unknown must fold as if the signal did not exist
// (absence of evidence), and the two halves must be conjoined so that
// neither can veto the other.
//
// Falsifiability: drop the `&& rega != regaLivenessDown` term from
// [ccuReachable] and the two "rega down" rows fail.
func TestCCUReachableConjoinsTheInterfaceFoldWithRegaLiveness(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		interfaces map[string]bool
		rega       regaLivenessState
		want       bool
	}{
		{"interfaces up, rega serving", map[string]bool{"HmIP-RF": true}, regaLivenessServing, true},
		{"interfaces up, rega never probed", map[string]bool{"HmIP-RF": true}, regaLivenessUnknown, true},
		{"interfaces up, rega down", map[string]bool{"HmIP-RF": true}, regaLivenessDown, false},
		{"one interface down, rega serving", map[string]bool{"HmIP-RF": true, "CUxD": false}, regaLivenessServing, true},
		{"every interface down, rega serving", map[string]bool{"HmIP-RF": false}, regaLivenessServing, false},
		{"every interface down, rega down", map[string]bool{"HmIP-RF": false}, regaLivenessDown, false},
		{"nothing observed at all", nil, regaLivenessUnknown, true},
		{"nothing observed, rega down", nil, regaLivenessDown, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn := hub.NewConnectivity()
			for iface, up := range tc.interfaces {
				conn.OnState(iface, up)
			}
			hubModel := hub.NewHub("ccu-01").SetConnectivity(conn)
			if got := ccuReachable(hubModel, tc.rega); got != tc.want {
				t.Fatalf("ccuReachable(interfaces=%v, rega=%v) = %v, want %v",
					tc.interfaces, tc.rega, got, tc.want)
			}
		})
	}
}

// TestRegaLivenessSeparatesANegativeAnswerFromAFailureToGetOne pins the
// asymmetry that keeps a transient from flapping the fleet.
//
// An answer that is not "OK" is ReGa itself saying it is not serving, and it
// is acted on at once. A probe that does not complete is ambiguous — a
// saturated lighttpd, a duty-cycle burst, a DNS blip on the daemon's side —
// and the same transient tends to hit every CCU on a shared network
// together, so acting on one would grey out the whole fleet at once.
//
// Falsifiability: set regaLivenessFailureThreshold to 1, or route
// regaProbeNoAnswer through the same branch as regaProbeNotServing, and the
// "below the threshold" assertions fail.
func TestRegaLivenessSeparatesANegativeAnswerFromAFailureToGetOne(t *testing.T) {
	t.Parallel()

	t.Run("a not-serving answer flips immediately", func(t *testing.T) {
		t.Parallel()
		tr := newRegaLivenessTracker()
		tr.observe("ccu-01", regaProbeServing)
		if got := tr.observe("ccu-01", regaProbeNotServing); got != regaLivenessDown {
			t.Fatalf("a CCU that answered %q with something other than the readiness marker "+
				"is still %v — that is the hung-ReGa case the gate exists to catch",
				checkRegaPath, got)
		}
	})

	t.Run("failures below the threshold hold the previous conclusion", func(t *testing.T) {
		t.Parallel()
		// A threshold of one would make this whole distinction vanish: every
		// transient would be evidence, which is the fleet-wide flap the
		// constant exists to prevent. Assert it rather than let the loop
		// below silently run zero times.
		if regaLivenessFailureThreshold < 2 {
			t.Fatalf("regaLivenessFailureThreshold is %d: a single failed probe is then "+
				"enough to grey out a healthy CCU's whole hub plane",
				regaLivenessFailureThreshold)
		}
		tr := newRegaLivenessTracker()
		tr.observe("ccu-01", regaProbeServing)
		for i := 1; i < regaLivenessFailureThreshold; i++ {
			if got := tr.observe("ccu-01", regaProbeNoAnswer); got != regaLivenessServing {
				t.Fatalf("probe failure %d of %d already flipped the state to %v: one transient "+
					"would grey out every hub entity of a healthy CCU",
					i, regaLivenessFailureThreshold, got)
			}
		}
	})

	t.Run("the threshold-th consecutive failure is evidence", func(t *testing.T) {
		t.Parallel()
		tr := newRegaLivenessTracker()
		tr.observe("ccu-01", regaProbeServing)
		var got regaLivenessState
		for range regaLivenessFailureThreshold {
			got = tr.observe("ccu-01", regaProbeNoAnswer)
		}
		if got != regaLivenessDown {
			t.Fatalf("%d consecutive silences folded to %v: a CCU that has stopped answering "+
				"its own web server is the case the connectivity probe provably cannot see",
				regaLivenessFailureThreshold, got)
		}
	})

	t.Run("any answer breaks the run", func(t *testing.T) {
		t.Parallel()
		tr := newRegaLivenessTracker()
		tr.observe("ccu-01", regaProbeServing)
		for i := 1; i < regaLivenessFailureThreshold; i++ {
			tr.observe("ccu-01", regaProbeNoAnswer)
		}
		tr.observe("ccu-01", regaProbeServing)
		for i := 1; i < regaLivenessFailureThreshold; i++ {
			if got := tr.observe("ccu-01", regaProbeNoAnswer); got != regaLivenessServing {
				t.Fatalf("the failure run was not reset by an answer: state %v after %d "+
					"post-answer failures", got, i)
			}
		}
	})
}

// TestRegaLivenessLatchesOffAnEndpointTheCCURefuses is the guard against
// turning a firmware difference into a fleet-wide outage.
//
// A 401/403 (the CGI behind auth on that firmware) or a 404 (not there at
// all) is an answer about AUTHORISATION, never about ReGa. Folding it to
// "down" would grey out the hub plane of every CCU whose firmware differs;
// folding it to "serving" would claim evidence nobody gave. It latches the
// probe off instead and returns the CCU to unknown, which is exactly how the
// gate behaved before this signal existed.
//
// Falsifiability: classify 401/403/404 as regaProbeNotServing in
// [probeRegaLiveness], or drop the unsupported branch from
// [regaLivenessTracker.observe], and this fails.
func TestRegaLivenessLatchesOffAnEndpointTheCCURefuses(t *testing.T) {
	t.Parallel()
	tr := newRegaLivenessTracker()
	tr.observe("ccu-01", regaProbeNotServing)
	if got := tr.observe("ccu-01", regaProbeUnsupported); got != regaLivenessUnknown {
		t.Fatalf("an unaskable endpoint left the CCU at %v; it must return to unknown so the "+
			"gate folds as it did before the probe existed", got)
	}
	if !tr.unsupported("ccu-01") {
		t.Fatal("the probe was not latched off: the daemon would keep asking a question the " +
			"CCU has refused, every interval, forever")
	}
}

// TestProbeRegaLivenessClassifiesWhatTheCCUSaid covers the wire half: the
// four verdicts against a real HTTP server.
//
// Falsifiability: return regaProbeServing for a 200 with a non-marker body —
// the exact collapse [probeCCUReady] makes, which is right for a bring-up
// gate and wrong here — and the "still booting" case fails.
func TestProbeRegaLivenessClassifiesWhatTheCCUSaid(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		status  int
		body    string
		want    systemProbeResult
		closeIt bool
	}{
		{name: "ready", status: http.StatusOK, body: "OK\n", want: regaProbeServing},
		{name: "still booting", status: http.StatusOK, body: "", want: regaProbeNotServing},
		{name: "rega not answering", status: http.StatusOK, body: "NOK", want: regaProbeNotServing},
		{name: "behind auth", status: http.StatusUnauthorized, body: "denied", want: regaProbeUnsupported},
		{name: "forbidden", status: http.StatusForbidden, body: "denied", want: regaProbeUnsupported},
		{name: "absent", status: http.StatusNotFound, body: "nope", want: regaProbeUnsupported},
		{name: "server error", status: http.StatusBadGateway, body: "boom", want: regaProbeNoAnswer},
		{name: "nothing listening", closeIt: true, want: regaProbeNoAnswer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			url := srv.URL + checkRegaPath
			if tc.closeIt {
				srv.Close()
			} else {
				defer srv.Close()
			}
			got := probeRegaLiveness(context.Background(), srv.Client(), url)
			if got != tc.want {
				t.Fatalf("probeRegaLiveness = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestAHungRegaPublishesOfflineWhileEveryInterfaceIsUp is the end-to-end
// claim, and it is the user-visible defect: the CCU's radio processes keep
// serving, every interface reads reachable, and the gate has to say `offline`
// anyway because the values behind it are frozen.
//
// It drives one poll directly rather than waiting out the ticker, and it does
// so on a publisher that was never started — [HubMQTTPublisher.publish] then
// runs the job inline — so the assertion is about the fold and the byte, not
// about scheduling. It is also the poll's FIRST observation for this CCU,
// which is the one write the gate's dwell exempts; the dwell itself is the
// bridge's and is tested there.
//
// Falsifiability: make [HubMQTTPublisher.publishCCUReachability] ignore the
// tracker (pass regaLivenessUnknown) and the offline case fails.
func TestAHungRegaPublishesOfflineWhileEveryInterfaceIsUp(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		result systemProbeResult
		want   string
	}{
		{"rega serving", regaProbeServing, "true"},
		{"rega answered that it is not serving", regaProbeNotServing, "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, pub, publisher := hubDiscoveryFixture(t)
			conn := hub.NewConnectivity()
			conn.OnState("HmIP-RF", true)
			conn.OnState("BidCos-RF", true)
			c.HubModel.SetConnectivity(conn)

			b := publisher.wiring.Bridge()
			publisher.observeRegaLiveness(context.Background(), b, "ccu-01", c.HubModel, livenessOutcome(tc.result))

			var payload string
			var seen bool
			for _, p := range pub.Published() {
				if p.Topic == "openccu-loom/status/ccu-01/online" {
					payload, seen = plainVal(p.Payload), true
				}
			}
			if !seen {
				t.Fatalf("the per-CCU gate was never written; topics=%v", publishedTopics(pub))
			}
			if payload != tc.want {
				t.Fatalf("the CCU's online item = %q, want %q — every interface of this CCU reads "+
					"reachable, so only the ReGa half can decide it", payload, tc.want)
			}
		})
	}
}

// TestTheRegaTrackerSurvivesARewire is a claim about what a broker reconnect
// must NOT undo.
//
// [HubMQTTPublisher.Start] runs again on every broker connect and re-wires
// every central from scratch. The gate's own entries survive that by design
// (Reset re-opens levels without forgetting CCUs) and the first write after
// a reset is exempt from the dwell — so a liveness tracker rebuilt with the
// wiring would forget a ReGa already known to be dead and immediately
// republish a retained `online` for a CCU whose sysvars are frozen.
//
// Falsifiability: move the `rega: newRegaLivenessTracker()` initialisation
// out of the constructor and into Start, and this fails.
func TestTheRegaTrackerSurvivesARewire(t *testing.T) {
	t.Parallel()
	c, _, publisher := hubDiscoveryFixture(t)
	c.SetSystemInformation(central.SystemInfo{Serial: "3014F711A0001F0123456789"})
	publisher.rega.observe("ccu-01", regaProbeNotServing)

	publisher.Start(context.Background())
	defer publisher.Stop()
	publisher.Flush()

	if got := publisher.rega.state("ccu-01"); got != regaLivenessDown {
		t.Fatalf("the re-wire forgot that ReGa is down (state %v): the gate's first write "+
			"after a reset is exempt from the dwell, so this republishes `online` for a "+
			"CCU whose sysvars are frozen", got)
	}
}

// TestAHostlessCentralHasNoLivenessProbe pins the one configuration that
// cannot be probed. A central with no host has no URL to build, so its
// generation starts no poller and its liveness stays unknown, which folds
// exactly as the gate did before this signal existed.
func TestAHostlessCentralHasNoLivenessProbe(t *testing.T) {
	t.Parallel()
	if southLivenessFor(&config.CentralConfig{Name: "ccu-01", Host: "ccu.local", SystemType: hmenum.SystemTypeCCU}, nil) == nil {
		t.Fatal("a central with a host got no liveness probe")
	}
	if southLivenessFor(&config.CentralConfig{Name: "ccu-02", SystemType: hmenum.SystemTypeCCU}, nil) != nil {
		t.Fatal("a central without a host got a liveness probe: there is no URL to build")
	}
}

// probeFunc adapts a function to [LivenessProbe].
type probeFunc func(context.Context) systemProbeResult

func (f probeFunc) Probe(ctx context.Context) systemProbeResult { return f(ctx) }

// collectLiveness records every liveness outcome published on bus.
func collectLiveness(bus *events.Bus) (outcomes func() []hmenum.LivenessOutcome) {
	var mu sync.Mutex
	var got []hmenum.LivenessOutcome
	bus.Subscribe(func(e hmevent.CentralLivenessProbedEvent) {
		mu.Lock()
		got = append(got, e.Outcome)
		mu.Unlock()
	})
	return func() []hmenum.LivenessOutcome {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// TestLivenessPollStopWaitsForTheProbe pins the lifecycle contract of the
// poller: when its stop returns, nothing it started is still running.
// Cancelling the probe's context is not enough on its own: a poller still
// inside a probe would come back to publish for a central whose wiring has
// been torn down, alongside the next generation's poller.
//
// Falsifiability: make the returned stop a bare cancel() — dropping the
// `<-done` receive — and stop returns while the probe is still in flight.
func TestLivenessPollStopWaitsForTheProbe(t *testing.T) {
	t.Parallel()
	bus := events.NewBus()
	var inFlight atomic.Int32
	entered := make(chan struct{}, 1)
	stop := runLivenessPoll(context.Background(), bus, "ccu-01", probeFunc(func(context.Context) systemProbeResult {
		inFlight.Add(1)
		defer inFlight.Add(-1)
		select {
		case entered <- struct{}{}:
		default:
		}
		// A real probe is blocking network I/O against a CCU that may be
		// exactly the one that stopped answering.
		time.Sleep(150 * time.Millisecond)
		return regaProbeServing
	}), time.Millisecond, slog.New(slog.DiscardHandler))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		stop()
		t.Fatal("the poller never ran")
	}
	stop()
	if got := inFlight.Load(); got != 0 {
		t.Fatalf("stop returned with %d probe(s) still in flight", got)
	}
}

// TestLivenessPollPublishesEveryOutcomeAndStopsWhenRefused pins the two
// halves of the poller's contract: every outcome reaches the bus, the
// refusal included (a consumer that concluded "down" must see it to return
// to unknown), and a refusal ends the poll, because asking again is load
// with no signal in it.
//
// Falsifiability: return before the publish on an unsupported outcome and
// the last outcome is missing; drop the return after it and the probe
// count keeps growing.
func TestLivenessPollPublishesEveryOutcomeAndStopsWhenRefused(t *testing.T) {
	t.Parallel()
	bus := events.NewBus()
	outcomes := collectLiveness(bus)
	results := []systemProbeResult{regaProbeServing, regaProbeNotServing, regaProbeUnsupported}
	var probes atomic.Int32
	stop := runLivenessPoll(context.Background(), bus, "ccu-01", probeFunc(func(context.Context) systemProbeResult {
		n := probes.Add(1)
		return results[min(int(n), len(results))-1]
	}), time.Millisecond, slog.New(slog.DiscardHandler))
	defer stop()
	want := []hmenum.LivenessOutcome{hmenum.LivenessServing, hmenum.LivenessNotServing, hmenum.LivenessUnsupported}
	deadline := time.Now().Add(5 * time.Second)
	for len(outcomes()) < len(want) {
		if time.Now().After(deadline) {
			t.Fatalf("outcomes %v, want %v", outcomes(), want)
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if got := outcomes(); !slices.Equal(got, want) {
		t.Fatalf("outcomes %v, want %v", got, want)
	}
	if got := probes.Load(); got != int32(len(want)) {
		t.Fatalf("%d probes, want %d: the poll kept asking after the refusal", got, len(want))
	}
}

// TestRetractCentralDropsTheLivenessSubscription pins what a runtime
// removal must stop: an outcome that arrives after the retract (the
// central's poller ends with its generation, which may be later) must not
// re-fold the gate. With the tracker entry just forgotten,
// [regaLivenessTracker.observe] would take its seed branch and
// [mqtt.Bridge.RetractHubStatus] had just forgotten the debounced level, so
// the fold would SEED a retained `online` on the gate topic of a CCU that
// no longer exists. The orphan sweep is scoped to registered centrals, so
// nothing would ever reach that topic again.
//
// Falsifiability: drop the `p.unsubscribeRegaLiveness(u.Name())` call from
// RetractCentral and the post-retract outcome writes the gate.
func TestRetractCentralDropsTheLivenessSubscription(t *testing.T) {
	t.Parallel()
	c, pub, publisher := hubDiscoveryFixture(t)
	c.SetSystemInformation(central.SystemInfo{Serial: "3014F711A0001F0123456789"})
	conn := hub.NewConnectivity()
	conn.OnState("HmIP-RF", true)
	c.HubModel.SetConnectivity(conn)

	publisher.Start(context.Background())
	defer publisher.Stop()
	publisher.Flush()
	c.EventBus.Publish(hmevent.CentralLivenessProbedEvent{CentralName: "ccu-01", Outcome: hmenum.LivenessNotServing})
	publisher.Flush()
	if got := publisher.rega.state("ccu-01"); got != regaLivenessDown {
		t.Fatalf("the wired central did not read its liveness outcome (state %v)", got)
	}

	publisher.RetractCentral(c, nil)
	publisher.Flush()
	afterRetract := len(pub.Published())
	c.EventBus.Publish(hmevent.CentralLivenessProbedEvent{CentralName: "ccu-01", Outcome: hmenum.LivenessServing})
	publisher.Flush()
	for _, p := range pub.Published()[afterRetract:] {
		if p.Topic == "openccu-loom/status/ccu-01/online" {
			t.Fatalf("an outcome after the retract wrote %q to the gate of a removed CCU; "+
				"nothing ever reaches that topic again, so it stays retained forever",
				string(p.Payload))
		}
	}
}

// TestALatchedOffProbeRefoldsTheGateBeforeItLeaves is the highest-severity
// lifecycle defect of the ReGa half, and it is about ORDERING, not about the
// latch.
//
// The latch is the poller's last tick. [regaLivenessTracker.observe] has
// already moved the CCU back to [regaLivenessUnknown] by the time
// the poller stops, so the fold has
// just changed — from `offline` to `online` — and no later tick exists to
// write it. Returning before the re-fold left that write unwritten forever:
// a CCU whose previous verdict was `down` kept a retained `offline` on
// `<base>/<central>/hub/status` for the rest of the process, and under Home
// Assistant's `availability_mode: "all"` every sysvar, program,
// system-health, message and install-mode entity of it stayed permanently
// unavailable — on healthy hardware that is answering, with nothing on the
// wire naming the cause.
//
// The field sequence is the one
// [TestRegaLivenessLatchesOffAnEndpointTheCCURefuses] already models:
// ReGaHss hangs (`NotServing` → down), the CCU reboots into a firmware or a
// reverse proxy that answers 401/403/404 (`Unsupported` → latched off, back
// to unknown). Reverse-proxied CCUs are explicitly supported (see
// [ccuBaseURLFor]).
//
// The assertion is on the BYTE, not on the latch: the pre-existing latch
// test passes with the defect present, because the latch itself was never
// broken. The gate here is unwritten when the latching tick arrives — the
// state it is in after a broker reconnect re-opened it
// ([mqtt.Bridge.ResetRuntimeGates]) or after a write failed and was rolled
// back — so the re-fold is a seeding write and lands synchronously, without
// the gate's fifteen-second dwell.
//
// Falsifiability: return from [HubMQTTPublisher.observeRegaLiveness] before
// its `p.publish(...)` call when the outcome is unsupported — the pre-fix
// order — and the gate is never written at all.
func TestALatchedOffProbeRefoldsTheGateBeforeItLeaves(t *testing.T) {
	t.Parallel()
	c, pub, publisher := hubDiscoveryFixture(t)
	conn := hub.NewConnectivity()
	conn.OnState("HmIP-RF", true)
	c.HubModel.SetConnectivity(conn)

	// The verdict the earlier ticks reached: ReGa answered that it is not
	// serving, so the fold for this CCU is `offline`.
	if got := publisher.rega.observe("ccu-01", regaProbeNotServing); got != regaLivenessDown {
		t.Fatalf("setup: tracker is %v, want down", got)
	}

	b := publisher.wiring.Bridge()
	publisher.observeRegaLiveness(context.Background(), b, "ccu-01", c.HubModel, hmenum.LivenessUnsupported)

	var writes int
	var last string
	for _, p := range pub.Published() {
		if p.Topic == "openccu-loom/status/ccu-01/online" {
			writes++
			last = plainVal(p.Payload)
		}
	}
	if writes == 0 {
		t.Fatalf("the latch left the gate unwritten; topics=%v — the CCU's last verdict was "+
			"`down`, so its hub plane stays `offline` for the life of the process on "+
			"hardware that is healthy and answering", publishedTopics(pub))
	}
	if last != "true" {
		t.Fatalf("the CCU's online item = %q after the latch, want %q: the tracker is back at unknown, "+
			"which folds to reachable, and this tick is the last one that can say so", last, "true")
	}
	if got := publisher.rega.state("ccu-01"); got != regaLivenessUnknown {
		t.Fatalf("the latch left the tracker at %v, want unknown", got)
	}
}

// TestTheLivenessProbeStaysOnTheCCU pins that the probe asks no other address
// than the CCU's, with the TLS check and without it.
func TestTheLivenessProbeStaysOnTheCCU(t *testing.T) {
	t.Parallel()
	for _, cc := range []config.CentralConfig{{}, {TLS: true, TLSInsecureSkipVerify: true}} {
		foreign := 0
		other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { foreign++ }))
		ccu := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
		resp, err := regaLivenessClient(cc).Get(ccu.URL) //nolint:noctx // the client has a timeout
		if err == nil {
			_ = resp.Body.Close()
		}
		ccu.Close()
		other.Close()
		if err == nil || foreign != 0 {
			t.Errorf("TLS %v: err=%v, %d requests at the other address", cc.TLS, err, foreign)
		}
	}
}
