// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/bridge"
	"thingfabric.dev/go-fabric/clock/clocktest"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	matterendpoint "thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/im"
	"thingfabric.dev/go-fabric/im/subscription"
	"thingfabric.dev/go-fabric/mdns"
	"thingfabric.dev/go-fabric/secure/channel"
	"thingfabric.dev/go-fabric/secure/operational"
	"thingfabric.dev/go-fabric/tlv"
	"thingfabric.dev/go-fabric/transport/message"
	"thingfabric.dev/go-fabric/transport/mrp"

	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// openedExchange names an exchange as Matter does: by its id and by the side
// that opened it.
type openedExchange struct {
	id       datatype.ExchangeID
	byBridge bool
}

// scenarioHarness drives a single scenario file end-to-end against a
// real Bridge + real CASE session pair on UDP loopback. The bridge is
// driven exclusively through go-fabric's published API: everything the
// harness needs to observe or provoke either travels over the wire or
// goes through an exported method, which makes the corpus an exercise
// of that API as much as of the bridge behind it.
type scenarioHarness struct {
	t  *testing.T
	s  *scenario
	br *bridge.Bridge

	peerConn *net.UDPConn
	peerAddr *net.UDPAddr
	bridgeIn *net.UDPAddr

	bridgeNodeID datatype.NodeID
	peerNodeID   datatype.NodeID

	subMgr *subscription.Manager

	// Per-subscription state, indexed in scenario order. Each
	// subscription has its own (bridgeSess, peerSess) pair and its
	// own *subscription.Subscription. peerSessionByID is the
	// reverse-lookup for inbound peer datagrams (the harness sees
	// only the session id in the header).
	subs            []*subscription.Subscription
	peerSessions    []*channel.Session
	peerSessionByID map[datatype.SessionID]*channel.Session

	topology *scenarioTopology

	// anchored is set when the scenario declares no topology and runs on
	// anchorTopology, its subscriptions anchored on anchorPath.
	anchored bool

	// seenExchanges are the exchange ids this scenario has met so far —
	// the peer's subscribe exchanges and every exchange of an outbound
	// datagram — against which exchange_id_fresh holds a new one.
	seenExchanges map[openedExchange]bool

	// t0 anchors deterministic engine ticks; captured immediately
	// before the subscriptions are established, so engine_tick_at
	// offsets relate to subscription admission time.
	t0 time.Time

	// engineClock is the subscription engine's clock when a step drives
	// the engine's ticks itself (engine_tick_at, fire_attribute_change):
	// its ticker fires only when [scenarioHarness.engineTick] moves it.
	// nil for a scenario the engine ticks for on the wall clock.
	engineClock *clocktest.Fake

	// fireAt is the engine moment of the last fire_attribute_change
	// tick; the next one runs at least one floor later.
	fireAt time.Time

	bindings   map[string]any
	logCapture *scenarioLogCapture

	// seenCounters records, per session, the MRP message counters the
	// peer has already taken delivery of. A datagram whose counter is
	// in here is a retransmission: MRP re-ships a reliable message
	// until it is acknowledged, so the same ReportData can arrive
	// twice with nothing wrong. A real controller drops the duplicate
	// (Spec §4.6.7); this peer did not, so a step reading "the next
	// message" could be handed the previous one — which is how
	// dataversion__monotonic_per_cluster came to compare a
	// DataVersion against itself.
	seenCounters map[datatype.SessionID]map[datatype.MessageCounter]struct{}

	// skippedAcks / skippedDupes count what the filter absorbed, and
	// are reported at the end of the run. They are the evidence that
	// the filter did anything: a scenario that goes green while both
	// are zero was not fixed by it.
	skippedAcks  int
	skippedDupes int
}

// Per-subscription session keys derive from a fixed base + the
// subscription index so multi-subscription scenarios get distinct
// AES-CCM-128 contexts. Wire bytes are deterministic across runs
// except for message counters and exchange IDs (the harness binds
// those via $vars).
const (
	scenarioBridgeNodeID datatype.NodeID = 0xBBBBAAAA
	scenarioPeerNodeID   datatype.NodeID = 0xCCCCDDDD
)

// peerInitialCounter is the MRP counter the peer's session for
// subscription idx emits on its FIRST datagram. channel.Config's
// InitialCounter primes the counter with this exact value
// (secure/channel/session.go seeds mrp.NewCounterFromSeed, which stores
// the seed verbatim), and Counter.NextNoRollover returns the current
// value before advancing — so no offset separates the seed from the
// first counter on the wire.
//
// Both the session seed and the subscription target's anchor derive
// from this one function, because the two must stay exactly one apart:
// see establishSubscription for what a drift between them costs.
func peerInitialCounter(idx int) datatype.MessageCounter {
	return 200 + datatype.MessageCounter(idx)*1000 //nolint:gosec // G115: idx is bounded by the subscription count
}

// scenarioReadDeadline bounds every blocking read on the peer socket.
// Long enough to absorb the engine's MinIntervalFloor gate (1 s in the
// harness default) plus one MRP backoff.
const scenarioReadDeadline = 2 * time.Second

