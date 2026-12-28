// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/e2e/harness"
)

// TestE2ELinkedValveDrivesThermostatActivity pins that a running daemon knows
// the links of a wall thermostat after its boot: its heating action follows
// the floor heating actuator it is linked to on channel 7. The CCU boots not
// ready, so the devices and links arrive after the daemon's services.
func TestE2ELinkedValveDrivesThermostatActivity(t *testing.T) {
	t.Parallel()
	h := harness.Start(t, harness.Options{
		StartCCUNotReady: true, EnableMQTT: true, Devices: []string{"HmIP-WTH-2", "HmIP-FALMOT-C12"},
	})
	if err := h.REST().LoginSession(harness.AdminUser, harness.AdminPass); err != nil {
		t.Fatalf("login: %v", err)
	}
	addresses := map[string]string{}
	const thermostat, valve = "VCU2680226", "VCU9245535"
	if !h.CCU().V().RPC().AddLink(thermostat+":7", valve+":3", "", "") {
		t.Fatal("addLink failed")
	}
	actions := make(chan string, 256)
	if err := h.MQTT().Subscribe("openccu-loom/status/#", func(topic string, payload []byte, _ bool) {
		if !strings.Contains(topic, "/"+thermostat+"/1/custom/climate") {
			return
		}
		var state struct {
			Val struct {
				Action string `json:"action"`
			} `json:"val"`
		}
		if json.Unmarshal(payload, &state) == nil {
			select {
			case actions <- state.Val.Action:
			default:
			}
		}
	}); err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	h.SetCCUReady(true)
	for deadline := time.Now().Add(45 * time.Second); len(addresses) < 2; time.Sleep(250 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("devices did not appear, got %v", addresses)
		}
		for _, item := range getJSONArrayOnce(t, h, "/api/v1/devices", "items") {
			if d, ok := item.(map[string]any); ok {
				addr, _ := d["address"].(string)
				model, _ := d["model"].(string)
				addresses[addr] = model
			}
		}
	}

	for _, step := range []struct {
		level float64
		want  string
	}{{0.4, "heating"}, {0, "idle"}} {
		// Repeated, because the first event can precede the bring-up's end.
		deadline := time.After(30 * time.Second)
		tick := time.NewTicker(time.Second)
		for got := ""; got != step.want; {
			select {
			case got = <-actions:
			case <-tick.C:
				// Without a mode and a temperature the thermostat reads as off.
				for _, ev := range []struct {
					channel, parameter string
					value              any
				}{
					{thermostat + ":1", "SET_POINT_TEMPERATURE", 21.0},
					{thermostat + ":1", "SET_POINT_MODE", 1},
					{valve + ":3", "LEVEL", step.level},
				} {
					if err := h.CCU().V().SimulateDeviceEvent(ev.channel, ev.parameter, ev.value); err != nil {
						t.Fatalf("%s %s: %v", ev.channel, ev.parameter, err)
					}
				}
			case <-deadline:
				t.Fatalf("valve LEVEL %v: the thermostat's action never became %q (last %q); devices %v", step.level, step.want, got, addresses)
			}
		}
		tick.Stop()
	}
}
