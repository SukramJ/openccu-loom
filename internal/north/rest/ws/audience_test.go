// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestEventAudienceReachesOnlyConnectionsHoldingTheRole pins the
// per-frame audience over the real pumps: a viewer subscribed to the
// topic does not receive an admin-audience frame but does receive the
// unrestricted frame published after it, and once the connection holds
// the admin role the next admin-audience frame reaches it. Frames are
// written in publish order, so the viewer reading the unrestricted frame
// first is the negative control: without the gate the admin frame would
// arrive ahead of it.
func TestEventAudienceReachesOnlyConnectionsHoldingTheRole(t *testing.T) {
	t.Parallel()
	hub, _, _, _, _, _ := newTestHub(t)
	server := httptest.NewServer(Handler(hub, nil, nil))
	t.Cleanup(server.Close)

	c := dialWS(t, server)
	waitForRegistered(t, hub)
	grantIdentity(hub, testViewerIdentity)
	c.send(map[string]any{"op": "subscribe", "topics": []string{"node.*"}})
	waitForMatch(t, hub, "node.diagnostic_report")

	hub.Publish(Event{Topic: "node.diagnostic_report", Type: "node.diagnostic_report", When: time.Now(), Payload: map[string]any{"id": "admin-only"}, Audience: auth.RoleAdmin})
	hub.Publish(Event{Topic: "node.window_opened", Type: "node.window_opened", When: time.Now(), Payload: map[string]any{"discriminator": 3840}})

	var ev outboundEvent
	c.recv(&ev)
	if ev.Topic != "node.window_opened" {
		t.Fatalf("viewer received %q first, want node.window_opened: the admin-audience frame reached a viewer", ev.Topic)
	}

	grantIdentity(hub, testAdminIdentity)
	hub.Publish(Event{Topic: "node.diagnostic_report", Type: "node.diagnostic_report", When: time.Now(), Payload: map[string]any{"id": "for-admin"}, Audience: auth.RoleAdmin})
	c.recv(&ev)
	if ev.Topic != "node.diagnostic_report" {
		t.Fatalf("admin received %q, want node.diagnostic_report", ev.Topic)
	}
}
