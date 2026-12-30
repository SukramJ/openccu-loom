// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// firmwareCheckFixture is a central with one updatable HmIP-STHD on 3.0.0
// and a server that publishes 3.2.0 for it.
type firmwareCheckFixture struct {
	check    *FirmwareCheck
	files    *FirmwareFilesDomain
	unit     *central.Unit
	dev      *device.Device
	store    *sqlite.DeviceFirmwareCheckStore
	requests atomic.Int32
	down     atomic.Bool
	on       bool
	clock    time.Time
}

func newFirmwareCheckFixture(t *testing.T) *firmwareCheckFixture {
	t.Helper()
	f := &firmwareCheckFixture{on: true, clock: time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)}
	var domain *FirmwareFilesDomain
	domain, _, _, f.unit = newFirmwareFilesFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/firmware/download" {
			_, _ = w.Write(firmwareArchive(t, "3.0.0"))
			return
		}
		f.requests.Add(1)
		if f.down.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `f([{"type":"HmIP-STHD","version":"3.2.0"}]);`)
	}))
	t.Cleanup(srv.Close)
	port, ok := f.unit.SystemServices().FirmwareFiles.(*ccuFirmwareFiles)
	if !ok {
		t.Fatalf("port is %T", f.unit.SystemServices().FirmwareFiles)
	}
	port.source.BaseURL = srv.URL
	f.dev = device.New(device.Config{InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: "A", Model: "HmIP-STHD"})
	f.dev.Firmware().Set(device.FirmwareInfo{Current: "3.0.0", Updatable: true})
	f.unit.ModelRegistry.Put(f.dev)

	db, err := sqlite.Open(t.Context(), sqlite.FileDSN(filepath.Join(t.TempDir(), "check.db")))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f.store = sqlite.NewDeviceFirmwareCheckStore(db)
	f.restart(domain.registry)
	return f
}

// restart replaces the check with a new one on the same store.
func (f *firmwareCheckFixture) restart(reg *central.Registry) {
	f.check = NewFirmwareCheck(reg, f.store, func(context.Context) bool { return f.on })
	f.check.now = func() time.Time { return f.clock }
	f.files = NewFirmwareFilesDomain(reg, nil, f.check)
}

func (f *firmwareCheckFixture) run(t *testing.T) {
	t.Helper()
	if err := f.check.Run(t.Context(), "ccu-01"); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func (f *firmwareCheckFixture) wantFound(t *testing.T, when string, firmware ...string) {
	t.Helper()
	var want []warnings.NewFirmware
	if len(firmware) > 0 {
		want = []warnings.NewFirmware{{Central: "ccu-01", Firmware: firmware}}
	}
	if got := f.check.NewDeviceFirmware(t.Context()); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: found %+v, want %+v", when, got, want)
	}
}

func (f *firmwareCheckFixture) wantRequests(t *testing.T, when string, want int32) {
	t.Helper()
	if got := f.requests.Load(); got != want {
		t.Errorf("%s: eQ-3 was asked %d times, want %d", when, got, want)
	}
}

func TestFirmwareCheckAsksOnlyWhileSwitchedOn(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.on = false
	f.run(t)
	f.wantRequests(t, "switched off", 0)
	f.on = true
	f.run(t)
	f.wantFound(t, "switched on", "HmIP-STHD 3.2.0")
	f.on = false
	f.wantFound(t, "switched off again")
}

func TestFirmwareCheckAsksOnceADayAcrossRestarts(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.run(t)
	f.run(t)
	f.wantRequests(t, "second run", 1)

	f.clock = f.clock.Add(23 * time.Hour)
	f.restart(f.files.registry)
	f.run(t)
	f.wantRequests(t, "after a restart", 1)
	f.wantFound(t, "after a restart", "HmIP-STHD 3.2.0")

	f.clock = f.clock.Add(time.Hour)
	f.run(t)
	f.wantRequests(t, "a day later", 2)
}

func TestFirmwareCheckCountsAFailedRequest(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.run(t)
	f.clock = f.clock.Add(firmwareCheckPeriod)
	f.down.Store(true)
	if err := f.check.Run(t.Context(), "ccu-01"); !errors.Is(err, devicefirmware.ErrSourceUnavailable) {
		t.Fatalf("Run with the server down = %v", err)
	}
	f.run(t)
	f.wantRequests(t, "after a failure", 2)
	f.wantFound(t, "after a failure", "HmIP-STHD 3.2.0")
}

func TestFirmwareCheckEndsWithTheStoredFileOrTheUpdate(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.run(t)
	out, err := f.files.Download(t.Context(), "ccu-01", "HmIP-STHD")
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	f.wantFound(t, "stored")
	if _, err := f.files.Delete(t.Context(), "ccu-01", out.File.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	f.wantFound(t, "deleted again", "HmIP-STHD 3.2.0")
	f.dev.Firmware().Set(device.FirmwareInfo{Current: "3.2.0", Updatable: true})
	f.wantFound(t, "device updated")
}

func TestFirmwareCheckLeavesNoRowForACentralThatLeft(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.run(t)
	f.check.Forget("ccu-01")
	f.wantFound(t, "forgotten")
	port := f.unit.SystemServices().FirmwareFiles
	before, _, _ := f.store.Load(t.Context(), "ccu-01")
	f.clock = f.clock.Add(time.Hour)
	if err := f.check.ask(t.Context(), f.unit, port); err != nil {
		t.Fatal(err)
	}
	if after, _, _ := f.store.Load(t.Context(), "ccu-01"); !after.Equal(before) {
		t.Errorf("a check that outlived its central wrote %v", after)
	}
}

func TestFirmwareCheckLeavesASystemThatManagesTheFilesAlone(t *testing.T) {
	t.Parallel()
	f := newFirmwareCheckFixture(t)
	f.unit.SetFeatures(liteFeatures(map[string]bool{}, logicAbsent))
	f.unit.SetSystemServices(central.SystemServices{FirmwareFiles: liteFirmwareFiles{liteSystem: &liteSystem{unit: f.unit, name: "ccu-01"}}})
	f.run(t)
	f.wantRequests(t, "openccu-lite", 0)
}
