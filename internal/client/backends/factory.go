// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package backends

import (
	"fmt"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// FactoryInput bundles the transports the factory can wire. The
// factory picks the right ones based on the interface's [Kind].
type FactoryInput struct {
	XMLRPC  Caller
	BINRPC  Caller
	JSONRPC Caller
}

// Factory returns the backend suited for iface. The Homegear variant is
// selected via [FactoryWithKind] — it cannot be derived from the interface
// ID alone (Homegear looks like a CCU interface to openccu-loom).
func Factory(iface hmenum.Interface, in FactoryInput) (Operations, error) {
	return FactoryWithKind(iface, KindFor(iface), in)
}

// FactoryWithKind constructs the backend for a known kind: the south-bound
// wiring takes the kind from the system's south profile.
func FactoryWithKind(iface hmenum.Interface, kind Kind, in FactoryInput) (Operations, error) {
	switch kind {
	case KindCCU:
		if in.XMLRPC == nil {
			return nil, fmt.Errorf("backends: %s requires XML-RPC caller", iface)
		}
		return NewCcuBackendForInterface(iface, in.XMLRPC, in.JSONRPC), nil
	case KindCUxD:
		if in.BINRPC == nil {
			return nil, fmt.Errorf("backends: %s requires BIN-RPC caller", iface)
		}
		return NewCuxdBackend(in.BINRPC), nil
	case KindHomegear:
		if in.XMLRPC == nil {
			return nil, fmt.Errorf("backends: %s requires XML-RPC caller", iface)
		}
		// Homegear is XML-RPC-only — JSON-RPC is not forwarded.
		return NewHomegearBackend(in.XMLRPC), nil
	case KindOpenCCULite:
		if in.XMLRPC == nil {
			return nil, fmt.Errorf("backends: %s requires XML-RPC caller", iface)
		}
		// The box has no JSON-RPC surface; in.JSONRPC is not forwarded.
		return NewLiteBackend(iface, in.XMLRPC), nil
	}
	return nil, fmt.Errorf("backends: no backend for %s", iface)
}
