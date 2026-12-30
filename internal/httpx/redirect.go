// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package httpx

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirects bounds the redirects within one origin.
const maxRedirects = 5

// StayOnOrigin returns a copy of c that follows a redirect only to the scheme,
// host and port it called. It is for a client that has a session id or a login
// in hand: [net/http] would send the address with the session along as Referer
// and repeat the body of a 307 or 308 wherever the answer points.
func StayOnOrigin(c *http.Client) *http.Client {
	own := *c
	own.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !sameOrigin(req.URL, via[0].URL) {
			return fmt.Errorf("redirect to another address refused: %s://%s", req.URL.Scheme, req.URL.Host)
		}
		if len(via) > maxRedirects {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &own
}

// WithoutRedirects returns a copy of c that takes a redirect for the answer.
// It is for a client that delivers something: after a 301, 302 or 303
// [net/http] asks for the new address without the body, and whatever answers
// there would pass for the receipt.
func WithoutRedirects(c *http.Client) *http.Client {
	own := *c
	own.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &own
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// port returns the port of u, also when it is the default one and left out.
func port(u *url.URL) string {
	switch p := u.Port(); {
	case p != "":
		return p
	case u.Scheme == "https":
		return "443"
	default:
		return "80"
	}
}
