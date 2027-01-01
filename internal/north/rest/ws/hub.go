// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"crypto/rand"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Event is one item the domain layer hands to [*Hub.Publish]. Topic
// is expected to follow the hierarchical naming convention described
// in the package doc.
//
// Seq is assigned by the hub at Publish time — callers may leave it
// zero. An empty Kind defaults to [KindChange] on the wire, so the
// envelope field stays opt-in for emit-site callers that do not care
// about the distinction.
type Event struct {
	Seq     uint64
	Kind    hmenum.WSEnvelopeKind
	Topic   string
	Type    string
	When    time.Time
	Payload any
	// Audience is the least role a connection needs to receive the frame;
	// empty reaches every connection. It is checked when the frame is
	// written, not when it is published, so a frame replayed on resume and
	// a connection whose role a reauth changed are both held to the role
	// the connection holds at that moment.
	Audience auth.Role
}

// Kind values surfaced on the WebSocket envelope. Producers set
// these explicitly when the distinction matters; the default
// (empty -> "change") matches the dominant case (value-change
// broadcast). See ADR 0022.
//
// Package-local spellings of [hmenum.WSEnvelopeKind], which is where
// the vocabulary is declared and from where the contract export
// publishes it.
const (
	KindInitial = hmenum.WSEnvelopeKindInitial
	KindChange  = hmenum.WSEnvelopeKindChange
	KindRefresh = hmenum.WSEnvelopeKindRefresh
)

// defaultReplayCapacity is the in-memory replay buffer size when no
// explicit cap is set via [Hub.SetReplayCapacity]. Sized to roughly
// cover a 30-second burst at 30 events/second — beyond that, clients
// fall through to the snapshot resync path.
const defaultReplayCapacity = 1024

// Hub dispatches domain events to every subscribed client. It is
// the one piece the REST router wires into the domain layer; the
// per-connection plumbing lives in [Handler].
//
// The hub also owns a [*Router] that routes RPC-style `call` frames
// from clients to registered command handlers. Wire-level structure:
//
//	→ {"op":"call", "id":"req-1", "command":"system.health", "args":{}}
//	← {"op":"result", "id":"req-1", "data":{...}}
//	← {"op":"result", "id":"req-1", "error":{"code":"...","message":"..."}}
//
// Each command is registered once at daemon boot and dispatched per inbound
// frame.
//
// Sequence + replay (ADR 0022): the hub assigns a monotonic Seq to
// every published Event and retains the most recent
// [defaultReplayCapacity] events in a ring buffer. Clients can
// re-subscribe with a `since` cursor to replay events they missed
// across a reconnect. If `since` precedes the oldest buffered Seq,
// the hub signals `replay_lost` so the client knows it must take a
// fresh [/snapshot] instead of relying on the stream.
//
// Seq is process-local and restarts at 0, so a cursor alone cannot tell
// two daemon lifetimes apart. The hub therefore draws a random epoch at
// construction and sends it in the `hello` frame of every connection; a
// client resumes with both, and a foreign epoch is `replay_lost` whatever
// the cursor says (see [Hub.Resume]).
type Hub struct {
	mu      sync.RWMutex
	clients map[*client]struct{}
	// responses are the long-lived HTTP responses that end with the
	// credential they were opened with, see [Hub.BindResponse].
	responses map[*boundResponse]struct{}
	router    *Router

	// epoch names this hub's lifetime. Set once in [NewHub], never
	// written afterwards, so it is read without a lock.
	epoch string

	seqMu   sync.Mutex
	seqNext uint64
	// resyncSeq is the sequence number the last [Hub.SignalResync] took; a
	// resume from below it missed that signal. Guarded by seqMu.
	resyncSeq uint64
	// droppedSeq is the newest event the replay buffer no longer holds. The
	// oldest one it holds does not tell: a resync signal takes a number
	// without being an event. Guarded by seqMu.
	droppedSeq uint64
	replay     []Event
	replayMx   int

	// tokens, when non-nil, enables the {op:"reauth"} in-band
	// token-rotation flow on every connected client. See the
	// `Auth lifecycle on long-lived connections` section in
	// docs/external-clients/topic-hierarchy.md.
	//
	// Guarded by tokensMu: the composition root registers it twice —
	// once with the config-seeded in-memory store and again with the
	// database-chained store once the stores exist — and the second
	// registration can land while the listener is already accepting.
	tokensMu sync.RWMutex
	tokens   auth.TokenStore

	// releaseCheck answers "has this device finished onboarding" for the
	// per-connection released-only filter. Nil means every device counts
	// as released, which is the correct fallback: withholding on a
	// missing checker would silently blank a subscriber's whole stream.
	//
	// Guarded by releaseMu: the composition root installs it after the
	// listener is already accepting.
	releaseMu    sync.RWMutex
	releaseCheck func(deviceAddress string) bool

	// resyncSignals counts [Hub.SignalResync] calls so a wiring test
	// can assert that a producer actually reaches this seam.
	resyncSignals atomic.Uint64
}

