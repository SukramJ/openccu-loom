// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/jsonrpc"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

var testListenerTiming = sysvarListenerTiming{
	maxWait:           time.Second,
	minWait:           0,
	backoffMin:        5 * time.Millisecond,
	backoffMax:        20 * time.Millisecond,
	noFreeClient:      30 * time.Millisecond,
	unknownRefreshGap: time.Hour,
	stopTimeout:       time.Second,
}

type pollAnswer struct {
	changes jsonrpc.ValueChanges
	err     error
}

// fakeValueChangeSource is a scripted ValueChange endpoint: each poll takes
// the next answer from polls, or waits for one until its ctx ends.
type fakeValueChangeSource struct {
	mu           sync.Mutex
	subscribeErr []error // consumed one per subscribe; nil entries succeed
	subscribes   int
	unsubscribed []string
	valuesCalls  int
	values       jsonrpc.ValueChanges
	polls        chan pollAnswer
	events       chan string
}

func newFakeValueChangeSource() *fakeValueChangeSource {
	return &fakeValueChangeSource{polls: make(chan pollAnswer, 16), events: make(chan string, 64)}
}

func (f *fakeValueChangeSource) note(ev string) {
	select {
	case f.events <- ev:
	default:
	}
}

func (f *fakeValueChangeSource) SubscribeValueChanges(_ context.Context, opts jsonrpc.ValueChangeOptions) (jsonrpc.ValueChangeSubscription, error) {
	f.mu.Lock()
	f.subscribes++
	n := f.subscribes
	var err error
	if len(f.subscribeErr) > 0 {
		err = f.subscribeErr[0]
		f.subscribeErr = f.subscribeErr[1:]
	}
	f.mu.Unlock()
	f.note("subscribe")
	if err != nil {
		return jsonrpc.ValueChangeSubscription{}, err
	}
	return jsonrpc.ValueChangeSubscription{Client: strconv.Itoa(n), MaxWait: opts.MaxWait}, nil
}

func (f *fakeValueChangeSource) PollValueChanges(ctx context.Context, _ jsonrpc.ValueChangeSubscription) (jsonrpc.ValueChanges, error) {
	select {
	case a := <-f.polls:
		return a.changes, a.err
	case <-ctx.Done():
		return jsonrpc.ValueChanges{}, ctx.Err()
	}
}

func (f *fakeValueChangeSource) ValueChangeValues(context.Context, jsonrpc.ValueChangeSubscription) (jsonrpc.ValueChanges, error) {
	f.mu.Lock()
	f.valuesCalls++
	v := f.values
	f.mu.Unlock()
	f.note("values")
	return v, nil
}

func (f *fakeValueChangeSource) UnsubscribeValueChanges(_ context.Context, sub jsonrpc.ValueChangeSubscription) (bool, error) {
	f.mu.Lock()
	f.unsubscribed = append(f.unsubscribed, sub.Client)
	f.mu.Unlock()
	f.note("unsubscribe " + sub.Client)
	return true, nil
}

// waitFor reads events until want arrives.
func (f *fakeValueChangeSource) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case ev := <-f.events:
			if ev == want {
				return
			}
		case <-deadline:
			t.Fatalf("no %q event", want)
		}
	}
}

func change(id, raw string) jsonrpc.ValueChange {
	return jsonrpc.ValueChange{ID: id, Value: json.RawMessage(raw)}
}

func addSysvar(h *hub.Hub, name string, vid int, vt hmenum.HubValueType) *hub.Sysvar {
	sv := hub.NewSysvar(h.CentralName, name, "", vt, nil)
	sv.ApplyMeta(hub.SysvarMeta{ValueType: vt, Vid: vid})
	h.PutSysvar(sv)
	return sv
}

func quietLogger() *slog.Logger { return slog.New(slog.DiscardHandler) }

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func valueOf(sv *hub.Sysvar) hmtypes.ParamValue {
	v, _ := sv.Value()
	return v
}

