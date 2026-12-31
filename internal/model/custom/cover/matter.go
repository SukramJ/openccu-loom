// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package cover

import (
	"context"
	"errors"

	"thingfabric.dev/go-fabric/cluster/spec"
	closuredef "thingfabric.dev/go-fabric/cluster/spec/closurecontrol"
	windowcoveringspec "thingfabric.dev/go-fabric/cluster/spec/windowcovering"
	"thingfabric.dev/go-fabric/contract"
	"thingfabric.dev/go-fabric/datatype"
	fabricdevice "thingfabric.dev/go-fabric/device"

	"github.com/SukramJ/openccu-loom/internal/model/custom"
	"github.com/SukramJ/openccu-loom/internal/model/generic"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/interfaces"
)

// matterDispatchPriority is the southbound urgency every Matter-driven
// write and invoke carries. The bridge is a controller-facing
// foreground path — a tap in a Matter app must not queue behind a
// background refresh — so it dispatches at High, and the cluster
// contract no longer negotiates it per call.
//
// Spelled out as a constant rather than left to a variable: the zero
// value of [hmenum.CommandPriority] is Critical, so anything that
// reached these calls defaulted would silently escalate every bridged
// command.
const matterDispatchPriority = hmenum.CommandPriorityHigh

// Compile-time assertions: Cover, Blind, and Garage participate in the
// Matter source surface (ADR 0012). Cover and Blind are WindowCovering
// (0x0202) devices whose WindowCovering (0x0102) cluster is a
// declaration for go-fabric's device kit — the lift axis for a Cover,
// lift and tilt for a Blind that has slats — with the cover's CCU writes behind its
// [windowcoveringspec.Mover] port and the CCU's confirmed position and
// motion fed back through the kit server's typed Set. Garage is a
// Closure device with ClosureControl declared ([Garage.MatterDevice]).
var (
	_ interfaces.MatterDeviceSource = (*Cover)(nil)
	_ interfaces.MatterDeviceSource = (*Blind)(nil)
	_ interfaces.MatterDeviceSource = (*Garage)(nil)
	// All three implement OnMatterValueChanged explicitly below,
	// fanning every cluster state carrier (position + motion, plus
	// tilt for Blind) into one notifier. The WindowCovering attributes
	// themselves are reported by the server's own change notifier once
	// the confirmed value reaches it.
	_ interfaces.MatterChangeNotifier = (*Cover)(nil)
	_ interfaces.MatterChangeNotifier = (*Blind)(nil)
	_ interfaces.MatterChangeNotifier = (*Garage)(nil)

	_ windowcoveringspec.Mover = wcMover{}
)

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier] for
// Cover. The WindowCovering projection has two independent state
// carriers: the lift position (the embedded LEVEL *generic.Float) and
// the motion parameter (DIRECTION / ACTIVITY_STATE) that drives
// OperationalStatus and the inferred TargetPosition. Fan both into the
// bridge's dirty-marking — a movement start updates only the motion
// parameter, so without it the Stopped→Moving transition ships no
// proactive report at all and a controller learns about the motion only
// from the eventual position echo. Mirrors the reactor set matter.js
// installs in WindowCoveringServer.ts initialize() (:147-155), which
// reacts to position and operational-status sources alike.
func (c *Cover) OnMatterValueChanged(cb func(context.Context)) func() {
	if c == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		c.Float.OnMatterValueChanged(cb),
		c.directionDp.OnMatterValueChanged(cb),
	)
}

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier] for
// Blind: the Cover carriers (LEVEL + motion) plus the slat-tilt axis
// (LEVEL_2) feeding CurrentPositionTiltPercent100ths.
func (b *Blind) OnMatterValueChanged(cb func(context.Context)) func() {
	if b == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		b.Cover.OnMatterValueChanged(cb),
		b.level2.OnMatterValueChanged(cb),
	)
}

// OnMatterValueChanged implements [interfaces.MatterChangeNotifier] for
// Garage. Unlike Cover/Blind it does not embed a *generic.Float; its
// Closure projection is driven by the door state (open/closed/venting)
// and the optional section DP. Fan both in so a door operated at the wall
// button or by a CCU program reaches Apple's Subscribe rather than only the
// commands Apple itself sent.
func (g *Garage) OnMatterValueChanged(cb func(context.Context)) func() {
	if g == nil || cb == nil {
		return func() {}
	}
	return custom.CombineUnsubs(
		g.doorStateDp.OnMatterValueChanged(cb),
		g.sectionDp.OnMatterValueChanged(cb),
	)
}

