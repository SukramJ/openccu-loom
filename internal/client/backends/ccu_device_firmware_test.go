// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"sukramj.dev/go-hmrpc/jsonrpc"

	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// deviceFirmwarePage is the list page as an OpenCCU 3.89.16 served it,
// without the script below the table.
//
//go:embed testdata/device_firmware_page.html
var deviceFirmwarePage string

func answering(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) }
}

func TestListDeviceFirmwareReadsTheRecordedPage(t *testing.T) {
	t.Parallel()
	b := newJpagesTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/pages/jpages/devicefirmware" || r.URL.Query().Get("sid") != "SID" {
			t.Errorf("request = %s %s", r.Method, r.URL)
		}
		_, _ = io.WriteString(w, deviceFirmwarePage)
	})
	got, err := b.ListDeviceFirmware(context.Background())
	if err != nil {
		t.Fatalf("ListDeviceFirmware: %v", err)
	}
	if len(got) != 8 {
		t.Fatalf("%d files, want 8", len(got))
	}
	want := devicefirmware.File{ID: "321", Name: "HmIP-SWDO-I", Version: "1.18.10", MinSystemVersion: "3.65.11"}
	if got[0] != want {
		t.Errorf("first file = %+v, want %+v", got[0], want)
	}
}

func TestListDeviceFirmwareRefusesAPageItCannotReadInFull(t *testing.T) {
	t.Parallel()
	empty := `<table id="DeviceListTable"><tbody></tbody></table>`
	if got, err := newJpagesTestBackend(t, answering(empty)).ListDeviceFirmware(context.Background()); err != nil || len(got) != 0 {
		t.Errorf("empty table = %v, %v; want no files and no error", got, err)
	}
	for name, page := range map[string]string{
		"another page":     "<html><body>login</body></html>",
		"one row reshaped": strings.Replace(deviceFirmwarePage, "<td class='DeviceListCell'>1.18.10</td>", "<td>1.18.10</td>", 1),
	} {
		if got, err := newJpagesTestBackend(t, answering(page)).ListDeviceFirmware(context.Background()); err == nil {
			t.Errorf("%s: no error, %d files", name, len(got))
		}
	}
	_, err := newJpagesTestBackend(t, answering("Invalid Session")).ListDeviceFirmware(context.Background())
	if !errors.Is(err, hmerr.ErrAuthFailure) {
		t.Errorf("invalid session = %v, want ErrAuthFailure", err)
	}
}

func TestAddDeviceFirmwareSendsTheFileAndReadsTheAnswer(t *testing.T) {
	t.Parallel()
	b := newJpagesTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			return
		}
		data, _ := io.ReadAll(f)
		if r.URL.Path != "/pages/jpages/system/DeviceFirmware/addFirmware" || h.Filename != "sthd.tgz" || string(data) != "DATA" || r.ContentLength <= 0 {
			t.Errorf("path %s, file %q, data %q, length %d", r.URL.Path, h.Filename, data, r.ContentLength)
		}
		_, _ = io.WriteString(w, "${addDevFirmwareSuccess}")
	})
	if err := b.AddDeviceFirmware(context.Background(), "sthd.tgz", []byte("DATA")); err != nil {
		t.Fatalf("AddDeviceFirmware: %v", err)
	}

	err := newJpagesTestBackend(t, answering("${addDevFirmwareInvalid}")).AddDeviceFirmware(context.Background(), "x.tgz", nil)
	rejected, ok := errors.AsType[*devicefirmware.RejectedError](err)
	if !ok || rejected.Reason != devicefirmware.ReasonRefused || !strings.Contains(rejected.Detail, "addDevFirmwareInvalid") {
		t.Errorf("refused upload = %v", err)
	}
	err = newJpagesTestBackend(t, answering("Invalid Session")).AddDeviceFirmware(context.Background(), "x.tgz", nil)
	if !errors.Is(err, hmerr.ErrAuthFailure) {
		t.Errorf("invalid session = %v, want ErrAuthFailure", err)
	}
}

