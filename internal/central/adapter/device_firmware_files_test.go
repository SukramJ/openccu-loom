// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// fakeFirmwareStore is a CCU backend holding its firmware files in memory.
type fakeFirmwareStore struct {
	fakeOperations

	files     []devicefirmware.File
	addErr    error
	refreshed int
	failed    []string
}

func (f *fakeFirmwareStore) ListDeviceFirmware(context.Context) ([]devicefirmware.File, error) {
	return slices.Clone(f.files), nil
}

func (f *fakeFirmwareStore) AddDeviceFirmware(ctx context.Context, _ string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.addErr != nil {
		return f.addErr
	}
	file, err := devicefirmware.Inspect(data)
	f.files = append(f.files, file)
	return err
}

func (f *fakeFirmwareStore) DeleteDeviceFirmware(_ context.Context, file devicefirmware.File) error {
	i := slices.Index(f.files, file)
	if i < 0 {
		return errors.New("a real CCU does not answer this")
	}
	f.files = slices.Delete(f.files, i, i+1)
	return nil
}

func (f *fakeFirmwareStore) DeviceFirmwareChangelog(_ context.Context, id string) (string, error) {
	return "log of " + id, nil
}

func (f *fakeFirmwareStore) RefreshDeployedDeviceFirmware(context.Context) []string {
	f.refreshed++
	return f.failed
}

