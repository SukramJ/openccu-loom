// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/model/custom/climate"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
)

// linkLister is the part of a backend that lists an interface's links.
type linkLister interface {
	GetLinks(ctx context.Context, channelAddress string) ([]hmproto.LinkDescription, error)
}

// linkReadTimeout bounds one read of an interface's links. The bring-up and
// the recovery wait for it, and must not hang on an interface process that
// accepts the request and never answers.
const linkReadTimeout = 30 * time.Second

// refreshLinkPeers reads every link of an interface with one request, caches
// the receivers on the sending channels and publishes a
// [hmevent.LinkPeerChangedEvent] for each channel that has receivers or just
// lost its last one. A channel whose receivers did not change is published
// too: a receiver may have joined the model since.
//
// It is best-effort. Without the links a thermostat only misses the activity
// of its linked valves, so a failure is logged and the known links stay.
func refreshLinkPeers(ctx context.Context, unit *central.Unit, interfaceID string, links linkLister, logger *slog.Logger) {
	if unit == nil || unit.ModelRegistry == nil || unit.EventBus == nil || links == nil {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithTimeout(ctx, linkReadTimeout)
	defer cancel()
	// The empty address asks for the links of the whole interface.
	list, err := links.GetLinks(ctx, "")
	if err != nil {
		logger.Debug("link_peers.refresh_failed",
			slog.String("central", unit.Name()),
			slog.String("interface", interfaceID),
			slog.String("err", err.Error()))
		return
	}
	receivers := make(map[string][]string)
	for _, l := range list {
		receivers[l.Sender] = append(receivers[l.Sender], l.Receiver)
	}
	for _, d := range unit.ModelRegistry.List() {
		if d.InterfaceID != interfaceID {
			continue
		}
		for _, ch := range d.Channels() {
			peers := receivers[ch.Address]
			if len(peers) == 0 && len(ch.LinkPeers()) == 0 {
				continue
			}
			slices.Sort(peers)
			peers = slices.Compact(peers)
			// Cached here and not only by the subscriber: the bring-up can
			// read the links before [WireClimateLinkPeerRefresh] subscribes,
			// which then starts from the cache.
			ch.SetLinkPeers(peers)
			unit.EventBus.Publish(hmevent.LinkPeerChangedEvent{
				Base:        hmevent.NewBase(),
				CentralName: unit.Name(),
				Address:     ch.Address,
				Peers:       peers,
			})
		}
	}
}

// sendsHeatDemand reports whether links sent by ch drive a heating actuator.
// A thermostat has other senders as well, whose receivers say nothing about
// the heating of its room: the buttons of a glass thermostat can switch a
// lamp, and the CONDITIONAL_SWITCH channels of an HmIP-BWTH drive a boiler, a
// pump and a dehumidifier.
func sendsHeatDemand(ch *device.Channel) bool {
	if slices.Contains(ch.LinkSourceRoles(), "CONDITIONAL_SWITCH") {
		return false
	}
	return strings.Contains(ch.Type, "CLIMATE") ||
		slices.ContainsFunc(ch.LinkSourceRoles(), func(role string) bool { return strings.Contains(role, "CLIMATE") })
}

// climateOn returns the Climate that ch hosts, or nil.
func climateOn(ch *device.Channel) *climate.Climate {
	if ch == nil {
		return nil
	}
	c, _ := ch.CustomDataPoint().(*climate.Climate)
	return c
}

// actuatorChannels returns the channels that report what the linked channel
// receiver does. A floor heating actuator reports on the linked channel
// itself. A radiator thermostat is linked on a channel without any value
// (HmIP-eTRV channel 6) and reports its valve on the climate channel.
func actuatorChannels(receiver *device.Channel) []*device.Channel {
	if receiver.Parameter(hmenum.ParameterLevel) != nil || receiver.Parameter(hmenum.ParameterState) != nil {
		return []*device.Channel{receiver}
	}
	var out []*device.Channel
	if d := receiver.Device(); d != nil {
		for _, ch := range d.Channels() {
			if climateOn(ch) != nil {
				out = append(out, ch)
			}
		}
	}
	return out
}

// modelChannel returns the channel at addr, or nil if the model has none.
func modelChannel(unit *central.Unit, addr string) *device.Channel {
	d, ok := unit.ModelRegistry.Get(deviceAddressOf(addr))
	if !ok {
		return nil
	}
	return d.Channel(addr)
}

// linkedActuators returns the channels of the actuators that d drives.
func linkedActuators(unit *central.Unit, d *device.Device) []*device.Channel {
	var out []*device.Channel
	for _, ch := range d.Channels() {
		if !sendsHeatDemand(ch) {
			continue
		}
		for _, addr := range ch.LinkPeers() {
			// A link inside the device adds nothing: its own channels are
			// activity sources through the device profile.
			receiver := modelChannel(unit, addr)
			if receiver == nil || receiver.Device() == d {
				continue
			}
			for _, actuator := range actuatorChannels(receiver) {
				if !slices.Contains(out, actuator) {
					out = append(out, actuator)
				}
			}
		}
	}
	return out
}

// linkedTo reports whether d sends a link to the device at address.
func linkedTo(d *device.Device, address string) bool {
	for _, peers := range d.LinkPeerChannels() {
		if slices.ContainsFunc(peers, func(addr string) bool { return deviceAddressOf(addr) == address }) {
			return true
		}
	}
	return false
}

// WireClimateLinkPeerRefresh keeps every [climate.Climate] subscribed to the
// actuators its thermostat is linked to. A wall thermostat without a valve or
// relay of its own derives its activity (heating/idle) from them.
//
// HomeMatic links a thermostat on dedicated channels, not on the one that
// hosts the Climate: an HmIP-WTH sends to a floor heating actuator on channel
// 7 and to a radiator thermostat on channel 1. The links of all channels of
// the device that send a heat demand therefore count ([sendsHeatDemand]);
// links the thermostat only receives, such as those of window contacts, do
// not.
//
// The subscriptions are rebuilt
//
//   - once at wiring, from the links the bring-up may have read before,
//   - on [hmevent.LinkPeerChangedEvent], for the device of the named channel,
//   - on [hmevent.DeviceRemovedEvent], for the devices linked to it,
//   - on [hmevent.RecoveryCompletedEvent] with Result Success or Partial, for
//     every device of the recovered interface.
//
// All of them run as bus handlers, which the bus calls one at a time.
//
// Returns a closer that drops the bus subscriptions. Safe to call on daemon
// shutdown — it does not touch the Climate's own peer closers.
func WireClimateLinkPeerRefresh(unit *central.Unit) func() {
	if unit == nil || unit.EventBus == nil || unit.ModelRegistry == nil {
		return func() {}
	}
	bus := unit.EventBus

	// peerClosers maps a climate channel's address to the closer of its
	// current subscriptions. Only bus handlers touch it.
	peerClosers := make(map[string]func())

	refreshDevice := func(d *device.Device) {
		peers := linkedActuators(unit, d)
		for _, ch := range d.Channels() {
			clim := climateOn(ch)
			if clim == nil {
				continue
			}
			prev := peerClosers[ch.Address]
			if prev == nil && len(peers) == 0 {
				continue
			}
			if prev != nil {
				prev()
			}
			peerClosers[ch.Address] = clim.RefreshLinkPeerActivitySources(peers)
		}
	}

	unsub1 := bus.Subscribe(func(e hmevent.RecoveryCompletedEvent) {
		if e.Result != hmenum.RecoveryResultSuccess && e.Result != hmenum.RecoveryResultPartial {
			return
		}
		for _, d := range unit.ModelRegistry.List() {
			if d.InterfaceID == e.InterfaceID {
				refreshDevice(d)
			}
		}
	})

	unsub2 := bus.Subscribe(func(e hmevent.LinkPeerChangedEvent) {
		if ch := modelChannel(unit, e.Address); ch != nil {
			ch.SetLinkPeers(e.Peers)
			refreshDevice(ch.Device())
		}
	})

	unsub3 := bus.Subscribe(func(e hmevent.DeviceRemovedEvent) {
		for _, d := range unit.ModelRegistry.List() {
			if linkedTo(d, e.Address) {
				refreshDevice(d)
			}
		}
	})

	for _, d := range unit.ModelRegistry.List() {
		for addr, peers := range d.LinkPeerChannels() {
			bus.Publish(hmevent.LinkPeerChangedEvent{
				Base: hmevent.NewBase(), CentralName: unit.Name(), Address: addr, Peers: peers,
			})
		}
	}

	return func() {
		unsub1()
		unsub2()
		unsub3()
	}
}