// The Matter device type of the cover projections (matter.js
// packages/node/src/devices/window-covering.ts). The WindowCovering
// cluster's ids, revision, feature bits, enums, attribute and command
// lists come from go-fabric's generated definition behind
// [windowcoveringspec.Server].
const (
	matterDeviceTypeWindowCovering datatype.DeviceTypeID = 0x0202

	// matterCoverPctMax is the Matter percent100ths saturation point —
	// 100.00% in 0.01% units.
	matterCoverPctMax uint16 = 10000

	// OperationalStatus motion codes (window-covering-cluster.element.ts
	// MovementStatus: Stopped 0, Opening 1, Closing 2) and the bitmap
	// layout the server stores verbatim: global in bits 0-1, lift in
	// bits 2-3, tilt in bits 4-5 (:128-131). The Blind's tilt bits stay
	// 00 — the model carries no tilt motion signal.
	matterWCMotionStopped uint8 = 0b00
	matterWCMotionOpening uint8 = 0b01
	matterWCMotionClosing uint8 = 0b10
	matterWCLiftShift     uint8 = 2
)

// errMatterUnknownCommand is the Garage closure projection's answer to a
// command id its cluster does not carry.
var errMatterUnknownCommand = errors.New("matter: unknown command")

// hmLevelToMatterPct100ths converts an HM domain-level position
// (0.0 = closed, 1.0 = open) into Matter's CurrentPositionLiftPercent100ths
// convention (0 = open, 10000 = closed). Note the inversion — this is
// the core encoding gotcha for window covering and lives in the model
// (rich-model principle) rather than the bridge.
func hmLevelToMatterPct100ths(hmLevel float64) uint16 {
	v := (1 - hmLevel) * float64(matterCoverPctMax)
	if v < 0 {
		return 0
	}
	if v > float64(matterCoverPctMax) {
		return matterCoverPctMax
	}
	return uint16(v + 0.5)
}

// matterPct100thsToHMLevel is the inverse of [hmLevelToMatterPct100ths].
func matterPct100thsToHMLevel(matterPct uint16) float64 {
	if matterPct >= matterCoverPctMax {
		return 0
	}
	return 1 - float64(matterPct)/float64(matterCoverPctMax)
}

// coverTypeFor maps a [CoverVariant] to the Matter WindowCovering
// Type attribute (5.3.6.2). A Blind with slats does not keep the result:
// matterWindowCoveringDevice sets TiltBlindLift for a device with a tilt
// axis. One that drives a roller shutter comes in as VariantShutter.
func coverTypeFor(v CoverVariant) windowcoveringspec.TypeEnum {
	switch v {
	case VariantAwning:
		return windowcoveringspec.TypeAwning
	case VariantCurtain:
		return windowcoveringspec.TypeDrapery
	case VariantShutter, VariantWindow:
		return windowcoveringspec.TypeShutter
	case VariantShade, VariantDamper, VariantBlind, VariantGarage:
		return windowcoveringspec.TypeRollershade
	default:
		return windowcoveringspec.TypeRollershade
	}
}

// coverEndProductTypeFor maps a [CoverVariant] to the Matter
// WindowCovering EndProductType attribute (0x000D). EndProductType
// names the finished product the motor drives (matter.js
// window-covering-cluster.element.ts:166-192), so it does NOT reuse
// the TypeEnum code from [coverTypeFor]. CentralCurtain is the
// neutral pick among the three curtain geometries (LateralLeft /
// LateralRight / Central) — the HM channel does not report which one
// the actuator drives. VariantBlind normally projects via
// [Blind.MatterDevice]; the mapping here keeps a plain Cover
// carrying that variant consistent.
func coverEndProductTypeFor(v CoverVariant) windowcoveringspec.EndProductTypeEnum {
	switch v {
	case VariantAwning:
		return windowcoveringspec.EndProductTypeAwningTerracePatio
	case VariantCurtain:
		return windowcoveringspec.EndProductTypeCentralCurtain
	case VariantShutter, VariantWindow:
		return windowcoveringspec.EndProductTypeRollerShutter
	case VariantBlind:
		return windowcoveringspec.EndProductTypeInteriorBlind
	case VariantShade, VariantDamper, VariantGarage:
		return windowcoveringspec.EndProductTypeRollerShade
	default:
		return windowcoveringspec.EndProductTypeRollerShade
	}
}

