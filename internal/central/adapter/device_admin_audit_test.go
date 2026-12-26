// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// auditOperations is a backend whose every device-admin call answers err.
type auditOperations struct {
	*fakeOperations
	err error
}

func (o *auditOperations) DeleteDevice(context.Context, string, int) error { return o.err }
func (o *auditOperations) UpdateFirmware(context.Context, string) error    { return o.err }
func (o *auditOperations) RestoreConfigToDevice(context.Context, string) error {
	return o.err
}
func (o *auditOperations) ClearConfigCache(context.Context, string) error { return o.err }
func (o *auditOperations) SetBidcosInterface(context.Context, string, string, bool) error {
	return o.err
}

func (o *auditOperations) SetInstallMode(context.Context, bool, int, int, string) error {
	return o.err
}
func (o *auditOperations) ReplaceDevice(context.Context, string, string) error { return o.err }
func (o *auditOperations) SetTeam(context.Context, string, string) error       { return o.err }
func (o *auditOperations) SearchDevices(context.Context) (int, error)          { return 2, o.err }
func (o *auditOperations) TestDevice(context.Context, string, float64, float64) (hmapi.CommunicationTestResult, error) {
	return hmapi.CommunicationTestResult{}, o.err
}

// SetDeviceRooms and SetDeviceFunctions make the same fake the hub's
// assignment mutator.
func (o *auditOperations) SetDeviceRooms(context.Context, string, []string) error { return o.err }

func (o *auditOperations) SetDeviceFunctions(context.Context, string, []string) error {
	return o.err
}

// auditContext is the context of a request user "anna" sent over surface.
func auditContext(surface hmenum.Surface) context.Context {
	return hmreqctx.WithSurface(audit.WithActor(context.Background(), audit.Actor{User: "anna"}), surface)
}

// deviceAdminAuditFixture is one central "ccu-01" with a BidCos-RF device
// DEV (channel DEV:1) and a wired device WIR, whose backends and hub
// mutators answer err.
func deviceAdminAuditFixture(t *testing.T, err error) (*DeviceAdminDomain, *audit.Buffer) {
	t.Helper()
	cu, nerr := central.New(central.Config{Name: "ccu-01"})
	if nerr != nil {
		t.Fatalf("central.New: %v", nerr)
	}
	reg := central.NewRegistry()
	if rerr := reg.Register(cu); rerr != nil {
		t.Fatalf("reg.Register: %v", rerr)
	}
	ops := &auditOperations{fakeOperations: &fakeOperations{kind: backends.KindCCU}, err: err}
	w := client.NewValueWriter()
	for addr, iface := range map[string]hmenum.Interface{"DEV": hmenum.InterfaceBidCosRF, "WIR": hmenum.InterfaceBidCosWired} {
		wire := hmtypes.NewWireInterfaceID("ccu-01", iface)
		dev := device.New(device.Config{InterfaceID: string(wire), Interface: iface, Address: addr, Model: "HM-Test"})
		dev.AddChannel(addr+":1", 1, "SWITCH", hmenum.ParamsetKeyValues)
		cu.ModelRegistry.Put(dev)
		w.Register("ccu-01", wire, ops)
	}
	cu.HubModel.RoomMutator, cu.HubModel.FunctionMutator = ops, ops
	cu.SetRenameDeviceFn(func(context.Context, string, string) error { return err })
	buf := audit.NewBuffer(10)
	return NewDeviceAdminDomain(reg, w).SetAuditRecorder(buf), buf
}

// deviceAdminAuditCases is every change of the domain with the one entry it
// leaves.
var deviceAdminAuditCases = []struct {
	name    string
	call    func(context.Context, *DeviceAdminDomain) error
	action  audit.Action
	address string
	note    string
}{
	{"unpair", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.UnpairDevice(ctx, "DEV", true, false)
	}, audit.ActionDeviceDelete, "DEV", "reset=true force=false"},
	{"rename device", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.RenameDevice(ctx, "DEV", "Hall", false)
	}, audit.ActionDeviceRename, "DEV", `name="Hall" include_channels=false`},
	{"rename channel", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.RenameChannel(ctx, "DEV", 1, "Lamp")
	}, audit.ActionDeviceRename, "DEV:1", `name="Lamp"`},
	{"firmware", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.UpdateFirmware(ctx, "DEV")
	}, audit.ActionDeviceFirmwareUpdate, "DEV", ""},
	{"restore config", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.RestoreDeviceConfig(ctx, "DEV")
	}, audit.ActionDeviceConfigRestore, "DEV", "restore stored config to device"},
	{"clear config cache", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.ClearConfigCache(ctx, "DEV")
	}, audit.ActionDeviceConfigCacheClear, "DEV", ""},
	{"assign gateway", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.AssignRFInterface(ctx, "DEV", "GW2", true)
	}, audit.ActionDeviceRFInterfaceAssign, "DEV", "interface GW2, roaming true"},
	{"install mode", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetInstallMode(ctx, "DEV", 60)
	}, audit.ActionDeviceInstallMode, "DEV", "targeted pairing window"},
	{"device rooms", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetRooms(ctx, "DEV", []string{"Hall"})
	}, audit.ActionDeviceAssignment, "DEV", "rooms=[Hall]"},
	{"device functions", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetFunctions(ctx, "DEV", []string{"Light"})
	}, audit.ActionDeviceAssignment, "DEV", "functions=[Light]"},
	{"channel rooms", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetChannelRooms(ctx, "DEV", 1, []string{"Hall"})
	}, audit.ActionDeviceAssignment, "DEV:1", "rooms=[Hall]"},
	{"channel functions", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetChannelFunctions(ctx, "DEV", 1, nil)
	}, audit.ActionDeviceAssignment, "DEV:1", "functions=[]"},
	{"replace", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.ReplaceDevice(ctx, "ccu-01", "DEV", "NEW")
	}, audit.ActionDeviceReplace, "DEV", "replaced by NEW"},
	{"team", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetChannelTeam(ctx, "DEV", 1, "TEAM:1")
	}, audit.ActionDeviceTeamSet, "DEV:1", "team=TEAM:1"},
	{"team reset", func(ctx context.Context, d *DeviceAdminDomain) error {
		return d.SetChannelTeam(ctx, "DEV", 1, "")
	}, audit.ActionDeviceTeamSet, "DEV:1", "team=reset"},
	{"communication test", func(ctx context.Context, d *DeviceAdminDomain) error {
		_, err := d.TestDeviceCommunication(ctx, "DEV")
		return err
	}, audit.ActionDeviceCommunicationTest, "DEV", "communication test"},
	{"wired search", func(ctx context.Context, d *DeviceAdminDomain) error {
		_, err := d.SearchWiredDevices(ctx, "ccu-01", "BidCos-Wired")
		return err
	}, audit.ActionDeviceSearch, "", "wired bus scan on BidCos-Wired"},
}