func TestDeleteDeviceFirmwareNamesIDAndDevice(t *testing.T) {
	t.Parallel()
	var body string
	b := newJpagesTestBackend(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body = r.URL.Path + " " + string(raw)
		_, _ = io.WriteString(w, `{"isSuccessful":true,"errorCode":"","content":"${delDevFirmwareSuccessA} HmIP-STHD (313)${delDevFirmwareSuccessB}"}`)
	})
	if err := b.DeleteDeviceFirmware(context.Background(), devicefirmware.File{ID: "313", Name: "HmIP-STHD"}); err != nil {
		t.Fatalf("DeleteDeviceFirmware: %v", err)
	}
	if want := `/pages/jpages/system/DeviceFirmware/deleteFirmware {"deviceName":"HmIP-STHD","firmwareID":"313"}`; body != want {
		t.Errorf("request = %s, want %s", body, want)
	}
	b = newJpagesTestBackend(t, answering(`{"isSuccessful":false,"errorCode":"1","content":"${delDevFirmwareFailed}"}`))
	if err := b.DeleteDeviceFirmware(context.Background(), devicefirmware.File{ID: "1"}); err == nil {
		t.Error("a failed deletion returned no error")
	}
}

func TestDeviceFirmwareChangelogIsPlainText(t *testing.T) {
	t.Parallel()
	for answer, want := range map[string]string{
		`{"isSuccessful":true,"errorCode":"","content":"\u003cp\u003eVersion 1.18.10\u003c/p\u003e\u003cp\u003e\u003c/p\u003e\u003cp\u003e a \u0026lt; b\u003c/p\u003e"}`: "Version 1.18.10\n\n a < b",
		`{"isSuccessful":true,"errorCode":"","content":"${errorReadChangelog}"}`:                                                                                          "",
		"{\"isSuccessful\":true,\"errorCode\":\"\",\"content\":\"<p>f\xfcr</p>\"}":                                                                                        "für",
	} {
		got, err := newJpagesTestBackend(t, answering(answer)).DeviceFirmwareChangelog(context.Background(), "321")
		if err != nil || got != want {
			t.Errorf("changelog = %q, %v; want %q", got, err, want)
		}
	}
}

func TestDeviceFirmwareRequestsRenewTheSessionFirst(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("sid"); got != "FRESH" {
			t.Errorf("sid = %q, want the renewed one", got)
		}
		_, _ = io.WriteString(w, deviceFirmwarePage)
	}))
	t.Cleanup(srv.Close)
	b := NewCcuBackend(nil, nil)
	b.SetHTTPTransport(srv.URL, srv.Client(), func() string { return "STALE" })
	b.SetSessionRenewer(func(context.Context) (string, error) { return "FRESH", nil })
	if _, err := b.ListDeviceFirmware(context.Background()); err != nil {
		t.Fatal(err)
	}
}

type refreshCaller struct {
	Caller
	answer func(iface string) (any, error)
}

func (c refreshCaller) Call(_ context.Context, method string, args ...any) (any, error) {
	if method != "Interface.refreshDeployedDeviceFirmwareList" {
		return nil, errors.New("unexpected method " + method)
	}
	iface, _ := args[0].(map[string]any)["interface"].(string)
	return c.answer(iface)
}

func TestRefreshDeployedDeviceFirmwareNamesTheInterfacesThatFailed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		hmip func() (any, error)
		want []string
	}{
		"both":              {func() (any, error) { return true, nil }, nil},
		"absent interface":  {func() (any, error) { return nil, &jsonrpc.Error{Code: 500} }, nil},
		"failed call":       {func() (any, error) { return nil, &jsonrpc.Error{Code: 601} }, []string{"HmIP-RF"}},
		"answered not true": {func() (any, error) { return false, nil }, []string{"HmIP-RF"}},
	} {
		b := NewCcuBackend(nil, refreshCaller{answer: func(iface string) (any, error) {
			if iface == "HmIP-RF" {
				return tc.hmip()
			}
			return true, nil
		}})
		if got := b.RefreshDeployedDeviceFirmware(context.Background()); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: failed = %v, want %v", name, got, tc.want)
		}
	}
}
