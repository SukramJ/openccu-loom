// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package measurements

import (
	"context"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// overrideKey identifies one data-point instance for a recording
// override. It mirrors the measurement primary key minus the timestamp.
type overrideKey struct {
	central   string
	iface     string
	channel   string
	parameter string
}

// RecordingOverrides is the in-memory overlay the forwarder consults on
// the hot path. A present entry forces recording on/off for one data
// point, overriding the parameter-name glob policy; an absent entry
// falls back to that policy. It write-throughs mutations to the backing
// store and keeps the map in sync so the hot path never touches disk.
//
// All methods are safe on a nil receiver (the feature-off case), so the
// forwarder's policy step consults the overlay unconditionally.
type RecordingOverrides struct {
	store   *sqlite.RecordingOverrideStore
	include []string
	exclude []string

	mu sync.RWMutex
	m  map[overrideKey]bool
}

// NewRecordingOverrides builds the overlay bound to a store and the glob
// policy (Include/Exclude) that applies when no override is present.
func NewRecordingOverrides(store *sqlite.RecordingOverrideStore, include, exclude []string) *RecordingOverrides {
	return &RecordingOverrides{
		store:   store,
		include: include,
		exclude: exclude,
		m:       make(map[overrideKey]bool),
	}
}

// Load populates the overlay from the store. Called once at wire time.
func (o *RecordingOverrides) Load(ctx context.Context) error {
	if o == nil || o.store == nil {
		return nil
	}
	rows, err := o.store.List(ctx)
	if err != nil {
		return err
	}
	m := make(map[overrideKey]bool, len(rows))
	for _, r := range rows {
		m[overrideKey{r.CentralName, r.InterfaceID, r.ChannelAddress, r.Parameter}] = r.Record
	}
	o.mu.Lock()
	o.m = m
	o.mu.Unlock()
	return nil
}

// Decide returns whether a sample should be recorded: a present override
// wins, otherwise the caller's glob-policy decision stands: a single RLock
// and a map lookup, no I/O. The forwarder does not call it; its policy step
// reads the override itself, because it also names the reason.
func (o *RecordingOverrides) Decide(central, iface, channel, parameter string, policyAllow bool) bool {
	if v, ok := o.lookup(central, iface, channel, parameter); ok {
		return v
	}
	return policyAllow
}

// lookup returns the override for one data point and whether one exists.
// Safe on a nil overlay, which holds none.
func (o *RecordingOverrides) lookup(central, iface, channel, parameter string) (record, ok bool) {
	if o == nil {
		return false, false
	}
	o.mu.RLock()
	record, ok = o.m[overrideKey{central, iface, channel, parameter}]
	o.mu.RUnlock()
	return record, ok
}

// Effective reports the current recording decision for one data point
// plus its source: "override" when an explicit override row exists,
// "policy" when the parameter-name glob policy applies.
func (o *RecordingOverrides) Effective(central, iface, channel, parameter string) (record bool, source string) {
	if o == nil {
		return false, "policy"
	}
	o.mu.RLock()
	v, ok := o.m[overrideKey{central, iface, channel, parameter}]
	o.mu.RUnlock()
	if ok {
		return v, "override"
	}
	return allow(parameter, o.include, o.exclude), "policy"
}

// Set persists a recording override and updates the live overlay.
func (o *RecordingOverrides) Set(
	ctx context.Context, central, iface, channel, parameter string, record bool, updatedBy string,
) error {
	if o == nil || o.store == nil {
		return nil
	}
	if err := o.store.Set(ctx, central, iface, channel, parameter, record, updatedBy); err != nil {
		return err
	}
	o.mu.Lock()
	o.m[overrideKey{central, iface, channel, parameter}] = record
	o.mu.Unlock()
	return nil
}

// Clear removes a recording override (reverting the data point to the
// glob policy) from both the store and the live overlay.
func (o *RecordingOverrides) Clear(
	ctx context.Context, central, iface, channel, parameter string,
) error {
	if o == nil || o.store == nil {
		return nil
	}
	if err := o.store.Clear(ctx, central, iface, channel, parameter); err != nil {
		return err
	}
	o.mu.Lock()
	delete(o.m, overrideKey{central, iface, channel, parameter})
	o.mu.Unlock()
	return nil
}

// DeleteDevice removes every override of every channel of one device, from
// the store and from the live overlay. A device removal has to reach both:
// the overlay is loaded once, so rows deleted only on disk would keep
// deciding for a device re-paired at the same address until the next
// restart. Prefix-safe ("DEVICE" never matches "DEVICE2:0"). Safe on a nil
// receiver.
func (o *RecordingOverrides) DeleteDevice(ctx context.Context, central, iface, deviceAddress string) error {
	if o == nil || o.store == nil {
		return nil
	}
	if err := o.store.DeleteDevice(ctx, central, iface, deviceAddress); err != nil {
		return err
	}
	// The store matches the address with any trailing colon trimmed; the
	// overlay has to draw the same line or the two disagree about which
	// rows are gone.
	device := strings.TrimRight(deviceAddress, ":")
	channelPrefix := device + ":"
	o.mu.Lock()
	for k := range o.m {
		if k.central != central || k.iface != iface {
			continue
		}
		if k.channel == deviceAddress || k.channel == device || strings.HasPrefix(k.channel, channelPrefix) {
			delete(o.m, k)
		}
	}
	o.mu.Unlock()
	return nil
}

// DeleteCentral drops every override this overlay holds for central from
// the in-memory map, without touching the backing store. The caller — the
// central-removal path — deletes the durable rows itself (via
// [sqlite.RecordingOverrideStore.DeleteForCentral]) and must call this
// right after, so the two halves stay in sync: [Load] only runs once at
// wire time, so a central removed and re-adopted under the same name would
// otherwise keep serving stale "never record" verdicts from rows the store
// no longer has, until the next daemon restart. Returns the number of keys
// removed, for logging. Safe on a nil receiver.
func (o *RecordingOverrides) DeleteCentral(central string) int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	n := 0
	for k := range o.m {
		if k.central == central {
			delete(o.m, k)
			n++
		}
	}
	return n
}