// TestDeviceAdminRecordsEveryChangeOnce pins one entry per successful
// change, with the caller, the central that owns the device and the surface.
func TestDeviceAdminRecordsEveryChangeOnce(t *testing.T) {
	t.Parallel()
	for _, tc := range deviceAdminAuditCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, buf := deviceAdminAuditFixture(t, nil)
			if err := tc.call(auditContext(hmenum.SurfaceWebSocket), d); err != nil {
				t.Fatalf("call: %v", err)
			}
			rows := buf.List(10)
			if len(rows) != 1 {
				t.Fatalf("got %d entries, want 1: %+v", len(rows), rows)
			}
			note := strings.TrimSpace(tc.note + " source=websocket")
			if e := rows[0]; e.Action != tc.action || e.DeviceAddress != tc.address || e.Note != note ||
				e.User != "anna" || e.Central != "ccu-01" {
				t.Errorf("entry = %+v, want %s on %q, note %q, by anna on ccu-01", e, tc.action, tc.address, note)
			}
		})
	}
}

// TestDeviceAdminRecordsNoFailedChange is the control: a change the system
// refused leaves nothing.
func TestDeviceAdminRecordsNoFailedChange(t *testing.T) {
	t.Parallel()
	for _, tc := range deviceAdminAuditCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, buf := deviceAdminAuditFixture(t, errors.New("refused"))
			if err := tc.call(auditContext(hmenum.SurfaceREST), d); err == nil {
				t.Fatal("the call succeeded; the test measures nothing")
			}
			if rows := buf.List(10); len(rows) != 0 {
				t.Errorf("a failed change was recorded: %+v", rows)
			}
		})
	}
}

// TestDeviceAcceptAndReleaseAreRecorded drives the onboarding of a parked
// device: accepting it with a first configuration that fails halfway still
// records the accept, because the device is in, and the release is a second
// entry.
func TestDeviceAcceptAndReleaseAreRecorded(t *testing.T) {
	t.Parallel()
	reg, _ := acceptRenameCentral(t, "ccu-accept-audit", "ACCAUD01", true)
	buf := audit.NewBuffer(10)
	d := NewDeviceAdminDomain(reg, nil).SetAuditRecorder(buf)
	ctx := auditContext(hmenum.SurfaceREST)
	// No room mutator is wired, so the room of the first configuration fails.
	err := d.AcceptInboxDevice(ctx, "ACCAUD01", interfaces.AcceptInboxOptions{Name: "Hall", Rooms: []string{"Attic"}})
	if !errors.Is(err, interfaces.ErrAcceptConfigIncomplete) {
		t.Fatalf("accept: %v, want ErrAcceptConfigIncomplete", err)
	}
	if err := d.ReleaseDevice(ctx, "ACCAUD01"); err != nil {
		t.Fatalf("release: %v", err)
	}
	if err := d.ReleaseDevice(ctx, "ACCAUD01"); err == nil {
		t.Fatal("a second release succeeded")
	}
	rows := buf.List(10)
	if len(rows) != 2 {
		t.Fatalf("got %d entries, want accept and release: %+v", len(rows), rows)
	}
	if e := rows[1]; e.Action != audit.ActionDeviceAccept || e.DeviceAddress != "ACCAUD01" || e.User != "anna" ||
		!strings.Contains(e.Note, `name="Hall"`) || !strings.Contains(e.Note, "partial") {
		t.Errorf("accept entry = %+v", e)
	}
	if e := rows[0]; e.Action != audit.ActionDeviceRelease || e.DeviceAddress != "ACCAUD01" || e.Central != "ccu-accept-audit" {
		t.Errorf("release entry = %+v", e)
	}
}