// motionForOpeningClosing packs the (opening, closing) booleans into
// the 2-bit MovementStatus code of the OperationalStatus bitmap.
func motionForOpeningClosing(opening, closing bool) uint8 {
	switch {
	case opening:
		return matterWCMotionOpening
	case closing:
		return matterWCMotionClosing
	default:
		return matterWCMotionStopped
	}
}

// wcPorts is what a cover variant hands the shared server builder: the
// FeatureMap it serves and the device operations behind the Mover. The
// Blind supplies its own open / close / stop / position methods (they
// drive both axes through one combined write) and the tilt axis; a
// plain Cover leaves the tilt fields nil, and a Blind set to drive a
// roller shutter fills only onTiltConfirmed of them: the hook is
// registered once, and the slats may come back with the setting.
type wcPorts struct {
	features             windowcoveringspec.Feature
	shape                string // [generic.MatterDeviceBuild.Shape]; empty on a plain Cover
	variant              CoverVariant
	open, close, stop    func(ctx context.Context, priority hmenum.CommandPriority) error
	setPosition, setTilt func(ctx context.Context, level float64, priority hmenum.CommandPriority) error
	tiltPosition         func() (custom.Position, bool)
	onTiltConfirmed      func(fn func())
}

// wcMover is the [windowcoveringspec.Mover] of a cover: the server validates
// the command and stores the target, the Mover carries it to the CCU.
// UpOrOpen and DownOrClose arrive as one GoTo with every served axis at
// its limit and become the cover's Open / Close — the HM motor drives
// both axes in one motion; a lift target at a limit goes out at once
// too ([wcMover.goToLift]), any other target is slider-gesture debounced
// ([dispatchGoToPercentage]); StopMotion becomes Stop at Critical
// priority and drops every pending debounced write.
type wcMover struct {
	c     *Cover
	ports wcPorts
}

// GoTo implements [windowcoveringspec.Mover].
func (m wcMover) GoTo(ctx context.Context, lift, tilt *uint16) error {
	m.c.matterCommanded.Store(true)
	if lift != nil && tilt != nil && *lift == *tilt && (*lift == 0 || *lift == matterCoverPctMax) {
		// UpOrOpen / DownOrClose on a lift+tilt server
		// (WindowCoveringServer.ts:518-536, :542-560 set both axes).
		m.c.matterGoTo.cancelAll()
		if *lift == 0 {
			return m.ports.open(ctx, matterDispatchPriority)
		}
		return m.ports.close(ctx, matterDispatchPriority)
	}
	if lift != nil {
		if err := m.goToLift(ctx, *lift); err != nil {
			return err
		}
	}
	if tilt != nil && m.ports.setTilt != nil {
		dispatchGoToPercentage(ctx, &m.c.matterGoTo, goToAxisTilt, m.c.Address(), *tilt,
			m.ports.tiltPosition, m.atPriority(m.ports.setTilt))
	}
	return nil
}

// goToLift carries a lift target: the limits are written at once, any
// other value through the debounced SetPosition. A limit is the cover's
// Open / Close, except with slats: those two move the slats as well, and a
// lift target must leave them, so it is the plain SetPosition there.
func (m wcMover) goToLift(ctx context.Context, pct uint16) error {
	switch pct {
	case 0:
		m.c.matterGoTo.cancel(goToAxisLift)
		if m.ports.setTilt != nil {
			return m.ports.setPosition(ctx, 1.0, matterDispatchPriority)
		}
		return m.ports.open(ctx, matterDispatchPriority)
	case matterCoverPctMax:
		m.c.matterGoTo.cancel(goToAxisLift)
		if m.ports.setTilt != nil {
			return m.ports.setPosition(ctx, 0.0, matterDispatchPriority)
		}
		return m.ports.close(ctx, matterDispatchPriority)
	default:
		dispatchGoToPercentage(ctx, &m.c.matterGoTo, goToAxisLift, m.c.Address(), pct,
			m.c.Position, m.atPriority(m.ports.setPosition))
		return nil
	}
}

