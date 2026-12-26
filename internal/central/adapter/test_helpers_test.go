// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central"
	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// newTestInterfaceClient builds a minimal InterfaceClient for unit tests.
func newTestInterfaceClient(t *testing.T, centralName, iface string) *clientpkg.InterfaceClient {
	t.Helper()
	ic, err := clientpkg.New(clientpkg.Config{
		Supervision: testSupervision{},
		CentralName: centralName,
		Interface:   hmenum.Interface(iface),
		Caller: clientpkg.CallerFunc(func(_ context.Context, _ string, _ []any) (any, error) {
			return nil, nil
		}),
	})
	if err != nil {
		t.Fatalf("clientpkg.New: %v", err)
	}
	return ic
}

// newTestCentralNamed builds a Unit with a custom name.
func newTestCentralNamed(t *testing.T, name string) *central.Unit {
	t.Helper()
	c, err := central.New(central.Config{Name: name})
	if err != nil {
		t.Fatalf("central.New: %v", err)
	}
	return c
}