// SignalResync tells every connected client that its view of the model
// may be stale and that it should reload from REST rather than wait for
// the stream to catch up. Reports how many clients were told.
//
// It carries the same `replay_lost` frame a too-old `since` cursor gets:
// both mean "the stream cannot get you to the current state, take a
// snapshot". The boot snapshot uses it instead of one broadcast per data
// point, which would overrun the queue of every "*" subscriber on a large
// installation.
//
// The signal takes a sequence number of its own, so that a client which was
// away when it went out is answered `replay_lost` when it resumes
// ([Hub.Resume]): the events it missed do not add up to the new model. The
// number is taken before the connections are listed, so a client connecting
// meanwhile learns of the signal one way or the other.
func (h *Hub) SignalResync() int {
	h.resyncSignals.Add(1)
	h.seqMu.Lock()
	h.seqNext++
	h.resyncSeq = h.seqNext
	anchor := h.resyncSeq
	h.seqMu.Unlock()
	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		if !c.isClosed() {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()

	for _, c := range targets {
		c.sendOp(outboundOp{Op: "replay_lost", OldestSeq: anchor, Epoch: h.epoch})
	}
	return len(targets)
}

// SetReleaseChecker wires the predicate the released-only subscribe
// option consults. Nil disables the filter for every connection.
//
// The option exists because this plane serves two kinds of consumer at
// once: the Config UI, which must see a device that is still being
// onboarded, and an ecosystem client, which must not adopt it. Filtering
// by default would blind the first; not offering the filter at all makes
// the second reimplement it, including the race where a creation push
// arrives before its snapshot read completes.
func (h *Hub) SetReleaseChecker(fn func(deviceAddress string) bool) {
	h.releaseMu.Lock()
	h.releaseCheck = fn
	h.releaseMu.Unlock()
}

// deviceReleased reports whether an address may reach a filtering
// subscriber. True when no checker is wired.
func (h *Hub) deviceReleased(address string) bool {
	h.releaseMu.RLock()
	fn := h.releaseCheck
	h.releaseMu.RUnlock()
	if fn == nil || address == "" {
		return true
	}
	return fn(address)
}

// ResyncSignals reports how many times [Hub.SignalResync] has been
// called. Producers of the signal are wired far from the hub, so this
// is what lets a test assert the wiring instead of the mechanism.
func (h *Hub) ResyncSignals() uint64 {
	return h.resyncSignals.Load()
}

// admit registers c and closes it when ctx ends, which the router ties to the
// credential of the upgrade (see [Hub.BindResponse]). The returned function
// undoes both.
//
// A revocation closes the connections the hub knows. The context covers what
// that cannot reach: a revocation that ran after the credential was resolved
// and before the registration, and the end of the one session the connection
// was opened with.
//
// A connection that has taken another credential in-band no longer depends on
// the first one and stays.
func (h *Hub) admit(ctx context.Context, c *client) (leave func()) {
	opened := c.Identity()
	h.register(c)
	closeIfUnchanged := func() {
		if c.Identity() == opened {
			c.close()
		}
	}
	if ctx.Err() != nil {
		closeIfUnchanged()
	}
	stop := context.AfterFunc(ctx, closeIfUnchanged)
	return func() {
		stop()
		h.deregister(c)
	}
}

// boundResponse is one HTTP response [Hub.BindResponse] watches.
type boundResponse struct {
	id     auth.Identity
	cancel context.CancelFunc
}

// BindResponse ties a long-lived HTTP response to the credential it was
// opened with. The returned context ends when that credential is revoked —
// by the same calls that close the principal's WebSocket connections — or
// expires. The hub knows principals and tokens, not sessions: what ends one
// session alone, its idle timeout included, is the router's to add (see
// [auth.SessionStore.WaitEnded]). release stops the watch and must be called when the response is
// done.
//
// A response such as the log tail authenticates once, when it is opened. It
// then outlives a logout, a role change and the deletion of the account for
// as long as the client keeps reading.
func (h *Hub) BindResponse(ctx context.Context, id auth.Identity) (bound context.Context, release func()) {
	var cancel context.CancelFunc
	if id.ExpiresAt.IsZero() {
		bound, cancel = context.WithCancel(ctx)
	} else {
		bound, cancel = context.WithDeadline(ctx, id.ExpiresAt)
	}
	r := &boundResponse{id: id, cancel: cancel}
	h.mu.Lock()
	if h.responses == nil {
		h.responses = make(map[*boundResponse]struct{})
	}
	h.responses[r] = struct{}{}
	h.mu.Unlock()
	return bound, func() {
		h.mu.Lock()
		delete(h.responses, r)
		h.mu.Unlock()
		cancel()
	}
}

// CloseBySubject tears down every open connection of the local account
// subject and reports how many it closed. Like the two calls below it ends
// the responses bound by [Hub.BindResponse] too, which it does not count.
//
// A connection captures its identity once, at the upgrade, and the
// command router gates every later write on that snapshot — for as long
// as the socket lives, which is unbounded for a client that answers
// pings. A credential revocation (role change, account deletion,
// password reset) therefore has to reach the socket as well, or the
// demoted principal keeps its connect-time role on the command plane
// while REST already refuses it.
//
// Closing rather than re-resolving is deliberate: the raw credential is
// never retained, so the connection cannot be re-validated in place. The
// client reconnects and the upgrade re-runs the full auth chain, which
// is the authority on what the principal may still do.
//
// Connections of a federated principal of the same name stay open, as their
// sessions do in [auth.SessionStore.RevokeBySubject]: they belong to somebody
// else, and a change to the local account changes nothing about them. Their
// own logout goes through [Hub.CloseFederated].
func (h *Hub) CloseBySubject(subject string) int {
	subject = auth.CanonicalSubject(subject)
	if subject == "" {
		return 0
	}
	return h.closeMatching(func(id auth.Identity) bool {
		return !id.Scheme.Federated() && auth.CanonicalSubject(id.Subject) == subject
	})
}

// CloseFederated tears down every open connection of the principal that
// scheme's provider knows as subject, and reports how many it closed.
// Without it a logout would leave that principal's command plane running
// under its connect-time role. The subject is compared exactly, as in
// [auth.SessionStore.RevokeFederated].
func (h *Hub) CloseFederated(scheme auth.Scheme, subject string) int {
	if subject == "" || !scheme.Federated() {
		return 0
	}
	return h.closeMatching(func(id auth.Identity) bool {
		return id.Scheme == scheme && id.Subject == subject
	})
}

func (h *Hub) closeMatching(match func(auth.Identity) bool) int {
	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		if c.isClosed() {
			continue
		}
		if !match(c.Identity()) {
			continue
		}
		targets = append(targets, c)
	}
	for r := range h.responses {
		if match(r.id) {
			r.cancel()
		}
	}
	h.mu.RUnlock()

	// close() deregisters, which takes h.mu for writing — hence the two
	// phases, mirroring [Hub.SignalResync].
	for _, c := range targets {
		c.close()
	}
	return len(targets)
}

