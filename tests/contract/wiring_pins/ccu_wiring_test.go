// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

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

// TestPin_CUxDRunsOnBINRPCInCCUWiring pins that a CCU central's connection
// reaches CUxD over BIN-RPC: the interface is handed over under the CCU's
// xmlrpc_bin:// notation and called through the BIN-RPC caller. Losing
// either would put CUxD on the XML-RPC path, violating the
// CUxD-must-use-BIN-RPC contract.
func TestPin_CUxDRunsOnBINRPCInCCUWiring(t *testing.T) {
	contract.MustFindStringLiteralInFile(
		t,
		"internal/central/adapter/ccu_connection.go",
		"xmlrpc_bin://",
	)
	contract.MustFindStructLiteralField(
		t,
		"internal/central/adapter/ccu_connection.go",
		"binrpcCaller", "client",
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

// TestPin_FactoryInput_JSONRPCField_SetInCCUWiring pins that both bring-up
// paths set the JSONRPC field of backends.FactoryInput.  If omitted, CCU
// backends silently fall back to XML-RPC-only mode, losing
// JSON-RPC-exclusive operations (e.g. install-mode via JSON-RPC).
func TestPin_FactoryInput_JSONRPCField_SetInCCUWiring(t *testing.T) {
	contract.MustFindStructLiteralField(t, "internal/central/adapter/ccu_connection.go", "FactoryInput", "JSONRPC")
}

// TestPin_ConfigureBackend_CalledInInterfaceWiring pins the link between the
// per-interface wiring and the CCU backend extras pinned above: the
// generation's wireInterface hands every freshly built backend to its hub session's transport strategy.
// Without this call the extras exist in south_ccu_hub.go and are never
// applied — every pin above stays green while none of them runs.
func TestPin_ConfigureBackend_CalledInInterfaceWiring(t *testing.T) {
	contract.MustFindMethodCall(t, "internal/central/adapter/ccu_connection.go", "transports", "ConfigureBackend")
}

// TestPin_ReliableCaller_BuiltInInterfaceWiring pins that every interface
// client reads the breaker and the call counters from the central's
// connection, which runs every interface call through go-hmrpc's
// reliability stack, and that the connection's observer chain marks the
// wire calls for the session recorder.
func TestPin_ReliableCaller_BuiltInInterfaceWiring(t *testing.T) {
	const conn = "internal/central/adapter/ccu_connection.go"
	contract.MustFindStructLiteralField(t, conn, "client.Config", "Supervision")
	contract.MustFindCallerInFile(t, conn, "internal/client", "WireMarkObserver")
}