// newScenarioHarness fully wires a harness for s:
//   - Bridge built with a captured logger so log-record assertions work.
//   - CASE session pair per subscription, injected via AttachSessionLookup.
//   - Real subscription.Manager attached, wired to the bridge's own
//     Reporter, so the engine ships through the production path.
//   - Every subscription the scenario declares (unless it opts out with
//     skip_auto_subscribe) established off the wire — see
//     establishSubscription. Bring-up emits no datagram at all, so a
//     scenario's first step measures its own traffic and nothing else.
func newScenarioHarness(t *testing.T, s *scenario) *scenarioHarness {
	t.Helper()

	logCap := newScenarioLogCapture()
	logger := slog.New(logCap)

	// A scenario without a topology still needs one attribute the bridge
	// serves: its subscriptions are established over the wire, and a
	// Subscribe whose paths match nothing is refused (go-fabric
	// bridge/subscribe.go, the no_match stage, after matter.js
	// ServerSubscription.ts). The module's empty assembly serves no
	// attribute a subscriber can read, so such a scenario runs on the
	// smallest named topology and anchors its Subscribe on that topology's
	// OnOff attribute (see establishSubscription).
	topologyName := s.Given.Topology
	anchored := topologyName == ""
	if anchored {
		topologyName = anchorTopology
	}
	topology, err := resolveTopology(topologyName)
	if err != nil {
		t.Fatalf("scenario: topology: %v", err)
	}
	// A named topology carries its own assembler, because only the host can
	// project its device model into endpoint specs.
	//
	// No endpoint store is passed: bridge.New used to take one and never read
	// it, so the harness held an instance solely to hand over. The topology's
	// own store still backs its assembler; what went away is the pretence
	// that the bridge shared it.
	snapshotter := topology.snapshotter

	br, err := bridge.New(
		snapshotter,
		mdns.NewNoop(),
		bridge.Config{
			Version: interfaces.MatterProfile(),
			Listen:  "127.0.0.1:0",
		},
		logger,
	)
	if err != nil {
		t.Fatalf("scenario: bridge New: %v", err)
	}
	// Scenarios exercise the wire, not the AccessControl entries: they drive
	// operational reads on fabrics no scenario ever provisions an ACL for.
	// An unwired source denies those, so the harness states its opt-out
	// rather than inheriting it — the scenario for per-fabric projection
	// otherwise reports an empty AttributeDataIB, which reads as a codec
	// defect rather than as a denied read.
	if err := br.AttachACLLister(matterendpoint.UnenforcedACL{}); err != nil {
		t.Fatalf("scenario: attach ACL lister: %v", err)
	}

	// Engage MRP before Start, which is the order the daemon uses and the
	// only order that spawns the bridge's ack pump. The pump both answers
	// the peer's owed acks and retransmits un-acked reliable output, so
	// the retransmit scenario needs it running: go-fabric exports no
	// single-shot tick for the outbound half.
	if err := br.AttachAckTracker(mrp.NewAckTracker(50 * time.Millisecond)); err != nil {
		t.Fatalf("scenario: attach ack tracker: %v", err)
	}

	if len(s.Given.Subscriptions) == 0 {
		t.Fatalf("scenario: given carries no subscriptions; loader bug?")
	}

	bridgeSessionByID := make(map[datatype.SessionID]*channel.Session, len(s.Given.Subscriptions))
	peerSessionByID := make(map[datatype.SessionID]*channel.Session, len(s.Given.Subscriptions))
	peerSessions := make([]*channel.Session, len(s.Given.Subscriptions))

	for i, spec := range s.Given.Subscriptions {
		bridgeKey := bytes.Repeat([]byte{0xA0 | byte(i)}, 16)
		peerKey := bytes.Repeat([]byte{0xB0 | byte(i)}, 16)
		bSess, err := channel.New(channel.Config{
			EncryptKey:     bridgeKey,
			DecryptKey:     peerKey,
			LocalNodeID:    scenarioBridgeNodeID,
			PeerNodeID:     scenarioPeerNodeID,
			InitialCounter: 100 + datatype.MessageCounter(i)*1000, //nolint:gosec // G115: i is bounded by the subscription count
		})
		if err != nil {
			t.Fatalf("scenario: bridge session[%d]: %v", i, err)
		}
		pSess, err := channel.New(channel.Config{
			EncryptKey:     peerKey,
			DecryptKey:     bridgeKey,
			LocalNodeID:    scenarioPeerNodeID,
			PeerNodeID:     scenarioBridgeNodeID,
			InitialCounter: peerInitialCounter(i),
		})
		if err != nil {
			t.Fatalf("scenario: peer session[%d]: %v", i, err)
		}
		if _, dupe := bridgeSessionByID[spec.SessionID]; dupe {
			t.Fatalf("scenario: subscriptions[%d]: session_id %d already used by an earlier subscription", i, spec.SessionID)
		}
		bridgeSessionByID[spec.SessionID] = bSess
		peerSessionByID[spec.SessionID] = pSess
		peerSessions[i] = pSess
	}

	fabricByID := make(map[datatype.SessionID]datatype.FabricIndex, len(s.Given.Subscriptions))
	for _, spec := range s.Given.Subscriptions {
		fabricByID[spec.SessionID] = spec.fabric()
	}
	// The lookup describes each scenario session in one DescriptorFor —
	// its fabric, its subject (the harness's one CASE peer) and its CASE
	// auth mode.
	if err := br.AttachSessionLookup(scenarioFabricResolver{
		sessions: bridgeSessionByID,
		fabrics:  fabricByID,
	}); err != nil {
		t.Fatalf("scenario: attach session lookup: %v", err)
	}

	// AttachSubscriptionManager installs the bridge's own report sender,
	// so engine-tick step kinds drive the production ship path.
	// A scenario whose steps tick the engine themselves runs it on a fake
	// clock, so no wall-clock tick drains a dirty mark before the step
	// chose the moment; every other scenario relies on the engine's own
	// cadence and keeps the wall clock.
	var engineClock *clocktest.Fake
	if drivesEngineTicks(s) {
		engineClock = clocktest.New(time.Now())
	}
	subCfg := subscription.Config{Version: interfaces.MatterProfile()}
	if engineClock != nil {
		subCfg.Clock = engineClock
	}
	subMgr := subscription.NewManager(subCfg, logger)
	if err := br.AttachSubscriptionManager(subMgr); err != nil {
		t.Fatalf("scenario: attach subscription manager: %v", err)
	}
	// The remaining required ports. The scenario sessions live in the
	// lookup above, not in a registry: no handshake runs, so the registry
	// stays empty and no CASE handler is ever resolved.
	if err := br.AttachSessionRegistry(operational.NewManager()); err != nil {
		t.Fatalf("scenario: attach session registry: %v", err)
	}
	if err := br.AttachCaseHandlerProvider(bridge.NewPerExchangeCaseProvider(nil)); err != nil {
		t.Fatalf("scenario: attach CASE handler provider: %v", err)
	}
	// On the fake clock the engine's ticker fires only when a step moves
	// the clock, so starting it here gives those scenarios no tick of
	// their own.
	subMgrCtx, subMgrCancel := context.WithCancel(context.Background())
	subMgr.Start(subMgrCtx)
	t.Cleanup(func() {
		subMgrCancel()
		subMgr.Stop()
	})

	startCtx, startCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer startCancel()
	if err := br.Start(startCtx); err != nil {
		t.Fatalf("scenario: bridge Start: %v", err)
	}
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer stopCancel()
		_ = br.Stop(stopCtx)
	})

	bridgeIn, err := net.ResolveUDPAddr("udp", br.LocalAddr())
	if err != nil {
		t.Fatalf("scenario: resolve bridge addr %q: %v", br.LocalAddr(), err)
	}

	peerConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("scenario: peer ListenUDP: %v", err)
	}
	t.Cleanup(func() { _ = peerConn.Close() })
	peerAddr, ok := peerConn.LocalAddr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("scenario: unexpected peer addr type %T", peerConn.LocalAddr())
	}

	h := &scenarioHarness{
		t:               t,
		s:               s,
		br:              br,
		peerConn:        peerConn,
		peerAddr:        peerAddr,
		bridgeIn:        bridgeIn,
		bridgeNodeID:    scenarioBridgeNodeID,
		peerNodeID:      scenarioPeerNodeID,
		subMgr:          subMgr,
		engineClock:     engineClock,
		subs:            make([]*subscription.Subscription, len(s.Given.Subscriptions)),
		peerSessions:    peerSessions,
		peerSessionByID: peerSessionByID,
		topology:        topology,
		anchored:        anchored,
		bindings:        make(map[string]any),
		seenCounters:    make(map[datatype.SessionID]map[datatype.MessageCounter]struct{}),
		logCapture:      logCap,
	}

	h.t0 = time.Now()
	if h.engineClock != nil {
		h.t0 = h.engineClock.Now()
	}
	for i, spec := range s.Given.Subscriptions {
		if spec.SkipAutoSubscribe {
			continue
		}
		h.establishSubscription(i, spec)
	}
	return h
}

// establishSubscription puts one subscription in place the way a
// controller does: a SubscribeRequest on the subscription's exchange,
// every priming ReportData chunk answered with a StatusResponse, the
// SubscribeResponse acknowledged. The bridge decrypts the request, so it
// anchors its duplicate-detection window for the session itself and
// captures the report target from the request's own headers.
//
// The setup traffic must not reach the first measured step. After the
// SubscribeResponse the harness therefore keeps reading until the socket
// stays quiet for settleQuiet: the bridge's standalone acks for the
// StatusResponses (sent on its own cadence, go-fabric
// transport/mrp/ack.go) and any retransmission land here and are
// discarded, so the scenario's first step observes only what it
// provoked.
func (h *scenarioHarness) establishSubscription(idx int, spec scenarioSubSpec) {
	h.t.Helper()
	ctx := fmt.Sprintf("scenario: setup subscribe[%d]", idx)

	paths := h.pathsOf(spec, false)
	if h.anchored && !slices.Contains(paths, anchorPath) {
		// The scenario's own paths may name endpoints its anchor topology
		// does not have; the anchor makes the Subscribe match. It is
		// dirty-marked only by a step that names it, so it appears in no
		// report after the priming one otherwise.
		paths = append(paths, anchorPath)
	}
	req := im.SubscribeRequest{
		KeepSubscriptions:  true,
		MinIntervalFloor:   effectiveMinFloor(spec),
		MaxIntervalCeiling: effectiveMaxCeiling(spec),
		AttributeRequests:  paths,
	}
	enc := tlv.NewEncoder()
	req.MarshalTLV(enc, interfaces.MatterProfile().InteractionModelRevision())
	reqBody, err := enc.Bytes()
	if err != nil {
		h.t.Fatalf("%s: encode SubscribeRequest: %v", ctx, err)
	}
	if !h.sendFromPeer(spec, im.OpcodeSubscribeRequest, spec.PeerSubscribeExchangeID, reqBody, true, true) {
		h.t.Fatalf("%s: send SubscribeRequest", ctx)
	}
	deadline := time.Now().Add(5 * time.Second)
	var subID uint32
	established := false
	for !established && time.Now().Before(deadline) {
		hdr, proto, body, ok := h.readOutbound(ctx)
		if !ok {
			h.t.Fatalf("%s: no SubscribeResponse; captured log: %s", ctx, h.logCapture.dump())
		}
		h.ackIfNeeded(spec, hdr, proto)
		switch proto.Opcode {
		case im.OpcodeReportData:
			h.sendStatusResponseOn(spec, proto.ExchangeID, contract.StatusSuccess, true)
		case im.OpcodeSubscribeResponse:
			resp, err := im.UnmarshalSubscribeResponseTLV(tlv.NewDecoder(body))
			if err != nil {
				h.t.Fatalf("%s: decode SubscribeResponse: %v", ctx, err)
			}
			subID = resp.SubscriptionID
			established = true
		default:
			h.t.Fatalf("%s: unexpected opcode 0x%02X (want ReportData or SubscribeResponse), body % X; captured log: %s",
				ctx, proto.Opcode, body, h.logCapture.dump())
		}
	}
	if !established {
		h.t.Fatalf("%s: never saw SubscribeResponse within deadline", ctx)
	}
	h.settle(ctx)

	sub, err := h.subMgr.Get(subID)
	if err != nil {
		h.t.Fatalf("%s: subscription %d not in the manager: %v", ctx, subID, err)
	}
	h.subs[idx] = sub
}

