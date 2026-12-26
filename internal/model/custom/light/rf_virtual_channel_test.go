// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package light

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// levelWrite is one LEVEL write a test observed.
type levelWrite struct {
	address string
	value   float64
}

// levelWriteRecorder records every LEVEL write with its channel address.
type levelWriteRecorder struct {
	mu     sync.Mutex
	writes []levelWrite
}

func (w *levelWriteRecorder) SetValue(_ context.Context, address string, _ hmenum.Parameter, value any, _ hmenum.CommandPriority) error {
	f, _ := value.(float64)
	w.mu.Lock()
	w.writes = append(w.writes, levelWrite{address: address, value: f})
	w.mu.Unlock()
	return nil
}

func (w *levelWriteRecorder) count() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.writes)
}

func (w *levelWriteRecorder) last() levelWrite {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.writes[len(w.writes)-1]
}

// rfVirtualDimmer is an HM-LC-Dim1PWM-CV materialised through the production
// catalogue, with the wire data points the test drives.
type rfVirtualDimmer struct {
	lights    map[int]*Light
	level     map[int]*generic.Float
	levelReal map[int]*generic.Float
	writer    *levelWriteRecorder
}

// newRFVirtualDimmer builds the device as the godevccu fixture describes it
// (device_descriptions/HM-LC-Dim1PWM-CV.json, paramset_descriptions of the
// same name): channel 1 DIMMER, channels 2 and 3 VIRTUAL_DIMMER, each of the
// three with its own LEVEL and LEVEL_REAL.
func newRFVirtualDimmer(t *testing.T) *rfVirtualDimmer {
	t.Helper()
	const addr = "VCU0000079"
	w := &levelWriteRecorder{}
	dev := device.New(device.Config{
		InterfaceID:  "BidCos-RF",
		Interface:    hmenum.InterfaceBidCosRF,
		Address:      addr,
		Model:        "HM-LC-Dim1PWM-CV",
		ProductGroup: hmenum.ProductGroupHM,
	})
	types := []string{"MAINTENANCE", "DIMMER", "VIRTUAL_DIMMER", "VIRTUAL_DIMMER"}
	rig := &rfVirtualDimmer{
		lights:    map[int]*Light{},
		level:     map[int]*generic.Float{},
		levelReal: map[int]*generic.Float{},
		writer:    w,
	}
	chs := map[int]*device.Channel{}
	for no, typ := range types {
		chs[no] = dev.AddChannel(fmt.Sprintf("%s:%d", addr, no), no, typ, hmenum.ParamsetKeyValues)
	}
	for no := 1; no <= 3; no++ {
		chAddr := fmt.Sprintf("%s:%d", addr, no)
		level := generic.NewFloat(generic.Spec{
			Key: hmtypes.DataPointKey{ChannelAddress: chAddr, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterLevel)},
			Descriptor: hmproto.ParameterData{
				Type:       hmenum.ParameterTypeFloat,
				Operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
			},
			Writer: w,
		})
		levelReal := generic.NewFloat(generic.Spec{
			Key: hmtypes.DataPointKey{ChannelAddress: chAddr, ParamsetKey: hmenum.ParamsetKeyValues, Parameter: string(hmenum.ParameterLevelReal)},
			Descriptor: hmproto.ParameterData{
				Type:       hmenum.ParameterTypeFloat,
				Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
			},
		})
		chs[no].Put(level)
		chs[no].Put(levelReal)
		rig.level[no], rig.levelReal[no] = level, levelReal
	}
	if err := custom.CreateCustomDataPoints(dev, custom.DefaultRegistry()); err != nil {
		t.Fatalf("materialize custom data points: %v", err)
	}
	for no := 1; no <= 3; no++ {
		l, ok := chs[no].CustomDataPoint().(*Light)
		if !ok {
			t.Fatalf("custom data point on channel %d is %T, want *Light", no, chs[no].CustomDataPoint())
		}
		l.Subscribe(chs[no])
		t.Cleanup(l.Close)
		rig.lights[no] = l
	}
	return rig
}

