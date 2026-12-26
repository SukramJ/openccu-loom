// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestASilentPanicSensorIsAlwaysOnHoweverItWasStored raises a silent panic
// on a disarmed zone with rows the form of today would not write: without
// the always-on flag, and with a hold time on top. Both the engine and the
// security plane have to treat the sensor as always on, or each leaves the
// report to the other and nobody hears of it.
func TestASilentPanicSensorIsAlwaysOnHoweverItWasStored(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, config string
		button       bool
	}{
		{"contact", `{"panic_silent":true}`, false},
		{"contact with a hold time", `{"panic_silent":true,"hold_time":5}`, false},
		{"button", `{"panic_silent":true}`, true},
		{"button with a hold time", `{"panic_silent":true,"hold_time":5}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newPanicStack(t, panicStackOptions{
				visibility: hmenum.DuressVisibilityNotifyOnly, silent: true, config: tc.config, button: tc.button,
			})
			if tc.button {
				s.press()
			} else {
				s.contact(panicChannel, true)
			}
			s.await("the engine to raise the panic", func() bool { return s.triggers.Load() == 1 })
			s.await("the report of the panic", func() bool { return len(s.securityPublishes("event")) == 1 })

			// The editor shows what is in force, and what it shows it can
			// save again.
			var sensors []hmapi.AlarmSensor
			s.get("/alarm/zones/"+panicZone+"/sensors", &sensors)
			for i := range sensors {
				if sensors[i].ID != "panic" {
					continue
				}
				cfg, err := engine.ParseSensorConfig(string(sensors[i].Config))
				if err != nil || !cfg.AlwaysOn || cfg.HoldTimeSeconds != 0 {
					t.Errorf("shown config = %s, %v; want always_on and no hold time", sensors[i].Config, err)
				}
			}
			body, err := json.Marshal(sensors)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			rr := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/v1/alarm/zones/"+panicZone+"/sensors", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			s.router.ServeHTTP(rr, req)
			if rr.Code != http.StatusNoContent {
				t.Errorf("saving what the editor shows = %d %s", rr.Code, rr.Body.String())
			}
		})
	}
}
