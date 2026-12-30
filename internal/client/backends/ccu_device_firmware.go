// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"sukramj.dev/go-hmrpc/jsonrpc"

	"github.com/SukramJ/openccu-loom/internal/devicefirmware"
	"github.com/SukramJ/openccu-loom/internal/httpx"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

// The device firmware files stored on a CCU are managed through the endpoints
// behind the WebUI's "Device firmware" page, authenticated with the JSON-RPC
// session like the group editor (docs/adr/0055-groups-jpages-proxy.md). The
// calls are those of the page's own script,
// ../OpenCCU-Base/opt/HMServer/pages/AvailableFirmware.ftl:43-266; the answers
// were recorded from a CCU and are described in
// notes/reference/ccu-jpages-device-firmware-reference.md.

const (
	jpagesFirmwareListPath   = "devicefirmware"
	jpagesFirmwareAddPath    = "system/DeviceFirmware/addFirmware"
	jpagesFirmwareDeletePath = "system/DeviceFirmware/deleteFirmware"
	jpagesFirmwareLogPath    = "system/DeviceFirmware/showChangelog"

	// jpagesFirmwareAdded is the upload's answer on success. Every other
	// answer is the name of an error text.
	jpagesFirmwareAdded = "${addDevFirmwareSuccess}"
	// jpagesNoChangelog is the content of a changelog the CCU cannot read.
	jpagesNoChangelog = "${errorReadChangelog}"
	// jpagesInvalidSession is the whole answer of an endpoint that returns a
	// page or a text when the session is not valid.
	jpagesInvalidSession = "Invalid Session"
	// jpagesFirmwareTable marks the page that lists the files.
	jpagesFirmwareTable = `id="DeviceListTable"`

	jpagesUploadTimeout = 2 * time.Minute
	// jsonrpcNoSuchInterface is the API's answer for an interface the CCU
	// does not have (AvailableFirmware.ftl:59).
	jsonrpcNoSuchInterface = 500
)

var (
	// reFirmwareRow matches one row of the list: the cells name, version and
	// minimum CCU version, then the id in the delete button's call.
	reFirmwareRow = regexp.MustCompile(`(?s)<td class='DeviceListCell'>([^<]*)</td>\s*` +
		`<td class='DeviceListCell'>([^<]*)</td>\s*` +
		`<td class='DeviceListCell'>([^<]*)</td>\s*` +
		`<td class='DeviceListCell'><div[^>]*onclick='deleteFirmware\("([^"]*)","[^"]*"\);'`)
	reFirmwareDelete = regexp.MustCompile(`onclick='deleteFirmware\("`)
	reHTMLTag        = regexp.MustCompile(`<[^>]*>`)
)

// ListDeviceFirmware returns the device firmware files stored on the CCU. The
// CCU offers the list only as a page; a page this method cannot read in full
// is an error rather than a shorter list.
func (b *CcuBackend) ListDeviceFirmware(ctx context.Context) ([]devicefirmware.File, error) {
	raw, err := b.jpagesFirmwareDo(ctx, http.MethodGet, jpagesFirmwareListPath, "", nil, jpagesReadTimeout)
	if err != nil {
		return nil, err
	}
	page := toUTF8(raw)
	if !strings.Contains(page, jpagesFirmwareTable) {
		return nil, errors.New("ccu device firmware: the list page has no device table")
	}
	rows := reFirmwareRow.FindAllStringSubmatch(page, -1)
	if want := len(reFirmwareDelete.FindAllString(page, -1)); len(rows) != want {
		return nil, fmt.Errorf("ccu device firmware: read %d of %d rows of the list page", len(rows), want)
	}
	out := make([]devicefirmware.File, 0, len(rows))
	for _, m := range rows {
		out = append(out, devicefirmware.File{
			Name:             cellText(m[1]),
			Version:          cellText(m[2]),
			MinSystemVersion: cellText(m[3]),
			ID:               html.UnescapeString(m[4]),
		})
	}
	return out, nil
}

// AddDeviceFirmware stores a firmware file on the CCU. A file the CCU refuses
// is reported as a [*devicefirmware.RejectedError]; the CCU gives the same
// answer for a damaged file and for one that needs a newer CCU firmware.
func (b *CcuBackend) AddDeviceFirmware(ctx context.Context, filename string, data []byte) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return fmt.Errorf("ccu device firmware: form file: %w", err)
	}
	if _, err := part.Write(data); err != nil {
		return fmt.Errorf("ccu device firmware: form file: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("ccu device firmware: close form: %w", err)
	}
	raw, err := b.jpagesFirmwareDo(ctx, http.MethodPost, jpagesFirmwareAddPath, w.FormDataContentType(), &body, jpagesUploadTimeout)
	if err != nil {
		return err
	}
	answer := strings.TrimSpace(toUTF8(raw))
	if answer != jpagesFirmwareAdded {
		return &devicefirmware.RejectedError{Reason: devicefirmware.ReasonRefused, Detail: "the CCU answered " + truncate(answer, 120)}
	}
	return nil
}

