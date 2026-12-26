// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package hmenum collects the Homematic-domain enumerations shared
// across the daemon. Wire strings are stable because recorded sessions,
// paramset patches, and generated device profiles all refer to them.
package hmenum

// Interface is the identifier of a CCU interface process. Its String()
// value is exactly the token used in XML-RPC / JSON-RPC URLs, logs, and
// config files; do not change casing.
type Interface string

// Interface values. The string form is the wire token used in CCU URLs
// and config files — do not change casing.
//
// HmIP-Wired is deliberately absent: the CCU exposes a single HmIP-RF
// XML-RPC service that hosts both RF and Wired devices. The
// HmIP-Wired flavour is a [ProductGroup] (ProductGroupHmIPW), derived
// from the device model-name prefix via [ProductGroupForModel].
const (
	InterfaceHmIPRF         Interface = "HmIP-RF"
	InterfaceBidCosRF       Interface = "BidCos-RF"
	InterfaceBidCosWired    Interface = "BidCos-Wired"
	InterfaceVirtualDevices Interface = "VirtualDevices"
	InterfaceCUxD           Interface = "CUxD"
)

// String returns the wire representation.
func (i Interface) String() string { return string(i) }

// IsXMLRPC reports whether the interface speaks XML-RPC.
func (i Interface) IsXMLRPC() bool { _, ok := XMLRPCInterfaces[i]; return ok }

// IsBINRPC reports whether the interface speaks BIN-RPC (CUxD).
func (i Interface) IsBINRPC() bool { _, ok := BINRPCInterfaces[i]; return ok }

// IsJSONRPCOnly reports whether the interface is pull-only via JSON-RPC.
// It holds for none: every interface the daemon supports pushes.
func (i Interface) IsJSONRPCOnly() bool { _, ok := JSONRPCOnlyInterfaces[i]; return ok }

// SupportsRPCCallback reports whether the CCU can push events to us for
// this interface (XML-RPC callback for HTTP interfaces, BIN-RPC for CUxD).
func (i Interface) SupportsRPCCallback() bool {
	_, ok := InterfacesSupportingRPCCallback[i]
	return ok
}

// SupportsFirmwareUpdates reports whether firmware updates can be
// triggered for devices on this interface.
func (i Interface) SupportsFirmwareUpdates() bool {
	_, ok := InterfacesSupportingFirmwareUpdates[i]
	return ok
}

// SupportsInstallMode reports whether pairing/install mode can be opened
// on this interface: HmIP-RF and BidCos-RF. VirtualDevices (aggregated
// groups, no radio) and CUxD (synchronous, returns ErrUnsupported) do not
// qualify. HmIP-Wired has no own interface — it rides the HmIP-RF service,
// so it is covered transitively.
//
// BidCos-Wired does not qualify either: hs485d registers searchDevices and
// no setInstallMode (../OpenCCU-Base/src/hs485d/XmlRpcMethods.cpp:66-71), so
// wired devices are found with the bus scan, see
// [Interface.SupportsDeviceSearch].
func (i Interface) SupportsInstallMode() bool {
	_, ok := InterfacesSupportingInstallMode[i]
	return ok
}

// SupportsConfigRestore reports whether the stored configuration can be
// re-transmitted to a device on this interface via
// `restoreConfigToDevice`. True for BidCos-RF only: rfd implements the
// method, while the HmIP process lists it but answers every call for
// its devices with `-1 Generic error` — measured live against an
// openccu-lite box's HmIP service. hs485d (BidCos-Wired) implements it in
// current firmware (../OpenCCU-Base/src/hs485d/XmlRpcMethods.cpp:448), but
// loom does not offer it there. CUxD and VirtualDevices are excluded.
func (i Interface) SupportsConfigRestore() bool {
	_, ok := InterfacesSupportingConfigRestore[i]
	return ok
}

