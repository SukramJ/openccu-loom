// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// firmwareTakeUpTimeout bounds what follows a stored or removed file: the
// interfaces reading the files again and the daemon reading the devices'
// firmware data. It runs detached from the request, because the CCU holds the
// changed file whether or not the caller still waits.
const firmwareTakeUpTimeout = time.Minute

// firmwareChangeTimeout bounds a change to the stored files. A change runs
// detached from the request too: the REST server ends a request after 30
// seconds, and a call to the CCU that is cut off leaves open whether it stored
// the file.
const firmwareChangeTimeout = 5 * time.Minute

// deviceFirmwareStore is the capability a backend exposes when it can manage
// the device firmware files of its CCU. Only the CCU backend implements it.
type deviceFirmwareStore interface {
	ListDeviceFirmware(ctx context.Context) ([]devicefirmware.File, error)
	AddDeviceFirmware(ctx context.Context, filename string, data []byte) error
	DeleteDeviceFirmware(ctx context.Context, f devicefirmware.File) error
	DeviceFirmwareChangelog(ctx context.Context, id string) (string, error)
	RefreshDeployedDeviceFirmware(ctx context.Context) (failed []string)
}

// ccuFirmwareFiles is a CCU central's device-firmware-file port. Like the
// other CCU ports it resolves the primary backend at call time.
type ccuFirmwareFiles struct {
	unit   *central.Unit
	writer *client.ValueWriter
	source devicefirmware.Source
	// change serializes the changes, each of which reads the list first.
	change sync.Mutex
}

func (f *ccuFirmwareFiles) store() (deviceFirmwareStore, error) {
	_, backend, err := primaryBackendOf(f.unit, f.writer)
	if err != nil {
		return nil, err
	}
	s, ok := backend.(deviceFirmwareStore)
	if !ok {
		return nil, backends.ErrUnsupported
	}
	return s, nil
}

// List implements [central.DeviceFirmwareFiles].
func (f *ccuFirmwareFiles) List(ctx context.Context) ([]devicefirmware.File, error) {
	s, err := f.store()
	if err != nil {
		return nil, err
	}
	return s.ListDeviceFirmware(ctx)
}

// Changelog implements [central.DeviceFirmwareFiles].
func (f *ccuFirmwareFiles) Changelog(ctx context.Context, id string) (string, error) {
	s, err := f.store()
	if err != nil {
		return "", err
	}
	if _, err := findFirmwareFile(ctx, s, id); err != nil {
		return "", err
	}
	return s.DeviceFirmwareChangelog(ctx, id)
}

// Upload implements [central.DeviceFirmwareFiles]. The file is inspected
// before it reaches the CCU.
func (f *ccuFirmwareFiles) Upload(ctx context.Context, filename string, data []byte) (devicefirmware.Stored, error) {
	file, err := devicefirmware.Inspect(data)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	s, err := f.store()
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	ctx, cancel := detachedChange(ctx)
	defer cancel()
	f.change.Lock()
	defer f.change.Unlock()
	if err := s.AddDeviceFirmware(ctx, filename, data); err != nil {
		return devicefirmware.Stored{}, f.explain(err, file)
	}
	return devicefirmware.Stored{File: file, RefreshFailed: f.takeUp(ctx, s)}, nil
}

// Delete implements [central.DeviceFirmwareFiles].
func (f *ccuFirmwareFiles) Delete(ctx context.Context, id string) (devicefirmware.Stored, error) {
	s, err := f.store()
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	ctx, cancel := detachedChange(ctx)
	defer cancel()
	f.change.Lock()
	defer f.change.Unlock()
	file, err := findFirmwareFile(ctx, s, id)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	if err := s.DeleteDeviceFirmware(ctx, file); err != nil {
		return devicefirmware.Stored{}, err
	}
	return devicefirmware.Stored{File: file, RefreshFailed: f.takeUp(ctx, s)}, nil
}

// Offers implements [central.DeviceFirmwareFiles].
func (f *ccuFirmwareFiles) Offers(ctx context.Context) ([]devicefirmware.Offer, error) {
	files, err := f.List(ctx)
	if err != nil {
		return nil, err
	}
	releases, err := f.source.Releases(ctx, f.unit.SystemInformation().Version)
	if err != nil {
		return nil, err
	}
	return devicefirmware.Offers(releases, installedFirmware(f.unit), files), nil
}

