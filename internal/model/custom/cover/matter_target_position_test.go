// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from matter.js, Copyright 2022-2026 Matter.js Authors, Apache-2.0.

package cover

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"

	windowcoveringspec "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/datatype"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// TestParityCover_TargetPositionLiftPresent verifies that TargetPositionLift
// (0x000B) is listed in MatterDescribe().Attributes for Cover and Blind. The
// garage projects as ClosureControl, which has no lift axis.
// For Blind, TargetPositionTilt (0x000C) must also be present.
// Conformance LF & PA_LF / TL & PA_TL requires these given the advertised
// FeatureMaps.
func TestParityCover_TargetPositionLiftPresent(t *testing.T) {
	t.Parallel()

	// matterAttrs extracts the advertised attribute list from a cluster
	// server's description.
	matterAttrs := func(t *testing.T, srv interfaces.MatterClusterServer) []datatype.AttributeID {
		t.Helper()
		return srv.MatterDescribe().Attributes
	}

	t.Run("Cover", func(t *testing.T) {
		t.Parallel()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		attrs := matterAttrs(t, matterServers(t, c)[0])
		if !slices.Contains(attrs, windowcoveringspec.AttrTargetPositionLiftPercent100ths) {
			t.Errorf("Cover MatterDescribe().Attributes missing 0x%04X (TargetPositionLiftPercent100ths); got %v",
				windowcoveringspec.AttrTargetPositionLiftPercent100ths, attrs)
		}
	})

	t.Run("Blind_Lift", func(t *testing.T) {
		t.Parallel()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		attrs := matterAttrs(t, matterServers(t, b)[0])
		if !slices.Contains(attrs, windowcoveringspec.AttrTargetPositionLiftPercent100ths) {
			t.Errorf("Blind MatterDescribe().Attributes missing 0x%04X (TargetPositionLiftPercent100ths); got %v",
				windowcoveringspec.AttrTargetPositionLiftPercent100ths, attrs)
		}
	})

	t.Run("Blind_Tilt", func(t *testing.T) {
		t.Parallel()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		attrs := matterAttrs(t, matterServers(t, b)[0])
		if !slices.Contains(attrs, windowcoveringspec.AttrTargetPositionTiltPercent100ths) {
			t.Errorf("Blind MatterDescribe().Attributes missing 0x%04X (TargetPositionTiltPercent100ths); got %v",
				windowcoveringspec.AttrTargetPositionTiltPercent100ths, attrs)
		}
	})
}

// TestParityCover_TargetPositionMirrors_Current verifies that
// TargetPositionLiftPercent100ths (0x000B) returns the same encoded value as
// CurrentPositionLiftPercent100ths (0x000E) for Cover and Blind.
// HM devices converge target == current at rest; this is the spec-compliant
// degenerate case.
func TestParityCover_TargetPositionMirrors_Current(t *testing.T) {
	t.Parallel()

	t.Run("Cover", func(t *testing.T) {
		t.Parallel()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		c.OnLevel(0.7)
		srv := matterServers(t, c)[0]

		current, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		if !ok || current == nil {
			t.Fatalf("CurrentPositionLift read = (%v, %v)", current, ok)
		}
		target, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if !ok || target == nil {
			t.Fatalf("TargetPositionLift read = (%v, %v)", target, ok)
		}
		if current.(uint16) != target.(uint16) {
			t.Errorf("Cover: target=%d != current=%d; expected mirror", target.(uint16), current.(uint16))
		}
	})

	t.Run("Blind_Lift", func(t *testing.T) {
		t.Parallel()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		b.OnLevel(0.4)
		srv := matterServers(t, b)[0]

		current, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		if !ok || current == nil {
			t.Fatalf("Blind CurrentPositionLift read = (%v, %v)", current, ok)
		}
		target, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if !ok || target == nil {
			t.Fatalf("Blind TargetPositionLift read = (%v, %v)", target, ok)
		}
		if current.(uint16) != target.(uint16) {
			t.Errorf("Blind lift: target=%d != current=%d; expected mirror", target.(uint16), current.(uint16))
		}
	})

	t.Run("Blind_Tilt", func(t *testing.T) {
		t.Parallel()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		b.level2.OnEvent(0.6)
		srv := matterServers(t, b)[0]

		current, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionTiltPercent100ths)
		if !ok || current == nil {
			t.Fatalf("Blind CurrentPositionTilt read = (%v, %v)", current, ok)
		}
		target, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths)
		if !ok || target == nil {
			t.Fatalf("Blind TargetPositionTilt read = (%v, %v)", target, ok)
		}
		if current.(uint16) != target.(uint16) {
			t.Errorf("Blind tilt: target=%d != current=%d; expected mirror", target.(uint16), current.(uint16))
		}
	})
}

