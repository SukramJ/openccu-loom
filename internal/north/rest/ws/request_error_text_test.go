// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// A failed request to the CCU reaches the client by its reason; the address
// of the request stays out of the text.
func TestACommandErrorLeavesTheRequestAddressOut(t *testing.T) {
	t.Parallel()
	failure := fmt.Errorf("groups: %w", &url.Error{
		Op: "Get", URL: "http://192.0.2.1/pages?sid=example", Err: errors.New("connection refused"),
	})
	for name, returned := range map[string]error{
		"raw":     failure,
		"wrapped": commandErr(CommandErrorInternal, "groups.types: ", failure),
	} {
		r := NewRouter()
		r.Register("groups.types", func(context.Context, json.RawMessage) (any, error) { return nil, returned })
		res := r.Dispatch(t.Context(), "groups.types", nil)
		if res.Error == nil {
			t.Fatalf("%s: no error", name)
		}
		if strings.Contains(res.Error.Message, "sid") || strings.Contains(res.Error.Message, "192.0.2.1") {
			t.Errorf("%s: message names the address: %q", name, res.Error.Message)
		}
		if !strings.Contains(res.Error.Message, "connection refused") {
			t.Errorf("%s: message lost the reason: %q", name, res.Error.Message)
		}
	}
}