// Download implements [central.DeviceFirmwareFiles]. Only an offered type is
// fetched, in the server's spelling.
func (f *ccuFirmwareFiles) Download(ctx context.Context, deviceType string) (devicefirmware.Stored, error) {
	ctx, cancel := detachedChange(ctx)
	defer cancel()
	offers, err := f.Offers(ctx)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	i := slices.IndexFunc(offers, func(o devicefirmware.Offer) bool { return o.Type == deviceType })
	if i < 0 {
		return devicefirmware.Stored{}, devicefirmware.ErrNotFound
	}
	name, data, err := f.source.Download(ctx, f.unit.SystemInformation().Version, offers[i].Release)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	file, err := devicefirmware.Inspect(data)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	if !file.Matches(offers[i].Release) {
		return devicefirmware.Stored{}, fmt.Errorf("the server delivered %s %s instead of %s %s",
			file.Name, file.Version, offers[i].Type, offers[i].Version)
	}
	return f.Upload(ctx, name, data)
}

// installedFirmware returns the firmware of every device that can be updated.
func installedFirmware(unit *central.Unit) []devicefirmware.Installation {
	var out []devicefirmware.Installation
	for _, dev := range unit.ModelRegistry.List() {
		if dev == nil || dev.Firmware() == nil {
			continue
		}
		if info := dev.Firmware().Info(); info.Updatable {
			out = append(out, devicefirmware.Installation{Type: dev.Model, Version: info.Current})
		}
	}
	return out
}

func detachedChange(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), firmwareChangeTimeout)
}

// takeUp has the interfaces read the stored files again and refreshes the
// devices' firmware data, which name the version now available.
func (f *ccuFirmwareFiles) takeUp(ctx context.Context, s deviceFirmwareStore) []string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), firmwareTakeUpTimeout)
	defer cancel()
	failed := s.RefreshDeployedDeviceFirmware(ctx)
	// The coordinator logs an interface it cannot read; the periodic refresh
	// catches up on it.
	_ = RefreshCentralFirmwareData(ctx, f.unit, f.writer)
	return failed
}

// explain names the reason the CCU leaves out: when it refuses a well-formed
// file that states a newer CCU firmware than the CCU runs, that is why.
func (f *ccuFirmwareFiles) explain(err error, file devicefirmware.File) error {
	rejected, ok := errors.AsType[*devicefirmware.RejectedError](err)
	if !ok {
		return err
	}
	have := f.unit.SystemInformation().Version
	if !devicefirmware.OlderVersion(have, file.MinSystemVersion) {
		return err
	}
	return &devicefirmware.RejectedError{
		Reason:           devicefirmware.ReasonNeedsNewerSystem,
		MinSystemVersion: file.MinSystemVersion,
		Detail:           fmt.Sprintf("needs CCU firmware %s, the CCU runs %s; %s", file.MinSystemVersion, have, rejected.Detail),
	}
}

func findFirmwareFile(ctx context.Context, s deviceFirmwareStore, id string) (devicefirmware.File, error) {
	files, err := s.ListDeviceFirmware(ctx)
	if err != nil {
		return devicefirmware.File{}, err
	}
	for _, f := range files {
		if f.ID == id {
			return f, nil
		}
	}
	return devicefirmware.File{}, devicefirmware.ErrNotFound
}

// liteFirmwareFiles is an openccu-lite central's port: the box manages the
// device firmware on its own Updates page, so every call is refused.
type liteFirmwareFiles struct{ *liteSystem }

func (f liteFirmwareFiles) refuse() error {
	return f.require(hmenum.FeatureDeviceFirmwareFiles, backends.ErrUnsupported)
}

// List implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) List(context.Context) ([]devicefirmware.File, error) {
	return nil, f.refuse()
}

// Changelog implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) Changelog(context.Context, string) (string, error) {
	return "", f.refuse()
}

// Upload implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) Upload(context.Context, string, []byte) (devicefirmware.Stored, error) {
	return devicefirmware.Stored{}, f.refuse()
}

// Offers implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) Offers(context.Context) ([]devicefirmware.Offer, error) {
	return nil, f.refuse()
}

// Download implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) Download(context.Context, string) (devicefirmware.Stored, error) {
	return devicefirmware.Stored{}, f.refuse()
}