// failingWriter fails every SetValue call. Used to verify the
// accepted-before-written contract: the commanded target stays stored
// even when the deferred CCU write later fails — matter.js
// goToLiftPercentage sets the target and returns while the movement
// runs as a detached worker (WindowCoveringServer.ts:574-589, :379-383),
// so a device-side failure never unwinds the acknowledged command.
type failingWriter struct{}

var errFailingWriterWrite = errors.New("cover: simulated write failure")

func (failingWriter) SetValue(context.Context, string, hmenum.Parameter, any, hmenum.CommandPriority) error {
	return errFailingWriterWrite
}

// TestCoverTargetPosition_GoToLiftPercentage_TracksIndependentlyOfCurrent
// is the behavioural core: TargetPositionLiftPercent100ths (0x000B) is
// the commanded destination the server stores before it calls the
// Mover, distinct from CurrentPositionLiftPercent100ths (0x000E) — the
// position the CCU confirmed (WindowCoveringServer.ts:578 sets the
// target on GoToLiftPercentage; :142 is the mirror-when-unset default).
//
// The server learns the position only from confirmed LEVEL reports: the
// optimistic value Cover.SetPosition applies to the data point
// (generic/datapoint.go sendAndObserve) stays the data point's, so right
// after the deferred write Current still reads the last confirmed value
// and Target the commanded one. A mid-motion echo with a different value
// moves Current and leaves the commanded Target alone — only a new
// command, StopMotion or the stop the CCU reports changes it.
func TestCoverTargetPosition_GoToLiftPercentage_TracksIndependentlyOfCurrent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		c.OnLevel(0.4) // CCU-confirmed baseline: HM 0.4 → Matter 6000.
		srv := matterServers(t, c)[0]

		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths); !ok || v.(uint16) != 6000 {
			t.Fatalf("baseline TargetPositionLift = (%v, %v), want (6000, true) — must mirror current", v, ok)
		}

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage(3000): %v", err)
		}
		target, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if !ok || target.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift after GoToLift = (%v, %v), want (3000, true)", target, ok)
		}
		// The deferred CCU write is optimistic on the data point only;
		// the server's Current waits for the CCU's confirmation.
		settleGoToWrites()
		current, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		if !ok || current.(uint16) != 6000 {
			t.Fatalf("CurrentPositionLift after deferred GoToLift write = (%v, %v), want (6000, true) (last confirmed)", current, ok)
		}

		// A CCU-confirmed echo (mid-motion telemetry) moves Current but
		// must not touch the stored Matter target while the command is
		// in effect.
		c.OnLevel(0.55) // HM 0.55 → Matter 4500, distinct from the 3000 target.
		current2, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		if !ok || current2.(uint16) != 4500 {
			t.Fatalf("CurrentPositionLift after mismatching echo = (%v, %v), want (4500, true)", current2, ok)
		}
		target2, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if !ok || target2.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift after mismatching echo = (%v, %v), want (3000, true) — the command is still in effect", target2, ok)
		}
		if current2.(uint16) == target2.(uint16) {
			t.Fatalf("expected Current(%d) != Target(%d) after the mismatching echo", current2, target2)
		}
	})
}

