// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/receiver"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

const receiptChannel = "0001ABCD:1"

// stampedDataPoint is the part of a data point the receipt tests read.
type stampedDataPoint interface {
	ModifiedAt() time.Time
	LastSeenAt() time.Time
}

// receiptFixture is a central with one channel carrying a bool, a float
// and a sensor data point, and a recorder of the value-changed events the
// central's bus publishes for them.
type receiptFixture struct {
	unit *central.Unit
	dps  map[string]stampedDataPoint

	mu     sync.Mutex
	events []hmevent.DataPointValueChangedEvent
	got    chan struct{}
}

func newReceiptFixture(t *testing.T) *receiptFixture {
	t.Helper()
	reg, dev := registryWithDevice(t)
	ch := dev.AddChannel(receiptChannel, 1, "TEST", hmenum.ParamsetKeyValues)
	f := &receiptFixture{
		unit: reg.List()[0],
		dps:  make(map[string]stampedDataPoint, 3),
		got:  make(chan struct{}, 16),
	}
	spec := func(param string, typ hmenum.ParameterType) generic.Spec {
		return generic.Spec{
			Key: hmtypes.DataPointKey{
				InterfaceID: "HmIP-RF", ChannelAddress: receiptChannel,
				ParamsetKey: hmenum.ParamsetKeyValues, Parameter: param,
			},
			Descriptor: hmproto.ParameterData{
				Type:       typ,
				Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
			},
		}
	}
	state := generic.NewDataPoint[bool](spec("STATE", hmenum.ParameterTypeBool))
	level := generic.NewDataPoint[float64](spec("LEVEL", hmenum.ParameterTypeFloat))
	// A sensor declares its own OnWireValueAt (its RSSI normalisation is
	// pinned in the generic package); the stamp must reach it as well.
	temp := generic.NewSensor[float64](spec("ACTUAL_TEMPERATURE", hmenum.ParameterTypeFloat))
	for name, dp := range map[string]device.ParameterDataPoint{"STATE": state, "LEVEL": level, "ACTUAL_TEMPERATURE": temp} {
		ch.Put(dp)
		f.dps[name] = dp.(stampedDataPoint)
	}
	unsub := f.unit.EventBus.Subscribe(func(e hmevent.DataPointValueChangedEvent) {
		if e.Key.ChannelAddress != receiptChannel {
			return
		}
		f.mu.Lock()
		f.events = append(f.events, e)
		f.mu.Unlock()
		f.got <- struct{}{}
	})
	t.Cleanup(unsub)
	return f
}

// waitEvents waits until n value-changed events were published.
func (f *receiptFixture) waitEvents(t *testing.T, n int) []hmevent.DataPointValueChangedEvent {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		f.mu.Lock()
		if len(f.events) >= n {
			out := append([]hmevent.DataPointValueChangedEvent(nil), f.events...)
			f.mu.Unlock()
			return out
		}
		f.mu.Unlock()
		select {
		case <-f.got:
		case <-deadline:
			t.Fatalf("only %d of %d value-changed events were published", len(f.events), n)
		}
	}
}

// assertOneStamp fails unless every data point and every published event
// carries want.
func (f *receiptFixture) assertOneStamp(t *testing.T, want time.Time, events []hmevent.DataPointValueChangedEvent) {
	t.Helper()
	for name, dp := range f.dps {
		if got := dp.ModifiedAt(); !got.Equal(want) {
			t.Errorf("%s last_changed_at = %v, want the telegram's time %v", name, got, want)
		}
		if got := dp.LastSeenAt(); !got.Equal(want) {
			t.Errorf("%s last_seen_at = %v, want the telegram's time %v", name, got, want)
		}
	}
	for i := range events {
		e := &events[i]
		if got := e.Timestamp(); !got.Equal(want) {
			t.Errorf("value-changed event for %s carries %v, want the telegram's time %v "+
				"(it becomes the push's modified_at)", e.Key.Parameter, got, want)
		}
	}
}

// TestEventStampsTheTelegramsReceiveTime pins that a callback value is
// stamped with the time its telegram arrived, as the go-hmrpc receive path
// records it, and not with the time it is processed: the data point's
// last_changed_at / last_seen_at and the bus event (the WebSocket push's
// modified_at) all carry it.
func TestEventStampsTheTelegramsReceiveTime(t *testing.T) {
	t.Parallel()
	f := newReceiptFixture(t)
	h := NewCallbackHandlers(f.unit, nil)

	received := time.Date(2026, 12, 13, 9, 30, 0, 123456789, time.UTC)
	ctx := hmrpc.WithReceipt(context.Background(), received, 7)
	for _, ev := range []struct {
		param string
		v     value.Value
	}{
		{"STATE", value.Bool(true)},
		{"LEVEL", value.Double(0.5)},
		{"ACTUAL_TEMPERATURE", value.Double(21.5)},
	} {
		if err := h.Event(ctx, "HmIP-RF", receiptChannel, ev.param, ev.v); err != nil {
			t.Fatalf("Event %s: %v", ev.param, err)
		}
	}
	f.assertOneStamp(t, received, f.waitEvents(t, 3))
}

// TestMulticallValuesShareOneStamp drives the path a CCU uses: the events
// queued for a client arrive as one system.multicall at the production
// receiver, which unrolls it into one handler call per value. Every value
// of that telegram must carry one time, taken when the request arrived.
func TestMulticallValuesShareOneStamp(t *testing.T) {
	t.Parallel()
	f := newReceiptFixture(t)

	recv, err := receiver.New(receiver.Config{XMLRPC: &receiver.Listen{Host: "127.0.0.1"}})
	if err != nil {
		t.Fatalf("receiver.New: %v", err)
	}
	if err := recv.Register("ccu-01", NewCallbackHandlers(f.unit, nil)); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := recv.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = recv.Close() })
	url, err := recv.XMLRPCURL("127.0.0.1", "ccu-01")
	if err != nil {
		t.Fatalf("XMLRPCURL: %v", err)
	}

	call := func(param, val string) string {
		return `<value><struct>` +
			`<member><name>methodName</name><value><string>event</string></value></member>` +
			`<member><name>params</name><value><array><data>` +
			`<value><string>HmIP-RF</string></value>` +
			`<value><string>` + receiptChannel + `</string></value>` +
			`<value><string>` + param + `</string></value>` +
			val +
			`</data></array></value></member></struct></value>`
	}
	body := `<?xml version="1.0"?><methodCall><methodName>system.multicall</methodName><params><param><value><array><data>` +
		call("STATE", `<value><boolean>1</boolean></value>`) +
		call("LEVEL", `<value><double>0.5</double></value>`) +
		call("ACTUAL_TEMPERATURE", `<value><double>21.5</double></value>`) +
		`</data></array></value></param></params></methodCall>`

	before := time.Now()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("multicall: %v", err)
	}
	_ = resp.Body.Close()
	after := time.Now()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("multicall status %d", resp.StatusCode)
	}

	events := f.waitEvents(t, 3)
	want := f.dps["STATE"].ModifiedAt()
	if want.Before(before) || want.After(after) {
		t.Fatalf("stamp %v lies outside the request (%v … %v)", want, before, after)
	}
	f.assertOneStamp(t, want, events)
}
