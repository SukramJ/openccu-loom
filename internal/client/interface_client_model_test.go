// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Tests for the InterfaceClient.Model property.

package client

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

func newModelClient(t *testing.T, kind backends.Kind) *InterfaceClient {
	t.Helper()
	c, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "test-central",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
		BackendKind: kind,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ---------------------------------------------------------------------------
// Model
// ---------------------------------------------------------------------------

func TestModelCCU(t *testing.T) {
	c := newModelClient(t, backends.KindCCU)
	if got := c.Model(); got != "ccu" {
		t.Errorf("Model() for KindCCU = %q; want %q", got, "ccu")
	}
}

func TestModelHomegear(t *testing.T) {
	c := newModelClient(t, backends.KindHomegear)
	if got := c.Model(); got != "homegear" {
		t.Errorf("Model() for KindHomegear = %q; want %q", got, "homegear")
	}
}

func TestModelCUxD(t *testing.T) {
	c := newModelClient(t, backends.KindCUxD)
	if got := c.Model(); got != "cuxd" {
		t.Errorf("Model() for KindCUxD = %q; want %q", got, "cuxd")
	}
}

func TestModelDefaultsToKindCCUWhenBackendKindNotSet(t *testing.T) {
	c, err := New(Config{
		Supervision: testSupervision{},
		CentralName: "test-central",
		Interface:   hmenum.InterfaceHmIPRF,
		Caller:      CallerFunc(func(context.Context, string, []any) (any, error) { return nil, nil }),
	})
	if err != nil {
		t.Fatal(err)
	}
	// The zero value of backends.Kind is KindCCU (iota = 0), so Model()
	// should return "ccu" when BackendKind is left unset.
	if got := c.Model(); got != "ccu" {
		t.Errorf("Model() for zero-value BackendKind = %q; want %q", got, "ccu")
	}
}