// The listener reads all values after subscribing and then applies every
// pushed change in the variable's declared type; the shapes are the CCU's
// (a list as its index, numbers and logic values as JSON).
func TestSysvarListenerAppliesValuesInTheDeclaredType(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	temp := addSysvar(h, "Temperatur", 2256, hmenum.HubValueTypeFloat)
	door := addSysvar(h, "Tuer", 2257, hmenum.HubValueTypeLogic)
	mode := addSysvar(h, "Modus", 2258, hmenum.HubValueTypeList)
	text := addSysvar(h, "Text", 2259, hmenum.HubValueTypeString)

	src := newFakeValueChangeSource()
	src.values = jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{change("2256", "20"), change("2257", "false")}}
	l := startSysvarValueListener("ccu", src, h, nil, nil, quietLogger(), testListenerTiming)
	defer l.stop()

	src.waitFor(t, "values")
	// The resync applies one variable after the other, so both are awaited.
	eventually(t, "the resync", func() bool {
		return valueOf(temp).Equal(hmtypes.FloatValue(20)) && valueOf(door).Equal(hmtypes.BoolValue(false))
	})

	src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{
		change("2256", "21.5"), change("2257", "true"), change("2258", "2"), change("2259", `"hä <x>"`),
	}}}
	eventually(t, "the pushed values", func() bool { return valueOf(text).Equal(hmtypes.StringValue("hä <x>")) })
	if !valueOf(temp).Equal(hmtypes.FloatValue(21.5)) || !valueOf(door).Equal(hmtypes.BoolValue(true)) {
		t.Errorf("Temperatur %v, Tuer %v; want 21.5, true", valueOf(temp), valueOf(door))
	}
	if got := valueOf(mode); got.Kind != hmtypes.ValueKindInt || got.Int != 2 {
		t.Errorf("Modus = %+v, want the list index 2", got)
	}
}

// An alarm variable's push carries Value(), which is empty for the CCU's own
// alarm variables and not the alarm state: it starts a refresh instead of
// being recorded.
func TestSysvarListenerRefreshesOnAnAlarmChange(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	alarm := addSysvar(h, "Rauchalarm", 950, hmenum.HubValueTypeAlarm)
	alarm.OnValue(hmtypes.BoolValue(false))
	refreshed := make(chan struct{}, 4)
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, func(context.Context) error {
		refreshed <- struct{}{}
		return nil
	}, nil, quietLogger(), testListenerTiming)
	defer l.stop()

	src.waitFor(t, "values")
	src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{change("950", `""`)}}}
	select {
	case <-refreshed:
	case <-time.After(3 * time.Second):
		t.Fatal("an alarm change started no refresh")
	}
	if !valueOf(alarm).Equal(hmtypes.BoolValue(false)) {
		t.Errorf("the pushed alarm value was recorded: %v", valueOf(alarm))
	}
}

// A change of an unknown variable starts one refresh; when the refresh does
// not turn it into a hub variable (excluded, internal), its further changes
// start none.
func TestSysvarListenerRefreshesOnceForAnUnknownVariable(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	var mu sync.Mutex
	refreshes := 0
	timing := testListenerTiming
	timing.unknownRefreshGap = 0
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, func(context.Context) error {
		mu.Lock()
		refreshes++
		mu.Unlock()
		return nil
	}, nil, quietLogger(), timing)
	defer l.stop()

	src.waitFor(t, "values")
	for range 3 {
		src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{change("7777", "1")}}}
	}
	eventually(t, "the polls", func() bool { return len(src.polls) == 0 })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if refreshes != 1 {
		t.Errorf("%d refreshes, want 1", refreshes)
	}
}

// The refreshes an unknown variable starts are spaced: a second unknown
// change within the gap starts none.
func TestSysvarListenerSpacesTheRefreshesForUnknownVariables(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	var mu sync.Mutex
	refreshes := 0
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, func(context.Context) error {
		mu.Lock()
		refreshes++
		mu.Unlock()
		return nil
	}, nil, quietLogger(), testListenerTiming) // gap: an hour
	defer l.stop()

	src.waitFor(t, "values")
	src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{change("7777", "1")}}}
	src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Changes: []jsonrpc.ValueChange{change("8888", "1")}}}
	eventually(t, "the polls", func() bool { return len(src.polls) == 0 })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if refreshes != 1 {
		t.Errorf("%d refreshes, want 1", refreshes)
	}
}