// TestCoverTargetPosition_UpOrOpenAndDownOrClose_SetExtremes verifies
// UpOrOpen sets the lift target fully open (0) and DownOrClose sets it
// fully closed (10000) — WindowCoveringServer.ts:522 / :546.
func TestCoverTargetPosition_UpOrOpenAndDownOrClose_SetExtremes(t *testing.T) {
	t.Parallel()
	c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
	c.OnLevel(0.4)
	srv := matterServers(t, c)[0]

	if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdUpOrOpen, nil); err != nil {
		t.Fatalf("UpOrOpen: %v", err)
	}
	if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths); !ok || v.(uint16) != 0 {
		t.Fatalf("TargetPositionLift after UpOrOpen = (%v, %v), want (0, true)", v, ok)
	}

	if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdDownOrClose, nil); err != nil {
		t.Fatalf("DownOrClose: %v", err)
	}
	if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths); !ok || v.(uint16) != 10000 {
		t.Fatalf("TargetPositionLift after DownOrClose = (%v, %v), want (10000, true)", v, ok)
	}
}

// TestCoverTargetPosition_StopMotionClearsTarget verifies StopMotion snaps
// TargetPositionLiftPercent100ths back to mirroring CurrentPosition
// (WindowCoveringServer.ts:490-493 handleStopMovement), both when the
// cover actually supports the STOP action and when [Cover.Stop] is a
// silent no-op (Capabilities.SupportsStop == false) — the server clears
// the stored target as soon as Stop returns a nil error, regardless of
// whether a wire write actually happened.
func TestCoverTargetPosition_StopMotionClearsTarget(t *testing.T) {
	t.Parallel()

	t.Run("SupportsStop", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			defer drainOptimisticRollbacks()
			w := &stubWriter{}
			c, _, _ := newRig(t, "HmIP-BROLL:3", w, custom.CoverCapabilities{SupportsStop: true})
			c.OnLevel(0.4)
			srv := matterServers(t, c)[0]
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
				t.Fatalf("GoToLift: %v", err)
			}
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdStopMotion, nil); err != nil {
				t.Fatalf("StopMotion: %v", err)
			}
			if w.last != true {
				t.Fatalf("STOP parameter not written, last=%v", w.last)
			}
			current, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
			target, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
			if current.(uint16) != target.(uint16) {
				t.Fatalf("after Stop: current=%v target=%v, want equal (mirror)", current, target)
			}
		})
	})

	t.Run("NoSupportsStop_SilentNoOpStillClears", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			defer drainOptimisticRollbacks()
			w := &stubWriter{}
			c, _, _ := newRig(t, "HmIP-BROLL:3", w, custom.CoverCapabilities{}) // SupportsStop defaults false
			c.OnLevel(0.4)
			srv := matterServers(t, c)[0]
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
				t.Fatalf("GoToLift: %v", err)
			}
			wireAfterGoToLift := w.last
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdStopMotion, nil); err != nil {
				t.Fatalf("StopMotion: %v", err)
			}
			// Cover.Stop is a no-op without SupportsStop — no new wire write.
			if w.last != wireAfterGoToLift {
				t.Fatalf("STOP unexpectedly reached the wire: last=%v, want unchanged %v", w.last, wireAfterGoToLift)
			}
			current, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
			target, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
			if current.(uint16) != target.(uint16) {
				t.Fatalf("after silent Stop: current=%v target=%v, want equal (mirror) — clear() still ran", current, target)
			}
		})
	})
}

// TestCoverTargetPosition_DeferredWriteFailureKeepsCommandedTarget pins
// the accepted-before-written contract on the failure path: the
// GoToLiftPercentage invoke succeeds and stores the commanded target
// immediately; when the deferred CCU write later fails it is only
// logged — CurrentPosition stays untouched and the mismatch surfaces
// through the normal value-event echo. Mirrors matter.js, where
// goToLiftPercentage sets the target and returns while the movement
// runs as a detached worker (WindowCoveringServer.ts:574-589, :379-383).
func TestCoverTargetPosition_DeferredWriteFailureKeepsCommandedTarget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		c, _, _ := newRig(t, "HmIP-BROLL:3", failingWriter{}, custom.CoverCapabilities{})
		c.OnLevel(0.4)
		srv := matterServers(t, c)[0]

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("MatterInvoke err=%v, want acceptance before the deferred write", err)
		}
		settleGoToWrites() // deferred write fails and is logged

		current, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		if !ok || current.(uint16) != 6000 {
			t.Fatalf("CurrentPositionLift after failed deferred write = (%v, %v), want (6000, true) — unchanged", current, ok)
		}
		target, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if !ok || target.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift after failed deferred write = (%v, %v), want (3000, true) — commanded value kept", target, ok)
		}
	})
}