// settleQuiet is how long the peer socket must stay silent before setup
// counts as finished. It sits above the bridge's standalone-ack delay
// (~200 ms) so an ack owed for the last StatusResponse arrives inside it.
const settleQuiet = 400 * time.Millisecond

// settle reads and discards transport noise until the socket has been
// quiet for settleQuiet. Anything else arriving here is setup traffic a
// scenario did not ask for and fails the setup.
func (h *scenarioHarness) settle(ctx string) {
	h.t.Helper()
	for {
		dg, ok, timedOut := h.readDatagram(ctx, time.Now().Add(settleQuiet))
		if !ok {
			if !timedOut {
				h.t.Fatalf("%s: undecodable datagram while settling", ctx)
			}
			return
		}
		if _, noise := h.transportNoise(dg); noise {
			continue
		}
		h.t.Fatalf("%s: unexpected opcode 0x%02X after SubscribeResponse", ctx, dg.proto.Opcode)
	}
}

// pathsOf converts a spec's attribute paths into the concrete form the
// IM codec takes. wildcard replaces the set with a single all-wildcard
// path so the dispatcher's expansion branch is driven instead.
func (h *scenarioHarness) pathsOf(spec scenarioSubSpec, wildcard bool) []im.ConcreteAttributePath {
	if wildcard {
		return []im.ConcreteAttributePath{{}}
	}
	eff := spec.effectivePaths()
	paths := make([]im.ConcreteAttributePath, 0, len(eff))
	for _, p := range eff {
		paths = append(paths, im.ConcreteAttributePath{
			Endpoint:     p.Endpoint,
			Cluster:      p.Cluster,
			Attribute:    p.Attribute,
			HasEndpoint:  true,
			HasCluster:   true,
			HasAttribute: true,
		})
	}
	return paths
}

// activeSub returns the subscription state the step targets via the
// optional subscription_idx field. Defaults to index 0 (the primary
// subscription, all single-subscription scenarios).
func (h *scenarioHarness) activeSub(idx int) (*subscription.Subscription, *channel.Session, scenarioSubSpec) {
	if idx < 0 || idx >= len(h.subs) {
		h.t.Fatalf("scenario: subscription_idx %d out of range (have %d subscriptions)", idx, len(h.subs))
	}
	return h.subs[idx], h.peerSessions[idx], h.s.Given.Subscriptions[idx]
}

// scenarioFabricResolver implements bridge.SessionLookup, so per-spec
// FabricIndex values flow through the bridge's session descriptor into the
// request's subject and its fabric-scoped reads.
type scenarioFabricResolver struct {
	// The embedded nil lookup answers what no scenario session states: the
	// peer's MRP schedule, its transport parameters and the activity marks.
	*bridge.OperationalSessionLookup

	sessions map[datatype.SessionID]*channel.Session
	fabrics  map[datatype.SessionID]datatype.FabricIndex
}

func (r scenarioFabricResolver) Lookup(id datatype.SessionID) (*channel.Session, bool) {
	sess, ok := r.sessions[id]
	return sess, ok
}

// DescriptorFor implements bridge.SessionLookup: every
// scenario session is a CASE session of the harness's one peer, without
// CATs, on its spec's fabric.
func (r scenarioFabricResolver) DescriptorFor(id datatype.SessionID) (bridge.SessionDescriptor, bool) {
	if _, ok := r.sessions[id]; !ok {
		return bridge.SessionDescriptor{}, false
	}
	return bridge.SessionDescriptor{
		AuthMode:    datatype.AuthModeCASE,
		Fabric:      r.fabrics[id],
		PeerNodeID:  scenarioPeerNodeID,
		LocalNodeID: scenarioBridgeNodeID,
	}, true
}

