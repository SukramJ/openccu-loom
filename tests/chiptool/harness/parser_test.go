// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

package harness

import "testing"

// chip-tool's stage lines (connectedhomeip
// examples/chip-tool/commands/pairing/PairingCommand.cpp).
// The surrounding log decoration (timestamp, pid, module tag) is irrelevant
// to the predicates, which match on the phrase alone -- so the fixtures
// carry a representative prefix rather than a pinned one.
const (
	lineSecurePairing = "[1788628785.724] [5822:5824] [CTL] Secure Pairing Success\n" +
		"[1788628785.724] [5822:5824] [CTL] CASE establishment successful\n"
	linePairing = "[1788628770.101] [5822:5824] [CTL] Pairing Success\n" +
		"[1788628770.101] [5822:5824] [CTL] PASE establishment successful\n"
	lineCommissioned = "[1788628790.900] [5822:5824] [CTL] Device commissioning completed with success\n"

	// The controller prints this for a finished attempt whatever its
	// outcome: connectedhomeip src/controller/CHIPDeviceController.cpp
	// (SendCommissioningCompleteCallbacks) puts "success" or the error
	// string into the same line. It marks completion, not success.
	lineControllerComplete = "[1788628790.901] [5822:5824] [CTL] Commissioning complete for node ID 0x0000000000001234: " +
		"src/lib/address_resolve/AddressResolve_DefaultImpl.cpp:124: CHIP Error 0x00000032: Timeout\n"
)

// TestPairingSuccessRequiresCommissioningComplete pins what counts as a
// commissioned bridge. chip-tool prints "Pairing Success" when PASE alone has
// finished, and the controller prints "Commissioning complete for node ID
// …" for a failed attempt as readily as a successful one. A predicate that
// accepted either would report a green suite for a bridge that never reached
// an operational session, the defect the chip-tool suite is there to catch.
func TestPairingSuccessRequiresCommissioningComplete(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"empty", "", false},
		{"pase only", linePairing, false},
		{"through CASE but not commissioned", linePairing + lineSecurePairing, false},
		{
			// PASE and CASE both fine, the fabric installed, then operational
			// discovery times out.
			name: "controller completion line reporting a failure",
			out:  linePairing + lineSecurePairing + lineControllerComplete,
			want: false,
		},
		{"fully commissioned", linePairing + lineSecurePairing + lineCommissioned, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := PairingSuccess(tc.out); got != tc.want {
				t.Errorf("PairingSuccess() = %v, want %v\nstage: %s\ninput:\n%s",
					got, tc.want, HandshakeStage(tc.out), tc.out)
			}
		})
	}
}

// TestPASEEstablishedIsNotConfusedByTheCASELine pins the substring trap.
// "Pairing Success" is a substring of "Secure Pairing Success", so matching
// on it cannot tell the PASE stage from the CASE stage. Both predicates key
// on the companion lines instead, which share no prefix.
func TestPASEEstablishedIsNotConfusedByTheCASELine(t *testing.T) {
	t.Parallel()

	if PASEEstablished(lineSecurePairing) {
		t.Error("PASEEstablished() matched the CASE stage lines alone — " +
			"the predicate is keying on a substring shared with \"Secure Pairing Success\"")
	}
	if !PASEEstablished(linePairing) {
		t.Error("PASEEstablished() did not match a completed PASE handshake")
	}
	if !PASEEstablished(linePairing + lineSecurePairing + lineCommissioned) {
		t.Error("PASEEstablished() did not match a full commissioning, which passes through PASE")
	}
}