// TestBlindTargetPosition_GoToLiftAndTilt_TrackAxesIndependently is the
// clearest demonstration of the fix: [Blind.SetPosition] / [Blind.SetTilt]
// write LEVEL/LEVEL_2 through [Blind.sendCombined], which never touches
// the underlying data points' optimistic-write machinery. So unlike plain
// Cover, a Blind's CurrentPosition genuinely stays put the instant a
// GoTo*Percentage invoke returns — Target and Current diverge without any
// extra CCU echo required.
func TestBlindTargetPosition_GoToLiftAndTilt_TrackAxesIndependently(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		b.OnLevel(0.4)        // Matter lift 6000.
		b.level2.OnEvent(0.6) // Matter tilt 4000.
		srv := matterServers(t, b)[0]

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage: %v", err)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths); !ok || v.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift = (%v, %v), want (3000, true)", v, ok)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths); !ok || v.(uint16) != 6000 {
			t.Fatalf("CurrentPositionLift = (%v, %v), want (6000, true) — sendCombined does not update LEVEL", v, ok)
		}
		// Tilt axis is untouched by a lift-only command.
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths); !ok || v.(uint16) != 4000 {
			t.Fatalf("TargetPositionTilt = (%v, %v), want (4000, true) — still mirroring current", v, ok)
		}

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToTiltPercentage, windowcoveringspec.GoToTiltPercentageRequest{TiltPercent100thsValue: 2500}); err != nil {
			t.Fatalf("GoToTiltPercentage: %v", err)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths); !ok || v.(uint16) != 2500 {
			t.Fatalf("TargetPositionTilt = (%v, %v), want (2500, true)", v, ok)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionTiltPercent100ths); !ok || v.(uint16) != 4000 {
			t.Fatalf("CurrentPositionTilt = (%v, %v), want (4000, true) — unchanged", v, ok)
		}
		// The earlier lift target must survive an unrelated tilt command.
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths); !ok || v.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift after GoToTilt = (%v, %v), want (3000, true) — unaffected", v, ok)
		}
	})
}

// TestBlindTargetPosition_UpOrOpenAndDownOrClose_SetBothAxes verifies
// UpOrOpen / DownOrClose set BOTH the lift and tilt targets in lockstep —
// WindowCoveringServer.ts:522-525 / :546-549.
func TestBlindTargetPosition_UpOrOpenAndDownOrClose_SetBothAxes(t *testing.T) {
	t.Parallel()
	b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
	b.OnLevel(0.4)
	b.level2.OnEvent(0.6)
	srv := matterServers(t, b)[0]

	if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdUpOrOpen, nil); err != nil {
		t.Fatalf("UpOrOpen: %v", err)
	}
	lift, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
	tilt, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths)
	if lift.(uint16) != 0 || tilt.(uint16) != 0 {
		t.Fatalf("after UpOrOpen: lift=%v tilt=%v, want both 0", lift, tilt)
	}

	if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdDownOrClose, nil); err != nil {
		t.Fatalf("DownOrClose: %v", err)
	}
	lift, _ = srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
	tilt, _ = srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths)
	if lift.(uint16) != 10000 || tilt.(uint16) != 10000 {
		t.Fatalf("after DownOrClose: lift=%v tilt=%v, want both 10000", lift, tilt)
	}
}

