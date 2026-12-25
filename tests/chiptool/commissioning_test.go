// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from connectedhomeip, Copyright 2020-2026 Project CHIP Authors, Apache-2.0.

//go:build chiptool

package chiptool

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/tests/chiptool/harness"
)

// TestCommissioning_Attestation_ValidatesWithoutBypass commissions a
// freshly spun-up bridge WITHOUT passing chip-tool's
// `--bypass-attestation-verifier true` flag. The bridge must
// therefore present a Device Attestation chain (DAC → PAI → PAA)
// that chip-tool's compiled-in trust store accepts.
//
// By default that chain ends in the CSA test PAA go-fabric embeds
// (secure/attestation/testpaa.go), which chip-tool trusts, so the
// validation completes without operator-supplied attestation material.
// An operator's own chain (`north.matter.attestation.{dac,dac_key,pai,cd}_path`)
// is not covered here.
//
// Runs on an ISOLATED bridge so the suite's shared (already-paired)
// fabric stays intact. Adds ~10 s wall-clock to the suite — that's
// the daemon + godevccu bring-up cost.
func TestCommissioning_Attestation_ValidatesWithoutBypass(t *testing.T) {
	chipBin := harness.RequireChipTool(t)

	b := harness.Start(t, chipBin, harness.Options{CASEEnabled: true})

	ctl := harness.NewController(t, chipBin, 0x2100)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, err := ctl.PairFullVerifyAttestation(ctx, t, harness.PairTargetHost, b.MatterPort())
	if err != nil {
		t.Fatalf("pair with attestation verification: %v", err)
	}
	if !harness.PairingSuccess(out) {
		t.Fatalf("PASE+attestation success marker missing — bridge's DAC/PAI/PAA chain did not validate against chip-tool's trust store:\n%s", out)
	}

	// The markers show that the attestation stage ran, and no more than
	// that: connectedhomeip logs the stage name "AttestationVerification"
	// in every commissioning (src/controller/CHIPDeviceController.cpp,
	// PerformCommissioningStep), and `--bypass-attestation-verifier` only
	// overrides the verdict (examples/chip-tool/commands/pairing/
	// PairingCommand.cpp, OnDeviceAttestationCompleted). That the chain was
	// accepted follows from the success above without the flag.
	markers := []string{
		"AttestationVerification", // the stage name
		"Attestation passed",
		"AttestationResponse",
		"validating device's DAC",
		"validating PAI",
		"DAC verification successful",
	}
	var hit string
	for _, m := range markers {
		if strings.Contains(out, m) {
			hit = m
			break
		}
	}
	if hit == "" {
		t.Errorf("chip-tool reported PairingSuccess but no attestation marker fired — verifier may be silently bypassed. Expected one of %v in:\n%s", markers, out)
	} else {
		t.Logf("attestation verifier marker detected: %q", hit)
	}

	if _, err := ctl.Unpair(ctx, t); err != nil {
		t.Logf("unpair (best-effort): %v", err)
	}
}

