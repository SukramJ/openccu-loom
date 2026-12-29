// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build integration_live

package integration

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// liveJSONCaller hands the live JSON-RPC session to a backend.
type liveJSONCaller struct {
	backends.Caller
	call func(ctx context.Context, method string, params map[string]any, out any) error
}

func (c liveJSONCaller) Call(ctx context.Context, method string, args ...any) (any, error) {
	params, _ := args[0].(map[string]any)
	var out any
	err := c.call(ctx, method, params, &out)
	return out, err
}

// TestLive_DeviceFirmwareRoundTrip stores a device firmware file on the live
// CCU, reads it back and deletes it again.
//
// IT WRITES TO THE CCU, which may transfer a stored image to devices of that
// type. It therefore runs only when OPENCCU_LOOM_LIVE_DEVICE_FIRMWARE names a
// .tgz, and stops before writing when the CCU already stores firmware for the
// type or lists a device of it.
func TestLive_DeviceFirmwareRoundTrip(t *testing.T) {
	path := os.Getenv("OPENCCU_LOOM_LIVE_DEVICE_FIRMWARE")
	if path == "" {
		t.Skip("set OPENCCU_LOOM_LIVE_DEVICE_FIRMWARE to a .tgz whose device type the CCU does not have")
	}
	env := checkLiveCCU(t)
	client := liveRegaClient(t, env)
	data, err := os.ReadFile(path) //nolint:gosec // operator-named file
	if err != nil {
		t.Fatal(err)
	}
	want, err := devicefirmware.Inspect(data)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	b := backends.NewCcuBackendForInterface(hmenum.InterfaceHmIPRF, nil, liveJSONCaller{call: func(ctx context.Context, method string, params map[string]any, out any) error {
		return client.Call(ctx, method, params, out)
	}})
	b.SetHTTPTransport("http://"+env.host, nil, client.SessionID)

	for _, iface := range []string{"BidCos-RF", "HmIP-RF"} {
		var devices []map[string]any
		if err := client.Call(ctx, "Interface.listDevices", map[string]any{"interface": iface}, &devices); err != nil {
			t.Fatalf("listDevices %s: %v", iface, err)
		}
		if slices.ContainsFunc(devices, func(d map[string]any) bool { return d["type"] == want.Name }) {
			t.Fatalf("the CCU has a device of type %s; not writing", want.Name)
		}
	}
	list := func() []devicefirmware.File {
		t.Helper()
		files, err := b.ListDeviceFirmware(ctx)
		if err != nil {
			t.Fatalf("ListDeviceFirmware: %v", err)
		}
		return files
	}
	before := list()
	if slices.ContainsFunc(before, func(f devicefirmware.File) bool { return f.ID == want.ID }) {
		t.Fatalf("the CCU already stores firmware with id %s; not writing", want.ID)
	}

	err = b.AddDeviceFirmware(ctx, "broken.tgz", []byte("this is not an archive"))
	if _, ok := errors.AsType[*devicefirmware.RejectedError](err); !ok {
		t.Errorf("a broken file = %v, want it refused", err)
	}

	if err := b.AddDeviceFirmware(ctx, filepath.Base(path), data); err != nil {
		t.Fatalf("AddDeviceFirmware: %v", err)
	}
	if i := slices.IndexFunc(list(), func(f devicefirmware.File) bool { return f == want }); i < 0 {
		t.Errorf("the CCU lists %+v, want %+v among them", list(), want)
	}
	if failed := b.RefreshDeployedDeviceFirmware(ctx); len(failed) > 0 {
		t.Errorf("not refreshed: %v", failed)
	}
	if text, err := b.DeviceFirmwareChangelog(ctx, want.ID); err != nil || text == "" {
		t.Errorf("changelog = %q, %v", text, err)
	} else {
		t.Logf("changelog starts %.80q", text)
	}
	if err := b.DeleteDeviceFirmware(ctx, want); err != nil {
		t.Fatalf("DeleteDeviceFirmware: %v", err)
	}
	if failed := b.RefreshDeployedDeviceFirmware(ctx); len(failed) > 0 {
		t.Errorf("not refreshed after the deletion: %v", failed)
	}
	if after := list(); !slices.Equal(after, before) {
		t.Errorf("the CCU lists %+v after the round trip, before %+v", after, before)
	}
}

// TestLive_DeviceFirmwareSource reads eQ-3's index and fetches one small file.
// It contacts eQ-3's server, not a CCU.
func TestLive_DeviceFirmwareSource(t *testing.T) {
	version := os.Getenv("OPENCCU_LOOM_LIVE_DEVICE_FIRMWARE_SOURCE")
	if version == "" {
		t.Skip("set OPENCCU_LOOM_LIVE_DEVICE_FIRMWARE_SOURCE to a CCU version, e.g. 3.89.16.20261223")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var src devicefirmware.Source
	releases, err := src.Releases(ctx, version)
	if err != nil {
		t.Fatalf("Releases: %v", err)
	}
	t.Logf("%d releases", len(releases))
	i := slices.IndexFunc(releases, func(r devicefirmware.Release) bool { return r.Type == "HmIP-STHD" })
	if i < 0 {
		t.Fatal("the index has no HmIP-STHD")
	}
	name, data, err := src.Download(ctx, version, releases[i])
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	file, err := devicefirmware.Inspect(data)
	if err != nil || file.Name != "HmIP-STHD" || file.Version != releases[i].Version {
		t.Errorf("%s = %+v, %v; want HmIP-STHD %s", name, file, err, releases[i].Version)
	}
}
