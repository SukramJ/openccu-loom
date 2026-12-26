// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// callsBack implements [SouthProfile]: a box streams its events.
func (*liteProfile) callsBack() bool { return false }

// configureConnection implements [SouthProfile]: the connection reads the
// box's event stream instead of registering, and reaches every interface
// through the box's XML-RPC proxy with the central's token. Every
// configured interface is served; one the box does not run waits for the
// stream to report it up. Every add-on interface the box reports is served
// as well (ADR 0097): the configuration names radios only, and the
// generation's interface list gains the add-ons, so ingest, readiness and
// the hub see them like a configured interface. An add-on installed later
// is attached when the stream reports it (interface_set.go).
func (p *liteProfile) configureConnection(g *ccuGeneration, cfg *ccu.Config) map[hmenum.Interface]bool {
	cfg.SystemType = ccu.SystemLite
	cfg.Lite = &ccu.Lite{
		Client:    p.client,
		Events:    p.eventsOptions,
		TypeValue: liteTypeValue(g.unit, g.cc.Name),
	}
	served := make(map[hmenum.Interface]bool, len(g.cc.Interfaces))
	for _, spec := range g.cc.Interfaces {
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		if iface == "" {
			continue
		}
		served[iface] = true
		cfg.Interfaces = append(cfg.Interfaces, ccu.Interface{Name: string(iface)})
	}
	addons := p.addonInterfaces(g)
	for _, iface := range addons {
		if served[iface] {
			continue
		}
		served[iface] = true
		cfg.Interfaces = append(cfg.Interfaces, ccu.Interface{Name: string(iface)})
		// Clip first: g.cc is a copy, but its slice still shares the
		// configuration's backing array.
		g.cc.Interfaces = append(slices.Clip(g.cc.Interfaces), config.InterfaceSpec{Name: string(iface)})
	}
	if len(addons) > 0 {
		g.logger.Info("lite.addon_interfaces.attached",
			slog.String("central", g.cc.Name),
			slog.Any("interfaces", addons))
	}
	fw := newLiteFirmwareRefresher(g.ctx, g.unit, g.deps.Writer, g.logger)
	g.addClose(fw.wait)
	cfg.Handler = liteHandler{CallbackHandlers: g.handlers, firmware: fw, gen: g}
	return served
}

// liteInterfacesTimeout bounds the interface-list read a generation makes
// before it builds its connection.
const liteInterfacesTimeout = 15 * time.Second

// addonInterfaces implements [SouthProfile]: it reads the box's interface
// list, records it on the unit, and returns every interface an add-on
// provides, running or not. occulited lists an interface it has just added
// as not running until the add-on's init (occulited internal/rpcsub
// rpcsub.go:432-479,699-718, at 818ea22), and the connection reports an
// interface up only while it carries it; so the connection carries every
// add-on interface and waits for its up. A failed read is logged and
// returns none.
func (p *liteProfile) addonInterfaces(g *ccuGeneration) []hmenum.Interface {
	ctx, cancel := context.WithTimeout(g.ctx, liteInterfacesTimeout)
	defer cancel()
	ifaces, ok := p.readInterfaces(ctx, g.unit, g.logger)
	if !ok {
		return nil
	}
	var out []hmenum.Interface
	for _, i := range ifaces {
		if i.IsAddon() && strings.TrimSpace(i.Name) != "" {
			out = append(out, hmenum.Interface(strings.TrimSpace(i.Name)))
		}
	}
	return out
}

// connectionStarted implements [SouthProfile]: nothing to add.
func (*liteProfile) connectionStarted(*ccuGeneration) {}

// liteTypeValue rebuilds the wire type of a value the box's stream delivers
// as JSON from the parameter's description in the paramset registry, which
// the ingest has already filled: no request to the box. A parameter the
// registry does not know is passed on in its JSON form; the data point's
// own coercion decides what to make of it.
func liteTypeValue(unit *central.Unit, centralName string) func(ctx context.Context, iface, address, parameter string, raw json.RawMessage) (value.Value, error) {
	return func(_ context.Context, iface, address, parameter string, raw json.RawMessage) (value.Value, error) {
		wire := hmtypes.ParseWireInterfaceID(WireInterfaceID(centralName, hmenum.Interface(iface)))
		pd, known := unit.ParamsetReg.GetParameterData(wire, address, hmenum.ParamsetKeyValues, parameter)
		return typedValue(pd, known, raw), nil
	}
}