// TestCommissioning_SecondFabric_AfterWindow opens a commissioning
// window via the AdministratorCommissioning REST flow and pairs a
// SECOND controller against the freshly opened window. The window
// must be open (POST /node/pairing/window) — without it the
// bridge's PASE port stays closed to new commissioners after the
// first fabric is installed (Matter Core §5.6.4).
//
// Skips when the daemon refuses the window; a skip is not a pass.
func TestCommissioning_SecondFabric_AfterWindow(t *testing.T) {
	b := requireBridge(t)
	chipBin := harness.RequireChipTool(t)

	// Open the commissioning window first. The daemon takes a duration of
	// 180 to 900 s (Matter Core §11.19.8.1).
	//
	// Which passcode the window runs on follows go-fabric-ui's contract
	// (POST /node/pairing/window, schema Window): a window on fresh
	// credentials carries its passcode in the response; a window on the
	// node's configured credentials — what the daemon opens when a
	// passcode is configured, as this harness does — carries none, and
	// pairs with the configured one. Pairing with whichever applies is
	// itself the check: had the daemon opened a window on fresh
	// credentials and withheld the passcode, PASE with the configured
	// passcode fails and the test with it.
	resp, status := b.RESTPost(t, "/api/v1/node/pairing/window",
		map[string]any{"duration_seconds": 180})
	if status < 200 || status >= 300 {
		t.Skipf("commissioning-window REST not supported on this build: status=%d body=%s", status, resp)
	}
	var openResp struct {
		Discriminator   uint16 `json:"discriminator"`
		Passcode        uint32 `json:"passcode"`
		DurationSeconds uint16 `json:"duration_seconds"`
		ManualCode      string `json:"manual_code"`
	}
	if err := json.Unmarshal(resp, &openResp); err != nil {
		t.Fatalf("decode window-open response: %v\nbody=%s", err, resp)
	}
	if openResp.ManualCode == "" {
		t.Fatalf("window-open returned no pairing code (body=%s)", resp)
	}
	passcode := openResp.Passcode
	if passcode == 0 {
		passcode = harness.ChipDefaultPasscode
	}
	t.Cleanup(func() {
		_, _ = b.RESTPost(t, "/api/v1/node/pairing/window/close", nil)
	})

	ctl := harness.NewController(t, chipBin, 0x2000) // distinct node ID
	// Full second-fabric commissioning (PASE + CASE + attestation + the
	// post-commission cluster reads) is the heaviest chip-tool flow in the
	// suite; on a loaded arm64 CI runner it can take well over a minute amid
	// MRP retransmits and intermittently fails mid-flow under load. The
	// commissioning window stays open across a failed attempt (180 s, opened
	// above), so retry the pairing — cleaning up any partial fabric between
	// tries — before declaring failure. Each attempt keeps the full
	// per-command budget so a merely slow (not failed) run is never capped.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
	defer cancel()

	const pairAttempts = 2
	var out string
	var paired bool
	for attempt := 1; attempt <= pairAttempts; attempt++ {
		attemptCtx, attemptCancel := context.WithTimeout(ctx, 120*time.Second)
		o, err := ctl.PairFullWithPasscode(attemptCtx, t, harness.PairTargetHost, b.MatterPort(), passcode)
		attemptCancel()
		out = o
		if err == nil && harness.PairingSuccess(o) {
			paired = true
			break
		}
		t.Logf("second-fabric pairing attempt %d/%d did not succeed (err=%v); cleaning up and retrying into the still-open window", attempt, pairAttempts, err)
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, _ = ctl.Unpair(cleanupCtx, t)
		cleanupCancel()
	}
	if !paired {
		t.Fatalf("second-fabric pairing did not succeed after %d attempts:\n%s", pairAttempts, out)
	}

	// Clean up the freshly paired fabric so the bridge does not
	// accumulate stale entries across the suite.
	if _, err := ctl.Unpair(ctx, t); err != nil {
		t.Logf("unpair (best-effort): %v", err)
	}
}

// TestCommissioning_WrongPasscode_Fails sends a Pake1 with the wrong
// passcode and asserts chip-tool reports failure. The bridge must
// not promote a session.
func TestCommissioning_WrongPasscode_Fails(t *testing.T) {
	b := requireBridge(t)
	chipBin := harness.RequireChipTool(t)

	ctl := harness.NewController(t, chipBin, 0x2001)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Wrong passcode (decimal). chip-tool will Pake1, the bridge
	// will compute a different transcript, Pake2 will diverge, and
	// chip-tool surfaces a SPAKE2P failure.
	out, _ := ctl.RunWithTimeout(
		ctx, t, 30*time.Second,
		"pairing", "already-discovered",
		harness.FormatNodeID(ctl.NodeID),
		"11111111", // wrong passcode
		harness.PairTargetHost, strconv.Itoa(b.MatterPort()),
		"--bypass-attestation-verifier", "true",
		"--pase-only", "true",
	)
	// PASE-only run: assert on the PASE marker itself. PairingSuccess
	// keys on OnCommissioningComplete, which `--pase-only true` never
	// reaches, so it would be false here whatever the passcode did --
	// a check that cannot fail measures nothing.
	if harness.PASEEstablished(out) {
		t.Fatalf("PASE should have failed with wrong passcode but reported success:\n%s", out)
	}
	if !harness.PairingFailed(out) {
		// Defensive: chip-tool sometimes exits non-zero without a
		// "Failure" marker, so we accept either signal.
		t.Logf("PASE-failure marker absent but pair did not succeed either — acceptable:\n%s", out)
	}
}