// CloseByToken tears down every open connection that authenticated with
// the bearer token identified by fingerprint, and reports how many it
// closed.
//
// Revoking a token has to reach the socket for the same reason a role
// change does (see [Hub.CloseBySubject]): the connection captured its
// identity at the upgrade and the command router gates every later write
// on that snapshot, so a token deleted from the store keeps its role on
// the command plane until the client happens to reconnect — unbounded for
// a client that answers pings, while REST already answers 401.
//
// The match is on the token fingerprint rather than the subject: a
// subject may hold several tokens plus interactive sessions, and revoking
// one credential must not tear down the connections the others opened.
func (h *Hub) CloseByToken(fingerprint string) int {
	if fingerprint == "" {
		return 0
	}
	return h.closeMatching(func(id auth.Identity) bool {
		return id.Scheme == auth.SchemeBearer && id.TokenID == fingerprint
	})
}

// SetTokenStore wires the bearer-token resolver the in-band reauth
// op consults. Nil disables reauth: a client sending {op:"reauth"}
// then receives {op:"reauth_failed"} and the connection is closed —
// see [client.reauth], which treats an unresolvable token and an
// absent store alike, because both leave the connection's identity
// unverifiable.
//
// The store must resolve every token the HTTP upgrade accepts. A
// narrower one rejects a credential that is valid everywhere else.
func (h *Hub) SetTokenStore(t auth.TokenStore) {
	h.tokensMu.Lock()
	h.tokens = t
	h.tokensMu.Unlock()
}