// atPriority binds a position write to [matterDispatchPriority].
func (wcMover) atPriority(write func(ctx context.Context, level float64, priority hmenum.CommandPriority) error) func(ctx context.Context, level float64) error {
	return func(ctx context.Context, level float64) error {
		return write(ctx, level, matterDispatchPriority)
	}
}

// Stop implements [windowcoveringspec.Mover]. A debounced GoTo write firing
// after the STOP would restart the movement the user just halted, so
// the pending writes go first; the command in effect ends with the stop
// (the server has snapped the targets to the positions).
func (m wcMover) Stop(ctx context.Context) error {
	m.c.matterGoTo.cancelAll()
	m.c.matterCommanded.Store(false)
	return m.ports.stop(ctx, matterDispatchPriority)
}

// MatterDeviceType for Garage is Closure (0x0230), not WindowCovering.
//
// A garage drive's travel has named stops, and WindowCovering has only a
// lift percentage: the ventilation stop had to be expressed as a position
// near the middle, which no controller can label and no read can tell
// apart from a door that happens to be halfway. The Closure device type
// requires ClosureControl and forbids WindowCovering outright (matter.js
// closure-device.element.ts:20, conformance "X"), so the drive projects
// one cluster, not two.
func (g *Garage) MatterDeviceType() datatype.DeviceTypeID { return matterDeviceTypeClosure }

// MatterDevice implements [interfaces.MatterDeviceSource]: a Closure
// with ClosureControl declared on the drive as its Mover, held per drive
// (rebuilt only when the host's facts change) and seeded from the
// drive's state on every build; later DOOR_STATE and SECTION pushes
// reach the server through [Garage.publishClosure].
func (g *Garage) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return g.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			return generic.NewMatterDevice(ctx, g, matterDeviceTypeClosure, req.Options, append(host, closuredef.Declare{
				// Positioning and Ventilation, as the server advertised them
				// before (every garage drive, ventilation stop or not): the
				// MoveTo targets a controller may name follow the selection.
				Features: closuredef.FeaturePositioning | closuredef.FeatureVentilation,
				Mover:    garageMover{g: g},
			})...)
		},
		Settle: g.publishClosureTo,
	})
}

// MatterDeviceType implements [interfaces.MatterDeviceSource]. All
// cover variants surface as Matter WindowCovering (0x0202); the Type
// and EndProductType attributes inside the cluster carry the variant
// distinction.
func (c *Cover) MatterDeviceType() datatype.DeviceTypeID { return matterDeviceTypeWindowCovering }

// wcLiftFeatures is the lift-only selection a Cover serves: Lift and
// PositionAwareLift. Lift without PositionAwareLift would disallow the
// two position attributes (TargetPositionLiftPercent100ths and
// CurrentPositionLiftPercent100ths are "LF & PA_LF"), so the axis is
// always position-aware.
const wcLiftFeatures = windowcoveringspec.FeatureLift | windowcoveringspec.FeaturePositionAwareLift

// wcLiftTiltFeatures is the selection of a Blind that has slats: both axes,
// each position-aware.
const wcLiftTiltFeatures = wcLiftFeatures | windowcoveringspec.FeatureTilt | windowcoveringspec.FeaturePositionAwareTilt

// MatterDevice implements [interfaces.MatterDeviceSource]: the
// lift-only WindowCovering device with the Cover's own operations behind
// the Mover.
func (c *Cover) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	return c.matterWindowCoveringDevice(ctx, c, req, wcPorts{
		features:    wcLiftFeatures,
		variant:     c.Variant,
		open:        c.Open,
		close:       c.Close,
		stop:        c.Stop,
		setPosition: c.SetPosition,
	})
}

// MatterDeviceType for Blind shadows the embedded Cover's method so
// the Blind's own projection is reachable through the source-surface
// interface.
func (b *Blind) MatterDeviceType() datatype.DeviceTypeID { return matterDeviceTypeWindowCovering }

