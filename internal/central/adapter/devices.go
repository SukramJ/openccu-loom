// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// DevicesAdapter implements handlers.DeviceIndex across every
// registered Unit.
type DevicesAdapter struct {
	registry *central.Registry
	writer   *client.ValueWriter
}

// NewDevicesAdapter constructs an adapter.
func NewDevicesAdapter(r *central.Registry) *DevicesAdapter {
	return &DevicesAdapter{registry: r}
}

// WithWriter attaches the per-central value writer so the adapter can
// reach individual backends (used by RefreshDevices). Optional —
// without a writer the refresh path is a no-op.
func (a *DevicesAdapter) WithWriter(w *client.ValueWriter) *DevicesAdapter {
	a.writer = w
	return a
}

// Devices returns every device across every central, sorted by
// address.
func (a *DevicesAdapter) Devices() []*device.Device {
	if a.registry == nil {
		return nil
	}
	var out []*device.Device
	for _, u := range a.registry.List() {
		out = append(out, u.ModelRegistry.List()...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

// Device resolves a device by address, provided exactly one central holds it.
//
// An address is unique within one CCU but not across a registry holding
// several: the virtual-remote roots (BidCoS-RF, BidCos-Wir, HmIP-RCV-1) and
// the INT000* group devices repeat verbatim on every CCU, which is why the
// routing keys namespace themselves per central (see internal/routingkey).
// [central.Registry.List] walks in central-name order, so first-match served
// the alphabetically first CCU's device for those addresses — one
// installation's data under a bare address, and the later CCUs unreachable
// through every address-keyed surface.
//
// Resolving them correctly needs the central alongside the address. A request
// bound to a central (see [central.Registry.Scoped]) carries it, and the
// lookup consults that central only. An unbound caller does not, so an
// ambiguous address resolves to nothing: answering "not found" is wrong in a
// way the caller can see, while answering with an arbitrary CCU's device is
// wrong in a way it cannot. Single-CCU installations are unaffected, and so is
// every address only one central holds.
func (a *DevicesAdapter) Device(ctx context.Context, address string) (*device.Device, bool) {
	d, _, ok := a.Resolve(ctx, address)
	return d, ok
}

// Resolve is [DevicesAdapter.Device] plus the name of the central the device
// was resolved on, so a caller that goes on to read that central's state does
// not have to look the address up a second time — a second, unbound lookup
// could name a different CCU than the one the device came from.
func (a *DevicesAdapter) Resolve(ctx context.Context, address string) (dev *device.Device, centralName string, ok bool) {
	if a.registry == nil {
		return nil, "", false
	}
	d, name, err := resolveUniqueDevice(ctx, a.registry, address)
	if err != nil || d == nil {
		return nil, "", false
	}
	return d, name, true
}

// RefreshDevices asks every interface for its device list and brings in the
// devices the model does not hold, on the path a newDevices callback takes;
// the names are read again on the way. The hold on new devices applies as it
// does to a callback, and a device the CCU no longer lists stays in the
// model. An interface that fails does not stop the others; its error is part
// of the returned one.
func (a *DevicesAdapter) RefreshDevices(ctx context.Context) error {
	if a.registry == nil {
		return errors.New("adapter: no registry wired")
	}
	if a.writer == nil {
		// Without the value writer we have no backend handle, so there is
		// nothing to ask.
		return nil
	}
	var errs []error
	for _, u := range a.registry.List() {
		// An interface without a device in the model is known by its client
		// only.
		ids := make(map[string]struct{})
		for _, e := range u.Clients.List() {
			ids[e.InterfaceID] = struct{}{}
		}
		for _, dev := range u.ModelRegistry.List() {
			ids[dev.InterfaceID] = struct{}{}
		}
		for _, id := range slices.Sorted(maps.Keys(ids)) {
			if err := a.refreshInterface(ctx, u, id); err != nil {
				errs = append(errs, fmt.Errorf("adapter: refresh %s on %s: %w", id, u.Name(), err))
			}
		}
	}
	return errors.Join(errs...)
}

// refreshInterface is the per-interface half of [DevicesAdapter.RefreshDevices].
func (a *DevicesAdapter) refreshInterface(ctx context.Context, u *central.Unit, interfaceID string) error {
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	backend, ok := a.writer.Backend(u.Name(), iface)
	if !ok {
		return nil // not connected yet; its bring-up reads the inventory
	}
	descs, err := backend.ListDevices(ctx)
	if err != nil {
		return err
	}
	descs, _ = admitDevices(ctx, u, iface, descs)
	if len(descs) == 0 {
		return nil
	}
	if err := u.IngestDevices(ctx, interfaceID, descs); err != nil {
		return err
	}
	// Booking announces a device, so it covers only what the model holds.
	modelled := make([]hmproto.DeviceDescription, 0, len(descs))
	for i := range descs {
		if _, ok := u.ModelRegistry.Get(deviceAddressOf(descs[i].Address)); ok {
			modelled = append(modelled, descs[i])
		}
	}
	u.Devices.HandleNewDevices(ctx, iface, modelled)
	return nil
}

// CentralOf returns the name of the central that owns the device.
// Empty string when the device is unknown. It resolves by address alone and
// takes no request binding, so an address that exists on several CCUs is
// attributed to the first one by name; a caller that serves a request bound to
// a central resolves through [DevicesAdapter.Resolve] instead.
func (a *DevicesAdapter) CentralOf(address string) string {
	if a.registry == nil {
		return ""
	}
	for _, u := range a.registry.List() {
		if _, ok := u.ModelRegistry.Get(address); ok {
			return u.Name()
		}
	}
	return ""
}

// HoldsDevice reports whether a central of that name is registered and
// whether it holds the device behind address; see
// [central.Registry.HoldsDevice]. A nil registry knows no central.
func (a *DevicesAdapter) HoldsDevice(centralName, address string) (known, holds bool) {
	if a.registry == nil {
		return false, false
	}
	return a.registry.HoldsDevice(centralName, address)
}

// ChannelMeta implements handlers.ChannelInfoReader: it resolves the
// device address, model, channel type and owning central for a channel
// address, so the config-export endpoint can stamp them onto the
// exported snapshot. Reports false when no central the request may consult
// (see [requestUnits]) holds the channel.
func (a *DevicesAdapter) ChannelMeta(
	ctx context.Context, channelAddress string,
) (deviceAddress, model, channelType, centralName string, ok bool) {
	u, dev, found := unitHolding(ctx, a.registry, deviceAddressOf(channelAddress))
	if !found {
		return "", "", "", "", false
	}
	ch := dev.Channel(channelAddress)
	if ch == nil {
		// The device exists but not that channel number — the export
		// would name a channel the CCU does not have.
		return "", "", "", "", false
	}
	return dev.Address, dev.Model, ch.Type, u.Name(), true
}

// SerialSuffix delegates to the registry's central → serial-suffix mapping
// so the device endpoints can stamp the canonical `unique_id` onto their
// summaries. Empty string when the central is unknown.
func (a *DevicesAdapter) SerialSuffix(centralName string) string {
	if a.registry == nil {
		return ""
	}
	return a.registry.SerialSuffix(centralName)
}

// Released delegates the onboarding-release state to the registry, so the
// REST surface can tell an ecosystem consumer which devices are finished.
//
// This surface deliberately still LISTS an unreleased device — the Config
// UI must see it to configure it — so the state travels as a field rather
// than as a filter. An unknown address reports released. A request bound to
// a central asks that central alone; see [central.Registry.Released].
func (a *DevicesAdapter) Released(ctx context.Context, address string) bool {
	if a.registry == nil {
		return true
	}
	return a.registry.Released(ctx, address)
}

// DataPointWriterAdapter routes SetValue calls to the right
// central's InterfaceClient via [ValueWriter] per central.
type DataPointWriterAdapter struct {
	registry *central.Registry
	writer   ValueWriter
}

// ValueWriter is the write-path contract every central's client
// layer exposes. Implementations live in the client package.
type ValueWriter interface {
	SetValue(ctx context.Context, centralName, interfaceID, channelAddress string,
		parameter hmenum.Parameter, value any, priority hmenum.CommandPriority) error
}

// ParamsetValueWriter is the optional extension a [ValueWriter] carries
// when it can write several parameters of one paramset in a single call.
//
// It is what lets a data point reach the device atomically where the
// semantics require it — a bounded switch-on has to carry its auto-off
// in the same write, or the two travel as separate radio transmissions
// out of a duty-cycle budget the following stop command needs. Writers
// without the capability keep working; the data point falls back to an
// ordered pair of single writes.
type ParamsetValueWriter interface {
	ValueWriter
	PutParamset(ctx context.Context, centralName, interfaceID, channelAddress string,
		paramsetKey hmenum.ParamsetKey, values map[string]any, priority hmenum.CommandPriority) error
}

// NewDataPointWriterAdapter wires the adapter. `writer` may be nil
// when the daemon runs read-only (e.g. during setup).
func NewDataPointWriterAdapter(r *central.Registry, w ValueWriter) *DataPointWriterAdapter {
	return &DataPointWriterAdapter{registry: r, writer: w}
}

// ErrNoWriter is returned when the adapter was constructed without a
// concrete ValueWriter.
var ErrNoWriter = errors.New("adapter: no value writer wired")

// SetValue implements handlers.DataPointWriter. It finds the device that owns
// channelAddress and dispatches through that central's writer.
//
// The lookup is address-keyed, so it carries the constraint documented on
// [DevicesAdapter.Device]: unless ctx binds the request to one central, a
// channel whose address exists on several CCUs is refused rather than written
// on an arbitrary one. Delivering a command to
// the wrong installation's hardware is the one outcome that cannot be
// noticed from the outside.
func (a *DataPointWriterAdapter) SetValue(
	ctx context.Context, channelAddress string, parameter hmenum.Parameter,
	value any, priority hmenum.CommandPriority,
) error {
	if a.writer == nil {
		return ErrNoWriter
	}
	deviceAddr := deviceAddressOf(channelAddress)
	dev, centralName, err := resolveUniqueDevice(ctx, a.registry, deviceAddr)
	if err != nil {
		return err
	}
	if dev == nil {
		return fmt.Errorf("adapter: device %s not found", deviceAddr)
	}
	// A modelled channel is written through [device.Channel.Set], the gate
	// REST, WS and the MQTT sink all pass: the operator channel lock
	// (ErrChannelOperationLocked), validation against the parameter
	// descriptor and writability. This adapter is what MCP set_datapoint
	// and the inbound webhook write through; going straight to the
	// backend let an assistant actuate a locked channel and send a value
	// to a read-only parameter. A channel the model does not carry keeps
	// the raw path — there is nothing to validate against.
	if ch := dev.Channel(channelAddress); ch != nil && ch.Writer() != nil && ch.Parameter(parameter) != nil {
		pv, ok := value.(hmtypes.ParamValue)
		if !ok {
			var err error
			if pv, err = hmtypes.NewParamValue(value); err != nil {
				return fmt.Errorf("adapter: %s: %w", parameter, err)
			}
		}
		return ch.Set(ctx, hmenum.ParamsetKeyValues, parameter, pv, device.SetOptions{
			Validate:   true,
			Optimistic: true,
			Priority:   priority,
			Source:     "adapter:DataPointWriterAdapter",
		})
	}
	return a.writer.SetValue(ctx, centralName, dev.InterfaceID, channelAddress, parameter, value, priority)
}

// resolveUniqueDevice finds the device with the given address and the name of
// the central that holds it, among the centrals ctx may consult (see
// [requestUnits]).
//
// Returns (nil, "", nil) when no such central holds the address, and an error
// naming every candidate when more than one does — the caller has not said
// which installation it means, and picking one silently routes reads and
// writes to a foreign CCU. A request bound to a central consults that central
// only, so it never sees more than one candidate.
func resolveUniqueDevice(ctx context.Context, reg *central.Registry, deviceAddress string) (*device.Device, string, error) {
	var (
		found      *device.Device
		foundOn    string
		candidates []string
	)
	for _, u := range requestUnits(ctx, reg) {
		d, ok := u.ModelRegistry.Get(deviceAddress)
		if !ok {
			continue
		}
		candidates = append(candidates, u.Name())
		if found == nil {
			found, foundOn = d, u.Name()
		}
	}
	if len(candidates) > 1 {
		return nil, "", fmt.Errorf("adapter: device %s exists on several centrals (%s); the address alone does not say which",
			deviceAddress, strings.Join(candidates, ", "))
	}
	return found, foundOn, nil
}

// The domain rule is [hmtypes.DeviceAddress], which cuts at the FIRST colon.
// This copy cuts at the last one. The two agree on every address with at most
// one colon, and none of the device descriptions godevccu embeds holds one
// with more. Nothing in them says which half a two-colon address would name,
// so the copies are left as they are rather than folded onto a convention
// no source carries.
func deviceAddressOf(channel string) string {
	for i := len(channel) - 1; i >= 0; i-- {
		if channel[i] == ':' {
			return channel[:i]
		}
	}
	return channel
}
