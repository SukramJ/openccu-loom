// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"testing"

	"github.com/SukramJ/openccu-loom/tests/contract"
)

// TestPin_AddOnStopHook_CalledInDaemon pins that daemon.go registers at
// least one AddOnStopHook on a Unit.  Stop hooks are the only
// mechanism for graceful CCU teardown (unsubscribe, close connections);
// losing them leaves the CCU with orphaned callbacks after a restart. This
// is a method call on a *central.Unit value, so it is pinned by receiver +
// method name, not by package function. The receiver parameter is named
// "u" throughout the composition root with no more specific alternative;
// the distinctive method name keeps the match meaningful.
func TestPin_AddOnStopHook_CalledInDaemon(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"cmd/openccu-loom",
		"u", "AddOnStopHook",
	)
}

// TestPin_CallbackReceiver_Started pins that the daemon stands up the
// shared callback receiver. That it binds the BIN-RPC listener as well as
// the XML-RPC one — without it CUxD, which speaks BIN-RPC exclusively,
// receives no push callback — is pinned by its effect in
// cmd/openccu-loom (TestCallbackReceiverBindsBothListeners).
func TestPin_CallbackReceiver_Started(t *testing.T) {
	contract.MustFindCallerInFile(
		t,
		"cmd/openccu-loom",
		"", "wireCallbackReceiver",
	)
}

// TestPin_CallbackReceiver_WiredToDeps pins that the daemon sets
// CallbackReceiver on WireDeps so every central registers its XML-RPC route
// and every CUxD interface its BIN-RPC route on the shared receiver.
func TestPin_CallbackReceiver_WiredToDeps(t *testing.T) {
	contract.MustFindStructLiteralField(
		t,
		"cmd/openccu-loom",
		"WireDeps", "CallbackReceiver",
	)
}

// TestPin_CallbackObserverFor_WiredToDeps pins that the daemon hands the
// per-central callback metrics to WireDeps. The adapter attaches the
// observer to every route it registers (pinned by its effect in
// TestCentralCallbackRouteReportsToTheCentralsObserver); without the field
// the central's rpc_server diagnostics stay at zero.
func TestPin_CallbackObserverFor_WiredToDeps(t *testing.T) {
	contract.MustFindStructLiteralField(
		t,
		"cmd/openccu-loom",
		"WireDeps", "CallbackObserverFor",
	)
}

// TestPin_NewMqttCollector_CalledInDaemon pins that daemon.go constructs the
// MQTT metrics collector via NewMqttCollector.  Without this call the MQTT
// supervisor never receives a collector and all per-topic publish metrics are
// silently dropped.
func TestPin_NewMqttCollector_CalledInDaemon(t *testing.T) {
	contract.MustFindCallerInFile(
		t,
		"cmd/openccu-loom",
		"internal/metrics", "NewMqttCollector",
	)
}

// TestPin_SetCollector_CalledInDaemon pins that daemon.go hands the
// mqttCollector to the MQTT supervisor via SetCollector.  The two-step
// pattern (construct then wire) is intentional; this pin ensures neither
// step is accidentally dropped. This is a method call on the mqttSupervisor
// field, so it is pinned by receiver + method name, not by package function.
func TestPin_SetCollector_CalledInDaemon(t *testing.T) {
	contract.MustFindMethodCall(
		t,
		"cmd/openccu-loom",
		"mqttSup", "SetCollector",
	)
}