// MatterDevice for Blind is the lift+tilt projection, with the Blind's
// combined-write operations behind the Mover, or the lift-only one of a
// roller shutter while the actuator is set to drive one. Shadows the embedded
// Cover's method; the device is the one held on the embedded Cover, so
// whichever method the assembler reaches first builds it.
func (b *Blind) MatterDevice(ctx context.Context, req interfaces.MatterDeviceRequest) (*fabricdevice.Device, error) {
	ports := wcPorts{
		features:    wcLiftFeatures,
		shape:       "lift",
		variant:     VariantShutter,
		open:        b.Open,
		close:       b.Close,
		stop:        b.Stop,
		setPosition: b.SetPosition,
		onTiltConfirmed: func(fn func()) {
			if b.level2 != nil {
				_ = b.level2.OnConfirmedUpdate(func(_, _ float64) { fn() })
			}
		},
	}
	if b.HasSlats() {
		ports.features = wcLiftTiltFeatures
		ports.shape = "lift+tilt"
		ports.variant = b.Variant
		ports.setTilt = b.SetTilt
		ports.tiltPosition = b.TiltPosition
	}
	return b.matterWindowCoveringDevice(ctx, b, req, ports)
}

// matterWindowCoveringDevice holds the cover's WindowCovering device,
// rebuilt only when the host's facts or the served axes change: the
// WindowCovering cluster declared with the variant's Type /
// EndProductType and features, the position the CCU last reported as the
// initial value (null — unknown — until the first report) and the cover's operations
// as its Mover; source is the variant (any: the Cover or the Blind that
// embeds it), whose change notifier the device carries. The LEVEL (and
// LEVEL_2) data points' confirmed-update hooks
// feed the CCU's values back through the kit server's typed Set — the
// path that stores without asking the Mover, so a position set at the
// wall or by a CCU program reaches a subscribed controller and a
// confirmed command does not echo into a second write. Motion reaches
// the server through [Cover.OnDirection] → [Cover.syncMatterMotion].
func (c *Cover) matterWindowCoveringDevice(ctx context.Context, source any, req interfaces.MatterDeviceRequest, ports wcPorts) (*fabricdevice.Device, error) {
	return c.matterDevice.Device(ctx, req, generic.MatterDeviceBuild{
		Shape: ports.shape,
		New: func(ctx context.Context, host []fabricdevice.Declaration) (*fabricdevice.Device, error) {
			c.matterPorts.Store(&ports)
			wcType := coverTypeFor(ports.variant)
			endProduct := coverEndProductTypeFor(ports.variant)
			if ports.tiltPosition != nil {
				// The lift+tilt interior product (window-covering-cluster.
				// element.ts:177); TiltOnlyInteriorBlind (9) would drop the
				// lift axis a Blind always carries.
				wcType = windowcoveringspec.TypeTiltBlindLift
				endProduct = windowcoveringspec.EndProductTypeInteriorBlind
			}
			initial := windowcoveringspec.Patch{Type: &wcType, EndProductType: &endProduct}
			if pct, ok := c.matterLiftPosition(); ok {
				initial.CurrentPositionLiftPercent100ths = nullablePosition(&pct)
			}
			if pct, ok := c.matterTiltPosition(); ok {
				initial.CurrentPositionTiltPercent100ths = nullablePosition(&pct)
			}
			return generic.NewMatterDevice(ctx, source, matterDeviceTypeWindowCovering, req.Options, append(host, windowcoveringspec.Declare{
				Initial:  initial,
				Features: ports.features,
				Mover:    wcMover{c: c, ports: ports},
			})...)
		},
		Bind: func() { //nolint:contextcheck // the hooks run on CCU events after the build, not under its ctx (generic.CCUEventContext)
			// The hooks resolve the server when they fire, so they feed
			// the device the holder holds after a rebuild.
			if c.Float != nil {
				_ = c.OnConfirmedUpdate(func(_, _ float64) {
					c.syncMatterLiftTo(generic.CCUEventContext(), wcServerOf(c.matterDevice.Current()))
				})
			}
			if ports.onTiltConfirmed != nil {
				ports.onTiltConfirmed(func() { c.syncMatterTiltTo(generic.CCUEventContext(), wcServerOf(c.matterDevice.Current())) })
			}
		},
		// A confirmation that landed between the initial read and the
		// hook registration is not lost: the current values are stored
		// again, which is a no-op when nothing changed.
		Settle: func(ctx context.Context, d *fabricdevice.Device) {
			srv := wcServerOf(d)
			c.syncMatterLiftTo(ctx, srv)
			c.syncMatterTiltTo(ctx, srv)
			c.syncMatterMotionTo(ctx, srv, false, c.moving())
		},
	})
}

