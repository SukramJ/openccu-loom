// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package wiring_pins

import (
	"testing"

	"github.com/SukramJ/openccu-loom/tests/contract"
)

// TestPin_CcuBackend_SetScriptRunner_CalledInWiring pins that the CCU hub
// session (south_ccu_hub.go) calls SetScriptRunner on the CcuBackend after construction. Without this
// call, ReGa-backed operations (GetServiceMessages via ReGa,
// AcceptDeviceInInbox via ReGa, TriggerFirmwareUpdate via ReGa) return
// ErrUnsupported in production.
func TestPin_CcuBackend_SetScriptRunner_CalledInWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"ccuBackend", "SetScriptRunner",
	)
}

// TestPin_CcuBackend_SetHTTPTransport_CalledInWiring pins that
// the CCU hub session (south_ccu_hub.go) calls SetHTTPTransport on the CcuBackend after
// construction. Without this call, CreateBackupAndDownload and the group
// editor return ErrUnsupported in production because the base URL and
// session-ID provider are never wired. DownloadFirmware does not depend
// on it — it goes through JSON-RPC.
func TestPin_CcuBackend_SetHTTPTransport_CalledInWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"ccuBackend", "SetHTTPTransport",
	)
}

// TestPin_CcuBackend_SetCCUTimezone_CalledInWiring pins that the CCU hub
// session (south_ccu_hub.go) hands the CCU's own IANA zone to the backend after construction.
//
// Without this call the backend falls back to time.Local, and the
// communication-test timestamps the ReGa scripts return are offset-free
// CCU-local wall clock — so a daemon in a different zone than its CCU
// reports the completion instant wrong by the offset between them, with
// nothing failing. The effect of a wired zone is covered in
// internal/client/backends/ccu_comtest_timezone_test.go; what only a pin
// can catch is the wiring going away.
func TestPin_CcuBackend_SetCCUTimezone_CalledInWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"ccuBackend", "SetCCUTimezone",
	)
}

// TestPin_CcuBackend_SetRenameDeviceFn_WiredInCCUWiring pins that
// the CCU hub session (south_ccu_hub.go) wires the per-central rename hook via SetRenameDeviceFn.
// Without this call, device and channel renames only mutate the in-memory
// model and are lost on the next device reload — never reaching the CCU's
// Device.setName / Channel.setName JSON-RPC surface.
func TestPin_CcuBackend_SetRenameDeviceFn_WiredInCCUWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"unit", "SetRenameDeviceFn",
	)
}

// TestPin_CcuBackend_GetIseIDByAddress_UsedInCCUWiring pins that the rename
// hook resolves the ReGa ISE-ID before calling setName. Skipping the lookup
// would pass a raw wire address where the CCU expects a numeric ISE-ID.
func TestPin_CcuBackend_GetIseIDByAddress_UsedInCCUWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"renameBackend", "GetIseIDByAddress",
	)
}

// TestPin_CcuBackend_SetRenameDeviceBatchFn_WiredInCCUWiring pins that
// the CCU hub session (south_ccu_hub.go) wires the batched rename hook. Without it the central
// falls back to the per-address hook — correct, but every address makes
// the backend fetch the CCU's whole inventory again (the CCU exposes no
// address→ise-id method), so renaming a 13-channel device along with its
// channels costs 14 full Device.listAllDetail listings instead of one.
// The fallback keeps working, which is exactly why nothing else notices.
func TestPin_CcuBackend_SetRenameDeviceBatchFn_WiredInCCUWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"unit", "SetRenameDeviceBatchFn",
	)
}

// TestPin_CcuBackend_GetIseIDsByAddresses_UsedInCCUWiring pins that the
// batched hook resolves the whole rename set in one call. Resolving each
// address through the single lookup instead would leave the batch hook in
// place and give back none of what it exists for.
func TestPin_CcuBackend_GetIseIDsByAddresses_UsedInCCUWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/south_ccu_hub.go",
		"renameBackend", "GetIseIDsByAddresses",
	)
}

// TestPin_wireCUxDInterface_CalledInCCUWiring pins that ccu_wiring.go calls
// wireCUxDInterface for CUxD interfaces.  Removing this call would silently
// fall through to the XML-RPC path, violating the CUxD-must-use-BIN-RPC
// contract.
func TestPin_wireCUxDInterface_CalledInCCUWiring(t *testing.T) {
	contract.MustFindCallerInFile(
		t,
		"internal/central/adapter/ccu_wiring.go",
		"internal/central/adapter", "wireCUxDInterface",
	)
}

// TestPin_SetInstallModeHMIP_InCcuBackend pins that ccu_extended.go passes
// the JSON-RPC method name "Interface.setInstallModeHMIP" for HmIP-RF
// install-mode requests.  HmIP-RF requires this distinct method; falling back
// to the generic Interface.setInstallMode raises an IllegalArgumentException
// on the Java HMIPServer.
func TestPin_SetInstallModeHMIP_InCcuBackend(t *testing.T) {
	contract.MustFindStringLiteralInFile(
		t,
		"internal/client/backends/ccu_extended.go",
		"Interface.setInstallModeHMIP",
	)
}

// TestPin_FactoryInput_JSONRPCField_SetInCCUWiring pins that ccu_wiring.go
// sets the JSONRPC field of backends.FactoryInput.  If omitted, CCU backends
// silently fall back to XML-RPC-only mode, losing JSON-RPC-exclusive
// operations (e.g. install-mode via JSON-RPC).
func TestPin_FactoryInput_JSONRPCField_SetInCCUWiring(t *testing.T) {
	contract.MustFindStructLiteralField(
		t,
		"internal/central/adapter/ccu_wiring.go",
		"FactoryInput", "JSONRPC",
	)
}

// TestPin_ConfigureBackend_CalledInInterfaceWiring pins the link between the
// per-interface wiring and the CCU backend extras pinned above: wireInterface
// hands every freshly built backend to its hub session's transport strategy.
// Without this call the extras exist in south_ccu_hub.go and are never
// applied — every pin above stays green while none of them runs.
func TestPin_ConfigureBackend_CalledInInterfaceWiring(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"internal/central/adapter/ccu_wiring.go",
		"transports", "ConfigureBackend",
	)
}

// TestPin_ReliableCaller_BuiltInInterfaceWiring pins that every XML-RPC and
// BIN-RPC interface runs its calls through the go-hmrpc reliability stack,
// and that the stack carries the daemon's observers. Without the call the
// interface still works — unguarded: no breaker, no retry, no throttle,
// and no breaker event for connection recovery to react to.
func TestPin_ReliableCaller_BuiltInInterfaceWiring(t *testing.T) {
	for _, file := range []string{
		"internal/central/adapter/ccu_wiring.go",
		"internal/central/adapter/cuxd_wiring.go",
	} {
		contract.MustFindCallerInFile(t, file, "internal/central/adapter", "newReliableCaller")
		// The transport under the stack is marked, so the session recorder
		// leaves out reads that joined a call in flight.
		contract.MustFindCallerInFile(t, file, "internal/client", "MarkWire")
		// The client needs the handle for the breaker state it reports,
		// the manual reset and the call counters.
		contract.MustFindStructLiteralField(t, file, "client.Config", "Reliability")
	}
}
