// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package devicefirmware

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
)

type member struct {
	name string
	data []byte
}

// linkTo is the data of a member that archive writes as a link.
const linkTo = "link:"

func archive(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, m := range members {
		if target, ok := strings.CutPrefix(string(m.data), linkTo); ok {
			if err := tw.WriteHeader(&tar.Header{Name: m.name, Typeflag: tar.TypeSymlink, Linkname: target}); err != nil {
				t.Fatal(err)
			}
			continue
		}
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
		"TypeCode a path":    {archive(t, member{"info", []byte("TypeCode=../x\nName=a")}, efw), ReasonNoInfo},
		"above the archive":  {archive(t, member{"info", []byte(sthdInfo)}, efw, member{"../x", nil}), ReasonNotAnArchive},
		"absolute name":      {archive(t, member{"info", []byte(sthdInfo)}, efw, member{"/etc/x", nil}), ReasonNotAnArchive},
		"link":               {archive(t, member{"info", []byte(sthdInfo)}, efw, member{"l", []byte(linkTo + "/etc")}), ReasonNotAnArchive},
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

// TestMatchesTheRelease pins what tells a file is the one that was offered,
// with the differences in spelling the published files have.
func TestMatchesTheRelease(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		file File
		rel  Release
		want bool
	}{
		{File{Name: "HmIP-SAM", Version: "1.4.6"}, Release{Type: "HmIP-SAM", Version: "1.4.6"}, true},
		{File{Name: "HMIP-HAP", Version: "3.0.18"}, Release{Type: "HmIP-HAP", Version: "3.0.18"}, true},
		{File{Name: "HmIP-eTRV-C", Version: "1.4.014"}, Release{Type: "HmIP-eTRV-C", Version: "1.4.14"}, true},
		{File{Name: "HmIP-SAM", Version: "1.4.4"}, Release{Type: "HmIP-SAM", Version: "1.4.6"}, false},
		{File{Name: "HmIP-SMI", Version: "1.4.6"}, Release{Type: "HmIP-SAM", Version: "1.4.6"}, false},
		{File{Name: "HmIP-SAM", Version: "x"}, Release{Type: "HmIP-SAM", Version: "y"}, false},
	} {
		if got := tc.file.Matches(tc.rel); got != tc.want {
			t.Errorf("%+v matches %+v = %t, want %t", tc.file, tc.rel, got, tc.want)
		}
	}
}