// TestHandshakeStageNamesTheFurthestStage keeps the diagnostic honest: a
// failure message that names the wrong stage sends the next reader to the
// wrong subsystem.
func TestHandshakeStageNamesTheFurthestStage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		want string
	}{
		{"nothing", "", "PASE not established"},
		{"pase only", linePairing, "PASE established, CASE not reached"},
		{"through CASE", linePairing + lineSecurePairing, "CASE established, commissioning did not complete"},
		{"full", linePairing + lineSecurePairing + lineCommissioned, "commissioning complete"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HandshakeStage(tc.out); got != tc.want {
				t.Errorf("HandshakeStage() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPairingFailedMarkers covers the negative-path predicate the
// wrong-passcode test leans on.
func TestPairingFailedMarkers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		out  string
		want bool
	}{
		{"clean run", linePairing + lineCommissioned, false},
		{"pairing failure", "[CTL] Pairing Failure: src/…: CHIP Error 0x00000003\n", true},
		{"bare error code", "[CTL] Error: 0x00000032\n", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := PairingFailed(tc.out); got != tc.want {
				t.Errorf("PairingFailed() = %v, want %v\ninput:\n%s", got, tc.want, tc.out)
			}
		})
	}
}

// The event and list fixtures below are built from the format strings in the
// connectedhomeip sources named at the parser functions, not from a recorded
// run.

func TestEventReceivedTellsTheReportFromTheRequest(t *testing.T) {
	t.Parallel()
	const (
		request = "[1788628785.724] [5822:5824] [CTL] Sending SubscribeEvent to:\n" +
			"[1788628785.724] [5822:5824] [TOO] \tcluster 0x0000_003B, event: 0x0000_0001, endpoint 5\n"
		report = "[1788628786.100] [5822:5824] [TOO] Endpoint: 5 Cluster: 0x0000_003B Event 0x0000_0001\n" +
			"[1788628786.100] [5822:5824] [TOO]   Event number: 7\n" +
			"[1788628786.100] [5822:5824] [TOO]   InitialPress: {\n" +
			"[1788628786.100] [5822:5824] [TOO]     NewPosition: 1\n"
	)
	if EventReceived(request, 5, 0x003B, 1) {
		t.Error("the logged request counts as a received event")
	}
	if !EventReceived(request+report, 5, 0x003B, 1) {
		t.Error("the received event is not recognised")
	}
	if EventReceived(request+report, 6, 0x003B, 1) {
		t.Error("an event of endpoint 5 counts for endpoint 6")
	}
	if EventReceived(request+report, 5, 0x003B, 2) {
		t.Error("event 1 counts as event 2")
	}
}

func TestAttestationVerified(t *testing.T) {
	t.Parallel()
	const (
		stage = "[1.0] [1:2] [CTL] Performing next commissioning step 'AttestationVerification'\n"
		ok    = "[1.0] [1:2] [CTL] Successfully validated 'Attestation Information' command received from the device.\n"
		bad   = "[1.0] [1:2] [CTL] Failed in verifying 'Attestation Information' command received from the device: err 101 (x)\n"
	)
	if AttestationVerified(stage + lineCommissioned) {
		t.Error("the stage name alone counts as a verdict")
	}
	if AttestationVerified(stage + bad + lineCommissioned) {
		t.Error("a failed verification counts as verified")
	}
	if !AttestationVerified(stage + ok + lineCommissioned) {
		t.Error("a successful verification is not recognised")
	}
}

func TestAttributeParsersReadListLengthNullAndBool(t *testing.T) {
	t.Parallel()
	const out = "[1.0] [1:2] [TOO]   NOCs: 0 entries\n" +
		"[1.0] [1:2] [TOO]   ACL: 2 entries\n" +
		"[1.0] [1:2] [TOO]   AdminFabricIndex: null\n" +
		"[1.0] [1:2] [TOO]   Reachable: TRUE\n"
	if n, ok := FindAttrUint(out, "NOCs"); !ok || n != 0 {
		t.Errorf("NOCs = %d, %t; want 0, true", n, ok)
	}
	if n, ok := FindAttrUint(out, "ACL"); !ok || n != 2 {
		t.Errorf("ACL = %d, %t; want 2, true", n, ok)
	}
	if v, ok := FindAttrString(out, "AdminFabricIndex"); !ok || v != "null" {
		t.Errorf("AdminFabricIndex = %q, %t; want null, true", v, ok)
	}
	if v, ok := FindAttrBool(out, "Reachable"); !ok || !v {
		t.Errorf("Reachable = %t, %t; want true, true", v, ok)
	}
}
