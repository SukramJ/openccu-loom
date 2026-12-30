// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration

package integration

import (
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/ccudata"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/custom/cdpkind"
	"github.com/SukramJ/openccu-loom/internal/model/custom/cover"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestBlindStateCarriesTheConfiguredOperationMode ingests a simulated
// HmIPW-DRBL4 through the production pipeline, with its first actuator set to
// BLIND and its second to SHUTTER, and reads the mode off the state of the
// covers behind them. The mode is a MASTER parameter of the transmitter
// channel, one channel in front of the cover; read from the cover's own
// channel it is silently absent, and a roller shutter is shown with slats.
func TestBlindStateCarriesTheConfiguredOperationMode(t *testing.T) {
	srv := startMockCCUWithDevices(t, []string{"HmIPW-DRBL4"})
	backend := backends.NewCcuBackend(&xmlrpcBackendCaller{client: newXMLRPCClient(t, srv.URL())}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const device = "VCU7807849"
	want := map[string]string{device + ":2": "BLIND", device + ":6": "SHUTTER"}
	for transmitter, index := range map[string]int{device + ":1": 1, device + ":5": 0} {
		values := map[string]any{string(hmenum.ParameterChannelOperationMode): index}
		if err := backend.PutParamset(
			ctx, transmitter, hmenum.ParamsetKeyMaster, values, hmenum.CommandPriorityHigh, "",
		); err != nil {
			t.Fatalf("set the mode of %s: %v", transmitter, err)
		}
	}

	c, err := central.New(central.Config{Name: "blind-mode-ccu"})
	if err != nil {
		t.Fatalf("central: %v", err)
	}
	if err := adapter.NewDevicePipeline(c).IngestFromBackend(
		ctx, "blind-mode-ccu-HmIP-RF", hmenum.InterfaceHmIPRF, backend, nil, nil, slog.New(slog.DiscardHandler),
	); err != nil {
		t.Fatalf("ingest: %v", err)
	}
	dev, ok := c.ModelRegistry.Get(device)
	if !ok {
		t.Fatalf("%s was not ingested", device)
	}
	for address, mode := range want {
		blind, ok := dev.Channel(address).CustomDataPoint().(*cover.Blind)
		if !ok {
			t.Errorf("%s carries %T, want *cover.Blind", address, dev.Channel(address).CustomDataPoint())
			continue
		}
		state, ok := blind.State().(*payload.BlindState)
		if !ok || state.OperationMode != mode {
			t.Errorf("%s: state = %+v, want operation_mode %s", address, blind.State(), mode)
		}
		if got, want := cdpkind.Capabilities(blind)["tilt"], mode == "BLIND"; got != want {
			t.Errorf("%s in %s mode: capability tilt = %v, want %v", address, mode, got, want)
		}
		if cfg, ok := blind.Config().(*payload.BlindConfig); !ok || cfg.SupportsTilt != (mode == "BLIND") {
			t.Errorf("%s in %s mode: config = %+v", address, mode, blind.Config())
		}
	}

	// The CCU keeps the BLIND channel type in both modes and shows a channel
	// set to roller shutter under the SHUTTER one: the transmitter and every
	// receiver behind it.
	for number, wantType := range map[int]string{
		1: "BLIND_TRANSMITTER", 2: "BLIND_VIRTUAL_RECEIVER", 3: "BLIND_VIRTUAL_RECEIVER", 4: "BLIND_VIRTUAL_RECEIVER",
		5: "SHUTTER_TRANSMITTER", 6: "SHUTTER_VIRTUAL_RECEIVER", 7: "SHUTTER_VIRTUAL_RECEIVER", 8: "SHUTTER_VIRTUAL_RECEIVER",
	} {
		ch := dev.Channel(fmt.Sprintf("%s:%d", device, number))
		if got := ch.LabelType(); got != wantType {
			t.Errorf("channel %d (%s): label type = %q, want %q", number, ch.Type, got, wantType)
		}
	}
	translations, err := ccudata.LoadTranslationsEmbedded()
	if err != nil {
		t.Fatalf("translations: %v", err)
	}
	if got := translations.ChannelType("de", dev.Channel(device+":6").LabelType()); got != "Rollladenaktor" {
		t.Errorf("German label of %s:6 = %q, want Rollladenaktor", device, got)
	}
}
