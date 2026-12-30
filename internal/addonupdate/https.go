// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package addonupdate

import (
	"errors"
	"net/http"
	"time"

	"github.com/SukramJ/openccu-loom/internal/httpx"
)

// ErrNotHTTPS is returned instead of a request over an unencrypted connection.
var ErrNotHTTPS = errors.New("addonupdate: address is not https")

// httpsOnly refuses every request that is not https. The archive is installed
// as root, and its checksum comes over the same connection, so nobody on the
// way may be able to change them (ADR 0057 decision 2). It sits in the
// transport because each redirect passes there again.
type httpsOnly struct{ next http.RoundTripper }

// RoundTrip implements [http.RoundTripper].
func (t httpsOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, ErrNotHTTPS
	}
	return t.next.RoundTrip(req)
}

// newHTTPSClient returns a client with a transport of its own that speaks
// https only.
func newHTTPSClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: httpsOnly{next: httpx.NewTransport()}}
}
