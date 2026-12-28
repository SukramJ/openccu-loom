// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	matterbridge "thingfabric.dev/go-fabric/bridge"
	"thingfabric.dev/go-fabric/datatype"
	mattersetup "thingfabric.dev/go-fabric/secure/setup"
	"thingfabric.dev/go-fabric/secure/spake2"
	matterstore "thingfabric.dev/go-fabric/store"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/health"
)

// TestMatterCommissioningCredentialsKeepAConfiguredPasscode: a valid
// configured passcode and the iterations reach the node verbatim and count
// as configured; the salt is a random one of the PBKDF size, since the
// node draws its own for every window.
func TestMatterCommissioningCredentialsKeepAConfiguredPasscode(t *testing.T) {
	t.Parallel()
	cm := config.NorthMatterCommissioning{Passcode: 20202021, Iterations: 1000}
	passcode, salt, iterations, configured, err := matterCommissioningCredentials(cm, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("matterCommissioningCredentials: %v", err)
	}
	if passcode != 20202021 || iterations != 1000 || !configured {
		t.Fatalf("got passcode=%d iterations=%d configured=%v; want the configured values, configured", passcode, iterations, configured)
	}
	if len(salt) < spake2.PBKDFMinSaltSize || len(salt) > spake2.PBKDFMaxSaltSize {
		t.Fatalf("salt is %d bytes, want %d..%d", len(salt), spake2.PBKDFMinSaltSize, spake2.PBKDFMaxSaltSize)
	}
}

// TestMatterCommissioningCredentialsNameTheRetiredSalt: a configuration
// that still sets north.matter.commissioning.salt is named in the log at
// the bridge's build, and one without it is not.
func TestMatterCommissioningCredentialsNameTheRetiredSalt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		section string
		warn    bool
	}{
		{`{"passcode":20202021,"salt":"openccu-loom-dev0"}`, true},
		{`{"passcode":20202021}`, false},
	} {
		var cm config.NorthMatterCommissioning
		if err := json.Unmarshal([]byte(tc.section), &cm); err != nil {
			t.Fatalf("decode %s: %v", tc.section, err)
		}
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, nil))
		if _, _, _, _, err := matterCommissioningCredentials(cm, logger); err != nil {
			t.Fatalf("matterCommissioningCredentials: %v", err)
		}
		if got := strings.Contains(buf.String(), "matter.bridge.pase.salt_retired"); got != tc.warn {
			t.Errorf("section %s: salt_retired logged = %v, want %v (log: %s)", tc.section, got, tc.warn, buf.String())
		}
	}
}

// TestMatterCommissioningCredentialsSubstituteWhatTheFacadeRefuses: the
// facade will not build without a valid passcode and a salt of spake2's
// size, the daemon runs without a passcode — so a missing passcode becomes
// a random valid one that is NOT reported as configured.
func TestMatterCommissioningCredentialsSubstituteWhatTheFacadeRefuses(t *testing.T) {
	t.Parallel()
	cm := config.NorthMatterCommissioning{Passcode: 0, Iterations: 1000}
	passcode, salt, _, configured, err := matterCommissioningCredentials(cm, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("matterCommissioningCredentials: %v", err)
	}
	if configured {
		t.Fatal("passcode 0 was reported as configured")
	}
	if !mattersetup.IsValidSetupPIN(passcode) || passcode == 0 {
		t.Fatalf("substitute passcode %d is not a valid setup PIN", passcode)
	}
	if len(salt) < spake2.PBKDFMinSaltSize || len(salt) > spake2.PBKDFMaxSaltSize {
		t.Fatalf("substitute salt is %d bytes, want %d..%d", len(salt), spake2.PBKDFMinSaltSize, spake2.PBKDFMaxSaltSize)
	}
	// A trivially guessable passcode is invalid too, not merely unset.
	cm.Passcode = 11111111
	if _, _, _, configured, err = matterCommissioningCredentials(cm, slog.New(slog.DiscardHandler)); err != nil || configured {
		t.Fatalf("passcode 11111111: configured=%v err=%v; want not configured", configured, err)
	}
}

func TestMatterLocales(t *testing.T) {
	t.Parallel()
	if got := matterLocales("de"); len(got) != 2 || got[0] != "de-DE" || got[1] != "en-US" {
		t.Fatalf("matterLocales(de) = %v, want [de-DE en-US]", got)
	}
	if got := matterLocales("en"); len(got) != 1 || got[0] != "en-US" {
		t.Fatalf("matterLocales(en) = %v, want [en-US]", got)
	}
}