// SupportsConfigCacheClear reports whether the interface process's cached
// configuration of a device can be discarded via `clearConfigCache`. True
// for BidCos-RF and BidCos-Wired (rfd / hs485d); false for HmIP-RF, whose
// process does not implement the method for its devices, and for CUxD and
// VirtualDevices.
func (i Interface) SupportsConfigCacheClear() bool {
	_, ok := InterfacesSupportingConfigCacheClear[i]
	return ok
}

// SupportsReplace reports whether a paired device on this interface can
// be swapped for a new one via `replaceDevice`. True for BidCos-RF and
// BidCos-Wired (rfd / hs485d); false for HmIP-*, whose process lists the
// method but does not carry out the swap (unverified: no recorded call), for
// CUxD and for VirtualDevices.
func (i Interface) SupportsReplace() bool {
	_, ok := InterfacesSupportingReplace[i]
	return ok
}

// SupportsDeviceSearch reports whether a wired-bus scan (`searchDevices`)
// can be triggered on this interface. True for BidCos-Wired (hs485d)
// only; false for every RF / HmIP / CUxD / VirtualDevices interface.
func (i Interface) SupportsDeviceSearch() bool {
	_, ok := InterfacesSupportingDeviceSearch[i]
	return ok
}

// PairingMethod names how a new device joins an interface. The values are
// public wire strings: `GET /interfaces` reports them.
type PairingMethod string

const (
	// PairingMethodWindow opens a pairing window for a time; the device
	// announces itself ([Interface.SupportsInstallMode]).
	PairingMethodWindow PairingMethod = "window"
	// PairingMethodSearch searches the bus once, which answers with what
	// it found ([Interface.SupportsDeviceSearch]).
	PairingMethodSearch PairingMethod = "search"
)

// String returns the wire representation.
func (m PairingMethod) String() string { return string(m) }

// PairingMethod derives how a new device joins this interface from the two
// capability sets, which never overlap. It is empty for an interface no
// device can be paired on (VirtualDevices, CUxD).
func (i Interface) PairingMethod() PairingMethod {
	switch {
	case i.SupportsInstallMode():
		return PairingMethodWindow
	case i.SupportsDeviceSearch():
		return PairingMethodSearch
	default:
		return ""
	}
}

// SupportsCommunicationTest reports whether the CCU's per-device
// communication/function test can run on this interface. True for the
// radio interfaces (HmIP-RF, BidCos-RF, BidCos-Wired); false for
// VirtualDevices and CUxD.
func (i Interface) SupportsCommunicationTest() bool {
	_, ok := InterfacesSupportingCommunicationTest[i]
	return ok
}

// SupportsTeams reports whether channel team assignment (`setTeam` /
// `listTeams`) is available on this interface. True for BidCos-RF and
// HmIP-RF; false for BidCos-Wired, CUxD and VirtualDevices.
func (i Interface) SupportsTeams() bool {
	_, ok := InterfacesSupportingTeams[i]
	return ok
}

// PushesConfigPending reports whether this interface — taken on its
// own — delivers reliable CONFIG_PENDING events on MASTER writes.
// True for HmIP-*; false for BidCos-* (CONFIG_PENDING is unreliable;
// `interface_client.put_paramset` polls MASTER on BidCos for that
// reason), CUxD (synchronous), and the bulk of the VirtualDevices
// interface.
//
// VirtualDevices is mixed: it hosts HmIP-flavored virtual devices
// (e.g. HmIP-HEATING groups) where CONFIG_PENDING does work, plus
// BidCos-flavored ones where it doesn't. The interface itself can't
// answer that — callers should additionally consult
// [PushesConfigPendingFor], which factors in the device's product
// group / model name and falls back to this interface check.
func (i Interface) PushesConfigPending() bool {
	_, ok := InterfacesPushingConfigPending[i]
	return ok
}