// Lost changes are read back with getValues.
func TestSysvarListenerResyncsAfterLostChanges(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, nil, nil, quietLogger(), testListenerTiming)
	defer l.stop()

	src.waitFor(t, "values")
	src.polls <- pollAnswer{changes: jsonrpc.ValueChanges{Lost: 201}}
	src.waitFor(t, "values")
}

// The CCU dropped the client: subscribe again at once and read all values,
// without unsubscribing the client it no longer knows.
func TestSysvarListenerResubscribesAfterUnknownClient(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	timing := testListenerTiming
	timing.backoffMin, timing.backoffMax = time.Hour, time.Hour // a backoff would stall the test
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, nil, nil, quietLogger(), timing)
	defer l.stop()

	src.waitFor(t, "values")
	src.polls <- pollAnswer{err: fmt.Errorf("%w: json-rpc error 404", jsonrpc.ErrValueChangeUnknownClient)}
	src.waitFor(t, "subscribe")
	src.waitFor(t, "values")
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.unsubscribed) != 0 {
		t.Errorf("unsubscribed %v after unknown client, want none", src.unsubscribed)
	}
}

// Any other failed poll may have consumed changes: unsubscribe, back off,
// subscribe again and read all values.
func TestSysvarListenerRecoversFromAFailedPoll(t *testing.T) {
	t.Parallel()
	h := hub.NewHub("ccu")
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, h, nil, nil, quietLogger(), testListenerTiming)
	defer l.stop()

	src.waitFor(t, "values")
	src.polls <- pollAnswer{err: errors.New("connection reset")}
	src.waitFor(t, "unsubscribe 1")
	src.waitFor(t, "subscribe")
	src.waitFor(t, "values")
}

// A CCU without the ValueChange methods leaves the hub on the periodic
// refresh: the listener ends without retrying.
func TestSysvarListenerEndsWhenTheMethodsAreMissing(t *testing.T) {
	t.Parallel()
	src := newFakeValueChangeSource()
	src.subscribeErr = []error{&jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found"}}
	l := startSysvarValueListener("ccu", src, hub.NewHub("ccu"), nil, nil, quietLogger(), testListenerTiming)
	select {
	case <-l.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the listener kept running without the methods")
	}
	src.mu.Lock()
	defer src.mu.Unlock()
	if src.subscribes != 1 {
		t.Errorf("%d subscribes, want 1", src.subscribes)
	}
}

// No free client: wait, then try again.
func TestSysvarListenerRetriesWhenNoClientIsFree(t *testing.T) {
	t.Parallel()
	src := newFakeValueChangeSource()
	src.subscribeErr = []error{fmt.Errorf("%w: 409", jsonrpc.ErrValueChangeNoFreeClient)}
	l := startSysvarValueListener("ccu", src, hub.NewHub("ccu"), nil, nil, quietLogger(), testListenerTiming)
	defer l.stop()
	src.waitFor(t, "subscribe")
	src.waitFor(t, "subscribe")
	src.waitFor(t, "values")
}

// Stopping unsubscribes the client, so the CCU frees it at once instead of
// after its expiry.
func TestSysvarListenerUnsubscribesOnStop(t *testing.T) {
	t.Parallel()
	src := newFakeValueChangeSource()
	l := startSysvarValueListener("ccu", src, hub.NewHub("ccu"), nil, nil, quietLogger(), testListenerTiming)
	src.waitFor(t, "values")
	l.stop()
	src.mu.Lock()
	defer src.mu.Unlock()
	if len(src.unsubscribed) != 1 || src.unsubscribed[0] != "1" {
		t.Errorf("unsubscribed %v, want [1]", src.unsubscribed)
	}
}

// The listener reports what subscribing found: the methods are there once
// the CCU took a subscription, missing on "method not found".
func TestSysvarListenerReportsItsProbe(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		err  []error
		want bool
	}{
		{"subscribed", nil, true},
		{"method not found", []error{&jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found"}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := newFakeValueChangeSource()
			src.subscribeErr = c.err
			got := make(chan bool, 4)
			l := startSysvarValueListener("ccu", src, hub.NewHub("ccu"), nil, func(ok bool) { got <- ok }, quietLogger(), testListenerTiming)
			defer l.stop()
			select {
			case ok := <-got:
				if ok != c.want {
					t.Errorf("probe = %v, want %v", ok, c.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the listener reported no probe")
			}
		})
	}
}
