// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"

	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
)

// TestLiteCentralAnchorsOnTheBoardSerial pins the boot order of a box and a
// daemon that start together: while the box answers with its host name as
// the serial, the central stays down and pins nothing; once the radio
// detection has written the board serial, that serial becomes the key
// anchor (ADR 0096).
func TestLiteCentralAnchorsOnTheBoardSerial(t *testing.T) {
	const hostname, board = "openccu-pi", "BOARD00001"
	fake := startFake(t, litefake.Options{Serial: board, Hostname: hostname})
	target, err := url.Parse(fake.URL())
	if err != nil {
		t.Fatalf("parse fake URL: %v", err)
	}
	var detected atomic.Bool
	var provisionalReads atomic.Int32
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.FlushInterval = -1
	box := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/upnp/basic_dev.cgi" || detected.Load() {
			proxy.ServeHTTP(w, r)
			return
		}
		provisionalReads.Add(1)
		type device struct {
			FriendlyName string `xml:"friendlyName"`
			SerialNumber string `xml:"serialNumber"`
		}
		_ = xml.NewEncoder(w).Encode(struct {
			XMLName xml.Name `xml:"root"`
			Device  device   `xml:"device"`
		}{Device: device{FriendlyName: "openccu-lite - " + hostname, SerialNumber: hostname}})
	}))
	t.Cleanup(box.Close)

	anchors := make(chan string, 8)
	unit, stop := startLiteCentralAt(t, box.URL, litefake.DefaultToken, config.CentralBehavior{}, adapter.WireDeps{
		Writer:        client.NewValueWriter(),
		PersistSerial: func(_ context.Context, _, _, keySerial string) { anchors <- keySerial },
	})
	t.Cleanup(stop)

	deadline := time.Now().Add(20 * time.Second)
	for provisionalReads.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the central never read the box's identity")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	select {
	case got := <-anchors:
		t.Fatalf("anchor %q pinned while the box still reported its host name", got)
	default:
	}
	if unit.IsSouthboundReady() {
		t.Fatal("the central came up on a provisional serial")
	}

	detected.Store(true)
	select {
	case got := <-anchors:
		if got != board {
			t.Fatalf("anchor = %q, want the board serial %q", got, board)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no anchor was pinned after the board serial was there")
	}
	if si := unit.SystemInformation(); si.Serial != board || si.KeySerial != board {
		t.Errorf("serial = %q, key serial = %q, want %q for both", si.Serial, si.KeySerial, board)
	}
}