// liteHandler is the callback handler of an openccu-lite connection: the
// central's handlers, plus the box's firmware messages, which a CCU sends
// as numeric firmwareUpdateStatusChanged callbacks instead. The Logic
// add-on's callbacks go to the generation's logic hub, never to the device
// pipeline (ADR 0097, point 7).
type liteHandler struct {
	*CallbackHandlers
	firmware *liteFirmwareRefresher
	gen      *ccuGeneration
}

// logic returns the generation's logic hub when interfaceID is the Logic
// add-on's interface, nil otherwise.
func (h liteHandler) logic(interfaceID string) *logicHub {
	if h.gen == nil || h.canonicalInterfaceID(interfaceID) != WireInterfaceID(h.gen.cc.Name, logicInterface) {
		return nil
	}
	if s, ok := h.gen.addonHubFor(logicInterface).(*liteHubSession); ok {
		return s.logic
	}
	return nil
}

// Event implements [ccu.Handler]. A Logic value reaches the hub; the
// central's handler still sees the event for the interface's liveness,
// and drops it, as no device of that address exists.
func (h liteHandler) Event(ctx context.Context, interfaceID, channelAddress, parameter string, v value.Value) error {
	if l := h.logic(interfaceID); l != nil {
		l.event(channelAddress, parameter, xmlRPCValueToGo(v))
	}
	return h.CallbackHandlers.Event(ctx, interfaceID, channelAddress, parameter, v)
}

// NewDevices implements [ccu.Handler]: a new Logic object is read into the
// hub rather than created as a device.
func (h liteHandler) NewDevices(ctx context.Context, interfaceID string, descs []value.Value) error {
	if l := h.logic(interfaceID); l != nil {
		l.devicesChanged("new_devices") //nolint:contextcheck // the reload outlives the callback; the logic hub's own context bounds it
		return nil
	}
	return h.CallbackHandlers.NewDevices(ctx, interfaceID, descs)
}

// DeleteDevices implements [ccu.Handler].
func (h liteHandler) DeleteDevices(ctx context.Context, interfaceID string, addresses []string) error {
	if l := h.logic(interfaceID); l != nil {
		l.devicesChanged("delete_devices") //nolint:contextcheck // the reload outlives the callback; the logic hub's own context bounds it
		return nil
	}
	return h.CallbackHandlers.DeleteDevices(ctx, interfaceID, addresses)
}

// UpdateDevice implements [ccu.Handler]: a Logic object's origin or
// description changed, which is read again.
func (h liteHandler) UpdateDevice(ctx context.Context, interfaceID, address string, hint int) error {
	if l := h.logic(interfaceID); l != nil {
		l.devicesChanged("update_device") //nolint:contextcheck // the reload outlives the callback; the logic hub's own context bounds it
		return nil
	}
	return h.CallbackHandlers.UpdateDevice(ctx, interfaceID, address, hint)
}

// ReaddedDevice implements [ccu.Handler].
func (h liteHandler) ReaddedDevice(ctx context.Context, interfaceID string, addresses []string) error {
	if l := h.logic(interfaceID); l != nil {
		h.publishReadded(h.canonicalInterfaceID(interfaceID), addresses)
		l.devicesChanged("readded_device") //nolint:contextcheck // the reload outlives the callback; the logic hub's own context bounds it
		return nil
	}
	return h.CallbackHandlers.ReaddedDevice(ctx, interfaceID, addresses)
}

// FirmwareUpdateStateChanged implements [ccu.FirmwareStateHandler]. The
// message says that a device's firmware state moved, not what every
// firmware field of its description now is; the interface's descriptions
// are read again instead (see [liteFirmwareRefresher]).
func (h liteHandler) FirmwareUpdateStateChanged(_ context.Context, interfaceID, _, _ string) error {
	h.firmware.refresh(hmtypes.ParseWireInterfaceID(h.canonicalInterfaceID(interfaceID))) //nolint:contextcheck // the refresh outlives this callback and runs on the generation's context
	return nil
}

