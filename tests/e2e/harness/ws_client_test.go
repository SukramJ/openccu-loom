// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package harness

import (
	"bufio"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// serverText writes one unmasked server text frame (payload < 126 bytes).
func serverText(t *testing.T, conn net.Conn, payload string) {
	t.Helper()
	if _, err := conn.Write(append([]byte{0x81, byte(len(payload))}, payload...)); err != nil {
		t.Errorf("server write: %v", err)
	}
}

func pipeClient(t *testing.T) (*WSClient, net.Conn) {
	t.Helper()
	client, server := net.Pipe()
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	// The client's subscribe frame is consumed and ignored.
	go func() { _, _ = io.Copy(io.Discard, server) }()
	return &WSClient{
		conn:   client,
		br:     bufio.NewReader(client),
		bw:     bufio.NewWriter(client),
		closed: make(chan struct{}),
	}, server
}

// The daemon registers the topics before it acknowledges them, so a live
// event can arrive ahead of `subscribed`. Subscribe must keep it for
// NextEvent rather than drop it.
func TestWSClientKeepsAnEventThatPrecedesTheSubscribeAck(t *testing.T) {
	w, server := pipeClient(t)
	go func() {
		serverText(t, server, `{"seq":1,"topic":"a.b","type":"x.changed","payload":{}}`)
		serverText(t, server, `{"op":"subscribed","topics":["a.b"]}`)
	}()
	if err := w.Subscribe([]string{"a.b"}, nil, 2*time.Second); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	ev, err := w.NextEvent(time.Second, func(ev PushedEvent) bool { return ev.Type == "x.changed" })
	if err != nil {
		t.Fatalf("the event sent before the ack was lost: %v", err)
	}
	if ev.Topic != "a.b" {
		t.Fatalf("topic %q, want a.b", ev.Topic)
	}
}

// A wait that times out names the control frames the stream sent instead,
// so a failure shows a `replay_lost` rather than an empty "seen" list.
func TestWSClientNextEventTimeoutNamesControlFrames(t *testing.T) {
	w, server := pipeClient(t)
	go serverText(t, server, `{"op":"replay_lost","oldest_seq":23}`)
	_, err := w.NextEvent(300*time.Millisecond, func(PushedEvent) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "replay_lost") {
		t.Fatalf("err = %v, want it to name replay_lost", err)
	}
}