// TestMatterAttestationWithoutVendorMaterialIsTheFacadesTestChain: no
// configured DAC / PAI / CD leaves the facade to build the CSA test chain
// (a nil node.Attestation); the dev self-signed fallback is gone.
func TestMatterAttestationWithoutVendorMaterialIsTheFacadesTestChain(t *testing.T) {
	t.Parallel()
	got := matterAttestation(config.NorthMatter{VendorID: 0xFFF1, ProductID: 0x8000}, slog.New(slog.DiscardHandler))
	if got != nil {
		t.Fatalf("matterAttestation without vendor material = %+v, want nil (the CSA test chain)", got)
	}
}

// TestStartMatterBridgeHandsTheFacadeTheAssemblersGroupManager: the
// endpoints' Groups servers (the assembler's manager) and the facade's
// root GroupKeyManagement plus the bridge's group routing (node.Config.Groups)
// must be one manager — two over the same store diverge in memory and an
// AddGroup on an endpoint is not routed until the next load.
func TestStartMatterBridgeHandsTheFacadeTheAssemblersGroupManager(t *testing.T) {
	t.Parallel()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: "ccu-groups", Host: "127.0.0.1"}}
	reg := buildTestRegistry(t, "ccu-groups")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bundle, _ := startMatterBridge(ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Fatal("startMatterBridge returned nil")
	}
	t.Cleanup(bundle.stop)
	// The daemon supplies no manager, so the node builds the one the
	// assembler is handed; TestStartMatterBridgeMountsGroupsOnBridgedEndpoints
	// pins that an endpoint's AddGroup lands in it.
	if bundle.Node().Groups() == nil {
		t.Fatal("the facade runs on no group manager")
	}
	if bundle.Node().Aggregator() == nil {
		t.Fatal("the facade built no Aggregator although the daemon syncs its model into it")
	}
	// The session and subscription managers go-fabric-ui's sessions route
	// reads (GET /node/sessions) are the facade's own.
	if bundle.Node().Sessions() == nil || bundle.Node().Subscriptions() == nil {
		t.Fatal("the facade reports no session or subscription manager")
	}
}

// matterTestConfig is an enabled Matter configuration on an ephemeral
// port with the mDNS advertiser off, over one registered central.
func matterTestConfig(t *testing.T, central string) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.North.Matter.Enabled = true
	cfg.North.Matter.MDNSAdvertise = "noop"
	cfg.North.Matter.Listen = ":0"
	cfg.DataDir = t.TempDir()
	cfg.Centrals = []config.CentralConfig{{Name: central, Host: "127.0.0.1"}}
	// These tests commission the node as it starts; the default opens no
	// window (matter_window_while_unpaired_test.go).
	cfg.North.Matter.Commissioning.WindowWhileUnpaired = true
	return cfg
}

// basicInformationAttrUniqueID is the BasicInformation UniqueID attribute
// id (Matter core spec §11.1.5.13).
const basicInformationAttrUniqueID datatype.AttributeID = 0x0012

// servedUniqueID reads the UniqueID the running root endpoint serves.
func servedUniqueID(t *testing.T, b *matterBridgeBundle) string {
	t.Helper()
	v, ok := b.Node().Root().BasicInformation.MatterRead(context.Background(), basicInformationAttrUniqueID)
	if !ok {
		t.Fatal("root BasicInformation does not serve a UniqueID")
	}
	s, ok := v.(string)
	if !ok || s == "" {
		t.Fatalf("root BasicInformation UniqueID = %#v, want a non-empty string", v)
	}
	return s
}

// TestStartMatterBridgeKeepsServingWithABrokenAttestationChain: a
// configured chain that does not load leaves the bridge running for the
// controllers already paired — attestation is checked only while
// commissioning — but blocks new commissioning on the node itself: the
// uncommissioned node opens no window at Start, and opening one is refused
// with go-fabric's ErrCommissioningBlocked (the same gate refuses a paired
// controller's AdministratorCommissioning).
func TestStartMatterBridgeKeepsServingWithABrokenAttestationChain(t *testing.T) {
	t.Parallel()
	cfg := matterTestConfig(t, "ccu-attest-broken")
	cfg.North.Matter.Commissioning.Passcode = 20202021
	cfg.North.Matter.Attestation.DACPath = filepath.Join(t.TempDir(), "missing-dac.pem")
	reg := buildTestRegistry(t, "ccu-attest-broken")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bundle, _ := startMatterBridge(ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Fatal("startMatterBridge refused to start on an unloadable attestation chain, want it serving the paired controllers")
	}
	t.Cleanup(bundle.stop)
	if bundle.commissioningBlocked == nil {
		t.Fatal("bundle.commissioningBlocked is nil on an unloadable attestation chain, want the load error")
	}
	if bundle.Node().Window().Open {
		t.Error("the uncommissioned node opened its own window, want commissioning blocked")
	}
	if err := bundle.Node().OpenOwnWindow(ctx, 3*time.Minute); !errors.Is(err, matterbridge.ErrCommissioningBlocked) {
		t.Errorf("OpenOwnWindow err = %v, want ErrCommissioningBlocked", err)
	}
}