// TokenStore returns the registered token resolver, or nil.
func (h *Hub) TokenStore() auth.TokenStore {
	h.tokensMu.RLock()
	defer h.tokensMu.RUnlock()
	return h.tokens
}

// NewHub returns an empty hub with a fresh [*Router].
func NewHub() *Hub {
	return &Hub{
		clients:  make(map[*client]struct{}),
		router:   NewRouter(),
		epoch:    rand.Text(),
		replay:   make([]Event, 0, defaultReplayCapacity),
		replayMx: defaultReplayCapacity,
	}
}

// Epoch returns the identifier of this hub's lifetime: random, drawn once
// at construction, stable until the process ends. It is what lets a client
// tell a cursor of the running daemon from one of a previous run.
func (h *Hub) Epoch() string { return h.epoch }

// Router returns the hub's command router. Daemons populate it at
// boot via [Router.Register] before clients connect.
func (h *Hub) Router() *Router { return h.router }

// SetReplayCapacity reconfigures the replay-buffer ceiling. n <= 0
// disables replay entirely (subscribe-with-since immediately yields
// `replay_lost`). Existing buffered events outside the new cap are
// dropped on the next Publish.
func (h *Hub) SetReplayCapacity(n int) {
	h.seqMu.Lock()
	defer h.seqMu.Unlock()
	if n < 0 {
		n = 0
	}
	h.replayMx = n
	if len(h.replay) > n {
		h.droppedSeq = h.replay[len(h.replay)-n-1].Seq
		h.replay = append([]Event(nil), h.replay[len(h.replay)-n:]...)
	}
}

// Publish fans the event out to every client whose subscription
// matches. The caller is free to re-use the payload after return.
// Assigns a monotonic Seq and appends the event to the replay
// buffer for future since-cursor resumes.
func (h *Hub) Publish(ev Event) {
	if ev.Kind == "" {
		ev.Kind = KindChange
	}
	ev = h.stampAndBuffer(ev)

	h.mu.RLock()
	targets := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		// A closed client is not a target. It normally leaves the set in
		// close(), but readPump and writePump both close asynchronously,
		// so a publish can still race the removal.
		if !c.isClosed() && c.matches(ev.Topic) {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.enqueue(ev)
	}
}

// stampAndBuffer assigns the next Seq to ev, stores it in the replay
// ring (truncating the oldest entry when the cap is reached), and
// returns the stamped event so Publish can fan out with the assigned
// Seq.
func (h *Hub) stampAndBuffer(ev Event) Event {
	h.seqMu.Lock()
	defer h.seqMu.Unlock()
	h.seqNext++
	ev.Seq = h.seqNext
	if h.replayMx > 0 {
		if len(h.replay) >= h.replayMx {
			// Drop the oldest entry. The slice retains its
			// capacity; append on the next call reuses the
			// underlying array.
			h.droppedSeq = h.replay[0].Seq
			h.replay = h.replay[1:]
		}
		h.replay = append(h.replay, ev)
	} else {
		h.droppedSeq = ev.Seq
	}
	return ev
}

// CurrentSeq reports the highest Seq the hub has ever assigned.
// Used by clients that want to anchor a resume cursor at "the
// current top" instead of "everything since boot".
func (h *Hub) CurrentSeq() uint64 {
	h.seqMu.Lock()
	defer h.seqMu.Unlock()
	return h.seqNext
}

// ReplayResult is what [Hub.Replay] returns. Events carries the
// buffered events whose Seq > since and whose Topic matches
// match(); Lost is true whenever the hub cannot place the cursor in
// its own sequence space — since precedes the oldest buffered Seq,
// exceeds the current top (a cursor from a previous daemon lifetime),
// or replay is disabled altogether — and the client then knows it
// must resync via /snapshot. OldestSeq is the anchor to resume from.
type ReplayResult struct {
	Events    []Event
	Lost      bool
	OldestSeq uint64
}