// DeleteDeviceFirmware removes a stored file. The caller passes an entry of
// [CcuBackend.ListDeviceFirmware]: the CCU does not answer a call that names
// an id it does not have.
func (b *CcuBackend) DeleteDeviceFirmware(ctx context.Context, f devicefirmware.File) error {
	_, err := b.jpagesFirmwareJSON(ctx, jpagesFirmwareDeletePath, "delete",
		map[string]string{"firmwareID": f.ID, "deviceName": f.Name})
	return err
}

// DeviceFirmwareChangelog returns the changelog of a stored file as plain
// text, empty when the file has none the CCU can read.
func (b *CcuBackend) DeviceFirmwareChangelog(ctx context.Context, id string) (string, error) {
	res, err := b.jpagesFirmwareJSON(ctx, jpagesFirmwareLogPath, "changelog", map[string]string{"firmwareID": id})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(res.Content) == jpagesNoChangelog {
		return "", nil
	}
	text := strings.ReplaceAll(res.Content, "</p>", "\n")
	return strings.TrimSpace(html.UnescapeString(reHTMLTag.ReplaceAllString(text, ""))), nil
}

// RefreshDeployedDeviceFirmware has the BidCos-RF and the HmIP server read the
// stored files again, as the WebUI does after every change. It returns the
// interfaces that did not; one the CCU does not have is not among them.
func (b *CcuBackend) RefreshDeployedDeviceFirmware(ctx context.Context) (failed []string) {
	for _, iface := range []hmenum.Interface{hmenum.InterfaceBidCosRF, hmenum.InterfaceHmIPRF} {
		if b.json == nil {
			failed = append(failed, string(iface))
			continue
		}
		ok, err := b.json.Call(ctx, "Interface.refreshDeployedDeviceFirmwareList", map[string]any{"interface": string(iface)})
		if rpcErr, isRPC := errors.AsType[*jsonrpc.Error](err); isRPC && rpcErr.Code == jsonrpcNoSuchInterface {
			continue
		}
		if done, _ := ok.(bool); err != nil || !done {
			failed = append(failed, string(iface))
		}
	}
	return failed
}

func (b *CcuBackend) jpagesFirmwareJSON(ctx context.Context, path, op string, body any) (jpagesResult, error) {
	buf, err := json.Marshal(body)
	if err != nil {
		return jpagesResult{}, fmt.Errorf("ccu device firmware: marshal %s: %w", op, err)
	}
	raw, err := b.jpagesFirmwareDo(ctx, http.MethodPost, path,
		"application/x-www-form-urlencoded; charset=UTF-8", bytes.NewReader(buf), jpagesReadTimeout)
	if err != nil {
		return jpagesResult{}, err
	}
	var res jpagesResult
	if err := json.Unmarshal([]byte(toUTF8(raw)), &res); err != nil {
		return res, fmt.Errorf("ccu device firmware: decode %s answer: %w", op, err)
	}
	switch {
	case res.IsSuccessful:
		return res, nil
	case res.ErrorCode == jpagesSessionExpiredCode:
		return res, fmt.Errorf("ccu device firmware: %s: %w", op, hmerr.ErrAuthFailure)
	default:
		return res, fmt.Errorf("ccu device firmware: %s failed (errorCode %q): %s", op, res.ErrorCode, truncate(res.Content, 120))
	}
}

// jpagesFirmwareDo sends one request with a session that was renewed first:
// the endpoints answer a stale one with HTTP 200.
func (b *CcuBackend) jpagesFirmwareDo(ctx context.Context, method, path, contentType string, body io.Reader, timeout time.Duration) ([]byte, error) {
	if b.baseURL == "" || b.sessionIDFn == nil {
		return nil, fmt.Errorf("ccu device firmware: HTTP transport not wired: %w", ErrUnsupported)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var sid string
	if b.sessionRenewFn != nil {
		var err error
		if sid, err = b.sessionRenewFn(ctx); err != nil {
			return nil, fmt.Errorf("ccu device firmware: renew session: %w", err)
		}
	} else {
		sid = b.sessionIDFn()
	}
	req, err := http.NewRequestWithContext(ctx, method,
		strings.TrimRight(b.baseURL, "/")+"/pages/jpages/"+path+"?sid="+url.QueryEscape(sid), body)
	if err != nil {
		return nil, fmt.Errorf("ccu device firmware: build request: %w", httpx.WithoutURL(err))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := b.jpagesClient().Do(req)
	if err != nil {
		// The URL in the error carries the session id.
		return nil, fmt.Errorf("ccu device firmware: %s %s: %w", method, path, httpx.WithoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("ccu device firmware: read %s: %w", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ccu device firmware: %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if strings.TrimSpace(string(raw)) == jpagesInvalidSession {
		return nil, fmt.Errorf("ccu device firmware: %s: %w", path, hmerr.ErrAuthFailure)
	}
	return raw, nil
}

func cellText(s string) string { return strings.TrimSpace(html.UnescapeString(s)) }

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// toUTF8 returns raw as text. The endpoints declare no charset; an answer that
// is not UTF-8 is read as ISO 8859-1, the CCU's own.
func toUTF8(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	out := make([]rune, len(raw))
	for i, c := range raw {
		out[i] = rune(c)
	}
	return string(out)
}