// PushesConfigPendingFor reports whether MASTER paramset writes for a
// *device* described by (interface, productGroup) emit reliable
// CONFIG_PENDING events. The product group wins over the interface
// classification — an HmIP-HEATING virtual device sits on the VirtualDevices
// interface but behaves like an HmIP-RF device for the purposes of
// CONFIG_PENDING.
func PushesConfigPendingFor(iface Interface, group ProductGroup) bool {
	switch group { //nolint:exhaustive // Virtual and Unknown groups fall through to the interface-level PushesConfigPending check
	case ProductGroupHmIP, ProductGroupHmIPW:
		return true
	case ProductGroupHM, ProductGroupHmW:
		return false
	}
	return iface.PushesConfigPending()
}

// Classification sets that drive protocol selection and capability
// computation. Keep in sync with SPECIFICATION.md §5.1 — the contract
// tests in tests/contract/ assert exactly these memberships.
var (
	// XMLRPCInterfaces speak XML-RPC over HTTP with an HTTP callback.
	XMLRPCInterfaces = map[Interface]struct{}{
		InterfaceHmIPRF:         {},
		InterfaceBidCosRF:       {},
		InterfaceBidCosWired:    {},
		InterfaceVirtualDevices: {},
	}

	// BINRPCInterfaces speak BIN-RPC over raw TCP with a BIN-RPC callback.
	BINRPCInterfaces = map[Interface]struct{}{
		InterfaceCUxD: {},
	}

	// JSONRPCOnlyInterfaces speak only JSON-RPC (no push). It stays empty:
	// every interface the daemon supports pushes.
	JSONRPCOnlyInterfaces = map[Interface]struct{}{}

	// InterfacesSupportingRPCCallback is the union of push-capable
	// interfaces. Equals every configurable interface.
	InterfacesSupportingRPCCallback = unionInterfaces(XMLRPCInterfaces, BINRPCInterfaces)

	// InterfacesRequiringPeriodicRefresh is an alias of JSONRPCOnlyInterfaces
	// and empty, because every interface pushes.
	InterfacesRequiringPeriodicRefresh = JSONRPCOnlyInterfaces

	// InterfacesSupportingFirmwareUpdates lists the interfaces for which
	// firmware update triggers are defined.
	InterfacesSupportingFirmwareUpdates = map[Interface]struct{}{
		InterfaceBidCosRF:    {},
		InterfaceBidCosWired: {},
		InterfaceHmIPRF:      {},
	}

	// LinkableInterfaces is an alias for the firmware-updatable set:
	// direct links exist on the same three interfaces.
	LinkableInterfaces = InterfacesSupportingFirmwareUpdates

	// InterfacesSupportingInstallMode lists the interfaces on which a
	// pairing/install-mode window can be opened. VirtualDevices and CUxD
	// cannot pair new physical devices; BidCos-Wired finds them with a bus
	// scan instead, see [InterfacesSupportingDeviceSearch]. The two sets
	// never overlap.
	InterfacesSupportingInstallMode = map[Interface]struct{}{
		InterfaceBidCosRF: {},
		InterfaceHmIPRF:   {},
	}

	// InterfacesSupportingConfigRestore lists the interfaces on which the
	// stored configuration can be sent to a device again with
	// `restoreConfigToDevice`: BidCos-RF only. The HmIP process lists the
	// method but answers every call for its devices with
	// `-1 Generic error` (measured live). hs485d (BidCos-Wired)
	// implements it in current firmware, but loom does not offer it there.
	InterfacesSupportingConfigRestore = map[Interface]struct{}{
		InterfaceBidCosRF: {},
	}

	// InterfacesSupportingConfigCacheClear lists the interfaces whose
	// daemon exposes `clearConfigCache`. rfd (BidCos-RF) and hs485d
	// (BidCos-Wired) implement it; HMIPServer (HmIP-RF) does not for its
	// devices, and CUxD / VirtualDevices keep no such cache.
	InterfacesSupportingConfigCacheClear = map[Interface]struct{}{
		InterfaceBidCosRF:    {},
		InterfaceBidCosWired: {},
	}

	// InterfacesSupportingReplace lists the interfaces whose daemon
	// exposes `listReplaceableDevices` / `replaceDevice`. rfd
	// (BidCos-RF) and hs485d (BidCos-Wired) implement the swap; the HmIP
	// process lists the methods but does not carry it out (unverified: no
	// recorded call), and CUxD / VirtualDevices have no such concept.
	InterfacesSupportingReplace = map[Interface]struct{}{
		InterfaceBidCosRF:    {},
		InterfaceBidCosWired: {},
	}

	// InterfacesSupportingDeviceSearch lists the interfaces whose daemon
	// exposes the wired-bus scan `searchDevices`. Only hs485d
	// (BidCos-Wired) implements it — RF pairing uses setInstallMode +
	// addDevice, not a bus scan, and HmIP / CUxD / VirtualDevices have no
	// bus to scan.
	InterfacesSupportingDeviceSearch = map[Interface]struct{}{
		InterfaceBidCosWired: {},
	}

	// InterfacesSupportingCommunicationTest lists the radio interfaces on
	// which the CCU's per-device communication test can run. HmIP-RF,
	// BidCos-RF and BidCos-Wired reach real devices over the bus/radio;
	// VirtualDevices (aggregated groups, no radio) and CUxD are excluded.
	InterfacesSupportingCommunicationTest = map[Interface]struct{}{
		InterfaceHmIPRF:      {},
		InterfaceBidCosRF:    {},
		InterfaceBidCosWired: {},
	}

	// InterfacesSupportingTeams lists the interfaces whose daemon exposes
	// `setTeam` / `listTeams` (channel team assignment, e.g. smoke
	// detectors). rfd (BidCos-RF) and HMIPServer (HmIP-RF) list both methods;
	// BidCos-Wired, CUxD and VirtualDevices do not. HmIP-Wired rides the
	// HmIP-RF service transitively.
	InterfacesSupportingTeams = map[Interface]struct{}{
		InterfaceBidCosRF: {},
		InterfaceHmIPRF:   {},
	}

	// InterfacesPushingConfigPending lists the interfaces that emit
	// reliable CONFIG_PENDING events on a MASTER write. HmIP devices
	// do; BidCos devices are treated as not doing so, which is not
	// verified against rfd or hs485d.
	// VirtualDevices and CUxD are synchronous and don't participate
	// in the CONFIG_PENDING flow either.
	//
	// The SPA reads the per-device projection of this set
	// (DeviceSummary.master_pushes_config_pending) to choose its
	// post-save refresh strategy.
	InterfacesPushingConfigPending = map[Interface]struct{}{
		InterfaceHmIPRF: {},
	}
)

