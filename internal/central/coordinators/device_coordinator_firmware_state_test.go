// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// device_coordinator_firmware_state_test.go — tests for
// DeviceCoordinator.RefreshFirmwareDataByState.

package coordinators

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/central/registry"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// ─── stubs ───────────────────────────────────────────────────────────────────

// stubFirmwareStateReader implements FirmwareStateReader.
type stubFirmwareStateReader struct {
	states map[string]hmenum.DeviceFirmwareState // address → state
}

func (s *stubFirmwareStateReader) DeviceFirmwareStates(_ hmtypes.WireInterfaceID) map[string]hmenum.DeviceFirmwareState {
	return s.states
}

// stubListDevices implements DeviceDescriptionFetcher for RefreshFirmwareDataByState.
type stubDeviceFetcher struct {
	descs []hmproto.DeviceDescription
	err   error
	calls int
}

func (s *stubDeviceFetcher) ListDevices(_ context.Context, _ hmtypes.WireInterfaceID) ([]hmproto.DeviceDescription, error) {
	s.calls++
	return s.descs, s.err
}

// newDCForW10 creates a minimal DeviceCoordinator for the tests of this file.
func newDCForW10(t *testing.T) (*DeviceCoordinator, *events.Bus, *registry.DeviceRegistry, *registry.DeviceDescriptionRegistry) {
	t.Helper()
	bus := events.NewBus()
	devs := registry.NewDeviceRegistry()
	descs := registry.NewDeviceDescriptionRegistry()
	psets := registry.NewParamsetRegistry()
	dc := NewDeviceCoordinator("c1", bus, devs, descs, psets, nil, nil)
	return dc, bus, devs, descs
}

// ─────────────────────────────────────────────────────────────────────────────
// RefreshFirmwareDataByState
// ─────────────────────────────────────────────────────────────────────────────

// TestRefreshFirmwareDataByStateCallsFetcherForMatchingDevice verifies that
// RefreshDeviceDescriptionsAndCreateMissingDevices is called when a device
// firmware state matches the filter.
func TestRefreshFirmwareDataByStateCallsFetcherForMatchingDevice(t *testing.T) {
	t.Parallel()
	dc, _, _, _ := newDCForW10(t)

	iface := wireKey(hmenum.InterfaceHmIPRF)

	devFetcher := &stubDeviceFetcher{descs: nil}
	stateReader := &stubFirmwareStateReader{
		states: map[string]hmenum.DeviceFirmwareState{
			"D1": hmenum.DeviceFirmwareStateDeliverFirmwareImage,
		},
	}

	err := dc.RefreshFirmwareDataByState(
		context.Background(),
		devFetcher,
		stateReader,
		iface,
		[]hmenum.DeviceFirmwareState{
			hmenum.DeviceFirmwareStateDeliverFirmwareImage,
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if devFetcher.calls != 1 {
		t.Errorf("expected 1 fetcher call, got %d", devFetcher.calls)
	}
}

// TestRefreshFirmwareDataByStateNoMatchDoesNotCallFetcher verifies that
// no fetcher call is made when no device matches the state filter.
func TestRefreshFirmwareDataByStateNoMatchDoesNotCallFetcher(t *testing.T) {
	t.Parallel()
	dc, _, _, _ := newDCForW10(t)

	iface := wireKey(hmenum.InterfaceHmIPRF)

	devFetcher := &stubDeviceFetcher{}
	stateReader := &stubFirmwareStateReader{
		states: map[string]hmenum.DeviceFirmwareState{
			"D1": hmenum.DeviceFirmwareStateUpToDate,
		},
	}

	err := dc.RefreshFirmwareDataByState(
		context.Background(),
		devFetcher,
		stateReader,
		iface,
		[]hmenum.DeviceFirmwareState{
			hmenum.DeviceFirmwareStateDeliverFirmwareImage,
		},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if devFetcher.calls != 0 {
		t.Errorf("expected 0 fetcher calls, got %d", devFetcher.calls)
	}
}

// TestRefreshFirmwareDataByStateNilFetcherReturnsError verifies that a nil
// fetcher returns an error.
func TestRefreshFirmwareDataByStateNilFetcherReturnsError(t *testing.T) {
	t.Parallel()
	dc, _, _, _ := newDCForW10(t)

	iface := wireKey(hmenum.InterfaceHmIPRF)
	stateReader := &stubFirmwareStateReader{}

	err := dc.RefreshFirmwareDataByState(
		context.Background(),
		nil,
		stateReader,
		iface,
		[]hmenum.DeviceFirmwareState{hmenum.DeviceFirmwareStateDeliverFirmwareImage},
	)
	if err == nil {
		t.Error("expected error for nil fetcher, got nil")
	}
}

// TestRefreshFirmwareDataByStateNilReaderIsNoOp verifies that a nil
// FirmwareStateReader results in a silent no-op (no error, no calls).
func TestRefreshFirmwareDataByStateNilReaderIsNoOp(t *testing.T) {
	t.Parallel()
	dc, _, _, _ := newDCForW10(t)

	iface := wireKey(hmenum.InterfaceHmIPRF)
	devFetcher := &stubDeviceFetcher{}

	err := dc.RefreshFirmwareDataByState(
		context.Background(),
		devFetcher,
		nil,
		iface,
		[]hmenum.DeviceFirmwareState{hmenum.DeviceFirmwareStateDeliverFirmwareImage},
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if devFetcher.calls != 0 {
		t.Errorf("expected 0 fetcher calls with nil reader, got %d", devFetcher.calls)
	}
}

// TestRefreshFirmwareDataByStateEmptyStatesIsNoOp verifies that an empty
// state slice is a no-op.
func TestRefreshFirmwareDataByStateEmptyStatesIsNoOp(t *testing.T) {
	t.Parallel()
	dc, _, _, _ := newDCForW10(t)

	iface := wireKey(hmenum.InterfaceHmIPRF)
	devFetcher := &stubDeviceFetcher{}
	stateReader := &stubFirmwareStateReader{
		states: map[string]hmenum.DeviceFirmwareState{
			"D1": hmenum.DeviceFirmwareStateDeliverFirmwareImage,
		},
	}

	err := dc.RefreshFirmwareDataByState(
		context.Background(),
		devFetcher,
		stateReader,
		iface,
		nil,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if devFetcher.calls != 0 {
		t.Errorf("expected 0 fetcher calls with empty states, got %d", devFetcher.calls)
	}
}
