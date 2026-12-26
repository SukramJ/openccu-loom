// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"sync"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// logicSystemValues serves one Logic system value, sun-elevation, with or
// without VALUE_KNOWN, the way the add-on describes and reads it.
type logicSystemValues struct {
	fakeOperations
	withKnown bool
	mu        sync.Mutex
	value     any
}

func (f *logicSystemValues) set(v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.value = v
}

func (*logicSystemValues) ListDevices(context.Context) ([]hmproto.DeviceDescription, error) {
	return []hmproto.DeviceDescription{
		{Address: "var-sun-elevation", Type: "LOGIC-VARIABLE"},
		{Address: "var-sun-elevation:1", Parent: "var-sun-elevation", Flags: logicFlagVisible},
	}, nil
}

func (f *logicSystemValues) GetParamsetDescription(context.Context, string, hmenum.ParamsetKey) (map[string]hmproto.ParameterData, error) {
	params := map[string]hmproto.ParameterData{
		logicParamValue: {Type: "FLOAT", Operations: hmenum.OperationsRead | hmenum.OperationsEvent},
	}
	if f.withKnown {
		params[logicParamValueKnown] = hmproto.ParameterData{Type: "BOOL", Operations: hmenum.OperationsRead | hmenum.OperationsEvent}
	}
	return params, nil
}

func (f *logicSystemValues) GetParamset(context.Context, string, hmenum.ParamsetKey) (map[string]any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	values := map[string]any{logicParamValue: f.value}
	if f.withKnown {
		values[logicParamValueKnown] = f.value != nil
	}
	return values, nil
}

// logicValueKnownFixture loads the system value into a fresh hub.
func logicValueKnownFixture(t *testing.T, withKnown bool, initial any) (*logicHub, *logicSystemValues, *hub.Sysvar) {
	t.Helper()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	b := &logicSystemValues{withKnown: withKnown, value: initial}
	set := &liteBackendSet{}
	set.put(logicInterface, b)
	l := newLogicHub(unit, "box", set, hubScanOptions{enableSysvarScan: true}, slog.New(slog.DiscardHandler), nil)
	t.Cleanup(l.close)
	if err := l.reloadFrom(context.Background(), b); err != nil {
		t.Fatalf("reloadFrom: %v", err)
	}
	sv, ok := unit.HubModel.Sysvar("sun-elevation")
	if !ok {
		t.Fatal("the system value is not on the hub")
	}
	return l, b, sv
}

// wantSysvarValue fails unless sv holds want, or no value for nil.
func wantSysvarValue(t *testing.T, sv *hub.Sysvar, want any, when string) {
	t.Helper()
	v, ok := sv.Value()
	switch {
	case want == nil && ok:
		t.Errorf("%s: value %v, want none", when, v.Unwrap())
	case want != nil && (!ok || v.Unwrap() != want):
		t.Errorf("%s: value %v (%v), want %v", when, v.Unwrap(), ok, want)
	}
}

// The add-on reports a change of a system value as VALUE then VALUE_KNOWN
// in one multicall. VALUE is held until VALUE_KNOWN says whether it is a
// value: false clears the variable, true records the held VALUE.
func TestLogicSystemValueFollowsValueKnownEvents(t *testing.T) {
	t.Parallel()
	l, _, sv := logicValueKnownFixture(t, true, 12.5)
	wantSysvarValue(t, sv, 12.5, "after the load")

	l.event("var-sun-elevation:1", logicParamValue, nil)
	wantSysvarValue(t, sv, 12.5, "after VALUE alone")
	l.event("var-sun-elevation:1", logicParamValueKnown, false)
	wantSysvarValue(t, sv, nil, "after VALUE_KNOWN false")
	if !sv.ValueUnknown() {
		t.Error("the variable does not report its value unknown")
	}

	l.event("var-sun-elevation:1", logicParamValue, 3.25)
	wantSysvarValue(t, sv, nil, "after a held VALUE")
	l.event("var-sun-elevation:1", logicParamValueKnown, true)
	wantSysvarValue(t, sv, 3.25, "after VALUE_KNOWN true")

	// A VALUE_KNOWN without a VALUE before it changes no value.
	l.event("var-sun-elevation:1", logicParamValueKnown, true)
	wantSysvarValue(t, sv, 3.25, "after a lone VALUE_KNOWN true")
}

// A reload reads VALUE_KNOWN with the value: false clears the variable, and
// the value coming back is recorded again.
func TestLogicSystemValueReloadReadsValueKnown(t *testing.T) {
	t.Parallel()
	l, b, sv := logicValueKnownFixture(t, true, 12.5)

	b.set(nil)
	if err := l.reloadFrom(context.Background(), b); err != nil {
		t.Fatalf("reloadFrom: %v", err)
	}
	wantSysvarValue(t, sv, nil, "after a reload read it unknown")

	b.set(7.0)
	if err := l.reloadFrom(context.Background(), b); err != nil {
		t.Fatalf("reloadFrom: %v", err)
	}
	wantSysvarValue(t, sv, 7.0, "after a reload read it known")
}

// A system value loaded while unknown records that, so a surface that
// keeps a value across daemon runs clears it.
func TestLogicSystemValueLoadedUnknownIsUnknown(t *testing.T) {
	t.Parallel()
	_, _, sv := logicValueKnownFixture(t, true, nil)
	wantSysvarValue(t, sv, nil, "after the load")
	if !sv.ValueUnknown() {
		t.Error("a system value loaded unknown does not report it")
	}
}

// An add-on without VALUE_KNOWN keeps the behaviour before it: a VALUE
// event is recorded at once and is never held.
func TestLogicVariableWithoutValueKnownTakesValueAtOnce(t *testing.T) {
	t.Parallel()
	l, _, sv := logicValueKnownFixture(t, false, 12.5)
	l.event("var-sun-elevation:1", logicParamValue, 3.25)
	wantSysvarValue(t, sv, 3.25, "after VALUE")
}
