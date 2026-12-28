// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestLiteStampIdentityHoldsAProvisionalSerial pins when a serial equal to
// the host name is held back: only on a freshly started box, and only while
// the central has no key anchor that it could spoil.
func TestLiteStampIdentityHoldsAProvisionalSerial(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		friendlyName string
		serial       string
		anchor       string
		uptime       int
		health       int
		wantHeld     bool
		wantErr      bool
	}{
		{name: "host name right after the start", friendlyName: "openccu-lite - pi", serial: "pi", uptime: 10, wantHeld: true, wantErr: true},
		{name: "just inside the hold", friendlyName: "openccu-lite - pi", serial: "pi", uptime: 299, wantHeld: true, wantErr: true},
		{name: "container that keeps the host name", friendlyName: "openccu-lite - pi", serial: "pi", uptime: 300},
		{name: "board serial right after the start", friendlyName: "openccu-lite - pi", serial: "BOARD00001", uptime: 10},
		{name: "anchor already pinned", friendlyName: "openccu-lite - pi", serial: "pi", anchor: "BOARD00001", uptime: 10},
		{name: "uptime unknown", friendlyName: "openccu-lite - pi", serial: "pi", health: http.StatusBadGateway, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			mux.HandleFunc("GET /upnp/basic_dev.cgi", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprintf(w, "<root><device><friendlyName>%s</friendlyName><serialNumber>%s</serialNumber></device></root>", tc.friendlyName, tc.serial)
			})
			mux.HandleFunc("GET /api/system/v1/health", func(w http.ResponseWriter, _ *http.Request) {
				if tc.health != 0 {
					w.WriteHeader(tc.health)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"ok":true,"uptime_s":%d}`, tc.uptime)
			})
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)
			host, portStr, err := net.SplitHostPort(srv.Listener.Addr().String())
			if err != nil {
				t.Fatalf("split host: %v", err)
			}
			port, err := strconv.Atoi(portStr)
			if err != nil {
				t.Fatalf("parse port: %v", err)
			}
			p, err := newLiteProfile(&config.CentralConfig{
				Name: "box", Host: host, JSONRPCPort: port, SystemType: hmenum.SystemTypeOpenCCULite, APIToken: "t",
			}, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatalf("newLiteProfile: %v", err)
			}
			unit, err := central.New(central.Config{Name: "box", KeySerial: tc.anchor})
			if err != nil {
				t.Fatalf("central.New: %v", err)
			}

			err = p.stampIdentity(context.Background(), unit)
			if held := errors.Is(err, errLiteSerialProvisional); held != tc.wantHeld || (err != nil) != tc.wantErr {
				t.Fatalf("stampIdentity = %v, want held %t, error %t", err, tc.wantHeld, tc.wantErr)
			}
			want := tc.serial
			if tc.wantErr {
				want = ""
			}
			if got := unit.SystemInformation().Serial; got != want {
				t.Errorf("serial = %q, want %q", got, want)
			}
		})
	}
}
