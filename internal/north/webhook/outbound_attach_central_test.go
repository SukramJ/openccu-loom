// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package webhook

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// TestDeliversForACentralRegisteredAfterStart pins the entry point the
// live-adopt path uses. Start used to subscribe by walking the registry
// exactly once, so a CCU adopted at runtime never produced a single webhook
// POST — not for its data points, not for its status changes, not for its
// incidents — until a daemon restart turned it into a boot-time central.
// Nothing failed and nothing logged.
func TestDeliversForACentralRegisteredAfterStart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reg := central.NewRegistry()
		ft := &fakeTransport{}
		o := NewOutbound(
			reg, config.NorthWebhook{Enabled: true, URL: "http://hook.test"}, nil,
			WithHTTPClient(&http.Client{Transport: ft}),
			WithBackoff(instantBackoff()),
		)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { _ = o.Stop(context.Background()) })

		// The central appears only now — after Start ran against an empty registry.
		late := makeCentral(t, "late")
		if err := reg.Register(late); err != nil {
			t.Fatalf("reg.Register: %v", err)
		}

		late.EventBus.Publish(datapointEvent("late-HmIP-RF", "ABC:1", "STATE",
			hmtypes.BoolValue(false), hmtypes.NoneValue()))
		waitForCount(t, ft, 1)

		// Leaving the registry must stop delivery again, or a removed CCU keeps
		// POSTing.
		if !reg.Unregister("late") {
			t.Fatal("Unregister reported the central was not present")
		}
		before := ft.count()
		late.EventBus.Publish(datapointEvent("late-HmIP-RF", "ABC:1", "STATE",
			hmtypes.BoolValue(true), hmtypes.NoneValue()))
		synctest.Wait()
		if after := ft.count(); after != before {
			t.Errorf("deliveries after Unregister = %d, want %d", after, before)
		}
	})
}

// TestAttachCentralRespectsTheCentralAllowList verifies the runtime-attach path
// applies the same `north.webhook.centrals` filter the boot-time walk does — a
// CCU the operator excluded must stay excluded however it joined.
func TestAttachCentralRespectsTheCentralAllowList(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		reg := central.NewRegistry()
		o := NewOutbound(
			reg,
			config.NorthWebhook{Enabled: true, URL: "http://hook.test", Centrals: []string{"wanted"}},
			nil,
			WithHTTPClient(&http.Client{Transport: &fakeTransport{}}),
			WithBackoff(instantBackoff()),
		)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		t.Cleanup(func() { _ = o.Stop(context.Background()) })

		if detach := o.AttachCentral(makeCentral(t, "unwanted")); detach != nil {
			t.Error("AttachCentral subscribed a central outside the allow-list")
		}
		if detach := o.AttachCentral(makeCentral(t, "wanted")); detach == nil {
			t.Error("AttachCentral skipped an allow-listed central")
		}
	})
}

// TestAttachCentralBeforeStartIsANoop pins that the observer cannot subscribe
// onto a bridge whose delivery worker is not running: the queue is nil until
// Start, so a subscription made earlier would drop every event it handled.
func TestAttachCentralBeforeStartIsANoop(t *testing.T) {
	t.Parallel()
	o := NewOutbound(
		central.NewRegistry(),
		config.NorthWebhook{Enabled: true, URL: "http://hook.test"}, nil,
	)
	if detach := o.AttachCentral(makeCentral(t, "early")); detach != nil {
		t.Error("AttachCentral subscribed before Start")
	}
}
