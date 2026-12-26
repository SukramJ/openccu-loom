// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package mqtt

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

type refusingClient struct{ *NoopClient }

func (refusingClient) Publish(context.Context, string, []byte, QoS, bool, ...PublishOption) error {
	return errors.New("connection lost")
}

// TestAFailedReportNamesNoTopic loses the report of a silent panic on its way
// to the broker. The failure is in the log, but the topic of the report,
// which nothing else goes out on at that moment, is not.
func TestAFailedReportNamesNoTopic(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	bridge := NewBridge(BridgeConfig{Base: "openccu-loom", CentralName: "ccu-01"}, refusingClient{NewNoopClient()})
	p := NewSecurityMQTTPublisher(staticSecuritySnapshot{roundTripSnapshot()},
		NewWiring(bridge, logger), "en", "", logger)
	bus := events.NewBus()
	p.Start(bus)
	bus.Publish(hmevent.SecurityNotificationEvent{Base: hmevent.NewBase(), Class: hmenum.SecurityClassPanic, ZoneID: "eg"})
	if err := p.quiesce(t.Context()); err != nil {
		t.Fatalf("quiesce: %v", err)
	}
	p.Stop()
	if strings.Contains(log.String(), "security/event") {
		t.Errorf("the log names the topic of the report: %s", log.String())
	}
	if !strings.Contains(log.String(), "security mqtt report not published") {
		t.Errorf("the log leaves the failure out: %s", log.String())
	}
}
