// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"

	"sukramj.dev/go-hmrpc/occulited"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// TestLiteFeatureTableMatchesRefusingPorts pins that every feature the
// lite table marks as absent from the system — and every one the Logic
// add-on brings, while it does not run — is refused, with that feature
// named, by the port the lite profile actually installs. The
// feature set a client reads and the behaviour it meets are built from the
// same table and cannot drift: a key without a refusing port here fails,
// and so does a port that answers anything but the refusal.
func TestLiteFeatureTableMatchesRefusingPorts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	unit.SetFeatures(liteFeatures(occulited.ExpandScopes([]string{"*"}), logicAbsent))
	p := &liteProfile{cc: config.CentralConfig{Name: "box"}, logger: slog.New(slog.DiscardHandler)}
	unit.SetSystemServices(p.SystemServices(unit, WireDeps{}))
	logic := newLogicHub(unit, "box", &liteBackendSet{}, hubScanOptions{}, slog.New(slog.DiscardHandler), nil)
	p.wireHubWriters(unit, newLiteSystem(p, unit), logic)
	services := unit.SystemServices()

	calls := map[hmenum.Feature]func() error{
		hmenum.FeatureHubSysvars: func() error {
			return unit.HubModel.CreateSysvarRemote(ctx, hub.SysvarCreateSpec{Name: "x"})
		},
		hmenum.FeatureHubPrograms:      func() error { return unit.Hub.ExecuteProgram(ctx, "1") },
		hmenum.FeatureHubAlarmMessages: func() error { return unit.HubModel.Messages.Acknowledge(ctx, "1") },
		hmenum.FeatureHubInbox:         func() error { return unit.HubModel.AcceptInboxDeviceRemote(ctx, "VCU0000001") },
		hmenum.FeatureHubServiceMessagesAck: func() error {
			return unit.HubModel.ServiceMessages.Acknowledge(ctx, "1")
		},
		hmenum.FeatureSystemSafeMode: func() error { return services.Power.EnterSafeMode(ctx) },
		hmenum.FeatureSystemPosition: func() error { return services.Position.SetPosition(ctx, 1, 1) },
		hmenum.FeatureDeviceFirmwareFiles: func() error {
			_, err := services.FirmwareFiles.List(ctx)
			return err
		},
		hmenum.FeatureDeviceCommunicationTest: func() error {
			_, err := backends.NewLiteBackend(hmenum.InterfaceHmIPRF, nil).TestDevice(ctx, "VCU0000001", 0, 0)
			return err
		},
	}

	// These keys describe how data arrives, not an action: there is no
	// call to refuse.
	noPort := map[hmenum.Feature]bool{
		hmenum.FeatureHubSysvarsPush:       true,
		hmenum.FeatureHubSysvarsChangeTime: true,
	}
	var absent []hmenum.Feature
	for k, req := range liteFeatureTable {
		if noPort[k] {
			continue
		}
		if req.never || req.logic {
			absent = append(absent, k)
		}
	}
	slices.Sort(absent)
	for _, k := range absent {
		call, ok := calls[k]
		if !ok {
			t.Errorf("%s is absent on openccu-lite but no refusing port is exercised for it", k)
			continue
		}
		err := call()
		fe, ok := errors.AsType[*hmerr.FeatureUnavailableError](err)
		if !ok || fe.Feature != k || fe.Reason != hmenum.FeatureReasonNotSupported {
			t.Errorf("%s: err = %v, want FeatureUnavailableError for that feature, not_supported_by_system", k, err)
		}
	}
	for k := range calls {
		if req := liteFeatureTable[k]; !req.never && !req.logic {
			t.Errorf("%s has a refusing port here but the table offers it", k)
		}
	}
}

// TestLiteSysvarManagementIsRefusedWhileLogicRuns pins that a call without a
// counterpart on openccu-lite is refused also when its feature is available:
// a running Logic add-on makes system variables readable and writable, and a
// nil answer to a create, edit or delete would reach the operator as a
// success that changed nothing.
func TestLiteSysvarManagementIsRefusedWhileLogicRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	unit, err := central.New(central.Config{Name: "box"})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	features := liteFeatures(occulited.ExpandScopes([]string{"*"}), logicRunning)
	unit.SetFeatures(features)
	if err := features.Require("box", hmenum.FeatureHubSysvars, hub.ErrNoSysvarMutator); err != nil {
		t.Fatalf("system variables are not available with a running Logic add-on: %v", err)
	}
	p := &liteProfile{cc: config.CentralConfig{Name: "box"}, logger: slog.New(slog.DiscardHandler)}
	logic := newLogicHub(unit, "box", &liteBackendSet{}, hubScanOptions{}, slog.New(slog.DiscardHandler), nil)
	p.wireHubWriters(unit, newLiteSystem(p, unit), logic)

	for name, tc := range map[string]struct {
		feature hmenum.Feature
		call    func() error
	}{
		"create": {hmenum.FeatureHubSysvars, func() error {
			return unit.HubModel.CreateSysvarRemote(ctx, hub.SysvarCreateSpec{Name: "x"})
		}},
		"update": {hmenum.FeatureHubSysvars, func() error {
			return unit.HubModel.UpdateSysvarRemote(ctx, hub.SysvarUpdateSpec{Name: "x", Unit: "V"})
		}},
		"delete": {hmenum.FeatureHubSysvars, func() error { return unit.HubModel.DeleteSysvarRemote(ctx, "x") }},
		"usage": {hmenum.FeatureHubSysvars, func() error {
			_, err := unit.HubModel.SysvarUsageRemote(ctx, "x")
			return err
		}},
		"create bool": {hmenum.FeatureHubSysvars, func() error {
			_, err := unit.Hub.CreateSysvarBool(ctx, "x", true)
			return err
		}},
		"create enum": {hmenum.FeatureHubSysvars, func() error {
			_, err := unit.Hub.CreateSysvarEnum(ctx, "x", []string{"a", "b"})
			return err
		}},
		"create float": {hmenum.FeatureHubSysvars, func() error {
			_, err := unit.Hub.CreateSysvarFloat(ctx, "x", 0, 1)
			return err
		}},
		"accept inbox": {hmenum.FeatureHubInbox, func() error {
			return unit.HubModel.AcceptInboxDeviceRemote(ctx, "VCU0000001")
		}},
	} {
		err := tc.call()
		fe, ok := errors.AsType[*hmerr.FeatureUnavailableError](err)
		if !ok || fe.Feature != tc.feature || fe.Reason != hmenum.FeatureReasonNotSupported || fe.Central != "box" {
			t.Errorf("%s: err = %v, want a not_supported_by_system refusal of %s", name, err, tc.feature)
		}
	}
}