// Delete implements [central.DeviceFirmwareFiles].
func (f liteFirmwareFiles) Delete(context.Context, string) (devicefirmware.Stored, error) {
	return devicefirmware.Stored{}, f.refuse()
}

var (
	_ central.DeviceFirmwareFiles = (*ccuFirmwareFiles)(nil)
	_ central.DeviceFirmwareFiles = liteFirmwareFiles{}
	_ deviceFirmwareStore         = (*backends.CcuBackend)(nil)
)

// FirmwareFilesDomain manages the device firmware files of the named central
// through the port its south profile installed, and records every change.
type FirmwareFilesDomain struct {
	registry *central.Registry
	audit    audit.Recorder
	check    *FirmwareCheck
}

// NewFirmwareFilesDomain wires the live adapter; rec may be nil. check learns
// every change, so its warning ends with the stored file; it may be nil too.
func NewFirmwareFilesDomain(r *central.Registry, rec audit.Recorder, check *FirmwareCheck) *FirmwareFilesDomain {
	return &FirmwareFilesDomain{registry: r, audit: rec, check: check}
}

func (d *FirmwareFilesDomain) port(centralName string) (central.DeviceFirmwareFiles, error) {
	if d.registry == nil {
		return nil, hmerr.ErrUnknownCentral
	}
	unit, ok := d.registry.Get(centralName)
	if !ok || unit == nil {
		return nil, hmerr.ErrUnknownCentral
	}
	p := unit.SystemServices().FirmwareFiles
	if p == nil {
		return nil, errNoSystemServices(unit)
	}
	return p, nil
}

func (d *FirmwareFilesDomain) record(ctx context.Context, centralName, op string, f devicefirmware.File) {
	audit.RecordFrom(ctx, d.audit, audit.Entry{
		Action: audit.ActionDeviceFirmwareFile, Central: centralName,
		Note: audit.SourceNote(ctx, fmt.Sprintf("%s %s %s (id %s)", op, f.Name, f.Version, f.ID)),
	})
}

// List returns the files stored on the central.
func (d *FirmwareFilesDomain) List(ctx context.Context, centralName string) ([]devicefirmware.File, error) {
	p, err := d.port(centralName)
	if err != nil {
		return nil, err
	}
	return p.List(ctx)
}

// Changelog returns a stored file's changelog; empty when it has none.
func (d *FirmwareFilesDomain) Changelog(ctx context.Context, centralName, id string) (string, error) {
	p, err := d.port(centralName)
	if err != nil {
		return "", err
	}
	return p.Changelog(ctx, id)
}

// Upload stores a file on the central.
func (d *FirmwareFilesDomain) Upload(ctx context.Context, centralName, filename string, data []byte) (devicefirmware.Stored, error) {
	p, err := d.port(centralName)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	out, err := p.Upload(ctx, filename, data)
	if err != nil {
		return out, err
	}
	d.record(ctx, centralName, "upload", out.File)
	d.check.changed(centralName, out.File, true)
	return out, nil
}

// Offers returns the firmware eQ-3 publishes that is newer than what devices
// of the central run.
func (d *FirmwareFilesDomain) Offers(ctx context.Context, centralName string) ([]devicefirmware.Offer, error) {
	p, err := d.port(centralName)
	if err != nil {
		return nil, err
	}
	return p.Offers(ctx)
}

// Download fetches an offered file from eQ-3 and stores it on the central.
func (d *FirmwareFilesDomain) Download(ctx context.Context, centralName, deviceType string) (devicefirmware.Stored, error) {
	p, err := d.port(centralName)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	out, err := p.Download(ctx, deviceType)
	if err != nil {
		return out, err
	}
	d.record(ctx, centralName, "download", out.File)
	d.check.changed(centralName, out.File, true)
	return out, nil
}

// Delete removes a stored file from the central.
func (d *FirmwareFilesDomain) Delete(ctx context.Context, centralName, id string) (devicefirmware.Stored, error) {
	p, err := d.port(centralName)
	if err != nil {
		return devicefirmware.Stored{}, err
	}
	out, err := p.Delete(ctx, id)
	if err != nil {
		return out, err
	}
	d.record(ctx, centralName, "delete", out.File)
	d.check.changed(centralName, out.File, false)
	return out, nil
}
