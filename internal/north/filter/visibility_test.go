// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package filter_test

import (
	"testing"

	"github.com/SukramJ/openccu-loom/internal/north/filter"
	"github.com/SukramJ/openccu-loom/internal/store/visibility"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestAdapterVisibleForChannelNilRegistryAllowsAll verifies that a nil
// registry makes VisibleForChannel return true.
func TestAdapterVisibleForChannelNilRegistryAllowsAll(t *testing.T) {
	t.Parallel()
	a := filter.NewAdapter(nil)
	if !a.VisibleForChannel("HmIP-STH", "TRANSCEIVER", 0, hmenum.ParamsetKeyValues, hmenum.ParameterState) {
		t.Error("nil registry must make VisibleForChannel return true (no filter)")
	}
}

// TestAdapterVisibleForChannelNilReceiverAllowsAll verifies that a nil
// *Adapter receiver also returns true from VisibleForChannel.
func TestAdapterVisibleForChannelNilReceiverAllowsAll(t *testing.T) {
	t.Parallel()
	var a *filter.Adapter
	if !a.VisibleForChannel("any", "any", 1, hmenum.ParamsetKeyValues, hmenum.ParameterLevel) {
		t.Error("nil receiver must make VisibleForChannel return true")
	}
}

// TestAdapterVisibleForChannelDelegatesRegistry verifies that VisibleForChannel
// consults the underlying registry with the channel number.
func TestAdapterVisibleForChannelDelegatesRegistry(t *testing.T) {
	t.Parallel()
	reg := visibility.NewRegistry()
	hiddenParam := hmenum.ParameterOnTimeList1
	visibleParam := hmenum.ParameterState
	a := filter.NewAdapter(reg)

	if a.VisibleForChannel("HmIP-BS2", "SWITCH", 1, hmenum.ParamsetKeyValues, hiddenParam) {
		t.Errorf("globally hidden parameter %q must return false from VisibleForChannel", hiddenParam)
	}
	if !a.VisibleForChannel("HmIP-BS2", "SWITCH", 1, hmenum.ParamsetKeyValues, visibleParam) {
		t.Errorf("visible parameter %q must return true from VisibleForChannel", visibleParam)
	}
}

// TestAdapterUnIgnoreExtendsVisibleSet verifies that an UnIgnore entry for a
// globally hidden parameter makes VisibleForChannel return true for the matching model
// after loading the override.
func TestAdapterUnIgnoreExtendsVisibleSet(t *testing.T) {
	t.Parallel()
	reg := visibility.NewRegistry()
	p := hmenum.ParameterOnTimeList1

	a := filter.NewAdapter(reg)

	// Before un-ignore: hidden.
	if a.VisibleForChannel("HmIP-BS2", "SWITCH", 1, hmenum.ParamsetKeyValues, p) {
		t.Fatal("parameter must be hidden before un-ignore")
	}

	// Load un-ignore for the specific model.
	reg.Parameter().LoadUnIgnore([]visibility.UnIgnoreEntry{
		{Parameter: p, Model: "HmIP-BS2"},
	})

	// After un-ignore: visible for the specified model.
	if !a.VisibleForChannel("HmIP-BS2", "SWITCH", 1, hmenum.ParamsetKeyValues, p) {
		t.Error("un-ignored parameter must be visible after LoadUnIgnore")
	}
	// Other models still hidden.
	if a.VisibleForChannel("HmIP-RGBW", "SWITCH", 1, hmenum.ParamsetKeyValues, p) {
		t.Error("un-ignore must not leak to other models")
	}
}
