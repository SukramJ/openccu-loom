// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/central/adapter"
)

// TestWSLinkQuery_ListLinks_DomainError_ReturnsError exercises the error path
// of wsLinkQuery.ListLinks where the domain.ListLinks call fails.
// We use a real LinksDomain with an empty central registry so lookupDevice fails.
func TestWSLinkQuery_ListLinks_DomainError_ReturnsError(t *testing.T) {
	t.Parallel()
	// Create a LinksDomain with a registry that has no devices.
	// ListLinks will fail at lookupDevice because the device is not registered.
	reg := buildTestRegistry(t, "ccu-01")
	domain := adapter.NewLinksDomain(reg, nil, nil)

	q := &wsLinkQuery{domain: domain, registry: reg}
	_, err := q.ListLinks(context.Background(), "NOSUCHDEV:0")
	// Expect error because the device is not found.
	if err == nil {
		t.Fatal("expected error when device not found in ListLinks, got nil")
	}
}

// TestWSLinkQuery_LinkableChannels_DeviceNotFound_ReturnsError exercises the
// device-not-found error path of wsLinkQuery.LinkableChannels where the loop
// over registered centrals finds no device matching the address.
func TestWSLinkQuery_LinkableChannels_DeviceNotFound_ReturnsError(t *testing.T) {
	t.Parallel()
	reg := buildTestRegistry(t, "ccu-01") // has no devices
	domain := adapter.NewLinksDomain(reg, nil, nil)

	q := &wsLinkQuery{domain: domain, registry: reg}
	_, err := q.LinkableChannels(context.Background(), "NOSUCHDEV:0")
	if err == nil {
		t.Fatal("expected error when device not found in LinkableChannels, got nil")
	}
}
