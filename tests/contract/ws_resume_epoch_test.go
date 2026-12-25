// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"encoding/json"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
)

// wsTextFrame reads server frames until the next text frame and decodes it.
func wsTextFrame(t *testing.T, conn interface{ SetReadDeadline(time.Time) error }, read func() (byte, []byte)) map[string]any {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		opcode, payload := read()
		if opcode != 0x1 {
			continue
		}
		var frame map[string]any
		if err := json.Unmarshal(payload, &frame); err != nil {
			t.Fatalf("decode frame %s: %v", payload, err)
		}
		return frame
	}
}

// TestWSHelloFrameMatchesTheContract holds the first frame of a real
// connection to the `hello` block of assets/wsapi.json: op `hello`, a
// non-empty epoch, and exactly the fields the contract declares. A client
// pairs every stored seq with this epoch, so a renamed or dropped field
// silently disables restart detection on every consumer.
func TestWSHelloFrameMatchesTheContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "assets", "wsapi.json"))
	if err != nil {
		t.Fatalf("read wsapi.json: %v", err)
	}
	var doc struct {
		Hello struct {
			Fields map[string]string `json:"fields"`
		} `json:"hello"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse wsapi.json: %v", err)
	}
	if len(doc.Hello.Fields) == 0 {
		t.Fatal("wsapi.json declares no hello.fields")
	}

	hub := ws.NewHub()
	server := httptest.NewServer(ws.Handler(hub, nil, nil))
	t.Cleanup(server.Close)
	conn, br := dialContractWS(t, server)

	frame := wsTextFrame(t, conn, func() (byte, []byte) { return readContractFrame(t, br) })

	if frame["op"] != "hello" {
		t.Fatalf("first frame = %v, want op hello", frame)
	}
	if epoch, _ := frame["epoch"].(string); epoch == "" || epoch != hub.Epoch() {
		t.Fatalf("hello epoch = %v, want the hub's %q", frame["epoch"], hub.Epoch())
	}
	got := slices.Sorted(maps.Keys(frame))
	want := slices.Sorted(maps.Keys(doc.Hello.Fields))
	if !slices.Equal(got, want) {
		t.Fatalf("hello fields = %v, wsapi.json declares %v", got, want)
	}
}

// TestWSResumeHonoursSinceEpoch drives the wire names of the resume
// contract through the real handler: a cursor inside the current sequence
// replays when `since_epoch` is this lifetime's and is `replay_lost` when it
// names another one. Both control frames carry the current epoch.
func TestWSResumeHonoursSinceEpoch(t *testing.T) {
	cases := []struct {
		name    string
		foreign bool
		wantOp  string
	}{
		{name: "same lifetime replays", foreign: false, wantOp: "replay_done"},
		{name: "other lifetime is lost", foreign: true, wantOp: "replay_lost"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hub := ws.NewHub()
			for range 8 {
				hub.Publish(ws.Event{Topic: "a", Type: "t", When: time.Now()})
			}
			server := httptest.NewServer(ws.Handler(hub, nil, nil))
			t.Cleanup(server.Close)
			conn, br := dialContractWS(t, server)
			read := func() (byte, []byte) { return readContractFrame(t, br) }

			hello := wsTextFrame(t, conn, read)
			epoch, _ := hello["epoch"].(string)
			if tc.foreign {
				epoch = "a-previous-lifetime"
			}
			sub, err := json.Marshal(map[string]any{
				"op": "subscribe", "topics": []string{"*"}, "since": 3, "since_epoch": epoch,
			})
			if err != nil {
				t.Fatal(err)
			}
			writeContractFrame(t, conn, 0x1, true, sub)

			for {
				frame := wsTextFrame(t, conn, read)
				op, _ := frame["op"].(string)
				if op != "replay_done" && op != "replay_lost" {
					continue
				}
				if op != tc.wantOp {
					t.Fatalf("resume answered %s (%v), want %s", op, frame, tc.wantOp)
				}
				if frame["epoch"] != hub.Epoch() {
					t.Fatalf("%s epoch = %v, want the current %q", op, frame["epoch"], hub.Epoch())
				}
				return
			}
		})
	}
}