// wcServer is the WindowCovering server of a cover's device, the inbound
// side the CCU's position and motion reach it through. Each setter is one
// typed Set: the server stores what it is told without asking the Mover
// (go-fabric cluster/cover SetAttributes, the path its own
// SetCurrentPosition / SetTargetPosition / SetOperationalStatus take). A
// cover whose device carries no WindowCovering server stores nothing.
type wcServer struct{ srv *windowcoveringspec.Server }

// wcServerOf returns the WindowCovering server of d.
func wcServerOf(d *fabricdevice.Device) wcServer {
	if d == nil {
		return wcServer{}
	}
	srv, err := fabricdevice.ServerOf[windowcoveringspec.Server](d)
	if err != nil {
		return wcServer{}
	}
	return wcServer{srv: srv}
}

// nullablePosition is a position the CCU reported as the Patch field the
// server takes: nil leaves the axis out of the Patch.
func nullablePosition(p *uint16) *spec.Nullable[uint16] {
	if p == nil {
		return nil
	}
	v := spec.ValueOf(*p)
	return &v
}

func (w wcServer) set(ctx context.Context, p windowcoveringspec.Patch) {
	if w.srv != nil {
		_ = w.srv.Set(ctx, p)
	}
}

// setCurrentPosition stores the current position of the axes given.
func (w wcServer) setCurrentPosition(ctx context.Context, lift, tilt *uint16) {
	w.set(ctx, windowcoveringspec.Patch{CurrentPositionLiftPercent100ths: nullablePosition(lift), CurrentPositionTiltPercent100ths: nullablePosition(tilt)})
}

// setTargetPosition stores the target position of the axes given.
func (w wcServer) setTargetPosition(ctx context.Context, lift, tilt *uint16) {
	if lift == nil && tilt == nil {
		return
	}
	w.set(ctx, windowcoveringspec.Patch{TargetPositionLiftPercent100ths: nullablePosition(lift), TargetPositionTiltPercent100ths: nullablePosition(tilt)})
}

// setOperationalStatus stores OperationalStatus.
func (w wcServer) setOperationalStatus(ctx context.Context, status uint8) {
	v := windowcoveringspec.OperationalStatusBitmap(status)
	w.set(ctx, windowcoveringspec.Patch{OperationalStatus: &v})
}

// MatterRead reads one of the server's attributes for the reader in ctx.
func (w wcServer) MatterRead(ctx context.Context, attrID datatype.AttributeID) (any, bool) {
	if w.srv == nil {
		return nil, false
	}
	return w.srv.Underlying().MatterRead(ctx, attrID)
}

// matterLiftPosition is the CCU's last reported lift position in
// percent100ths, false while unobserved.
func (c *Cover) matterLiftPosition() (uint16, bool) {
	pos, ok := c.Position()
	if !ok {
		return 0, false
	}
	return hmLevelToMatterPct100ths(pos.Level()), true
}

// matterTiltPosition is the CCU's last reported tilt position in
// percent100ths, false while unobserved or on a cover without a tilt
// axis.
func (c *Cover) matterTiltPosition() (uint16, bool) {
	ports := c.matterPorts.Load()
	if ports == nil || ports.tiltPosition == nil {
		return 0, false
	}
	pos, ok := ports.tiltPosition()
	if !ok {
		return 0, false
	}
	return hmLevelToMatterPct100ths(pos.Level()), true
}

// moving reports whether the cached motion state is an active movement
// in either direction.
func (c *Cover) moving() bool { return c.IsOpening() || c.IsClosing() }

// syncMatterLiftTo stores the confirmed lift position on srv. At rest
// with no command in effect the target follows it, so a cover moved
// without a Matter command (a wall button on a device that reports no
// motion parameter, a CCU program) reports a target equal to its
// position, as matter.js initialises the target from the position
// (WindowCoveringServer.ts:142) and the StopMotion snap leaves it
// (:492). A commanded target survives until the motion it started ends
// — [Cover.syncMatterMotion] snaps it on the moving→stopped transition.
func (c *Cover) syncMatterLiftTo(ctx context.Context, srv wcServer) {
	pct, ok := c.matterLiftPosition()
	if !ok {
		return
	}
	srv.setCurrentPosition(ctx, &pct, nil)
	if !c.moving() && !c.matterCommanded.Load() {
		srv.setTargetPosition(ctx, &pct, nil)
	}
}