// liteFirmwareRefresher re-reads an interface's device descriptions and
// applies their firmware fields to the live devices, so a device's firmware
// state follows the box instead of the next scheduled refresh. A transfer
// sends one message for many devices in a row; the refreshes are therefore
// coalesced: at most one runs per interface, and whatever arrives while it
// runs asks for one more after it. Each refresh runs on a goroutine of its
// own: the connection calls the handler from its stream reader.
type liteFirmwareRefresher struct {
	ctx    context.Context //nolint:containedctx // the generation's lifetime; refreshes started from the stream reader run under it
	unit   *central.Unit
	writer *client.ValueWriter
	logger *slog.Logger

	mu      sync.Mutex
	running map[hmtypes.WireInterfaceID]bool
	pending map[hmtypes.WireInterfaceID]bool
	wg      sync.WaitGroup
}

func newLiteFirmwareRefresher(ctx context.Context, unit *central.Unit, writer *client.ValueWriter, logger *slog.Logger) *liteFirmwareRefresher {
	return &liteFirmwareRefresher{
		ctx: ctx, unit: unit, writer: writer, logger: logger,
		running: map[hmtypes.WireInterfaceID]bool{}, pending: map[hmtypes.WireInterfaceID]bool{},
	}
}

// refresh starts a refresh of wire's descriptions, or asks the running one
// for one more.
func (r *liteFirmwareRefresher) refresh(wire hmtypes.WireInterfaceID) {
	if r.writer == nil || r.unit == nil || r.unit.Devices == nil {
		return
	}
	r.mu.Lock()
	if r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	if r.running[wire] {
		r.pending[wire] = true
		r.mu.Unlock()
		return
	}
	r.running[wire] = true
	r.wg.Add(1)
	r.mu.Unlock()

	SafeGo("lite_firmware."+r.unit.Name(), func() {
		defer r.wg.Done()
		fetcher := &writerDescFetcher{writer: r.writer, central: r.unit.Name()}
		waits := 0
		for {
			ctx, cancel := context.WithTimeout(r.ctx, deviceRefreshTimeout)
			err := r.unit.Devices.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, wire)
			cancel()
			switch {
			case err == nil:
				applyFirmwareFromDescriptions(r.unit)
			case errors.Is(err, ccu.ErrNotConnected) && waits < maxFirmwareRefreshWaits && r.awaitConnected(wire):
				waits++
				// A box that boots sends its firmware states while the
				// interface is still recovering; the read-back that
				// follows announces only devices it does not know, so
				// the refresh is the one path that brings the firmware
				// fields across. Run it again once the interface is up.
				r.mu.Lock()
				r.pending[wire] = true
				r.mu.Unlock()
			default:
				r.logger.Warn("lite.firmware.refresh_failed", slog.String("central", r.unit.Name()),
					slog.String("interface", string(wire)), slog.String("err", err.Error()))
			}
			r.mu.Lock()
			again := r.pending[wire] && r.ctx.Err() == nil
			r.pending[wire] = false
			if !again {
				r.running[wire] = false
				r.mu.Unlock()
				return
			}
			r.mu.Unlock()
		}
	})
}

// maxFirmwareRefreshWaits bounds how often one refresh waits for its
// interface and tries again: the client's state can read connected a moment
// before the connection serves calls, and a refresh must not spin on that.
const maxFirmwareRefreshWaits = 3

// awaitConnected blocks until wire's interface client is connected again.
// It reports false when there is no client to wait for or the generation
// ended first.
func (r *liteFirmwareRefresher) awaitConnected(wire hmtypes.WireInterfaceID) bool {
	entry, ok := r.unit.Clients.Get(string(wire))
	if !ok || entry.Client == nil {
		return false
	}
	return entry.Client.WaitForState(r.ctx, hmenum.ClientStateConnected) == nil
}

// wait blocks until every running refresh has returned; the generation's
// context has ended by then, so none starts again.
func (r *liteFirmwareRefresher) wait() { r.wg.Wait() }
