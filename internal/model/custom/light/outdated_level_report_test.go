// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"context"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// levelLog records every LEVEL that reaches the wire.
type levelLog struct{ sent []float64 }

func (w *levelLog) SetValue(_ context.Context, _ string, p hmenum.Parameter, value any, _ hmenum.CommandPriority) error {
	if f, ok := value.(float64); ok && p == hmenum.ParameterLevel {
		w.sent = append(w.sent, f)
	}
	return nil
}

func newProductGroupLight(group hmenum.ProductGroup) (*Light, *generic.Float, *levelLog) {
	const address = "ABC0001:4"
	w := &levelLog{}
	d := device.New(device.Config{InterfaceID: "HmIP-RF", Address: "ABC0001", ProductGroup: group})
	ch := d.AddChannel(address, 4, "DIMMER_VIRTUAL_RECEIVER", hmenum.ParamsetKeyValues)
	putWritableFloat(ch, address, hmenum.ParameterLevel, w)
	l := New(Config{Channel: ch, Writer: w, Capabilities: custom.LightCapabilities{Dimmable: true}})
	return l, l.Float, w
}

func assertOn(t *testing.T, l *Light, want bool, when string) {
	t.Helper()
	if on, observed := l.IsOn(); !observed || on != want {
		t.Fatalf("%s: IsOn() = %v (observed %v), want %v", when, on, observed, want)
	}
}

// TestHmIPDimmerSendsTurnOffAfterOutdatedReport replays the recorded
// HmIP-DRG-DALI sequence: the old level is reported once more after the
// command, and a turn-off follows before the new level is confirmed.
func TestHmIPDimmerSendsTurnOffAfterOutdatedReport(t *testing.T) {
	for _, group := range []hmenum.ProductGroup{hmenum.ProductGroupHmIP, hmenum.ProductGroupHmIPW} {
		t.Run(string(group), func(t *testing.T) {
			l, level, w := newProductGroupLight(group)
			ctx := context.Background()
			level.OnEvent(0)
			if err := l.SetLevel(ctx, 0.8, hmenum.CommandPriorityHigh); err != nil {
				t.Fatal(err)
			}
			level.OnEvent(0)
			assertOn(t, l, true, "after the outdated report")
			if err := l.TurnOff(ctx, hmenum.CommandPriorityHigh); err != nil {
				t.Fatal(err)
			}
			if want := []float64{0.8, 0}; !slices.Equal(w.sent, want) {
				t.Fatalf("sent levels = %v, want %v", w.sent, want)
			}
			level.OnEvent(0.8) // the late confirmation of the replaced target
			assertOn(t, l, false, "after the late confirmation")
			level.OnEvent(0)
			assertOn(t, l, false, "after the confirmation")
			if level.IsOptimistic() {
				t.Fatal("the confirmed command must end the optimistic value")
			}
		})
	}
}

// TestHmIPDimmerAcceptsAnotherLevel pins the limit of the rule: a level that
// is neither the target nor outdated is the state of the device.
func TestHmIPDimmerAcceptsAnotherLevel(t *testing.T) {
	l, level, _ := newProductGroupLight(hmenum.ProductGroupHmIP)
	level.OnEvent(0)
	if err := l.SetLevel(context.Background(), 0.8, hmenum.CommandPriorityHigh); err != nil {
		t.Fatal(err)
	}
	level.OnEvent(0)
	level.OnEvent(0.5)
	if v, _ := l.Value(); v != 0.5 || level.IsOptimistic() {
		t.Fatalf("Value() = %v (optimistic %v), want the reported 0.5", v, level.IsOptimistic())
	}
}

// TestRFDimmerTakesFirstReport pins that RF dimmers keep their behaviour.
func TestRFDimmerTakesFirstReport(t *testing.T) {
	l, level, _ := newProductGroupLight(hmenum.ProductGroupHM)
	level.OnEvent(0)
	if err := l.SetLevel(context.Background(), 0.8, hmenum.CommandPriorityHigh); err != nil {
		t.Fatal(err)
	}
	level.OnEvent(0)
	if level.IsOptimistic() {
		t.Fatal("an RF dimmer takes the first report over")
	}
}