// TestBlindTargetPosition_StopMotionClearsBothAxes verifies StopMotion
// snaps both the lift and tilt targets back to mirroring their respective
// Current attributes (WindowCoveringServer.ts:490-493).
func TestBlindTargetPosition_StopMotionClearsBothAxes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true, SupportsStop: true}, BlindKindHM)
		b.OnLevel(0.4)
		b.level2.OnEvent(0.6)
		srv := matterServers(t, b)[0]

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage: %v", err)
		}
		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToTiltPercentage, windowcoveringspec.GoToTiltPercentageRequest{TiltPercent100thsValue: 2500}); err != nil {
			t.Fatalf("GoToTiltPercentage: %v", err)
		}
		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdStopMotion, nil); err != nil {
			t.Fatalf("StopMotion: %v", err)
		}

		liftCur, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionLiftPercent100ths)
		liftTgt, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
		if liftCur.(uint16) != liftTgt.(uint16) {
			t.Fatalf("after Stop: lift current=%v target=%v, want equal (mirror)", liftCur, liftTgt)
		}
		tiltCur, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrCurrentPositionTiltPercent100ths)
		tiltTgt, _ := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths)
		if tiltCur.(uint16) != tiltTgt.(uint16) {
			t.Fatalf("after Stop: tilt current=%v target=%v, want equal (mirror)", tiltCur, tiltTgt)
		}
	})
}

// --- Inferred target on externally initiated movement ---

// readTargetLift is a small assertion helper for the inferred-target
// tests below.
func readTargetLift(t *testing.T, srv interfaces.MatterClusterServer) any {
	t.Helper()
	v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
	if !ok {
		t.Fatal("TargetPositionLift not readable")
	}
	return v
}

// newDirectionRig builds a channel carrying LEVEL plus a motion
// parameter (DIRECTION or ACTIVITY_STATE, selected by dirParam, with the
// matching VALUE_LIST) and constructs a Cover against it, matching the
// production assembly path where [resolveDirectionDP] picks up the
// channel's motion sensor.
func newDirectionRig(t *testing.T, dirParam hmenum.Parameter, caps custom.CoverCapabilities) (*Cover, *generic.Sensor[int32], *generic.Float) {
	t.Helper()
	const address = "ABC0001:1"
	d := device.New(device.Config{InterfaceID: "HmIP-RF", Address: "ABC0001"})
	ch := d.AddChannel(address, 1, "BLIND", hmenum.ParamsetKeyValues)
	level := generic.NewFloat(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(hmenum.ParameterLevel),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeFloat,
			Operations: hmenum.OperationsRead | hmenum.OperationsWrite | hmenum.OperationsEvent,
		},
		Writer: &stubWriter{},
	})
	ch.Put(level)
	valueList := []string{"NONE", "UP", "DOWN", "UNDEFINED"}
	if dirParam == hmenum.ParameterActivityState {
		valueList = []string{"UNKNOWN", "UP", "DOWN", "STABLE"}
	}
	dir := generic.NewIntegerSensor(generic.Spec{
		Key: hmtypes.DataPointKey{
			ChannelAddress: address,
			ParamsetKey:    hmenum.ParamsetKeyValues,
			Parameter:      string(dirParam),
		},
		Descriptor: hmproto.ParameterData{
			Type:       hmenum.ParameterTypeEnum,
			Operations: hmenum.OperationsRead | hmenum.OperationsEvent,
			ValueList:  valueList,
		},
	})
	ch.Put(dir)
	c := New(Config{Channel: ch, Writer: &stubWriter{}, Capabilities: caps})
	return c, dir, level
}

// TestCoverInferredTarget_ExternalMovementOverridesStaleTarget: when the
// CCU reports motion opposite to (or past) the last commanded target —
// wall button, CCU program — the reported TargetPositionLift is the
// direction limit, not the stale commanded destination. Apple Home
// derives the motion arrow from target-vs-current, so the stale target
// renders the wrong arrow. No matter.js equivalent exists: its
// WindowCoveringServer derives OperationalStatus FROM the target
// (WindowCoveringServer.ts:271-281) because a native device's movement
// always starts with a target write; the inference here is
// bridge-domain behaviour for externally moved covers.
func TestCoverInferredTarget_ExternalMovementOverridesStaleTarget(t *testing.T) {
	t.Parallel()

	t.Run("OpeningAgainstCloseCommand", func(t *testing.T) {
		t.Parallel()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		srv := matterServers(t, c)[0]
		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdDownOrClose, nil); err != nil {
			t.Fatalf("DownOrClose: %v", err)
		}
		c.OnLevel(0.5) // CCU echo: cover halfway, Matter 5000.
		c.OnDirection(DirectionUp)

		if v := readTargetLift(t, srv); v.(uint16) != 0 {
			t.Fatalf("TargetPositionLift while externally opening = %v, want 0 (stale close target overridden)", v)
		}
	})

	t.Run("ClosingAgainstOpenCommand", func(t *testing.T) {
		t.Parallel()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		srv := matterServers(t, c)[0]
		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdUpOrOpen, nil); err != nil {
			t.Fatalf("UpOrOpen: %v", err)
		}
		c.OnLevel(0.5)
		c.OnDirection(DirectionDown)

		if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
			t.Fatalf("TargetPositionLift while externally closing = %v, want 10000 (stale open target overridden)", v)
		}
	})
}

