// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/configui"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// unencodableParamsetWriter rejects every write the way the south-bound
// transports do when a string parameter carries a rune ISO-8859-1 cannot
// represent.
type unencodableParamsetWriter struct{}

func (unencodableParamsetWriter) PutParamset(
	_ context.Context, _ configui.SessionKey, _ map[string]any,
) (*interfaces.ParamsetWriteReport, error) {
	return nil, fmt.Errorf("parameter %q: %w", "NAME", hmerr.ErrUnencodableString)
}

// TestParamsetPutUnencodableStringReturnsTypedCode pins that an
// unencodable-string rejection reaches the client as its own structured
// code rather than as a generic internal error, so the SPA can point at
// the offending field instead of showing a backend failure.
func TestParamsetPutUnencodableStringReturnsTypedCode(t *testing.T) {
	r := NewRouter()
	RegisterExtendedCommands(r, ExtendedCommandsConfig{Paramsets: unencodableParamsetWriter{}})

	raw, _ := json.Marshal(map[string]any{
		"channel_address": "ABC0001:1",
		"paramset_key":    "MASTER",
		"values":          map[string]any{"NAME": "Küche ✓"},
	})
	res := r.Dispatch(opCtx(), "paramset.put", raw)
	if res.Error == nil {
		t.Fatal("expected an error for an unencodable string, got nil")
	}
	if res.Error.Code != CommandErrorUnencodableString {
		t.Fatalf("error code = %q, want %q (message: %s)",
			res.Error.Code, CommandErrorUnencodableString, res.Error.Message)
	}
}

// TestUnencodableStringKeepsItsCodeThroughTheErrorWrappers pins that the two
// helpers handlers wrap domain failures with keep the typed code, so
// commands such as links.add do not report an internal error. The ordinary
// failure is the negative control.
func TestUnencodableStringKeepsItsCodeThroughTheErrorWrappers(t *testing.T) {
	refused := fmt.Errorf("encode call: %w", hmerr.ErrUnencodableString)
	if got := commandErr(CommandErrorInternal, "add_link: ", refused).Code; got != CommandErrorUnencodableString {
		t.Errorf("commandErr code = %q, want %q", got, CommandErrorUnencodableString)
	}
	if got := wrapDomainError("rename", refused).Code; got != CommandErrorUnencodableString {
		t.Errorf("wrapDomainError code = %q, want %q", got, CommandErrorUnencodableString)
	}
	overtaken := fmt.Errorf("setValue: %w", hmerr.ErrSuperseded)
	if got := wrapDomainError("set_value", overtaken).Code; got != CommandErrorSuperseded {
		t.Errorf("superseded write: code = %q, want %q", got, CommandErrorSuperseded)
	}
	ordinary := errors.New("CCU refused")
	if got := commandErr(CommandErrorInternal, "add_link: ", ordinary).Code; got != CommandErrorInternal {
		t.Errorf("ordinary failure: code = %q, want %q", got, CommandErrorInternal)
	}
}
