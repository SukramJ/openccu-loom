// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package httpx

import (
	"errors"
	"net/url"
	"strings"
)

// WithoutURL reduces an error of a request to its reason, for a log line about
// a URL an operator configured. [url.Error] names the whole URL, whose user
// name, path and query can be credentials. The reason itself quotes what it
// could not use, for instance the address of a redirect, so it ends before the
// first quote.
func WithoutURL(err error) error {
	if uerr, ok := errors.AsType[*url.Error](err); ok {
		err = uerr.Err
	}
	reason, _, quoted := strings.Cut(err.Error(), `"`)
	if !quoted {
		return err
	}
	return errors.New(strings.TrimRight(reason, " (:"))
}
