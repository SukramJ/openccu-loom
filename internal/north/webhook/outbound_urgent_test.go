// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package webhook

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// heldTransport answers nothing until release is closed.
type heldTransport struct {
	fakeTransport
	release chan struct{}
}

func (h *heldTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	<-h.release
	return h.fakeTransport.RoundTrip(req)
}

// TestValuesDoNotPushOutAnAlarm pins the two queues: while the endpoint does
// not answer, values arrive in any number, and the alarm reported before them
// must neither be displaced nor wait behind them.
func TestValuesDoNotPushOutAnAlarm(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ht := &heldTransport{release: make(chan struct{})}
		alarms := events.NewBus()
		o := NewOutbound(
			central.NewRegistry(), config.NorthWebhook{Enabled: true, URL: "http://hook.test"}, nil,
			WithHTTPClient(&http.Client{Transport: ht}), WithBackoff(instantBackoff()),
		)
		o.SetAlarmBuses(alarms, nil)
		if err := o.Start(context.Background()); err != nil {
			t.Fatalf("Start: %v", err)
		}
		defer func() { _ = o.Stop(context.Background()) }()

		value := envelope{Schema: schemaVersion, Event: string(hmevent.EventTypeDataPointValueChanged)}
		// The worker takes the first value and hangs on it.
		o.enqueue(value)
		synctest.Wait()
		for range 10 {
			o.enqueue(value)
		}
		// Several, so that a worker choosing at random cannot pass.
		const reports = 8
		for range reports {
			alarms.Publish(hmevent.AlarmTriggeredEvent{Base: hmevent.NewBase(), ZoneID: "eg"})
		}
		for range 2 * queueCapacity {
			o.enqueue(value)
		}
		close(ht.release)
		synctest.Wait()

		if got := ht.count(); got != 1+reports+queueCapacity {
			t.Fatalf("%d deliveries, want the one in flight, %d alarms and a full queue", got, reports)
		}
		for i := 1; i <= reports; i++ {
			if got := ht.get(i).header.Get("X-OpenCCU-Event"); got != string(hmevent.EventTypeAlarmTriggered) {
				t.Errorf("delivery %d after the outage is %q, want an alarm", i, got)
			}
		}
		if got := o.Dropped(); got != 10+queueCapacity {
			t.Errorf("dropped = %d, want %d values", got, 10+queueCapacity)
		}
	})
}