// TestCoverInferredTarget_CommandedTargetAheadPreserved: a commanded
// target that lies strictly ahead of the current position in the
// observed movement direction is the motion's genuine destination and
// must survive the inference.
func TestCoverInferredTarget_CommandedTargetAheadPreserved(t *testing.T) {
	t.Parallel()

	t.Run("Opening", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			defer drainOptimisticRollbacks()
			c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
			srv := matterServers(t, c)[0]
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
				t.Fatalf("GoToLiftPercentage: %v", err)
			}
			c.OnLevel(0.2) // CCU echo: Matter 8000 — commanded 3000 is ahead when opening.
			c.OnDirection(DirectionUp)

			if v := readTargetLift(t, srv); v.(uint16) != 3000 {
				t.Fatalf("TargetPositionLift = %v, want 3000 (ahead of current 8000 while opening)", v)
			}
		})
	})

	t.Run("Closing", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			defer drainOptimisticRollbacks()
			c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
			srv := matterServers(t, c)[0]
			if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 8000}); err != nil {
				t.Fatalf("GoToLiftPercentage: %v", err)
			}
			c.OnLevel(0.8) // CCU echo: Matter 2000 — commanded 8000 is ahead when closing.
			c.OnDirection(DirectionDown)

			if v := readTargetLift(t, srv); v.(uint16) != 8000 {
				t.Fatalf("TargetPositionLift = %v, want 8000 (ahead of current 2000 while closing)", v)
			}
		})
	})
}

// TestCoverInferredTarget_ExternalMovementWithoutCommandTargetsLimit:
// movement with no Matter command in effect reports the direction limit
// as the target.
func TestCoverInferredTarget_ExternalMovementWithoutCommandTargetsLimit(t *testing.T) {
	t.Parallel()
	c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
	srv := matterServers(t, c)[0]
	c.OnLevel(0.5)

	c.OnDirection(DirectionUp)
	if v := readTargetLift(t, srv); v.(uint16) != 0 {
		t.Fatalf("TargetPositionLift while opening = %v, want 0", v)
	}
	c.OnDirection(DirectionDown)
	if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
		t.Fatalf("TargetPositionLift while closing = %v, want 10000", v)
	}
}

// TestCoverInferredTarget_MotionStopSnapsTargetToCurrent: an externally
// reported moving→stopped transition clears the commanded target — the
// StopMotion snap semantics (WindowCoveringServer.ts:490-493) applied
// to a stop the CCU reports on its own. Afterwards the target mirrors
// CurrentPosition, including subsequent position echoes.
func TestCoverInferredTarget_MotionStopSnapsTargetToCurrent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		srv := matterServers(t, c)[0]
		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage: %v", err)
		}
		c.OnLevel(0.2) // CCU echo: Matter 8000.
		c.OnDirection(DirectionUp)
		if v := readTargetLift(t, srv); v.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift while moving = %v, want commanded 3000", v)
		}

		c.OnDirection(DirectionNone) // motion stopped without StopMotion command
		if v := readTargetLift(t, srv); v.(uint16) != 8000 {
			t.Fatalf("TargetPositionLift after stop = %v, want 8000 (mirror current)", v)
		}
		// The commanded target is gone, not just shadowed: a later position
		// echo moves the mirrored target with it.
		c.OnLevel(0.4) // Matter 6000.
		if v := readTargetLift(t, srv); v.(uint16) != 6000 {
			t.Fatalf("TargetPositionLift after later echo = %v, want 6000 (still mirroring)", v)
		}
	})
}