// sortedSessionIDs is a deterministic dump of a session-id keyset
// used in error messages so diagnostics don't drift across runs.
func sortedSessionIDs(m map[datatype.SessionID]*channel.Session) []datatype.SessionID {
	out := make([]datatype.SessionID, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// run walks every step in order. Any per-step failure is reported via
// t.Errorf and the run continues so the test surfaces every problem
// from one scenario run rather than just the first.
func (h *scenarioHarness) run() {
	h.t.Helper()
	for i := range h.s.Steps {
		st := h.s.Steps[i] // local copy avoids a large rangeValCopy on the range variable
		stepCtx := fmt.Sprintf("step[%d] %s.%s", i, st.Actor, st.Kind)
		switch st.Kind {
		case kindFireAttributeChange:
			h.fireAttributeChange(stepCtx, st)
		case kindFireViaEngine:
			h.fireViaEngine(stepCtx, st)
		case kindFireNotifierSource:
			h.fireNotifierSource(stepCtx, st)
		case kindExpectTX:
			h.expectTX(stepCtx, st)
		case kindExpectNoTX:
			h.expectNoTX(stepCtx, st)
		case kindSendStatusResponse:
			h.sendStatusResponse(stepCtx, st)
		case kindExpectLog:
			h.expectLog(stepCtx, st)
		case kindCloseSession:
			h.closeSession(stepCtx, st)
		case kindDropNextTX:
			h.dropNextTX(stepCtx, st)
		case kindTickRetransmit:
			h.tickRetransmit(stepCtx, st)
		case kindWait:
			h.wait(stepCtx, st)
		case kindSendWriteRequest:
			h.sendWriteRequest(stepCtx, st)
		case kindSendSubscribeRequest:
			h.sendSubscribeRequest(stepCtx, st)
		case kindSendReadRequest:
			h.sendReadRequest(stepCtx, st)
		case kindAssertGT:
			h.assertGT(stepCtx, st)
		case kindDrainSubscribeChunks:
			h.drainSubscribeChunks(stepCtx, st)
		case kindEngineTickAt:
			h.engineTickAt(stepCtx, st)
		case kindSendInvokeMoveToLevel:
			h.sendInvokeMoveToLevel(stepCtx, st)
		default:
			h.t.Errorf("%s: unhandled kind", stepCtx)
		}
	}
	// Report what the transport filter absorbed. Without this a run that
	// goes green says nothing about whether the filter was the reason:
	// zero on both counters means the scenario never met the condition
	// the filter exists for, and its passing is evidence about something
	// else.
	if h.skippedAcks > 0 || h.skippedDupes > 0 {
		h.t.Logf("transport filter: skipped %d standalone ack(s), %d retransmission(s)",
			h.skippedAcks, h.skippedDupes)
	}
}

// fireAttributeChange simulates a CCU echo: it dirty-marks the path and
// runs one engine tick at a moment past the subscription's floor, so the
// bridge's report sender ships the change at once instead of after the
// engine's wall-clock cadence. Each fire moves that moment on by one
// floor, so consecutive echoes are each due.
func (h *scenarioHarness) fireAttributeChange(ctx string, st scenarioStep) {
	h.t.Helper()
	sub, _, spec := h.activeSub(st.SubscriptionIdx)
	if sub == nil {
		h.t.Errorf("%s: no established subscription at index %d", ctx, st.SubscriptionIdx)
		return
	}
	p := spec.effectivePaths()[0]
	h.subMgr.OnAttributeChanged(im.ConcreteAttributePath{
		Endpoint:     p.Endpoint,
		Cluster:      p.Cluster,
		Attribute:    p.Attribute,
		HasEndpoint:  true,
		HasCluster:   true,
		HasAttribute: true,
	})
	floor := time.Duration(effectiveMinFloor(spec)) * time.Second
	// The floor counts from the subscription's last report, and the end
	// of priming stamps that with the bridge's clock, the wall clock, not
	// the engine's: the moment starts from the later of the two.
	at := time.Now()
	if now := h.engineClock.Now(); now.After(at) {
		at = now
	}
	if h.fireAt.After(at) {
		at = h.fireAt
	}
	h.fireAt = at.Add(floor)
	h.engineTick(h.fireAt)
}

// drivesEngineTicks reports whether a step of s ticks the subscription
// engine itself, at a moment it chooses: such a scenario runs the engine
// on [scenarioHarness.engineClock].
func drivesEngineTicks(s *scenario) bool {
	for _, spec := range s.Given.Subscriptions {
		if spec.EngineManualOnly {
			return true
		}
	}
	for i := range s.Steps {
		if k := s.Steps[i].Kind; k == kindFireAttributeChange || k == kindEngineTickAt {
			return true
		}
	}
	return false
}

// engineTick runs one engine tick at the moment at: the engine clock
// jumps there without firing anything, and the overdue ticker then fires
// once, so the tick reads at as its now. The tick runs on the engine's
// goroutine; the expect_tx that follows waits for what it sends.
func (h *scenarioHarness) engineTick(at time.Time) {
	h.engineClock.Set(at)
	h.engineClock.Advance(0)
}

// effectiveMinFloor is the MinIntervalFloor the harness subscribes with:
// the spec's own, or one second when the spec states neither bound.
func effectiveMinFloor(spec scenarioSubSpec) uint16 {
	if spec.MinIntervalFloorSeconds == 0 && spec.MaxIntervalCeilingSeconds == 0 {
		return 1
	}
	return spec.MinIntervalFloorSeconds
}

// anchorTopology backs a scenario that declares no topology, and
// anchorPath is the attribute of it every such subscription includes:
// the OnOff attribute of its single bridged endpoint.
const anchorTopology = "single_onoff_endpoint_source"

var anchorPath = im.ConcreteAttributePath{
	Endpoint: 2, Cluster: 0x0006, Attribute: 0x0000,
	HasEndpoint: true, HasCluster: true, HasAttribute: true,
}

// effectiveMaxCeiling is the MaxIntervalCeiling the harness subscribes
// with: the spec's own, or 60 seconds.
func effectiveMaxCeiling(spec scenarioSubSpec) uint16 {
	if spec.MaxIntervalCeilingSeconds == 0 {
		return 60
	}
	return spec.MaxIntervalCeilingSeconds
}

// fireViaEngine drives the bridge through the dirty-mark → engine
// tick → report path that production uses for every CCU echo. The
// subscription manager was started during setup with the bridge's real
// Reporter, so OnAttributeChanged enqueues a dirty mark and the next
// tick drains it.
//
// The tick is bounded below by the subscription's MinIntervalFloor
// (1 s by harness default); expect_tx's read deadline absorbs that.
func (h *scenarioHarness) fireViaEngine(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	p := spec.effectivePaths()[0]
	h.subMgr.OnAttributeChanged(im.ConcreteAttributePath{
		Endpoint:     p.Endpoint,
		Cluster:      p.Cluster,
		Attribute:    p.Attribute,
		HasEndpoint:  true,
		HasCluster:   true,
		HasAttribute: true,
	})
	_ = ctx
}

// fireNotifierSource drives the bridge through the full change-notifier
// callback chain: it looks up a fake source in the topology recipe and
// calls its fire(). The listener the bridge registered at assembly time
// then dirty-marks the source's own cluster paths, and the engine
// drains on the next tick.
func (h *scenarioHarness) fireNotifierSource(ctx string, _ scenarioStep) {
	h.t.Helper()
	if h.anchored {
		h.t.Errorf("%s: scenario does not declare given.topology — fire_notifier_source needs a topology recipe", ctx)
		return
	}
	key := h.s.Given.FireSourceKey
	if key == "" && len(h.topology.sources) == 1 {
		for k := range h.topology.sources {
			key = k
		}
	}
	src, ok := h.topology.sources[key]
	if !ok {
		h.t.Errorf("%s: topology %q has no source keyed %q (have %v)", ctx, h.s.Given.Topology, key, sortedStringKeys(h.topology.sources))
		return
	}
	src.fire()
}

// outboundDatagram is one decoded datagram off the peer socket.
type outboundDatagram struct {
	hdr   message.Header
	proto message.ProtocolHeader
	body  []byte
	size  int
}

// readDatagram pulls one datagram off the peer socket and decodes its
// two headers, without judging what it is. A read that runs into the
// deadline reports timedOut and fails nothing — the callers differ on
// whether silence is the pass or the failure. Any other problem
// (undecodable header, unknown session, bad MIC) is a hard error here,
// because no caller can proceed past it.
func (h *scenarioHarness) readDatagram(ctx string, deadline time.Time) (dg outboundDatagram, ok, timedOut bool) {
	h.t.Helper()
	_ = h.peerConn.SetReadDeadline(deadline)
	buf := make([]byte, 1500)
	n, _, err := h.peerConn.ReadFromUDP(buf)
	if err != nil {
		return outboundDatagram{}, false, true
	}
	got := buf[:n]

	hdr, hdrLen, err := message.UnmarshalHeader(got)
	if err != nil {
		h.t.Errorf("%s: UnmarshalHeader: %v", ctx, err)
		return outboundDatagram{}, false, false
	}
	peerSess, sessOK := h.peerSessionByID[hdr.SessionID]
	if !sessOK {
		h.t.Errorf("%s: no peer session for header.SessionID=%d (have %v)", ctx, hdr.SessionID, sortedSessionIDs(h.peerSessionByID))
		return outboundDatagram{}, false, false
	}
	plain, _, err := peerSess.Decrypt(&hdr, got[hdrLen:])
	if err != nil {
		h.t.Errorf("%s: decrypt: %v", ctx, err)
		return outboundDatagram{}, false, false
	}
	proto, protoLen, err := message.UnmarshalProtocolHeader(plain)
	if err != nil {
		h.t.Errorf("%s: UnmarshalProtocolHeader: %v", ctx, err)
		return outboundDatagram{}, false, false
	}
	return outboundDatagram{hdr: hdr, proto: proto, body: plain[protoLen:], size: n}, true, false
}

// transportNoise reports whether a datagram is MRP bookkeeping rather
// than something a scenario step asked about, and names it if so.
//
// Two kinds qualify, and both are correct behaviour the bridge may emit
// at a moment no scenario controls:
//
//   - A standalone acknowledgement (Secure Channel, opcode 0x10). The
//     bridge owes an ack for every reliable message it receives and
//     sends one on its own cadence when no reply carries it — go-fabric
//     transport/mrp/ack.go puts that at ~200 ms after receipt. The
//     step that happens to be running then did not ask for it.
//   - A retransmission: a counter this session already delivered. MRP
//     re-ships until acknowledged, so a slow or reordered ack produces a
//     second copy of a message the peer already has. Spec §4.6.7 has the
//     receiver drop it; this peer now does too.
//
// Filtering these is not leniency. A step that reads "the next message"
// means the next one the bridge composed, and neither of these is that.
func (h *scenarioHarness) transportNoise(dg outboundDatagram) (string, bool) {
	if dg.proto.ProtocolID == mrp.SecureChannelProtocolID && mrp.SCOpcode(dg.proto.Opcode) == mrp.StandaloneAckOpcode {
		h.skippedAcks++
		return "standalone ack", true
	}
	seen := h.seenCounters[dg.hdr.SessionID]
	if seen == nil {
		seen = make(map[datatype.MessageCounter]struct{})
		h.seenCounters[dg.hdr.SessionID] = seen
	}
	if _, dup := seen[dg.hdr.MessageCounter]; dup {
		h.skippedDupes++
		return "retransmission", true
	}
	seen[dg.hdr.MessageCounter] = struct{}{}
	return "", false
}

// readOutbound pulls the next datagram the scenario is actually about,
// skipping the transport noise [transportNoise] classifies. The IM body
// is returned alongside so callers can assert on it without decrypting
// twice.
func (h *scenarioHarness) readOutbound(ctx string) (message.Header, message.ProtocolHeader, []byte, bool) {
	h.t.Helper()
	deadline := time.Now().Add(scenarioReadDeadline)
	for {
		dg, ok, timedOut := h.readDatagram(ctx, deadline)
		if !ok {
			if timedOut {
				h.t.Errorf("%s: peer ReadFromUDP: no application message within %s", ctx, scenarioReadDeadline)
			}
			return message.Header{}, message.ProtocolHeader{}, nil, false
		}
		if _, noise := h.transportNoise(dg); noise {
			continue
		}
		return dg.hdr, dg.proto, dg.body, true
	}
}

// expectTX captures the next outbound datagram on peerConn, decrypts
// it against the matching peer session, decodes the protocol header,
// and asserts the fields the step specifies. Bindings declared via
// bind_*_to enter the harness's variable table for later steps.
func (h *scenarioHarness) expectTX(ctx string, st scenarioStep) {
	h.t.Helper()
	hdr, proto, imBody, ok := h.readOutbound(ctx)
	if !ok {
		return
	}
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	h.ackIfNeeded(spec, hdr, proto)

	switch st.Opcode {
	case "ReportData":
		h.expectOpcode(ctx, proto.Opcode, im.OpcodeReportData, st.Opcode)
	case "WriteResponse":
		h.expectOpcode(ctx, proto.Opcode, im.OpcodeWriteResponse, st.Opcode)
	case "StatusResponse":
		h.expectOpcode(ctx, proto.Opcode, im.OpcodeStatusResponse, st.Opcode)
	case "SubscribeResponse":
		h.expectOpcode(ctx, proto.Opcode, im.OpcodeSubscribeResponse, st.Opcode)
	case "InvokeResponse":
		h.expectOpcode(ctx, proto.Opcode, im.OpcodeInvokeResponse, st.Opcode)
	case "":
		// caller does not constrain opcode
	default:
		h.t.Errorf("%s: opcode %q not yet supported by harness", ctx, st.Opcode)
	}

	if st.Initiator != nil && proto.Initiator != *st.Initiator {
		h.t.Errorf("%s: proto.Initiator = %t, want %t", ctx, proto.Initiator, *st.Initiator)
	}

	// An exchange the bridge opens takes the next id of a counter that
	// starts at a random 16-bit value and wraps over the full 16 bits, 0
	// included, as matter.js's ExchangeCounter
	// (packages/protocol/src/protocol/ExchangeManager.ts) and chip's
	// ExchangeManager allocate it: no id is out of range, and a fresh one
	// is one this scenario has not met before. An id says nothing without
	// the side that opened the exchange: the bridge's counter may well
	// reach a number the peer uses.
	exchange := openedExchange{id: proto.ExchangeID, byBridge: proto.Initiator}
	if h.seenExchanges == nil {
		h.seenExchanges = map[openedExchange]bool{}
		for _, sp := range h.s.Given.Subscriptions {
			h.seenExchanges[openedExchange{id: sp.PeerSubscribeExchangeID}] = true
		}
	}
	if st.ExchangeIDFresh && h.seenExchanges[exchange] {
		h.t.Errorf("%s: proto.ExchangeID = %d was met earlier in this scenario — the bridge reused an exchange instead of opening a new one", ctx, proto.ExchangeID)
	}
	h.seenExchanges[exchange] = true
	if st.ExchangeIDNeqSubscribe {
		for _, sp := range h.s.Given.Subscriptions {
			if exchange == (openedExchange{id: sp.PeerSubscribeExchangeID}) {
				h.t.Errorf("%s: proto.ExchangeID = %d equals subscription[session=%d] subscribe-exchange — an ongoing report reused the peer-opened exchange",
					ctx, proto.ExchangeID, sp.SessionID)
				break
			}
		}
	}

	if st.BindExchangeIDTo != "" {
		h.bindings[st.BindExchangeIDTo] = proto.ExchangeID
	}
	if st.BindCounterTo != "" {
		h.bindings[st.BindCounterTo] = hdr.MessageCounter
	}
	if st.BindAttributeValueTo != "" {
		v, err := tlvFirstAttributeUintValue(imBody)
		if err != nil {
			h.t.Errorf("%s: extract attribute value: %v", ctx, err)
		} else {
			h.bindings[st.BindAttributeValueTo] = v
		}
	}
	if st.ExpectAttributeValue != nil {
		got, err := tlvFirstAttributeUintValue(imBody)
		if err != nil {
			h.t.Errorf("%s: extract attribute value: %v", ctx, err)
		} else if got != *st.ExpectAttributeValue {
			h.t.Errorf("%s: attribute value = %d, want %d", ctx, got, *st.ExpectAttributeValue)
		}
	}
	if st.BindDataVersionTo != "" {
		v, err := tlvFirstAttributeDataVersion(imBody)
		if err != nil {
			h.t.Errorf("%s: extract DataVersion: %v", ctx, err)
		} else {
			h.bindings[st.BindDataVersionTo] = v
		}
	}
	if st.BindMaxIntervalTo != "" {
		v, err := tlvSubscribeResponseMaxInterval(imBody)
		if err != nil {
			h.t.Errorf("%s: extract MaxInterval: %v", ctx, err)
		} else {
			h.bindings[st.BindMaxIntervalTo] = v
		}
	}
	if st.ExpectInvokeStatus != nil {
		got, err := tlvInvokeResponseFirstStatus(imBody)
		if err != nil {
			h.t.Errorf("%s: extract InvokeResponse status: %v", ctx, err)
		} else if got != *st.ExpectInvokeStatus {
			h.t.Errorf("%s: InvokeResponse status = 0x%02X, want 0x%02X", ctx, got, *st.ExpectInvokeStatus)
		}
	}
	if st.ExpectMaxInterval != nil {
		got, err := tlvSubscribeResponseMaxInterval(imBody)
		if err != nil {
			h.t.Errorf("%s: extract MaxInterval: %v", ctx, err)
		} else if got != *st.ExpectMaxInterval {
			h.t.Errorf("%s: MaxInterval = %d, want %d", ctx, got, *st.ExpectMaxInterval)
		}
	}

	if st.AttributeReportsCount != nil {
		count, err := tlvAttributeReportsCount(imBody)
		if err != nil {
			h.t.Errorf("%s: count attribute_reports: %v", ctx, err)
		} else if count != *st.AttributeReportsCount {
			h.t.Errorf("%s: attribute_reports count = %d, want %d — the notifier emitted reports for paths outside its own cluster",
				ctx, count, *st.AttributeReportsCount)
		}
	}

	if len(st.TLVTagsPresent) > 0 || len(st.TLVTagsAbsent) > 0 {
		tags, err := tlvTopLevelContextTags(imBody)
		if err != nil {
			h.t.Errorf("%s: decode TLV body: %v", ctx, err)
			return
		}
		for _, want := range st.TLVTagsPresent {
			if !tags[want] {
				h.t.Errorf("%s: tag %d absent at TLV top level; got %v", ctx, want, sortedTagKeys(tags))
			}
		}
		for _, forbidden := range st.TLVTagsAbsent {
			if tags[forbidden] {
				h.t.Errorf("%s: tag %d present at TLV top level (forbidden); got %v", ctx, forbidden, sortedTagKeys(tags))
			}
		}
	}
}

func (h *scenarioHarness) expectOpcode(ctx string, got, want uint8, name string) {
	h.t.Helper()
	if got != want {
		h.t.Errorf("%s: proto.Opcode = %#x, want %s (%#x)", ctx, got, name, want)
	}
}

// sendFromPeer seals one IM payload under the spec's peer session and
// ships it to the bridge's listener.
func (h *scenarioHarness) sendFromPeer(spec scenarioSubSpec, opcode uint8, exchangeID datatype.ExchangeID, body []byte, initiator, needsAck bool) bool {
	h.t.Helper()
	peerSess, ok := h.peerSessionByID[spec.SessionID]
	if !ok {
		h.t.Errorf("scenario: no peer session for session_id %d", spec.SessionID)
		return false
	}
	proto := message.ProtocolHeader{
		Initiator:  initiator,
		NeedsAck:   needsAck,
		Opcode:     opcode,
		ExchangeID: exchangeID,
		ProtocolID: im.InteractionModelProtocolID,
	}
	protoBytes, err := proto.MarshalPayload()
	if err != nil {
		h.t.Errorf("scenario: protocol header (opcode 0x%02X): %v", opcode, err)
		return false
	}
	payload := append(protoBytes, body...) //nolint:gocritic // appendAssign: the header is the prefix of a fresh datagram
	hdr := message.Header{
		SessionID:  spec.SessionID,
		DestSize:   message.DestNodeID,
		DestNodeID: uint64(h.bridgeNodeID), // the wire header carries the raw id
	}
	sealed, err := peerSess.Encrypt(&hdr, payload)
	if err != nil {
		h.t.Errorf("scenario: peer.Encrypt (opcode 0x%02X): %v", opcode, err)
		return false
	}
	hdrBytes, err := hdr.MarshalPacket()
	if err != nil {
		h.t.Errorf("scenario: message header (opcode 0x%02X): %v", opcode, err)
		return false
	}
	datagram := slices.Concat(hdrBytes, sealed)
	if _, err := h.peerConn.WriteToUDP(datagram, h.bridgeIn); err != nil {
		h.t.Errorf("scenario: WriteToUDP (opcode 0x%02X): %v", opcode, err)
		return false
	}
	return true
}

// ackIfNeeded answers a reliable outbound message with a Secure-Channel
// StandaloneAck, which is what a real controller does when it has no
// reply to piggyback on. The bridge's ack pump is live in this harness,
// so an un-acked datagram would be retransmitted into the next step's
// assertion window.
func (h *scenarioHarness) ackIfNeeded(spec scenarioSubSpec, hdr message.Header, proto message.ProtocolHeader) {
	h.t.Helper()
	if !proto.NeedsAck {
		return
	}
	peerSess, ok := h.peerSessionByID[hdr.SessionID]
	if !ok {
		peerSess, ok = h.peerSessionByID[spec.SessionID]
		if !ok {
			return
		}
	}
	// Matter §4.4.3.1: the I flag says whether the SENDER opened the
	// exchange, so the acknowledging side inverts what it received.
	ackProto := message.ProtocolHeader{
		Initiator:  !proto.Initiator,
		HasAck:     true,
		AckCounter: hdr.MessageCounter,
		Opcode:     uint8(mrp.StandaloneAckOpcode),
		ExchangeID: proto.ExchangeID,
		ProtocolID: mrp.SecureChannelProtocolID,
	}
	ackHdr := message.Header{
		SessionID:  hdr.SessionID,
		DestSize:   message.DestNodeID,
		DestNodeID: uint64(h.bridgeNodeID), // the wire header carries the raw id
	}
	ackPayload, err := ackProto.MarshalPayload()
	if err != nil {
		h.t.Errorf("scenario: standalone ack protocol header: %v", err)
		return
	}
	sealed, err := peerSess.Encrypt(&ackHdr, ackPayload)
	if err != nil {
		h.t.Errorf("scenario: peer.Encrypt (standalone ack): %v", err)
		return
	}
	ackBytes, err := ackHdr.MarshalPacket()
	if err != nil {
		h.t.Errorf("scenario: standalone ack message header: %v", err)
		return
	}
	datagram := slices.Concat(ackBytes, sealed)
	if _, err := h.peerConn.WriteToUDP(datagram, h.bridgeIn); err != nil {
		h.t.Errorf("scenario: WriteToUDP (standalone ack): %v", err)
	}
}

// sendStatusResponse ships an IM:StatusResponse from the peer to the
// bridge on the specified exchange — the action a controller performs
// after consuming a ReportData. The bridge's receive pipeline then
// emits the matter.rx.im.status_ack debug log, which is the observable
// signal downstream steps assert.
func (h *scenarioHarness) sendStatusResponse(ctx string, st scenarioStep) {
	h.t.Helper()
	exch, ok := h.resolveExchange(st.Exchange)
	if !ok {
		h.t.Errorf("%s: cannot resolve exchange %q", ctx, st.Exchange)
		return
	}
	status, ok := scenarioStatusFromName(st.Status)
	if !ok {
		h.t.Errorf("%s: unknown status %q", ctx, st.Status)
		return
	}
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	// The initiator bit follows the exchange's origin, as it does on a
	// real peer: a StatusResponse on the exchange the peer opened with
	// its SubscribeRequest keeps I=1, one on a bridge-opened exchange (an
	// ongoing report) carries I=0. The bridge keys its per-chunk wait on
	// that bit — a Subscribe-Initial answered with I=0 is never matched,
	// and the bridge abandons the Subscribe instead of shipping the
	// SubscribeResponse.
	h.sendStatusResponseOn(spec, exch, status, exch == spec.PeerSubscribeExchangeID)
}

// sendStatusResponseOn is the exchange-explicit form used by both the
// scenario step and the chunk drain.
func (h *scenarioHarness) sendStatusResponseOn(spec scenarioSubSpec, exchangeID datatype.ExchangeID, status contract.Status, peerOpenedExchange bool) {
	h.t.Helper()
	body, err := bridge.EncodeStatusResponse(interfaces.MatterProfile().InteractionModelRevision(), im.StatusResponse{Status: status})
	if err != nil {
		h.t.Errorf("scenario: EncodeStatusResponse: %v", err)
		return
	}
	h.sendFromPeer(spec, im.OpcodeStatusResponse, exchangeID, body, peerOpenedExchange, false)
}

// expectLog scans the captured log records for one matching the step's
// msg / match_exchange. Polls briefly to absorb the receive pipeline's
// asynchronous dispatch — without that the assertion fires before the
// bridge has processed the inbound StatusResponse and times out.
func (h *scenarioHarness) expectLog(ctx string, st scenarioStep) {
	h.t.Helper()
	wantExch, exchBound := datatype.ExchangeID(0), false
	if st.MatchExchange != "" {
		v, ok := h.resolveExchange(st.MatchExchange)
		if !ok {
			h.t.Errorf("%s: cannot resolve exchange %q", ctx, st.MatchExchange)
			return
		}
		wantExch, exchBound = v, true
	}
	deadline := time.Now().Add(scenarioReadDeadline)
	for time.Now().Before(deadline) {
		for _, rec := range h.logCapture.snapshot() {
			if rec.message != st.Msg {
				continue
			}
			if exchBound {
				// go-fabric logs the exchange under `exchange_id` (its
				// observability guide's key table, v0.10.6).
				e, ok := rec.uint16("exchange_id")
				if !ok || datatype.ExchangeID(e) != wantExch {
					continue
				}
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.t.Errorf("%s: timed out waiting for log msg=%q match_exchange=%q; captured: %s",
		ctx, st.Msg, st.MatchExchange, h.logCapture.dump())
}

// expectNoTX asserts the bridge ships NO outbound datagram for the
// given quiet window (default 500 ms). Used after fault-injection
// steps such as close_session, where any outbound on a closed
// subscription's exchange is a regression.
func (h *scenarioHarness) expectNoTX(ctx string, st scenarioStep) {
	h.t.Helper()
	window := time.Duration(st.TimeoutMillis) * time.Millisecond
	if window == 0 {
		window = 500 * time.Millisecond
	}
	// The window is a budget for the whole step, not per datagram: an
	// ack landing mid-window must not extend the quiet period it is
	// being measured against.
	deadline := time.Now().Add(window)
	for {
		dg, ok, timedOut := h.readDatagram(ctx, deadline)
		if !ok {
			if timedOut {
				return // no application traffic in the window = pass
			}
			return // readDatagram already failed the test
		}
		if kind, noise := h.transportNoise(dg); noise {
			// MRP bookkeeping is not the bridge "sending": it is owed
			// for traffic the scenario itself produced, and its timing
			// tracks the ack timer rather than anything under test.
			h.t.Logf("%s: ignoring %s (%d B) inside the quiet window", ctx, kind, dg.size)
			continue
		}
		h.t.Errorf("%s: peer received a %d B application message during the quiet window — "+
			"bridge sent when it should not have. protocol=0x%04X opcode=0x%02X exchange=%d",
			ctx, dg.size, dg.proto.ProtocolID, dg.proto.Opcode, dg.proto.ExchangeID)
		return
	}
}

// closeSession drives the session-teardown cascade: CloseSession evicts
// every subscription on the session, mirroring the daemon's own hook on
// CASE teardown. Any subsequent fire on the same path is then expected
// to be a no-op, which the scenario asserts via expect_no_tx.
func (h *scenarioHarness) closeSession(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	h.subMgr.CloseSession(spec.SessionID)
	_ = ctx
}

// dropNextTX reads the next outbound datagram from the peer socket
// without acknowledging it. The bridge's MRP retransmit pump then
// re-ships the same datagram after the §4.12.6 backoff. The next
// expect_tx step asserts the retransmit lands.
func (h *scenarioHarness) dropNextTX(ctx string, _ scenarioStep) {
	h.t.Helper()
	hdr, _, _, ok := h.readOutbound(ctx)
	if !ok {
		return
	}
	// The peer is pretending this datagram never arrived, so it must not
	// remember having seen it: otherwise the retransmit the scenario is
	// waiting for would be filtered as a duplicate and the step would
	// time out against correct bridge behaviour.
	if seen := h.seenCounters[hdr.SessionID]; seen != nil {
		delete(seen, hdr.MessageCounter)
	}
}

// engineTickAt runs one engine tick at t0 + at_millis on the engine's
// fake clock, so cadence scenarios advance the engine deterministically
// — no wall-clock sleeps needed.
func (h *scenarioHarness) engineTickAt(ctx string, st scenarioStep) {
	h.t.Helper()
	if h.engineClock == nil {
		h.t.Errorf("%s: engine_tick_at needs a scenario whose engine runs on the fake clock", ctx)
		return
	}
	h.engineTick(h.t0.Add(time.Duration(st.AtMillis) * time.Millisecond))
	_ = ctx
}

// drainSubscribeChunks reads ReportData chunks from the peer socket,
// ACKs each with a StatusResponse on the same exchange, and stops once
// the bridge ships a SubscribeResponse. Locks the per-chunk handshake:
// without it the negotiation deadlocks between chunk N and chunk N+1,
// because a controller stays in the per-chunk read state until each
// StatusResponse round-trips.
//
// Binds the SubscribeResponse's exchange ID into the step's
// bind_exchange_id_to slot. The intermediate ReportData chunks all
// share the peer-opened Subscribe exchange.
func (h *scenarioHarness) drainSubscribeChunks(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	deadline := time.Now().Add(5 * time.Second)
	chunks := 0
	for time.Now().Before(deadline) {
		hdr, proto, _, ok := h.readOutbound(ctx)
		if !ok {
			return
		}
		h.ackIfNeeded(spec, hdr, proto)
		switch proto.Opcode {
		case im.OpcodeReportData:
			chunks++
			// The chunks ride the exchange the peer opened with its
			// SubscribeRequest, so its ack keeps I=1.
			h.sendStatusResponseOn(spec, proto.ExchangeID, contract.StatusSuccess, true)
		case im.OpcodeSubscribeResponse:
			if st.BindExchangeIDTo != "" {
				h.bindings[st.BindExchangeIDTo] = proto.ExchangeID
			}
			if st.MinChunks > 0 && chunks < st.MinChunks {
				h.t.Errorf("%s: drained %d chunks before SubscribeResponse, want >= %d (multi-chunk regression)",
					ctx, chunks, st.MinChunks)
			}
			return
		default:
			h.t.Errorf("%s: unexpected opcode 0x%02X (want ReportData or SubscribeResponse)", ctx, proto.Opcode)
			return
		}
	}
	h.t.Errorf("%s: drained %d chunks but never saw SubscribeResponse within deadline", ctx, chunks)
}

// assertGT is a cross-step assertion: bindings[gt.LHS] >
// bindings[gt.RHS] as uint32. The two binding values typically come
// from bind_data_version_to or bind_counter_to in earlier
// expect_tx steps. Used by DataVersion-monotonicity scenarios.
func (h *scenarioHarness) assertGT(ctx string, st scenarioStep) {
	h.t.Helper()
	if st.GT == nil {
		h.t.Errorf("%s: assert_gt requires `gt: {lhs, rhs}` body", ctx)
		return
	}
	lhs, ok1 := h.bindingAsUint32(st.GT.LHS)
	rhs, ok2 := h.bindingAsUint32(st.GT.RHS)
	if !ok1 || !ok2 {
		h.t.Errorf("%s: bindings missing or non-numeric: %s=%v %s=%v",
			ctx, st.GT.LHS, h.bindings[st.GT.LHS], st.GT.RHS, h.bindings[st.GT.RHS])
		return
	}
	if lhs <= rhs {
		h.t.Errorf("%s: assert_gt failed: %s=%d > %s=%d expected, got %d > %d false",
			ctx, st.GT.LHS, lhs, st.GT.RHS, rhs, lhs, rhs)
	}
}

func (h *scenarioHarness) bindingAsUint32(name string) (uint32, bool) {
	v, ok := h.bindings[name]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case datatype.MessageCounter:
		return uint32(t), true
	case datatype.DataVersion:
		return uint32(t), true
	case uint32:
		return t, true
	case uint16:
		return uint32(t), true
	case uint8:
		return uint32(t), true
	case int:
		if t < 0 {
			return 0, false
		}
		return uint32(t), true //nolint:gosec // G115: t >= 0 guarded by check above
	}
	return 0, false
}

// sendInvokeMoveToLevel ships an IM:InvokeRequestMessage carrying a
// LevelControl.MoveToLevel command (cluster 0x0008, command 0x00) from
// the peer. The command-fields struct contains tag 0 Level (uint8)
// only, which pins that a command carrying a field payload reaches the
// cluster server with that payload intact.
func (h *scenarioHarness) sendInvokeMoveToLevel(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)
	level, ok := st.Value.(float64) // JSON numbers decode to float64
	if !ok {
		intLevel, intOK := st.Value.(int)
		if !intOK {
			h.t.Errorf("%s: send_invoke_move_to_level requires numeric `value` (got %T)", ctx, st.Value)
			return
		}
		level = float64(intLevel)
	}
	if level < 0 || level > 255 {
		h.t.Errorf("%s: level %v out of uint8 range", ctx, level)
		return
	}
	target := spec.effectivePaths()[0]
	body, err := encodeScenarioInvokeMoveToLevel(target.Endpoint, uint8(level))
	if err != nil {
		h.t.Errorf("%s: encode InvokeRequest: %v", ctx, err)
		return
	}
	exch := st.PeerExchangeID
	if exch == 0 {
		exch = 0x6000 + datatype.ExchangeID(len(h.bindings)%0x1FFF) //nolint:gosec // G115: modulo ensures value fits uint16
	}
	h.sendFromPeer(spec, im.OpcodeInvokeRequest, exch, body, true, true)
}

// sendReadRequest ships an IM:ReadRequestMessage from the peer to the
// bridge. The bridge resolves the requested paths through the
// dispatcher (with FabricFiltered scoping when the request flag is
// set, Matter §10.6.3), assembles the ReportData, and ships it back on
// the same exchange.
func (h *scenarioHarness) sendReadRequest(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)

	req := im.ReadRequest{
		AttributeRequests: h.pathsOf(spec, st.Wildcard),
		FabricFiltered:    st.FabricFiltered,
	}
	enc := tlv.NewEncoder()
	req.MarshalTLV(enc, interfaces.MatterProfile().InteractionModelRevision())
	body, err := enc.Bytes()
	if err != nil {
		h.t.Errorf("%s: encode ReadRequest: %v", ctx, err)
		return
	}
	exch := st.PeerExchangeID
	if exch == 0 {
		exch = 0x5000 + datatype.ExchangeID(len(h.bindings)%0x2FFF) //nolint:gosec // G115: modulo ensures value fits uint16
	}
	h.sendFromPeer(spec, im.OpcodeReadRequest, exch, body, true, true)
}

// sendSubscribeRequest ships an IM:SubscribeRequestMessage from the
// peer to the bridge — drives the full Subscribe-negotiation pipeline.
// The bridge replies with the initial ReportData stream (one or more
// chunks, each acked via per-chunk StatusResponse), then a
// SubscribeResponse echoing the negotiated subscriptionId and
// MaxInterval.
func (h *scenarioHarness) sendSubscribeRequest(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)

	minFloor := spec.MinIntervalFloorSeconds
	if minFloor == 0 && spec.MaxIntervalCeilingSeconds == 0 {
		minFloor = 1
	}
	maxCeil := spec.MaxIntervalCeilingSeconds
	if maxCeil == 0 {
		maxCeil = 60
	}
	req := im.SubscribeRequest{
		KeepSubscriptions:  true,
		MinIntervalFloor:   minFloor,
		MaxIntervalCeiling: maxCeil,
		AttributeRequests:  h.pathsOf(spec, st.Wildcard),
	}
	enc := tlv.NewEncoder()
	req.MarshalTLV(enc, interfaces.MatterProfile().InteractionModelRevision())
	body, err := enc.Bytes()
	if err != nil {
		h.t.Errorf("%s: encode SubscribeRequest: %v", ctx, err)
		return
	}
	h.sendFromPeer(spec, im.OpcodeSubscribeRequest, spec.PeerSubscribeExchangeID, body, true, true)
}

// sendWriteRequest ships an IM:WriteRequestMessage from the peer to the
// bridge. The bridge's dispatcher resolves the path, calls the matching
// cluster server (or surfaces a Status when the path isn't resolvable),
// and replies with a WriteResponse on the same exchange.
func (h *scenarioHarness) sendWriteRequest(ctx string, st scenarioStep) {
	h.t.Helper()
	_, _, spec := h.activeSub(st.SubscriptionIdx)

	target := spec.effectivePaths()[0]
	if st.WritePath != nil {
		target = *st.WritePath
	}
	value, ok := st.Value.(bool)
	if !ok {
		h.t.Errorf("%s: send_write_request requires a bool `value` (got %T)", ctx, st.Value)
		return
	}
	exch := st.PeerExchangeID
	if exch == 0 {
		exch = 0x4000 + datatype.ExchangeID(len(h.bindings)%0x3FFF) //nolint:gosec // G115: modulo ensures value fits uint16
	}

	body, err := encodeScenarioWriteRequest(im.ConcreteAttributePath{
		Endpoint:     target.Endpoint,
		Cluster:      target.Cluster,
		Attribute:    target.Attribute,
		HasEndpoint:  true,
		HasCluster:   true,
		HasAttribute: true,
	}, value)
	if err != nil {
		h.t.Errorf("%s: encode WriteRequest: %v", ctx, err)
		return
	}
	h.sendFromPeer(spec, im.OpcodeWriteRequest, exch, body, true, true)
}

// tickRetransmit yields to the bridge's own ack pump, which owns the
// outbound retransmit half. go-fabric exports no single-shot tick for
// it, so the harness runs the pump for real (attached before Start) and
// waits out one §4.12.6 backoff here; the following expect_tx's read
// deadline covers the rest.
func (h *scenarioHarness) tickRetransmit(ctx string, _ scenarioStep) {
	h.t.Helper()
	time.Sleep(mrp.MRPBackoffBase)
	_ = ctx
}

// wait pauses scenario execution for TimeoutMillis (default 500 ms).
// Used to span MRP retransmit backoffs or engine-tick boundaries
// where the scenario needs deterministic timing without a tighter
// observable signal.
func (h *scenarioHarness) wait(ctx string, st scenarioStep) {
	h.t.Helper()
	d := time.Duration(st.TimeoutMillis) * time.Millisecond
	if d == 0 {
		d = 500 * time.Millisecond
	}
	time.Sleep(d)
	_ = ctx
}

func (h *scenarioHarness) resolveExchange(ref string) (datatype.ExchangeID, bool) {
	if ref == "" {
		return 0, false
	}
	if ref[0] == '$' {
		v, ok := h.bindings[ref]
		if !ok {
			return 0, false
		}
		if e, ok := v.(datatype.ExchangeID); ok {
			return e, true
		}
		return 0, false
	}
	var u datatype.ExchangeID
	if err := json.Unmarshal([]byte(ref), &u); err != nil {
		return 0, false
	}
	return u, true
}

// scenarioStatusFromName maps the scenario file's symbolic status
// name to a Matter status code.
func scenarioStatusFromName(name string) (contract.Status, bool) {
	switch name {
	case "Success":
		return contract.StatusSuccess, true
	case "Failure":
		return contract.StatusFailure, true
	case "":
		return contract.StatusSuccess, true
	default:
		return 0, false
	}
}

// scenarioLogRecord captures one slog record's queryable fields.
type scenarioLogRecord struct {
	level   slog.Level
	message string
	attrs   map[string]any
}

func (r scenarioLogRecord) uint16(key string) (uint16, bool) {
	v, ok := r.attrs[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case uint16:
		return t, true
	case int64:
		if t < 0 || t > 0xFFFF {
			return 0, false
		}
		return uint16(t), true
	case int:
		if t < 0 || t > 0xFFFF {
			return 0, false
		}
		return uint16(t), true
	}
	return 0, false
}

// scenarioLogCapture is an in-memory slog.Handler the harness uses to
// inspect Bridge log output. Concurrent-safe: the engine, receive
// pipeline, and main test goroutine all emit records simultaneously.
type scenarioLogCapture struct {
	mu      sync.Mutex
	records []scenarioLogRecord
}

func newScenarioLogCapture() *scenarioLogCapture { return &scenarioLogCapture{} }

func (c *scenarioLogCapture) Enabled(context.Context, slog.Level) bool { return true }

func (c *scenarioLogCapture) Handle(_ context.Context, r slog.Record) error {
	rec := scenarioLogRecord{level: r.Level, message: r.Message, attrs: map[string]any{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.Any()
		return true
	})
	c.mu.Lock()
	c.records = append(c.records, rec)
	c.mu.Unlock()
	return nil
}

func (c *scenarioLogCapture) WithAttrs(attrs []slog.Attr) slog.Handler { _ = attrs; return c }
func (c *scenarioLogCapture) WithGroup(name string) slog.Handler       { _ = name; return c }

func (c *scenarioLogCapture) snapshot() []scenarioLogRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]scenarioLogRecord, len(c.records))
	copy(out, c.records)
	return out
}

func (c *scenarioLogCapture) dump() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b bytes.Buffer
	for _, r := range c.records {
		fmt.Fprintf(&b, "\n  [%s] %s %v", r.level, r.message, r.attrs)
	}
	return b.String()
}
