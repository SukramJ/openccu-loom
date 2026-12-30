// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package matteradapter

import (
	"context"
	"testing"
	"time"

	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"

	matterendpoint "github.com/SukramJ/openccu-loom/internal/store/matterendpoint"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// observedStub is a source whose state is known, with the callback the
// reconciler subscribed.
type observedStub struct {
	interfaces.MatterDeviceSource
	changed func(context.Context)
}

func (*observedStub) MatterDeviceType() datatype.DeviceTypeID { return fabricdevice.SmokeCoAlarmID }
func (*observedStub) MatterStateObserved() bool               { return true }
func (o *observedStub) OnMatterValueChanged(cb func(context.Context)) func() {
	o.changed = cb
	return func() {}
}

// TestAStatusChangeDoesNotWaitForABatch pins that an alarm of a detector whose
// state is already known passes while a batch holds reachMu: the callback runs
// on the CCU's event path.
func TestAStatusChangeDoesNotWaitForABatch(t *testing.T) {
	t.Parallel()
	r := NewReconciler(nil, nil, nil, nil)
	d := plugDevice(t, matterendpoint.SourceKey{
		CentralName: "ccu1", DeviceAddress: "SM1", ChannelNo: 1,
		DPKind: matterendpoint.DPKindCustom, DPKey: "STATE",
	})
	src := &observedStub{}
	r.held["ccu1"] = map[string]*heldEndpoint{"k": {
		dev: d, address: "SM1", available: func() bool { return true }, observed: src,
	}}
	r.reachMu.Lock()
	defer r.reachMu.Unlock()
	r.reindex(t.Context(), "ccu1", map[string]struct{}{"SM1": {}})
	if src.changed == nil {
		t.Fatal("the reconciler did not subscribe to the source")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		src.changed(context.Background())
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a status change that alters nothing waits for the batch")
	}
}