// TestCoverInferredTarget_UnobservedPositionReportsDirectionLimit: with
// no observed position the movement direction alone determines the
// reported target; a stop without a position leaves the target where
// the motion put it (there is no position to snap it to).
func TestCoverInferredTarget_UnobservedPositionReportsDirectionLimit(t *testing.T) {
	t.Parallel()
	c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
	srv := matterServers(t, c)[0]

	c.OnDirection(DirectionUp)
	if v := readTargetLift(t, srv); v.(uint16) != 0 {
		t.Fatalf("TargetPositionLift opening w/o position = %v, want 0", v)
	}
	c.OnDirection(DirectionDown)
	if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
		t.Fatalf("TargetPositionLift closing w/o position = %v, want 10000", v)
	}
	c.OnDirection(DirectionNone)
	if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
		t.Fatalf("TargetPositionLift stopped w/o position = %v, want 10000 (left where the motion put it)", v)
	}
}

// TestCoverCommandedTargetSurvivesAPositionEchoBeforeMotion: a position
// echo that lands after a GoTo but before the motion parameter reports
// movement (or on a device without one) must not snap the commanded
// target to the echoed position — the target is in effect until the
// motion it started ends. Without a command in effect the same echo
// does snap the target, so a cover moved by a wall button on a device
// that reports no motion parameter still reports target == current.
func TestCoverCommandedTargetSurvivesAPositionEchoBeforeMotion(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{})
		c.OnLevel(0.4) // Matter 6000
		srv := matterServers(t, c)[0]

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToLiftPercentage, windowcoveringspec.GoToLiftPercentageRequest{LiftPercent100thsValue: 3000}); err != nil {
			t.Fatalf("GoToLiftPercentage: %v", err)
		}
		c.OnLevel(0.5) // echo before any motion report: Matter 5000
		if v := readTargetLift(t, srv); v.(uint16) != 3000 {
			t.Fatalf("TargetPositionLift after an echo with the command in effect = %v, want 3000", v)
		}

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdStopMotion, nil); err != nil {
			t.Fatalf("StopMotion: %v", err)
		}
		c.OnLevel(0.2) // no command in effect: Matter 8000 mirrors
		if v := readTargetLift(t, srv); v.(uint16) != 8000 {
			t.Fatalf("TargetPositionLift after an echo with no command in effect = %v, want 8000 (mirror)", v)
		}
	})
}

// TestCoverInferredTarget_InvertedControlFollowsDomainMotion: with
// InvertedControl the wire DIRECTION flips, but IsOpening/IsClosing
// already resolve the domain motion — the inferred target must follow
// the domain direction, not the raw wire value.
func TestCoverInferredTarget_InvertedControlFollowsDomainMotion(t *testing.T) {
	t.Parallel()
	c, _, _ := newRig(t, "HmIP-BROLL:3", &stubWriter{}, custom.CoverCapabilities{InvertedControl: true})
	srv := matterServers(t, c)[0]
	c.OnLevel(0.3) // inverted: domain position 0.7 → Matter 3000.

	c.OnDirection(DirectionDown) // inverted: domain opening
	if !c.IsOpening() {
		t.Fatal("inverted DirectionDown must report IsOpening")
	}
	if v := readTargetLift(t, srv); v.(uint16) != 0 {
		t.Fatalf("TargetPositionLift while domain-opening = %v, want 0", v)
	}
	c.OnDirection(DirectionUp) // inverted: domain closing
	if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
		t.Fatalf("TargetPositionLift while domain-closing = %v, want 10000", v)
	}
}