func (r *rfVirtualDimmer) levelRealAll(v float64) {
	for no := 1; no <= 3; no++ {
		r.levelReal[no].OnEvent(v)
	}
}

func isOn(t *testing.T, l *Light) bool {
	t.Helper()
	on, ok := l.IsOn()
	if !ok {
		t.Fatalf("IsOn on %s not observed", l.DataPointKey().ChannelAddress)
	}
	return on
}

func brightnessByte(t *testing.T, l *Light) uint8 {
	t.Helper()
	b, ok := l.Brightness()
	if !ok {
		t.Fatalf("Brightness on %s not observed", l.DataPointKey().ChannelAddress)
	}
	return b.Byte()
}

// TestRFVirtualDimmerChannelReadsItsOwnLevel pins two rules on a dimmer with
// virtual channels. A virtual channel's LEVEL_REAL follows the output all
// channels drive together, so a virtual channel shows its own LEVEL; only the
// primary channel shows the output. And a command is dropped only when both
// the shown state and the channel's own LEVEL are at the target: the output
// can equal the target while the own channel is off, and dropping the command
// then leaves the own channel off once the other channel lets go.
func TestRFVirtualDimmerChannelReadsItsOwnLevel(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	prio := hmenum.CommandPriorityHigh
	d := newRFVirtualDimmer(t)
	primary, virtual := d.lights[1], d.lights[2]

	// Channel 1 switched on by a direct link: output at 100 %, channel 2 holds 0 %.
	d.level[1].OnEvent(1.0)
	d.level[2].OnEvent(0.0)
	d.levelReal[1].OnEvent(1.0)
	d.levelReal[2].OnEvent(1.0)

	if isOn(t, virtual) {
		t.Fatal("virtual channel shows on with its own LEVEL at 0 %; it took the shared output")
	}
	if b := brightnessByte(t, virtual); b != 0 {
		t.Fatalf("virtual brightness = %d, want 0", b)
	}
	if gb, _ := virtual.GroupBrightness(); gb != 255 {
		t.Fatalf("virtual group brightness = %d, want the output 255", gb)
	}
	if !isOn(t, primary) {
		t.Fatal("primary channel shows off with the output at 100 %")
	}

	// The command to channel 2 is sent although LEVEL_REAL already shows 100 %.
	n := d.writer.count()
	if err := virtual.SetLevel(ctx, 1.0, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n+1 || d.writer.last() != (levelWrite{"VCU0000079:2", 1.0}) {
		t.Fatalf("turn on channel 2 at 255: writes %d -> %d, last %+v; want one LEVEL 1.0 to :2", n, d.writer.count(), d.writer.last())
	}
	d.level[2].OnEvent(1.0)
	if !isOn(t, virtual) {
		t.Fatal("virtual channel off after its own LEVEL reached 100 %")
	}

	// Own LEVEL at target: the command is dropped.
	n = d.writer.count()
	if err := virtual.SetLevel(ctx, 1.0, prio); err != nil {
		t.Fatal(err)
	}
	if err := virtual.TurnOn(ctx, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n {
		t.Fatalf("commands at target on channel 2 wrote %d time(s), want 0", d.writer.count()-n)
	}

	// Channel 1 released while channel 2 keeps the output at 100 %: channel 2 stays on.
	d.level[1].OnEvent(0.0)
	if !isOn(t, virtual) {
		t.Fatal("virtual channel went off when channel 1 was released")
	}

	// The output changes after channel 1 went to 0 %: channel 1 shows the
	// output, yet a command to 100 % is sent because its own LEVEL is 0 %.
	d.levelReal[1].OnEvent(0.5)
	d.levelReal[1].OnEvent(1.0)
	if !isOn(t, primary) || brightnessByte(t, primary) != 255 {
		t.Fatalf("primary = on %v brightness %d, want the output on at 255", isOn(t, primary), brightnessByte(t, primary))
	}
	n = d.writer.count()
	if err := primary.SetLevel(ctx, 1.0, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n+1 || d.writer.last() != (levelWrite{"VCU0000079:1", 1.0}) {
		t.Fatalf("turn on channel 1 at 255 with its own LEVEL at 0: writes %d -> %d, want one LEVEL 1.0 to :1", n, d.writer.count())
	}

	// Own LEVEL and output at target: the command is dropped.
	d.level[1].OnEvent(1.0)
	d.levelReal[1].OnEvent(1.0)
	n = d.writer.count()
	if err := primary.SetLevel(ctx, 1.0, prio); err != nil {
		t.Fatal(err)
	}
	if err := primary.TurnOn(ctx, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n {
		t.Fatalf("commands at target on channel 1 wrote %d time(s), want 0", d.writer.count()-n)
	}

	// Turning channel 2 off is sent, and dropped once its LEVEL is 0 while the output stays on.
	n = d.writer.count()
	if err := virtual.TurnOff(ctx, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n+1 || d.writer.last() != (levelWrite{"VCU0000079:2", 0.0}) {
		t.Fatalf("turn off channel 2: writes %d -> %d, want one LEVEL 0 to :2", n, d.writer.count())
	}
	d.level[2].OnEvent(0.0)
	if isOn(t, virtual) {
		t.Fatal("virtual channel on after its own LEVEL went to 0")
	}
	n = d.writer.count()
	if err := virtual.TurnOff(ctx, prio); err != nil {
		t.Fatal(err)
	}
	if d.writer.count() != n {
		t.Fatalf("turn off at target on channel 2 wrote %d time(s), want 0", d.writer.count()-n)
	}
}

// TestRFDimmerPrimaryFollowsUnchangedLevelReal replays the device's event
// order: every LEVEL event is followed by LEVEL_REAL on all channels, carrying
// the output as it is at that moment. With another channel holding the output,
// LEVEL_REAL arrives unchanged; it is still the newer report, so the primary
// channel shows the output rather than its own stale LEVEL.
func TestRFDimmerPrimaryFollowsUnchangedLevelReal(t *testing.T) {
	t.Parallel()
	d := newRFVirtualDimmer(t)
	primary, virtual := d.lights[1], d.lights[2]

	d.level[1].OnEvent(0.0)
	d.level[2].OnEvent(0.005)
	d.levelRealAll(0.0)
	d.level[2].OnEvent(1.0)
	d.levelRealAll(1.0)
	if !isOn(t, primary) || !isOn(t, virtual) {
		t.Fatalf("setup: primary on %v, virtual on %v; want both on", isOn(t, primary), isOn(t, virtual))
	}

	// Channel 1 ramps up by a direct link and back down; channel 2 holds the output at 100 %.
	for _, level := range []float64{0.57, 1.0, 0.505, 0.0} {
		d.level[1].OnEvent(level)
		d.levelRealAll(1.0)
		if !isOn(t, primary) || brightnessByte(t, primary) != 255 {
			t.Fatalf("after own LEVEL %.3f and an unchanged LEVEL_REAL 1.0: primary on %v brightness %d, want on at 255",
				level, isOn(t, primary), brightnessByte(t, primary))
		}
	}
	if !isOn(t, virtual) {
		t.Fatal("virtual channel off while it holds the output")
	}

	// Channel 2 ramps down: the output stays at 100 % until the ramp ends, then both are off.
	d.level[2].OnEvent(0.995)
	d.levelRealAll(1.0)
	if !isOn(t, primary) {
		t.Fatal("primary off during channel 2's ramp with the output at 100 %")
	}
	d.level[2].OnEvent(0.0)
	d.levelRealAll(0.0)
	if isOn(t, primary) || isOn(t, virtual) {
		t.Fatalf("after the ramp: primary on %v, virtual on %v; want both off", isOn(t, primary), isOn(t, virtual))
	}

	// Before LEVEL_REAL follows, a newer LEVEL is shown.
	d.level[1].OnEvent(0.4)
	if b := brightnessByte(t, primary); b != 102 {
		t.Fatalf("primary brightness before LEVEL_REAL follows = %d, want the newer LEVEL 102", b)
	}
}
