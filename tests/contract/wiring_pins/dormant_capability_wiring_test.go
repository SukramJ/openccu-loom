// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"testing"

	"github.com/SukramJ/openccu-loom/tests/contract"
)

// This file guards against the "implemented-but-never-wired" bug class:
// a capability gate / setter / probe whose type, interface, and unit tests
// all exist, yet whose production call site is missing — so the feature
// silently never engages. The archetype was the Matter ACL gate, where
// CheckACL + the IM gates existed but the dispatcher's ACL source was never
// attached, leaving every stored ACL entry unenforced. Several more of the
// same shape were found in the same sweep (connectivity reconcile probe,
// ping-pong PONG correlation, BridgedDevice reachability, CASE-fabric and
// failsafe hooks, MQTT origin version).
//
// Each pin asserts the production call exists in the file that is supposed to
// make it, and that the daemon can reach it. A green unit test for the
// capability is NOT enough — these pins fail the build the moment the wiring
// is deleted, even though the capability keeps passing its own tests. When a
// wiring site is intentionally moved, update the pin to the new file; when a
// capability is intentionally retired, delete its pin in the same change that
// removes the wiring.
//
// What a pin here can and cannot establish is worth stating plainly, because
// the gap has been exploited once already. contract.MustFindMethodCall reads
// source: it rejects a call that sits in a function literal nothing runs and,
// for a whole `main` package, a call in a function the composition root never
// reaches — but it cannot tell whether the branch around the call is taken,
// and it cannot see the effect. A capability whose absence is a security
// problem therefore also gets an effect assertion through the composition
// root; the Matter ACL gate's lives in
// cmd/openccu-loom/daemon_matter_acl_wiring_test.go and asserts that an
// authorised subject is served and an unauthorised one is refused.

// --- Matter ACL gate (the archetype) ---

// TestPin_ConnectivityProbe_WiredInHubWiring pins that the hub wiring installs
// the Interface.listInterfaces probe as the Reconciler's Connect source.
// reconcileConnectivity needs BOTH the Connectivity cache (already seeded) AND
// this probe; with the probe nil the slow-cadence connectivity-drift sync
// short-circuits and never fires.
func TestPin_ConnectivityProbe_WiredInHubWiring(t *testing.T) {
	contract.MustFindCallerInFile(t,
		"internal/central/adapter/hub_wiring.go",
		"internal/central/adapter", "NewJSONRPCConnectivityProbe")
}

// --- D2: callback liveness stamp ---

// TestPin_NotifyCallback_WiredInCallbackHandler pins that the inbound callback
// handler stamps the per-client callback-liveness timestamp for every event.
// Without this call the client's state payload never reports a last
// callback. The behavioural guard lives in
// internal/central/adapter/callback_handlers_liveness_test.go.
func TestPin_NotifyCallback_WiredInCallbackHandler(t *testing.T) {
	contract.MustFindMethodCall(t,
		"internal/central/adapter/callback_handlers.go",
		"Client", "NotifyCallback")
}

// --- D3: BridgedDevice reachability ---

// TestPin_SetReachable_WiredInDaemon pins that the daemon forwards CCU
// device-availability transitions to the bridged devices the reconciler
// holds. Without it every bridged endpoint keeps the reachability it was
// bound with and a dead CCU device still shows online in Apple/Google Home.
func TestPin_SetReachable_WiredInDaemon(t *testing.T) {
	contract.MustFindMethodCall(t,
		"cmd/openccu-loom",
		"reconciler", "SetReachable")
}

// --- D4: stale CASE session teardown on NOC rotation ---

// TestPin_SetOriginVersion_WiredInDaemon pins that the daemon stamps the build
// version onto the MQTT Discovery origin block. Without it HA shows the bridge
// origin sw_version as its zero default.
func TestPin_SetOriginVersion_WiredInDaemon(t *testing.T) {
	contract.MustFindCallerInFile(t,
		"cmd/openccu-loom",
		"internal/north/mqtt", "SetOriginVersion")
}

// --- Periodic client-data refresh ---

// TestPin_SetLoadAndRefreshFn_WiredInCCUWiring pins that the southbound wiring
// installs the data-point reload handler via wireLoadAndRefresh. Without it the
// registered central.refresh_client_data scheduler job (default 5 min) fails
// every tick with "LoadAndRefreshDataPointData not wired" and the
// push-event-first reconciliation safety net — the periodic
// fetch-all-device-data sweep — never runs. The call lives in load_refresh.go's
// wireLoadAndRefresh, invoked from the gated per-central southbound bring-up.
func TestPin_SetLoadAndRefreshFn_WiredInCCUWiring(t *testing.T) {
	contract.MustFindMethodCall(t,
		"internal/central/adapter/load_refresh.go",
		"unit", "SetLoadAndRefreshFn")
}