// syncMatterTiltTo is [Cover.syncMatterLiftTo] for the tilt axis.
func (c *Cover) syncMatterTiltTo(ctx context.Context, srv wcServer) {
	pct, ok := c.matterTiltPosition()
	if !ok {
		return
	}
	srv.setCurrentPosition(ctx, nil, &pct)
	if !c.moving() && !c.matterCommanded.Load() {
		srv.setTargetPosition(ctx, nil, &pct)
	}
}

// syncMatterMotion stores the cover's motion on the WindowCovering
// server, if one was built; [Cover.OnDirection] calls it after every
// motion update with the moving state before and after it. The motion
// update is a CCU event, so the stores carry [generic.CCUEventContext].
func (c *Cover) syncMatterMotion(wasMoving, nowMoving bool) {
	if d := c.matterDevice.Current(); d != nil {
		c.syncMatterMotionTo(generic.CCUEventContext(), wcServerOf(d), wasMoving, nowMoving)
	}
}

// syncMatterMotionTo stores OperationalStatus from the cached motion
// state and infers the target from it (by_design
// BD-Matter-WindowCovering-InferredTarget). matter.js derives
// OperationalStatus FROM target-vs-current (#handleLiftTargetPositionChanging
// → #computeOperationalState, WindowCoveringServer.ts:217-224, :273-283)
// because on a native device every movement starts with a Matter command
// that first sets the target. A bridged HM cover moves the other way
// round: a wall button or CCU program starts motion that only surfaces as
// a DIRECTION / ACTIVITY_STATE push, with no Matter command updating the
// stored target. Reporting the stale commanded target then makes
// controllers that derive the motion arrow from target-vs-current (Apple
// Home) render the wrong or no direction, so the target is inferred from
// the motion instead:
//
//   - opening (percent100ths decreasing toward 0): keep the stored
//     target only when it lies strictly ahead of the current position
//     (target < current); otherwise store the direction limit 0.
//   - closing: mirror image — keep target > current, else 10000.
//   - moving → stopped: snap every served axis's target to its position
//     (the handleStopMovement semantics, :487-504, applied to a stop the
//     CCU reports on its own — end position reached, wall button,
//     obstruction) and end the command in effect, so a commanded target
//     does not outlive the motion it belonged to.
//
// An unobserved position reports the direction limit while moving and
// leaves the target alone at the stop.
func (c *Cover) syncMatterMotionTo(ctx context.Context, srv wcServer, wasMoving, nowMoving bool) {
	opening, closing := c.IsOpening(), c.IsClosing()
	motion := motionForOpeningClosing(opening, closing)
	srv.setOperationalStatus(ctx, motion|motion<<matterWCLiftShift)

	lift, hasLift := c.matterLiftPosition()
	switch {
	case opening:
		if target, ok := storedLiftTarget(ctx, srv); !ok || !hasLift || target >= lift {
			limit := uint16(0)
			srv.setTargetPosition(ctx, &limit, nil)
		}
	case closing:
		if target, ok := storedLiftTarget(ctx, srv); !ok || !hasLift || target <= lift {
			limit := matterCoverPctMax
			srv.setTargetPosition(ctx, &limit, nil)
		}
	case wasMoving && !nowMoving:
		c.matterCommanded.Store(false)
		var liftTarget, tiltTarget *uint16
		if hasLift {
			liftTarget = &lift
		}
		if tilt, ok := c.matterTiltPosition(); ok {
			tiltTarget = &tilt
		}
		srv.setTargetPosition(ctx, liftTarget, tiltTarget)
	}
}

// storedLiftTarget reads the server's TargetPositionLiftPercent100ths, as
// the node itself, with the values of ctx.
func storedLiftTarget(ctx context.Context, srv wcServer) (uint16, bool) {
	v, ok := srv.MatterRead(contract.WithSubject(ctx, contract.InternalSubject()), windowcoveringspec.AttrTargetPositionLiftPercent100ths)
	if !ok {
		return 0, false
	}
	target, ok := v.(uint16)
	return target, ok
}
