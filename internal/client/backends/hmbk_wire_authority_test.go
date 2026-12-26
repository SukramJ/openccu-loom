// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
)

// TestHmBkGetLinksRequestsFirmwareDefaultFlagWord pins the flag word both
// XML-RPC backends send with `getLinks`.
//
// The value is 0, which the firmware documents as the default and which
// selects the LEAST detail: no link paramsets, no channel descriptions
// (OpenCCU-Base src/rfd/XmlRpcMethods.cpp:370-377). Bit 0 is GL_FLAG_GROUP —
// fold a key pair partner's links into the same result — not a metadata
// toggle (OpenCCU-Base src/libhsscomm/LogicalInstance.h:33). The five fields
// this decoder reads are delivered under flags=0 regardless, so raising any
// bit here buys nothing and bit 0 in particular would duplicate rows the
// per-channel caller already collects.
func TestHmBkGetLinksRequestsFirmwareDefaultFlagWord(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		call func(Caller) error
	}{
		{"ccu", func(c Caller) error {
			_, err := NewCcuBackend(c, nil).GetLinks(context.Background(), "0001ABCD:1")
			return err
		}},
		{"homegear", func(c Caller) error {
			_, err := NewHomegearBackend(c).GetLinks(context.Background(), "0001ABCD:1")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := &fakeCaller{reply: []any{}}
			if err := tc.call(x); err != nil {
				t.Fatalf("GetLinks: %v", err)
			}
			method, args, ok := loadArgs(x)
			if !ok || method != "getLinks" {
				t.Fatalf("method=%q, want getLinks", method)
			}
			if len(args) != 2 {
				t.Fatalf("args=%v, want 2 (address, flags)", args)
			}
			if args[1] != 0 {
				t.Fatalf("getLinks flag word = %v, want 0 (the firmware default); "+
					"bit 0 is GL_FLAG_GROUP, not a metadata toggle", args[1])
			}
		})
	}
}

// TestHmBkCreateSystemVariableEnumJoinsValueListWithSemicolon pins the wire
// separator of the SysVar.createEnum value list on the shipping path.
//
// The parameter key is `valList` and the ReGa side splits it on ";", so the
// separator is a wire contract, not a formatting choice. The only test that
// covered it lived on a transport-level copy that no daemon reaches.
func TestHmBkCreateSystemVariableEnumJoinsValueListWithSemicolon(t *testing.T) {
	t.Parallel()
	x := &fakeCaller{reply: true}
	b := NewCcuBackend(nil, x)

	if _, err := b.CreateSystemVariableEnum(
		context.Background(), "Mode", []string{"Off", "Auto", "Boost"},
	); err != nil {
		t.Fatalf("CreateSystemVariableEnum: %v", err)
	}

	method, args, ok := loadArgs(x)
	if !ok || method != "SysVar.createEnum" {
		t.Fatalf("method=%q, want SysVar.createEnum", method)
	}
	if len(args) != 1 {
		t.Fatalf("args=%v, want a single params map", args)
	}
	params, ok := args[0].(map[string]any)
	if !ok {
		t.Fatalf("params type %T, want map[string]any", args[0])
	}
	got, ok := params["valList"].(string)
	if !ok {
		t.Fatalf("valList missing or not a string: %#v", params)
	}
	if got != "Off;Auto;Boost" {
		t.Fatalf("valList = %q, want %q (semicolon-separated, read back by "+
			"splitting on \";\")", got, "Off;Auto;Boost")
	}
	if strings.Contains(got, ", ") {
		t.Fatalf("valList = %q contains a comma separator", got)
	}
}

// TestHmBkGetAllDeviceDataKeyGrammarIsUniform pins the output grammar of
// [CcuBackend.GetAllDeviceData]: channelAddress → parameter → value, which is
// the contract its caller documents.
//
// The ReGa branch used to return the script's flat, still-escaped DP name as
// the outer key with a single literal "value" sub-key, which did not match the
// documented contract. Without a ScriptRunner the method is unsupported: the
// CCU's JSON-RPC method table has no bulk-value call.
func TestHmBkGetAllDeviceDataKeyGrammarIsUniform(t *testing.T) {
	t.Parallel()

	want := map[string]map[string]any{
		"00021BE9957782:4": {"LEVEL": 0.5},
		"0001ABCD:1":       {"STATE": true},
	}

	t.Run("rega", func(t *testing.T) {
		t.Parallel()
		// Both colon forms on purpose: the script UriEncodes the key, and
		// which characters that escapes is not stated by any source here.
		r := &fakeScriptRunner{rawJSON: `{
			"HmIP-RF.00021BE9957782%3A4.LEVEL": 0.5,
			"HmIP-RF.0001ABCD:1.STATE": true
		}`}
		b := NewCcuBackend(nil, nil)
		b.SetScriptRunner(r)

		got, err := b.GetAllDeviceData(context.Background())
		if err != nil {
			t.Fatalf("GetAllDeviceData: %v", err)
		}
		hmBkAssertDeviceData(t, got, want)
	})

	t.Run("without a script runner", func(t *testing.T) {
		t.Parallel()
		b := NewCcuBackend(nil, &fakeCaller{})
		if _, err := b.GetAllDeviceData(context.Background()); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("GetAllDeviceData without ScriptRunner: err = %v, want ErrUnsupported", err)
		}
	})
}

// hmBkAssertDeviceData compares a GetAllDeviceData result against the expected
// channelAddress → parameter → value shape.
func hmBkAssertDeviceData(t *testing.T, got, want map[string]map[string]any) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d channels %v, want %d %v", len(got), hmBkKeys(got), len(want), hmBkKeys(want))
	}
	for channel, params := range want {
		gotParams, ok := got[channel]
		if !ok {
			t.Fatalf("no entry for channel %q; keys are %v — the outer key must be the "+
				"channel address, not the script's flat data-point name", channel, hmBkKeys(got))
		}
		for name, value := range params {
			if gotParams[name] != value {
				t.Fatalf("channel %q parameter %q = %#v, want %#v (inner map: %#v)",
					channel, name, gotParams[name], value, gotParams)
			}
		}
	}
}

func hmBkKeys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