// TestBlindInferredTarget_LiftInferredTiltCommandedUntilStop: the
// inference applies to the lift axis only (the model has no tilt motion
// signal), so a commanded tilt target survives lift movement — but an
// externally reported stop snaps BOTH axes back to mirroring, matching
// the StopMotion handler (WindowCoveringServer.ts:490-493) since the HM
// motor drives both axes in one motion.
func TestBlindInferredTarget_LiftInferredTiltCommandedUntilStop(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		defer drainOptimisticRollbacks()
		b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
		b.OnLevel(0.5)        // Matter lift 5000.
		b.level2.OnEvent(0.6) // Matter tilt 4000.
		srv := matterServers(t, b)[0]

		if _, err := srv.MatterInvoke(context.Background(), windowcoveringspec.CmdGoToTiltPercentage, windowcoveringspec.GoToTiltPercentageRequest{TiltPercent100thsValue: 2500}); err != nil {
			t.Fatalf("GoToTiltPercentage: %v", err)
		}
		b.OnDirection(DirectionDown) // external lift movement

		if v := readTargetLift(t, srv); v.(uint16) != matterCoverPctMax {
			t.Fatalf("TargetPositionLift while closing = %v, want 10000 (inferred)", v)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths); !ok || v.(uint16) != 2500 {
			t.Fatalf("TargetPositionTilt while moving = (%v, %v), want commanded 2500", v, ok)
		}

		b.OnDirection(DirectionNone) // stop snaps both axes
		if v := readTargetLift(t, srv); v.(uint16) != 5000 {
			t.Fatalf("TargetPositionLift after stop = %v, want 5000 (mirror current)", v)
		}
		if v, ok := srv.MatterRead(context.Background(), windowcoveringspec.AttrTargetPositionTiltPercent100ths); !ok || v.(uint16) != 4000 {
			t.Fatalf("TargetPositionTilt after stop = (%v, %v), want 4000 (mirror current)", v, ok)
		}
	})
}

// --- Change notifier: motion parameter wired ---

// TestCoverOnMatterValueChangedFiresOnMotionOnlyUpdate: a DIRECTION /
// ACTIVITY_STATE push with no accompanying LEVEL change must reach a
// registered OnMatterValueChanged callback — the movement-start
// transition changes OperationalStatus and the inferred TargetPosition,
// and without the notification no proactive report ships at all.
// Mirrors the reactor set matter.js installs in
// WindowCoveringServer.ts initialize() (:147-155).
func TestCoverOnMatterValueChangedFiresOnMotionOnlyUpdate(t *testing.T) {
	t.Parallel()
	for _, param := range []hmenum.Parameter{hmenum.ParameterDirection, hmenum.ParameterActivityState} {
		t.Run(string(param), func(t *testing.T) {
			t.Parallel()
			c, dir, level := newDirectionRig(t, param, custom.CoverCapabilities{})
			var count int
			unsub := c.OnMatterValueChanged(func(context.Context) { count++ })

			dir.OnEvent(1) // motion start: UP — no LEVEL update involved
			if count != 1 {
				t.Fatalf("callbacks after motion-only update = %d, want 1", count)
			}
			level.OnEvent(0.5) // position echo still notifies
			if count != 2 {
				t.Fatalf("callbacks after LEVEL update = %d, want 2", count)
			}
			unsub()
			dir.OnEvent(0) // motion stop after unsubscribe
			if count != 2 {
				t.Fatalf("callbacks after unsubscribe = %d, want 2 (detached)", count)
			}
		})
	}
}

// TestBlindOnMatterValueChangedFiresOnTiltUpdate: the Blind notifier
// fans in the slat-tilt axis (LEVEL_2) feeding
// CurrentPositionTiltPercent100ths in addition to the Cover carriers.
func TestBlindOnMatterValueChangedFiresOnTiltUpdate(t *testing.T) {
	t.Parallel()
	b := newBlindRig(t, "VCU3560967:1", &putWriter{}, custom.CoverCapabilities{SupportsTilt: true}, BlindKindHM)
	var count int
	unsub := b.OnMatterValueChanged(func(context.Context) { count++ })

	b.level2.OnEvent(0.3)
	if count != 1 {
		t.Fatalf("callbacks after LEVEL_2 update = %d, want 1", count)
	}
	b.OnLevel(0.7)
	if count != 2 {
		t.Fatalf("callbacks after LEVEL update = %d, want 2", count)
	}
	unsub()
	b.level2.OnEvent(0.9)
	if count != 2 {
		t.Fatalf("callbacks after unsubscribe = %d, want 2 (detached)", count)
	}
}
