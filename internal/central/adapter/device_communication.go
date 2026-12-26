// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// comTester is the narrow capability the communication test needs from a
// backend — implemented by *backends.CcuBackend via the Operations
// contract.
type comTester interface {
	TestDevice(ctx context.Context, address string, maxWaitSecs, pollIntervalSecs float64) (hmapi.CommunicationTestResult, error)
}

// TestDeviceCommunication runs the CCU's per-device communication /
// function test: the backend starts it in ReGa and polls until the device's
// time of the last completed test advances. Gated to HmIP-RF, BidCos-RF and
// BidCos-Wired; VirtualDevices and CUxD answer
// [backends.ErrUnsupported] before any wire call. Multi-CCU safe via the
// registry scan.
func (a *DeviceAdminDomain) TestDeviceCommunication(ctx context.Context, address string) (hmapi.CommunicationTestResult, error) {
	if a.registry == nil || a.writer == nil {
		return hmapi.CommunicationTestResult{}, ErrNoDeviceBackend
	}
	for _, u := range a.registry.Scoped(ctx) {
		dev, ok := u.ModelRegistry.Get(address)
		if !ok {
			continue
		}
		if !dev.Interface.SupportsCommunicationTest() {
			return hmapi.CommunicationTestResult{}, fmt.Errorf("communication test: interface %s: %w", dev.Interface, backends.ErrUnsupported)
		}
		backend, ok := a.writer.Backend(u.Name(), hmtypes.ParseWireInterfaceID(dev.InterfaceID))
		if !ok {
			return hmapi.CommunicationTestResult{}, fmt.Errorf("%w: %s/%s", ErrNoDeviceBackend, u.Name(), dev.InterfaceID)
		}
		tester, ok := backend.(comTester)
		if !ok {
			return hmapi.CommunicationTestResult{}, fmt.Errorf("communication test: %w", backends.ErrUnsupported)
		}
		// Defaults (30s window, 2s poll) are applied by the backend.
		result, err := tester.TestDevice(ctx, address, 0, 0)
		// An elapsed poll budget means the test ran and the device did not
		// answer in time, so it is recorded like one that came back.
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			a.record(ctx, u.Name(), audit.ActionDeviceCommunicationTest, address, "communication test")
		}
		return result, err
	}
	return hmapi.CommunicationTestResult{}, fmt.Errorf("%w: %s", interfaces.ErrDeviceNotFound, address)
}
