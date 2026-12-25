// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/mqtt"
)

// TestConfiguredLastWillMatchesTheBridgePolicy pins the will the
// composition root puts on CONNECT against the one the bridge's discovery
// runtime derives from its own status topic.
//
// They are built in two places because they have to be: the will belongs to
// CONNECT, and the client is constructed before the bridge exists. If
// they drift apart, the will goes to a topic no published entity references:
// a hard crash then leaves every entity available forever, showing the last
// value it ever saw, and neither place shows the defect on its own.
//
// The will compared here comes off [northTCPConfig], the TCPConfig handed to
// `mqtt.NewTCPClient`. A will hand-built in the test would restate the
// production literals and stay green whatever the production path does.
func TestConfiguredLastWillMatchesTheBridgePolicy(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{}
	cfg.North.MQTT.TopicBase = "openccu-loom"
	cfg.North.MQTT.BrokerURL = "tcp://127.0.0.1:1"

	bridge := mqtt.NewBridge(mqtt.BridgeConfig{
		Base:               cfg.North.MQTT.TopicBase,
		HADiscoveryEnabled: true,
	}, mqtt.NewNoopClient())

	want, err := bridge.LastWill()
	if err != nil {
		t.Fatalf("LastWill: %v", err)
	}
	will := mustNorthTCPConfig(t, cfg, slog.Default()).Will
	if will == nil {
		t.Fatal("the composition root configures no last will at all: a hard crash then leaves " +
			"every entity available forever, showing the last value it ever saw")
	}
	got := *will
	if got.Topic != want.Topic {
		t.Fatalf("the configured will clears %q, the bridge announces on %q", got.Topic, want.Topic)
	}
	if !bytes.Equal(got.Payload, want.Payload) {
		t.Fatalf("the configured will writes %q, the policy expects %q", got.Payload, want.Payload)
	}
	if got.Retain != want.Retain {
		t.Fatalf("retain = %v, want %v: an unretained will tells a late subscriber nothing", got.Retain, want.Retain)
	}
}
