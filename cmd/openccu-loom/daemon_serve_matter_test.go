// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestDaemonServe_WithMatterEnabled starts the daemon with Matter enabled
// and a temp data dir so the full Matter wiring path is exercised.
func TestDaemonServe_WithMatterEnabled(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.North.REST.Enabled = new(false)
	// The REST listener starts regardless of Enabled (ADR 0044 folds the
	// bootstrap surface into it), so pin an ephemeral port — the fixed
	// default makes parallel daemon tests race for :8119.
	cfg.North.REST.Listen = "127.0.0.1:0"
	cfg.North.UI.Enabled = new(false)
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.North.Matter.VendorID = 0xFFF1
	cfg.North.Matter.ProductID = 0x8000
	cfg.North.Matter.Discriminator = 0xF00
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-01", Host: "127.0.0.1"}}
	cfg.Callback.Port = 0
	cfg.Callback.BinPort = 0

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- daemonServe(ctx, cfg, &bytes.Buffer{}, &bytes.Buffer{}) }()

	time.Sleep(300 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon returned: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("daemon did not shut down in time")
	}
}

// TestDaemonServe_WithMQTTEnabled starts the daemon with MQTT enabled
// so the MQTT wiring paths (lifecycle, wiring) are exercised.
func TestDaemonServe_WithMQTTEnabled(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.DataDir = t.TempDir() // isolate the SQLite DB from the shared "./var" so parallel daemon-serve tests don't contend on the DB / migration lock
	cfg.North.REST.Enabled = new(false)
	// The REST listener starts regardless of Enabled (ADR 0044 folds the
	// bootstrap surface into it), so pin an ephemeral port — the fixed
	// default makes parallel daemon tests race for :8119.
	cfg.North.REST.Listen = "127.0.0.1:0"
	cfg.North.UI.Enabled = new(false)
	cfg.North.MQTT.Enabled = true
	cfg.North.MQTT.BrokerURL = "" // no broker → noop client
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-01", Host: "127.0.0.1"}}
	cfg.Callback.Port = 0
	cfg.Callback.BinPort = 0

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- daemonServe(ctx, cfg, &bytes.Buffer{}, &bytes.Buffer{}) }()

	time.Sleep(200 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("daemon returned: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("daemon did not shut down in time")
	}
}