// InterfaceRPCServerType maps each Interface to the [RPCServerType] that
// would handle its callbacks. Unknown interfaces map to
// [RPCServerTypeNone].
//
// It does NOT drive a dispatcher: the XML-RPC callback server routes by URL
// path and the BIN-RPC one by the interface id in the envelope, neither of
// them through this table. Its only reader is
// [client.RPCServerTypeForInterface], whose own doc says the same — it is the
// answer a future callback-server caller should reach for, not a record of
// one that exists. Saying otherwise invited a reader to change routing here.
//
// Note: CUxD maps to [RPCServerTypeNone] here because openccu-loom routes
// CUxD through a dedicated BIN-RPC callback server, not the XML-RPC
// server. Callers that need to distinguish the BIN-RPC path should check
// [Interface.IsBINRPC] in addition to consulting this map.
var InterfaceRPCServerType = map[Interface]RPCServerType{
	InterfaceBidCosRF:       RPCServerTypeXMLRPC,
	InterfaceBidCosWired:    RPCServerTypeXMLRPC,
	InterfaceHmIPRF:         RPCServerTypeXMLRPC,
	InterfaceVirtualDevices: RPCServerTypeXMLRPC,
	InterfaceCUxD:           RPCServerTypeNone,
}

func unionInterfaces(sets ...map[Interface]struct{}) map[Interface]struct{} {
	out := make(map[Interface]struct{})
	for _, s := range sets {
		for k := range s {
			out[k] = struct{}{}
		}
	}
	return out
}
