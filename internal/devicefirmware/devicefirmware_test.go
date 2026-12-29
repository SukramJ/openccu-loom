// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package devicefirmware

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"testing"
)

type member struct {
	name string
	data []byte
}

func archive(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		if err := tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const sthdInfo = "TypeCode=313\r\nName=HmIP-STHD\r\nCCUFirmwareVersionMin=3.0.0\r\n" +
	"CCU3FirmwareVersionMin=3.81.5\r\nHCU1FirmwareVersionMin=1.4.0\r\nFirmwareVersion=3.2.0"

func TestInspectReadsTheInfoOfAFirmwareFile(t *testing.T) {
	t.Parallel()
	want := File{ID: "313", Name: "HmIP-STHD", Version: "3.2.0", MinSystemVersion: "3.81.5"}
	for _, prefix := range []string{"", "./"} {
		got, err := Inspect(archive(
			t,
			member{prefix + "changelog.txt", []byte("log")},
			member{prefix + "HmIP_STHD_update_3_2_0_260422.efw", []byte("image")},
			member{prefix + "info", []byte(sthdInfo)},
		))
		if err != nil {
			t.Fatalf("Inspect: %v", err)
		}
		if got != want {
			t.Errorf("Inspect = %+v, want %+v", got, want)
		}
	}
}

func TestInspectNamesWhatIsWrong(t *testing.T) {
	t.Parallel()
	efw := member{"x.efw", []byte("image")}
	whole := archive(t, member{"info", []byte(sthdInfo)}, member{"x.efw", bytes.Repeat([]byte("imäge"), 4096)})
	for name, tc := range map[string]struct {
		data []byte
		want Reason
	}{
		"empty":              {nil, ReasonNotAnArchive},
		"not a gzip":         {[]byte("this is not an archive"), ReasonNotAnArchive},
		"truncated":          {whole[:len(whole)/2], ReasonNotAnArchive},
		"no info":            {archive(t, efw), ReasonNoInfo},
		"info without name":  {archive(t, member{"info", []byte("TypeCode=313")}, efw), ReasonNoInfo},
		"texts only":         {archive(t, member{"info", []byte(sthdInfo)}, member{"changelog.txt", nil}), ReasonNoFirmware},
		"too large packed":   {make([]byte, MaxBytes+1), ReasonTooLarge},
		"too large unpacked": {archive(t, member{"x.efw", make([]byte, MaxBytes+1)}, member{"info", []byte(sthdInfo)}), ReasonTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Inspect(tc.data)
			rejected, ok := errors.AsType[*RejectedError](err)
			if !ok {
				t.Fatalf("Inspect error = %v, want a *RejectedError", err)
			}
			if rejected.Reason != tc.want {
				t.Errorf("reason = %s (%s), want %s", rejected.Reason, rejected.Detail, tc.want)
			}
		})
	}
}