// TestStartMatterBridgeStartsWithoutAttestationConfig: the same setup with
// no attestation file configured starts on the facade's test chain.
func TestStartMatterBridgeStartsWithoutAttestationConfig(t *testing.T) {
	t.Parallel()
	cfg := matterTestConfig(t, "ccu-attest-none")
	reg := buildTestRegistry(t, "ccu-attest-none")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	bundle, _ := startMatterBridge(ctx, cfg, reg, openTestLoomDB(t), nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Fatal("startMatterBridge returned nil without an attestation configuration")
	}
	t.Cleanup(bundle.stop)
	// The negative control of the blocked case: without a block the
	// uncommissioned node opens its own window at Start.
	if !bundle.Node().Window().Open {
		t.Error("the uncommissioned node opened no window without an attestation configuration")
	}
}

// TestStartMatterBridgePinsUniqueIDAcrossARename: BasicInformation
// UniqueID has quality F, so a node_label edit between two boots over the
// same database must not re-identify the bridge.
func TestStartMatterBridgePinsUniqueIDAcrossARename(t *testing.T) {
	db := openTestLoomDB(t)
	reg := buildTestRegistry(t, "ccu-uid-rename")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	logger := slog.New(slog.DiscardHandler)

	cfg := matterTestConfig(t, "ccu-uid-rename")
	cfg.North.Matter.NodeLabel = "Bridge One"
	first, _ := startMatterBridge(ctx, cfg, reg, db, nil, health.NewTracker(), nil, logger, nil)
	if first == nil {
		t.Fatal("first startMatterBridge returned nil")
	}
	want := servedUniqueID(t, first)
	first.stop()

	cfg = matterTestConfig(t, "ccu-uid-rename")
	cfg.North.Matter.NodeLabel = "Bridge Two"
	// A daemon restart builds a fresh registry; the manifest of the first
	// one has already declared the readiness seam.
	second, _ := startMatterBridge(ctx, cfg, buildTestRegistry(t, "ccu-uid-rename"), db, nil, health.NewTracker(), nil, logger, nil)
	if second == nil {
		t.Fatal("second startMatterBridge returned nil")
	}
	t.Cleanup(second.stop)
	if got := servedUniqueID(t, second); got != want {
		t.Fatalf("UniqueID after a node_label rename = %q, want the pinned %q", got, want)
	}
}

// TestStartMatterBridgeRotatesUniqueIDsOnlyWhenAsked: dev_rotate_unique_ids
// reaches the node the daemon builds. A start with it serves a UniqueID other
// than the pinned one, and the next start without it serves the pinned value
// again, because a rotating boot neither reads nor writes the pin. Without
// the option the three starts serve one value, the negative control.
func TestStartMatterBridgeRotatesUniqueIDsOnlyWhenAsked(t *testing.T) {
	db := openTestLoomDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	logger := slog.New(slog.DiscardHandler)

	start := func(rotate bool) string {
		t.Helper()
		cfg := matterTestConfig(t, "ccu-uid-rotate")
		cfg.North.Matter.DevRotateUniqueIDs = rotate
		b, _ := startMatterBridge(ctx, cfg, buildTestRegistry(t, "ccu-uid-rotate"), db, nil, health.NewTracker(), nil, logger, nil)
		if b == nil {
			t.Fatalf("startMatterBridge (rotate=%v) returned nil", rotate)
		}
		defer b.stop()
		return servedUniqueID(t, b)
	}

	pinned := start(false)
	if rotated := start(true); rotated == pinned {
		t.Errorf("a start with dev_rotate_unique_ids served the pinned UniqueID %q: the option does not reach the node", pinned)
	}
	if again := start(false); again != pinned {
		t.Errorf("the start after a rotating one served %q, want the pinned %q", again, pinned)
	}
}

// TestStartMatterBridgeServesAUniqueIDTheDaemonPinnedBefore: a UniqueID
// stored under the facade's setting key by an earlier daemon release is
// served verbatim — the upgrade path keeps paired controllers' identity.
func TestStartMatterBridgeServesAUniqueIDTheDaemonPinnedBefore(t *testing.T) {
	const pinned = "0123456789ABCDEF0123456789ABCDEF"
	db := openTestLoomDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := matterstore.New(db).SetSetting(ctx, matterstore.SettingUniqueID, pinned); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	cfg := matterTestConfig(t, "ccu-uid-pinned")
	reg := buildTestRegistry(t, "ccu-uid-pinned")
	bundle, _ := startMatterBridge(ctx, cfg, reg, db, nil, health.NewTracker(), nil, slog.New(slog.DiscardHandler), nil)
	if bundle == nil {
		t.Fatal("startMatterBridge returned nil")
	}
	t.Cleanup(bundle.stop)
	if got := servedUniqueID(t, bundle); got != pinned {
		t.Fatalf("served UniqueID = %q, want the previously pinned %q", got, pinned)
	}
}
