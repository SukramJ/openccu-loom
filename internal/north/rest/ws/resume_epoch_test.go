// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"bufio"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

// publishN publishes n events on topic "a" so a hub's sequence reaches n.
func publishN(hub *Hub, n int) {
	for range n {
		hub.Publish(Event{Topic: "a", Type: "t", When: time.Now()})
	}
}

// decodeOp decodes one control-frame payload queued on c.ctrl.
func decodeOp(t *testing.T, raw string) outboundOp {
	t.Helper()
	var op outboundOp
	if err := json.Unmarshal([]byte(raw), &op); err != nil {
		t.Fatalf("decode control frame %s: %v", raw, err)
	}
	return op
}

// TestResumeAcrossRestartWithOverlappingCursorSignalsLost pins the restart
// case the cursor alone cannot see: the restarted daemon has already
// published more events than the client's old cursor, so the cursor lies
// inside the new sequence space. Without the epoch the hub replays the new
// process's tail and confirms with replay_done, and the client skips the
// /snapshot resync it needs.
func TestResumeAcrossRestartWithOverlappingCursorSignalsLost(t *testing.T) {
	t.Parallel()
	before := NewHub()
	publishN(before, 5)
	cursorEpoch, cursorSeq := before.Epoch(), before.CurrentSeq()

	after := NewHub()
	publishN(after, 8)
	if after.Epoch() == cursorEpoch {
		t.Fatalf("two hubs share epoch %q; a restart would be invisible", cursorEpoch)
	}

	c := newPipeClient(t, after)
	c.subscribe([]string{"*"})
	c.replayFrom(cursorEpoch, cursorSeq)

	if evs := drainOutEvents(c); len(evs) != 0 {
		t.Fatalf("replayed %d event(s) of the new lifetime against a cursor of the old one, want 0", len(evs))
	}
	ops := drainCtrlOps(c)
	if len(ops) != 1 {
		t.Fatalf("control frames = %v, want exactly one replay_lost", ops)
	}
	op := decodeOp(t, ops[0])
	if op.Op != "replay_lost" {
		t.Fatalf("op = %q, want replay_lost", op.Op)
	}
	if op.Epoch != after.Epoch() {
		t.Fatalf("replay_lost epoch = %q, want the current %q", op.Epoch, after.Epoch())
	}
}

// TestResumeWithMatchingEpochReplays proves the epoch check does not
// swallow a legitimate resume: same lifetime, cursor inside the ring.
func TestResumeWithMatchingEpochReplays(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	publishN(hub, 8)
	c := newPipeClient(t, hub)
	c.subscribe([]string{"*"})

	c.replayFrom(hub.Epoch(), 5)

	evs := drainOutEvents(c)
	// Three replayed events plus the replay_done marker.
	if len(evs) != 4 {
		t.Fatalf("queued %d item(s), want 3 events + replay_done marker", len(evs))
	}
	for i, want := range []uint64{6, 7, 8} {
		if evs[i].Seq != want {
			t.Fatalf("event %d seq = %d, want %d", i, evs[i].Seq, want)
		}
	}
	if evs[3].Kind != kindReplayDoneMarker || evs[3].Seq != 8 {
		t.Fatalf("last item = %+v, want the replay_done marker at seq 8", evs[3])
	}
	if ops := drainCtrlOps(c); len(ops) != 0 {
		t.Fatalf("control frames = %v, want none", ops)
	}
}

// TestResumeWithoutEpochKeepsCursorHeuristic pins the fallback for a
// client that predates the epoch: an empty since_epoch is not a mismatch,
// and the cursor-above-top check still catches the restart it can see.
func TestResumeWithoutEpochKeepsCursorHeuristic(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	publishN(hub, 3)

	c := newPipeClient(t, hub)
	c.subscribe([]string{"*"})
	c.replayFrom("", 2)
	if evs := drainOutEvents(c); len(evs) != 2 || evs[0].Seq != 3 {
		t.Fatalf("no-epoch resume inside the ring queued %+v, want event 3 + marker", evs)
	}

	c.replayFrom("", 99)
	ops := drainCtrlOps(c)
	if len(ops) != 1 || decodeOp(t, ops[0]).Op != "replay_lost" {
		t.Fatalf("no-epoch cursor above the top produced %v, want one replay_lost", ops)
	}
}

// TestNewHubEpochIsStableAndNonEmpty pins the two properties a client
// relies on: the epoch exists, and it does not move within one lifetime.
func TestNewHubEpochIsStableAndNonEmpty(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	e := hub.Epoch()
	if e == "" {
		t.Fatal("epoch is empty")
	}
	publishN(hub, 3)
	if hub.Epoch() != e {
		t.Fatalf("epoch moved within one lifetime: %q -> %q", e, hub.Epoch())
	}
}

// TestHelloIsTheFirstFrameAndCarriesTheEpoch drives the real handler: the
// first frame a connection receives is `hello` with the hub's epoch, before
// the client has subscribed to anything. A client that pairs every stored
// seq with this epoch can resume across a daemon restart without guessing.
func TestHelloIsTheFirstFrameAndCarriesTheEpoch(t *testing.T) {
	t.Parallel()
	hub := NewHub()
	server := httptest.NewServer(Handler(hub, nil, nil))
	t.Cleanup(server.Close)
	c := dialWS(t, server)

	raw := readServerText(t, c.br)
	var op outboundOp
	if err := json.Unmarshal(raw, &op); err != nil {
		t.Fatalf("decode first frame %s: %v", raw, err)
	}
	if op.Op != "hello" {
		t.Fatalf("first frame op = %q (%s), want hello", op.Op, raw)
	}
	if op.Epoch == "" || op.Epoch != hub.Epoch() {
		t.Fatalf("hello epoch = %q, want the hub's %q", op.Epoch, hub.Epoch())
	}
}

// readServerTextAfterHello reads the next server text frame that is not the
// connection's `hello`, for a test that asserts the reply to its own frame.
func readServerTextAfterHello(t *testing.T, br *bufio.Reader) []byte {
	t.Helper()
	for {
		raw := readServerText(t, br)
		var probe struct {
			Op string `json:"op"`
		}
		if json.Unmarshal(raw, &probe) == nil && probe.Op == "hello" {
			continue
		}
		return raw
	}
}