// Replay returns the buffered events the caller missed since the
// supplied cursor. match selects which buffered events the caller is
// actually subscribed to — typically a closure over the client's
// active topic list.
//
// Concurrency: Replay reads the buffer under the seq mutex and
// returns a fresh slice so the caller can iterate without holding
// any hub state.
func (h *Hub) Replay(since uint64, match func(topic string) bool) ReplayResult {
	h.seqMu.Lock()
	defer h.seqMu.Unlock()
	// seqNext is process-local and restarts at 0, so a cursor above the
	// current top belongs to a previous daemon lifetime: the events it
	// names cannot be reconstructed. Reporting "caught up" here let a
	// conforming client skip its /snapshot resync and keep rendering
	// pre-restart state. This check sees only the restarts that left the
	// cursor above the new top; [Hub.Resume] catches the rest through the
	// epoch.
	if since > h.seqNext {
		return ReplayResult{Lost: true, OldestSeq: h.oldestBufferedSeqLocked()}
	}
	if len(h.replay) == 0 {
		// A disabled buffer can never satisfy a resume — that is what
		// SetReplayCapacity promises. An enabled-but-empty ring only
		// means nothing has been published yet, which is not a gap.
		if h.replayMx == 0 && since > 0 {
			return ReplayResult{Lost: true, OldestSeq: h.seqNext}
		}
		return ReplayResult{}
	}
	oldest := h.replay[0].Seq
	if since < h.droppedSeq {
		// since references an event that has aged out of the
		// buffer. The client must take a fresh snapshot.
		return ReplayResult{Lost: true, OldestSeq: oldest}
	}
	out := make([]Event, 0, len(h.replay))
	for _, e := range h.replay {
		if e.Seq <= since {
			continue
		}
		if match != nil && !match(e.Topic) {
			continue
		}
		out = append(out, e)
	}
	return ReplayResult{Events: out, OldestSeq: oldest}
}

// Resume is [Hub.Replay] for a cursor that names its lifetime. A non-empty
// epoch that is not this hub's belongs to a previous daemon run: its events
// cannot be reconstructed however the cursor compares with the current
// sequence, so the result is Lost. This closes the case the cursor check in
// Replay cannot see — a restarted daemon that has already published more
// events than the old cursor, which puts that cursor inside the new
// sequence space. An empty epoch comes from a client that predates the
// field and is not checked for it.
//
// A cursor from before the last [Hub.SignalResync] is Lost as well: the
// signal went out while the caller was away.
func (h *Hub) Resume(epoch string, since uint64, match func(topic string) bool) ReplayResult {
	h.seqMu.Lock()
	if (epoch != "" && epoch != h.epoch) || since < h.resyncSeq {
		defer h.seqMu.Unlock()
		return ReplayResult{Lost: true, OldestSeq: h.oldestBufferedSeqLocked()}
	}
	h.seqMu.Unlock()
	return h.Replay(since, match)
}

// oldestBufferedSeqLocked returns the oldest replayable Seq, falling back
// to the current top when the ring is empty, so a lost client always gets
// a usable resume anchor. The anchor is never below the last resync signal:
// resuming from there would be answered lost again. Callers hold h.seqMu.
func (h *Hub) oldestBufferedSeqLocked() uint64 {
	if len(h.replay) == 0 {
		return h.seqNext
	}
	return max(h.replay[0].Seq, h.resyncSeq)
}

// ClientCount is the current subscribed connection count.
func (h *Hub) ClientCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.clients)
}

// MatchCount reports how many active clients would receive an event
// on topic. Used by tests to synchronise with the subscribe handshake.
func (h *Hub) MatchCount(topic string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for c := range h.clients {
		if c.matches(topic) {
			n++
		}
	}
	return n
}

func (h *Hub) register(c *client) {
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
}

func (h *Hub) deregister(c *client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
}

// matchTopic reports whether topic matches pattern. "*" matches any
// topic; a pattern ending in ".*" matches every topic whose prefix
// (up to the final dot) equals the pattern's prefix.
func matchTopic(pattern, topic string) bool {
	if pattern == "*" || pattern == topic {
		return true
	}
	if before, ok := strings.CutSuffix(pattern, ".*"); ok {
		prefix := before
		return topic == prefix || strings.HasPrefix(topic, prefix+".")
	}
	return false
}
