// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package devicefirmware describes the device firmware files a CCU stores
// and inspects one before it is handed to the CCU.
//
// A device firmware file is a gzipped tar holding an `info` file with
// KEY=VALUE lines (TypeCode, Name, FirmwareVersion, CCU3FirmwareVersionMin),
// a changelog and the firmware image itself. The CCU stores it below
// /etc/config/firmware, where the interface processes read it
// (../OpenCCU-Base/etc/config_templates/crRFD.conf:10); its boot script
// removes a stored directory without an `info` naming the device type
// (../OpenCCU/buildroot-external/overlay/base/etc/init.d/S62HMServer:152-162).
//
// The CCU answers a damaged file and one it is too old for with the same
// message, so [Inspect] checks the structure first and names what is wrong.
package devicefirmware

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// MaxBytes bounds a firmware file, packed and unpacked. The files for
// battery and mains devices are around a hundred kilobytes, those of the
// access points some megabytes.
const MaxBytes = 64 << 20

// maxInfoBytes bounds the `info` member, which is a handful of short lines.
const maxInfoBytes = 16 << 10

const memberInfo = "info"

// File is one device firmware file stored on a CCU.
type File struct {
	// ID is the CCU's id of the file, the device type's number.
	ID string
	// Name is the device type the firmware is for, e.g. HmIP-SWDO-I.
	Name string
	// Version is the firmware version the file carries.
	Version string
	// MinSystemVersion is the oldest CCU firmware the file can be used
	// with; empty when the CCU states none.
	MinSystemVersion string
}

// Stored is the outcome of a change to the stored files.
type Stored struct {
	File File
	// RefreshFailed names the interfaces that did not read the stored files
	// again. The change itself is done; such an interface takes it up at its
	// next start.
	RefreshFailed []string
}

// ErrNotFound reports a file id the CCU does not list.
var ErrNotFound = errors.New("device firmware file not found")

// Reason says why a file was refused. The values are public wire strings.
type Reason string

// Reason values.
const (
	// ReasonNotAnArchive: not a readable gzipped tar.
	ReasonNotAnArchive Reason = "not_an_archive"
	// ReasonNoInfo: the archive has no `info`, or one without the device
	// type's number and name.
	ReasonNoInfo Reason = "no_info"
	// ReasonNoFirmware: the archive holds nothing beside the texts.
	ReasonNoFirmware Reason = "no_firmware"
	// ReasonTooLarge: the archive exceeds [MaxBytes].
	ReasonTooLarge Reason = "too_large"
	// ReasonNeedsNewerSystem: the CCU refused the file, and the file needs a
	// newer CCU firmware than the CCU runs.
	ReasonNeedsNewerSystem Reason = "needs_newer_system"
	// ReasonRefused: the CCU refused the file for a reason it does not name.
	ReasonRefused Reason = "refused_by_system"
)

// RejectedError reports a file that was not stored.
type RejectedError struct {
	Reason Reason
	// MinSystemVersion is set with [ReasonNeedsNewerSystem].
	MinSystemVersion string
	// Detail is the technical cause, in English.
	Detail string
}

// Error implements error.
func (e *RejectedError) Error() string {
	return fmt.Sprintf("device firmware file rejected (%s): %s", e.Reason, e.Detail)
}

func reject(r Reason, format string, args ...any) error {
	return &RejectedError{Reason: r, Detail: fmt.Sprintf(format, args...)}
}

// Inspect reads what a firmware file says about itself. A file that cannot be
// a device firmware file is reported as a [*RejectedError].
func Inspect(data []byte) (File, error) {
	if len(data) > MaxBytes {
		return File{}, reject(ReasonTooLarge, "%d bytes, at most %d", len(data), MaxBytes)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return File{}, reject(ReasonNotAnArchive, "gzip: %v", err)
	}
	defer func() { _ = gz.Close() }()

	limited := &io.LimitedReader{R: gz, N: MaxBytes + 1}
	tr := tar.NewReader(limited)
	var (
		info     map[string]string
		firmware bool
	)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if limited.N <= 0 {
			return File{}, reject(ReasonTooLarge, "more than %d bytes unpacked", MaxBytes)
		}
		if err != nil {
			return File{}, reject(ReasonNotAnArchive, "tar: %v", err)
		}
		// The CCU unpacks the file itself, so only what it needs is passed on:
		// plain files below the place it unpacks to.
		if h.Typeflag == tar.TypeDir && filepath.IsLocal(h.Name) {
			continue
		}
		if h.Typeflag != tar.TypeReg || !filepath.IsLocal(h.Name) {
			return File{}, reject(ReasonNotAnArchive, "%q is a link, a special file or outside the archive", h.Name)
		}
		switch name := path.Base(path.Clean(h.Name)); {
		case name == memberInfo:
			raw, err := io.ReadAll(io.LimitReader(tr, maxInfoBytes))
			if err != nil {
				return File{}, reject(ReasonNotAnArchive, "read info: %v", err)
			}
			info = parseInfo(raw)
		case strings.HasSuffix(strings.ToLower(name), ".txt"):
		default:
			firmware = true
		}
	}
	f := File{
		ID:               info["TypeCode"],
		Name:             info["Name"],
		Version:          info["FirmwareVersion"],
		MinSystemVersion: info["CCU3FirmwareVersionMin"],
	}
	if f.ID == "" || f.Name == "" {
		return File{}, reject(ReasonNoInfo, "info names TypeCode %q and Name %q", f.ID, f.Name)
	}
	// The device type's number, in every file eQ-3 publishes.
	if _, err := strconv.ParseUint(f.ID, 10, 16); err != nil {
		return File{}, reject(ReasonNoInfo, "TypeCode %q is not a number", f.ID)
	}
	if !firmware {
		return File{}, reject(ReasonNoFirmware, "no firmware image for %s", f.Name)
	}
	return f, nil
}

// Matches reports whether f is the published firmware r. The server and the
// file may write a type in different case and a version with leading zeros.
func (f File) Matches(r Release) bool {
	have, ok := versionParts(f.Version)
	want, wanted := versionParts(r.Version)
	return strings.EqualFold(f.Name, r.Type) &&
		(f.Version == r.Version || ok && wanted && slices.Equal(have, want))
}

func parseInfo(raw []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), "="); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}