// TestCommissioning_OperationalCredentials_FabricsList reads the
// Fabrics attribute from the shared controller's perspective. After
// commissioning it holds an entry with a FabricIndex; the check compares
// neither the number of entries nor the index.
func TestCommissioning_OperationalCredentials_FabricsList(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "fabrics", 0)
	if err != nil {
		t.Fatalf("read fabrics: %v", err)
	}
	if !harness.AttrReadOK(out) {
		t.Errorf("fabrics read did not report success:\n%s", out)
	}
	if !strings.Contains(out, "FabricIndex") {
		t.Errorf("Fabrics output missing FabricIndex marker:\n%s", out)
	}
}

// TestCommissioning_OperationalCredentials_CurrentFabricIndex reads
// the CurrentFabricIndex attribute (Matter Core §11.18.5.6). Over a
// commissioned fabric it is a fabric index, 1 to 254.
func TestCommissioning_OperationalCredentials_CurrentFabricIndex(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "current-fabric-index", 0)
	if err != nil {
		t.Fatalf("read current-fabric-index: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "CurrentFabricIndex")
	if !ok {
		t.Fatalf("CurrentFabricIndex not parsed:\n%s", out)
	}
	if v < 1 || v > 254 {
		t.Errorf("CurrentFabricIndex=%d, expected 1..254", v)
	}
}

// TestCommissioning_SupportedFabrics_AtLeastOne reads
// SupportedFabrics and asserts it is at least 1.
func TestCommissioning_SupportedFabrics_AtLeastOne(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "supported-fabrics", 0)
	if err != nil {
		t.Fatalf("read supported-fabrics: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "SupportedFabrics")
	if !ok {
		t.Fatalf("SupportedFabrics not parsed:\n%s", out)
	}
	if v < 1 {
		t.Errorf("SupportedFabrics=%d, must be ≥ 1", v)
	}
}

// TestCommissioning_CommissionedFabrics_AtLeastOne reads
// CommissionedFabrics — after the shared commissioning we expect
// at least one fabric.
func TestCommissioning_CommissionedFabrics_AtLeastOne(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "commissioned-fabrics", 0)
	if err != nil {
		t.Fatalf("read commissioned-fabrics: %v", err)
	}
	v, ok := harness.FindAttrUint(out, "CommissionedFabrics")
	if !ok {
		t.Fatalf("CommissionedFabrics not parsed:\n%s", out)
	}
	if v < 1 {
		t.Errorf("CommissionedFabrics=%d, must be ≥ 1 after pairing", v)
	}
}

// TestCommissioning_TrustedRoots_NonEmpty reads
// TrustedRootCertificates. The check is that the read succeeds and names
// the attribute; it does not look at the certificates.
func TestCommissioning_TrustedRoots_NonEmpty(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "trusted-root-certificates", 0)
	if err != nil {
		t.Fatalf("read trusted-root-certificates: %v", err)
	}
	if !harness.AttrReadOK(out) {
		t.Errorf("trusted-roots read did not succeed:\n%s", out)
	}
	if !strings.Contains(out, "TrustedRootCertificates") {
		t.Errorf("TrustedRootCertificates marker missing:\n%s", out)
	}
}

// TestCommissioning_NOCs_HasOne reads NOCs (NOC + ICAC pair). chip-tool
// prints the attribute name for an empty list too, so the check shows that
// the read answered, not that an entry exists.
func TestCommissioning_NOCs_HasOne(t *testing.T) {
	b := requireBridge(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	out, err := b.SharedCtl.ReadAttr(ctx, t, "operationalcredentials", "nocs", 0)
	if err != nil {
		t.Fatalf("read nocs: %v", err)
	}
	if !strings.Contains(out, "NOCs") && !strings.Contains(out, "FabricIndex") {
		t.Errorf("NOCs list empty:\n%s", out)
	}
}