func firmwareArchive(t *testing.T, minVersion string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range map[string]string{
		"info":  "TypeCode=313\nName=HmIP-STHD\nFirmwareVersion=3.2.0\nCCU3FirmwareVersionMin=" + minVersion,
		"x.efw": "image",
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newFirmwareFilesFixture(t *testing.T) (*FirmwareFilesDomain, *fakeFirmwareStore, *audit.Buffer, *central.Unit) {
	t.Helper()
	reg := central.NewRegistry()
	store := &fakeFirmwareStore{
		fakeOperations: fakeOperations{kind: backends.KindCCU},
		files:          []devicefirmware.File{{ID: "321", Name: "HmIP-SWDO-I", Version: "1.18.10"}},
	}
	registerCentralWithClient(t, reg, client.NewValueWriter(), "ccu-01", store)
	unit, _ := reg.Get("ccu-01")
	buf := audit.NewBuffer(10)
	return NewFirmwareFilesDomain(reg, buf, nil), store, buf, unit
}

func TestFirmwareFileUploadIsTakenUpAndRecorded(t *testing.T) {
	t.Parallel()
	d, store, buf, _ := newFirmwareFilesFixture(t)
	store.failed = []string{"HmIP-RF"}
	out, err := d.Upload(auditContext(hmenum.SurfaceREST), "ccu-01", "sthd.tgz", firmwareArchive(t, "3.81.5"))
	if err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if out.File.Name != "HmIP-STHD" || !slices.Equal(out.RefreshFailed, store.failed) {
		t.Errorf("Upload = %+v", out)
	}
	if store.refreshed != 1 || len(store.files) != 2 {
		t.Errorf("refreshed %d times, %d files; want 1 and 2", store.refreshed, len(store.files))
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionDeviceFirmwareFile, Central: "ccu-01", User: "anna", Note: "upload HmIP-STHD 3.2.0 (id 313) source=rest"})
}

func TestFirmwareFileDeleteAsksTheCCUOnlyForAListedID(t *testing.T) {
	t.Parallel()
	d, store, buf, _ := newFirmwareFilesFixture(t)
	ctx := auditContext(hmenum.SurfaceREST)
	if _, err := d.Delete(ctx, "ccu-01", "999"); !errors.Is(err, devicefirmware.ErrNotFound) {
		t.Fatalf("Delete of an unlisted id = %v, want ErrNotFound", err)
	}
	if _, err := d.Changelog(ctx, "ccu-01", "999"); !errors.Is(err, devicefirmware.ErrNotFound) {
		t.Errorf("Changelog of an unlisted id = %v, want ErrNotFound", err)
	}
	if store.refreshed != 0 || len(buf.List(10)) != 0 {
		t.Error("a refused deletion was taken up or recorded")
	}
	if _, err := d.Delete(ctx, "ccu-01", "321"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.refreshed != 1 || len(store.files) != 0 {
		t.Errorf("refreshed %d times, %d files left; want 1 and 0", store.refreshed, len(store.files))
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionDeviceFirmwareFile, Central: "ccu-01", User: "anna", Note: "delete HmIP-SWDO-I 1.18.10 (id 321) source=rest"})
}

func TestFirmwareFileRefusalNamesTheRequiredSystemVersion(t *testing.T) {
	t.Parallel()
	d, store, buf, unit := newFirmwareFilesFixture(t)
	store.addErr = &devicefirmware.RejectedError{Reason: devicefirmware.ReasonRefused}
	info := unit.SystemInformation()
	info.Version = "3.89.16.20261223"
	unit.SetSystemInformation(info)
	for minVersion, want := range map[string]devicefirmware.Reason{
		"3.90.1":           devicefirmware.ReasonNeedsNewerSystem,
		"3.89.16.20270101": devicefirmware.ReasonNeedsNewerSystem,
		"3.89.16":          devicefirmware.ReasonRefused,
		"3.9.9":            devicefirmware.ReasonRefused,
		"":                 devicefirmware.ReasonRefused,
	} {
		_, err := d.Upload(context.Background(), "ccu-01", "x.tgz", firmwareArchive(t, minVersion))
		rejected, ok := errors.AsType[*devicefirmware.RejectedError](err)
		if !ok || rejected.Reason != want {
			t.Errorf("minimum %q: %v, want reason %s", minVersion, err, want)
		}
	}
	if store.refreshed != 0 || len(buf.List(10)) != 0 {
		t.Error("a refused upload was taken up or recorded")
	}
}

func TestFirmwareFilesOnOtherSystems(t *testing.T) {
	t.Parallel()
	d, _, _, unit := newFirmwareFilesFixture(t)
	ctx := context.Background()
	if _, err := d.List(ctx, "nope"); !errors.Is(err, hmerr.ErrUnknownCentral) {
		t.Errorf("unknown central = %v", err)
	}
	// An openccu-lite box manages the files itself.
	unit.SetFeatures(liteFeatures(map[string]bool{}, logicAbsent))
	unit.SetSystemServices(central.SystemServices{FirmwareFiles: liteFirmwareFiles{liteSystem: &liteSystem{unit: unit, name: "ccu-01"}}})
	_, err := d.List(ctx, "ccu-01")
	fe, ok := errors.AsType[*hmerr.FeatureUnavailableError](err)
	if !ok || fe.Feature != hmenum.FeatureDeviceFirmwareFiles || fe.Reason != hmenum.FeatureReasonNotSupported {
		t.Errorf("openccu-lite = %v, want device.firmware_files not supported", err)
	}
}

// TestFirmwareFileUploadOutlivesTheRequest pins that the REST server's request
// deadline does not cut off the call to the CCU.
func TestFirmwareFileUploadOutlivesTheRequest(t *testing.T) {
	t.Parallel()
	d, store, _, _ := newFirmwareFilesFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := d.Upload(ctx, "ccu-01", "x.tgz", firmwareArchive(t, "3.0.0")); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(store.files) != 2 {
		t.Errorf("%d files, want 2", len(store.files))
	}
}

func TestFirmwareFileDownloadStoresAnOfferedFile(t *testing.T) {
	t.Parallel()
	d, store, buf, unit := newFirmwareFilesFixture(t)
	var downloads []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/firmware/download" {
			downloads = append(downloads, r.URL.Query().Get("product"))
			_, _ = w.Write(firmwareArchive(t, "3.0.0"))
			return
		}
		_, _ = io.WriteString(w, `f([{"type":"HmIP-STHD","version":"3.2.0"},{"type":"HmIP-FSM","version":"9.0.0"},{"type":"HmIP-WTH","version":"3.2.0"}]);`)
	}))
	t.Cleanup(srv.Close)
	files, ok := unit.SystemServices().FirmwareFiles.(*ccuFirmwareFiles)
	if !ok {
		t.Fatalf("port is %T", unit.SystemServices().FirmwareFiles)
	}
	files.source.BaseURL = srv.URL
	for addr, updatable := range map[string]bool{"A": true, "B": false} {
		dev := device.New(device.Config{InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: addr, Model: "HmIP-STHD"})
		dev.Firmware().Set(device.FirmwareInfo{Current: "3.0.0", Updatable: updatable})
		unit.ModelRegistry.Put(dev)
	}
	ctx := auditContext(hmenum.SurfaceREST)

	offers, err := d.Offers(ctx, "ccu-01")
	if err != nil {
		t.Fatalf("Offers: %v", err)
	}
	want := devicefirmware.Offer{Release: devicefirmware.Release{Type: "HmIP-STHD", Version: "3.2.0"}, Installed: "3.0.0", Devices: 1}
	if !slices.Equal(offers, []devicefirmware.Offer{want}) {
		t.Errorf("offers = %+v, want %+v", offers, want)
	}
	// A published type no device here needs is not fetched.
	if _, err := d.Download(ctx, "ccu-01", "HmIP-FSM"); !errors.Is(err, devicefirmware.ErrNotFound) || len(downloads) != 0 {
		t.Errorf("Download of a type not offered = %v after %v", err, downloads)
	}
	// A file that is not the offered one never reaches the CCU.
	other := device.New(device.Config{InterfaceID: "HmIP-RF", Interface: hmenum.InterfaceHmIPRF, Address: "C", Model: "HmIP-WTH"})
	other.Firmware().Set(device.FirmwareInfo{Current: "1.0.0", Updatable: true})
	unit.ModelRegistry.Put(other)
	if _, err := d.Download(ctx, "ccu-01", "HmIP-WTH"); err == nil || len(store.files) != 1 {
		t.Errorf("Download that delivers another type = %v, %d files stored", err, len(store.files))
	}
	unit.ModelRegistry.Remove("C")
	downloads = nil

	if _, err := d.Download(ctx, "ccu-01", "HmIP-STHD"); err != nil {
		t.Fatalf("Download: %v", err)
	}
	if len(store.files) != 2 || store.refreshed != 1 || !slices.Equal(downloads, []string{"HmIP-STHD"}) {
		t.Errorf("%d files, refreshed %d times, downloads %v", len(store.files), store.refreshed, downloads)
	}
	wantOneEntry(t, buf, audit.Entry{Action: audit.ActionDeviceFirmwareFile, Central: "ccu-01", User: "anna", Note: "download HmIP-STHD 3.2.0 (id 313) source=rest"})
	if offers, err = d.Offers(ctx, "ccu-01"); err != nil || len(offers) != 1 || !offers[0].Stored {
		t.Errorf("offers after the download = %+v, %v; want it marked as stored", offers, err)
	}
}
