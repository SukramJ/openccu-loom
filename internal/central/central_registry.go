// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package central

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/internal/wiring"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmreqctx"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// Registry holds every configured [*Unit] keyed by name.
// Multi-CCU support (ADR 0002) requires this registry as the entry
// point for every cross-cutting concern — REST, MQTT, UI iterate it
// to aggregate state across CCUs.
type Registry struct {
	mu    sync.RWMutex
	items map[string]*Unit

	// wireMu serializes every membership transition against the observer
	// fan-out, and is held while an observer or an unwire runs. It is a
	// second lock rather than a reuse of mu because observers read the
	// registry (List, Get, SerialSuffix) while they wire themselves, and mu
	// is what those reads take.
	//
	// The one rule it imposes: an observer must not itself Register,
	// Unregister or OnRegister. No collaborator needs to, and the
	// alternative — running observers outside the lock — reopens the window
	// where a replay and a concurrent Register wire the same unit twice.
	wireMu sync.Mutex
	// observers holds every registered observer in registration order, which
	// is the order they are run in for each unit.
	observers []*centralObserver
	// unwires is the ledger of what each observer attached to each central,
	// keyed by central name and kept in attach order.
	unwires map[string][]attachedUnwire

	// manifest records what each observer *claims* to wire, declared by
	// the wiring code as it attaches (ADR 0065). unwires answers "what is
	// currently attached"; manifest answers "what was ever meant to be" —
	// and the difference is the whole point, because a wire call that is
	// deleted, skipped by a nil guard or never reached leaves neither.
	manifest *wiring.Manifest
}

// Observer is wired for every unit that enters the registry: the ones
// already present when it is registered AND every one registered afterwards.
// It returns the teardown for whatever it attached, or nil when it attached
// nothing.
//
// It exists because the daemon's second-largest defect class was a
// collaborator that walked the registry once at boot and never learned about a
// CCU adopted later — measurement history stayed empty, no webhook was ever
// sent, WebSocket topics carried nothing. Every one of those is a boot walk
// that should have been an observer, and the replay over the units already
// present is what makes the two cases one case.
type Observer func(u *Unit) (unwire func())

// centralObserver is one registered observer. It is tracked by pointer so a
// removal can find exactly its own attachments in the ledger.
type centralObserver struct {
	observe Observer
}

// attachedUnwire is one observer's teardown for one central.
type attachedUnwire struct {
	owner  *centralObserver
	unwire func()
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return NewRegistryWithManifest(wiring.NewManifest())
}

// NewRegistryWithManifest returns an empty registry that records its
// seams into m.
//
// It exists because the manifest has to outlive the registry's own
// construction. The composition root wires several things before the
// registry exists — the audit overlay's cipher and secret transform among
// them — and a manifest created by [NewRegistry] could not hold their
// seams, so the one place where a missing seam means credentials in
// cleartext was the one place the manifest could not see. Building the
// manifest first and handing it over closes that.
//
// A nil manifest is replaced with a fresh one rather than accepted:
// [wiring.Manifest] tolerates nil, but a registry that silently recorded
// nothing would make every guard reading it pass for the wrong reason.
func NewRegistryWithManifest(m *wiring.Manifest) *Registry {
	if m == nil {
		m = wiring.NewManifest()
	}
	return &Registry{
		items:    make(map[string]*Unit),
		unwires:  make(map[string][]attachedUnwire),
		manifest: m,
	}
}

// Manifest returns the ledger of declared per-central seams. Never nil
// for a registry built by [NewRegistry]; a nil *Registry returns nil,
// which [wiring.Manifest] handles.
func (r *Registry) Manifest() *wiring.Manifest {
	if r == nil {
		return nil
	}
	return r.manifest
}

// OnRegisterDeclared is [Registry.OnRegister] with the seam written
// down: it declares s in the registry's manifest, then attaches observe.
//
// Prefer it everywhere. Plain OnRegister wires just as correctly; what
// it cannot do is leave a trace, and a seam that declares nothing can
// only be looked for by name. Name matching is what let a whole
// eviction subsystem — store method, overlay method, unit tests, a doc
// comment naming its trigger — reach production with no line anywhere
// calling it, and no guard able to see the gap (ADR 0065).
//
// The declaration happens first, so a seam whose observer panics on
// some central still shows in the ledger as attempted rather than
// silently absent.
func (r *Registry) OnRegisterDeclared(s wiring.Seam, observe Observer) (remove func()) {
	r.Manifest().Declare(s)
	return r.OnRegister(observe)
}

// OnRegister registers observe for every central in the registry — those
// already registered are wired immediately, in List order, and every later
// [Registry.Register] runs it too. The returned remove detaches everything
// observe attached and stops it receiving further centrals; it is idempotent.
//
// This is the sanctioned way to wire something per central. A boot walk plus a
// separate runtime-adopt hook is the same wiring written twice, and the second
// half is what gets forgotten.
func (r *Registry) OnRegister(observe Observer) (remove func()) {
	if r == nil || observe == nil {
		return func() {}
	}
	entry := &centralObserver{observe: observe}

	r.wireMu.Lock()
	r.observers = append(r.observers, entry)
	for _, u := range r.List() {
		r.attachLocked(entry, u)
	}
	r.wireMu.Unlock()

	var once sync.Once
	return func() { once.Do(func() { r.removeObserver(entry) }) }
}

// attachLocked runs one observer for one unit and records what it attached.
// Caller holds wireMu.
func (r *Registry) attachLocked(entry *centralObserver, u *Unit) {
	if u == nil {
		return
	}
	unwire := entry.observe(u)
	if unwire == nil {
		return
	}
	if r.unwires == nil {
		r.unwires = make(map[string][]attachedUnwire)
	}
	name := u.Name()
	r.unwires[name] = append(r.unwires[name], attachedUnwire{owner: entry, unwire: unwire})
}

// removeObserver drops entry from the observer list and runs every unwire it
// attached, newest central first so the teardown mirrors the attach.
func (r *Registry) removeObserver(entry *centralObserver) {
	r.wireMu.Lock()
	defer r.wireMu.Unlock()

	r.observers = slices.DeleteFunc(r.observers, func(o *centralObserver) bool { return o == entry })

	names := make([]string, 0, len(r.unwires))
	for name := range r.unwires {
		names = append(names, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, name := range names {
		kept := r.unwires[name][:0]
		var run []func()
		for _, a := range r.unwires[name] {
			if a.owner == entry {
				run = append(run, a.unwire)
				continue
			}
			kept = append(kept, a)
		}
		if len(kept) == 0 {
			delete(r.unwires, name)
		} else {
			r.unwires[name] = kept
		}
		for _, r := range slices.Backward(run) {
			r()
		}
	}
}

// ErrAlreadyRegistered is returned on duplicate Register.
var ErrAlreadyRegistered = errors.New("central: name already registered")

// Register adds c and runs every registered [Observer] for it, in
// registration order. Returns [ErrAlreadyRegistered] when the name is already
// taken — a rejected registration wires nothing, because a subscription for a
// unit the registry does not hold has no teardown path.
func (r *Registry) Register(c *Unit) error {
	if c == nil || c.Name() == "" {
		return errors.New("central: cannot register nil / unnamed unit")
	}
	r.wireMu.Lock()
	defer r.wireMu.Unlock()

	r.mu.Lock()
	if _, ok := r.items[c.Name()]; ok {
		r.mu.Unlock()
		return ErrAlreadyRegistered
	}
	r.items[c.Name()] = c
	r.mu.Unlock()

	for _, entry := range r.observers {
		r.attachLocked(entry, c)
	}
	return nil
}

// Get returns the unit bound to name.
func (r *Registry) Get(name string) (*Unit, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.items[name]
	return c, ok
}

// Scoped returns the units a request may resolve a device address on: every
// unit in name order for an unscoped ctx, the one bound unit for a ctx carrying
// [hmreqctx.CentralScope], and none when that central is not registered. A
// scoped request never falls back to another CCU — answering from the wrong
// one is the failure the scope exists to prevent, so "not here" stays empty.
//
// An address lookup that holds the request's ctx walks this instead of
// [Registry.List].
func (r *Registry) Scoped(ctx context.Context) []*Unit {
	name, scoped := hmreqctx.CentralScope(ctx)
	if !scoped {
		return r.List()
	}
	if u, ok := r.Get(name); ok && u != nil {
		return []*Unit{u}
	}
	return nil
}

// OpenDiagnoses returns the open diagnoses of every central ctx may see
// ([Registry.Scoped]), in central name order and by key within a central;
// a non-empty centralName narrows it to that central.
func (r *Registry) OpenDiagnoses(ctx context.Context, centralName string) []hmevent.Diagnosis {
	var out []hmevent.Diagnosis
	for _, u := range r.Scoped(ctx) {
		if u == nil || (centralName != "" && u.Name() != centralName) {
			continue
		}
		out = append(out, u.Diagnoses.Open()...)
	}
	return out
}

// HoldsDevice reports whether a central named central is registered and
// whether it holds the device behind address, which may be a device or a
// channel address. It is the check the REST device-route guard runs before it
// binds a request to that central.
//
// A central holds a device in three places, and the device routes address
// all of them: its model (a paired, released device), its inbox (a device the
// CCU offers for pairing, which POST /devices/{addr}/accept addresses), and
// the queue of devices this daemon holds back after pairing (which
// POST /devices/{addr}/release addresses). Counting the model alone would
// answer 404 to an accept or a release that names its central.
func (r *Registry) HoldsDevice(central, address string) (known, holds bool) {
	u, ok := r.Get(central)
	if !ok || u == nil {
		return false, false
	}
	if address == "" {
		return true, false
	}
	if i := strings.LastIndexByte(address, ':'); i >= 0 {
		address = address[:i]
	}
	if u.ModelRegistry != nil {
		if _, held := u.ModelRegistry.Get(address); held {
			return true, true
		}
	}
	if u.HubModel != nil && u.HubModel.Inbox != nil {
		inbox := u.HubModel.Inbox.List()
		for i := range inbox {
			if inbox[i].Address == address {
				return true, true
			}
		}
	}
	if u.Devices != nil {
		for _, p := range u.Devices.PendingDevices() {
			if p.Address == address {
				return true, true
			}
		}
	}
	return true, false
}

// SerialSuffix returns the routing-key central-id discriminator for the
// named central: the last-10 lower suffix ([routingkey.SerialSuffix]) of
// its key anchor, which outlives a move to new hardware (ADR 0096). It feeds the canonical external
// unique_id for hub / internal / virtual-remote addresses (normal
// devices need no prefix). The serial is only known post-connect, so an
// unknown or not-yet-connected central yields an empty suffix; callers
// building hub-level keys must tolerate that (hub keys are themselves
// only built for post-connect entities — see
// docs/external-clients/ha-unique-id-migration.md).
func (r *Registry) SerialSuffix(name string) string {
	r.mu.RLock()
	c, ok := r.items[name]
	r.mu.RUnlock()
	if !ok || c == nil {
		return ""
	}
	return routingkey.SerialSuffix(c.SystemInformation().KeySerial)
}

// Released reports whether a device has finished onboarding and may be
// adopted by an ecosystem. Unknown addresses and devices that never
// entered the wizard report true, so absence of a hold reads as
// released — the same rule the persisted queue uses.
//
// A bare device address is not a key across centrals, so every holder is
// consulted and a single hold wins: a device withheld on one CCU is not
// released, whatever a same-named device on another CCU says. Three of the
// firmware's address spaces are minted per CCU rather than globally, so the
// collision is structural and not a corner case — the BidCoS central device's
// serial is the compile-time literal at
// ../OpenCCU-Base/src/rfd/RFCentral.cpp:37 (`serial="BidCoS-RF";`, with
// `type="HM-RCV-50";` at :36) and is identical in every rfd build; an HmIP
// group's legacy device address is built from a per-CCU group-id counter;
// and the HmIP server's legacy virtual remote counts its id from 1 per
// instance, so HmIP-RCV-1 exists on every CCU. See interface_id.go for the same rule stated
// at the point where wire IDs are scoped, and internal/routingkey/uniqueid.go
// for the virtual-remote roots it already special-cases.
//
// Returning the first match instead made the answer depend on
// [Registry.List]'s name ordering, so renaming a central silently flipped the
// verdict for a device still in the onboarding wizard.
//
// VCU-prefixed HmIP device addresses are the one space that is device-borne
// and does not collide, but the caller has only an address and cannot tell the
// spaces apart, so the combining rule applies to all of them.
//
// A request bound to a central (see [Registry.Scoped]) is not in that
// position: it names the address space, so only that central's hold counts.
// A device released on one CCU reads released there even while a same-named
// device on another CCU is still held back.
func (r *Registry) Released(ctx context.Context, address string) bool {
	for _, u := range r.Scoped(ctx) {
		if u == nil || u.ModelRegistry == nil || u.Devices == nil {
			continue
		}
		d, ok := u.ModelRegistry.Get(address)
		if !ok || d == nil {
			continue
		}
		if !u.Devices.IsReleased(hmtypes.ParseWireInterfaceID(d.InterfaceID), d.Address) {
			return false
		}
	}
	return true
}

// CanonicalSerial returns the canonical (last-10, case-preserved) serial of
// the named central, or "" when it is unknown or unresolved. This is the exact
// string GET /system/ccu reports; consumers that must line up with that
// surface — the mDNS ccus= advertisement HA de-dupes discovery on — use this
// rather than the lower-cased [SerialSuffix] routing form.
func (r *Registry) CanonicalSerial(name string) string {
	r.mu.RLock()
	c, ok := r.items[name]
	r.mu.RUnlock()
	if !ok || c == nil {
		return ""
	}
	return routingkey.CanonicalSerial(c.SystemInformation().Serial)
}

// CanonicalKeySerial returns the canonical (last-10, case-preserved) key
// anchor of the named central (ADR 0096), or "" when it is unknown or
// unresolved. It equals [Registry.CanonicalSerial] until the central has
// moved to new hardware.
func (r *Registry) CanonicalKeySerial(name string) string {
	r.mu.RLock()
	c, ok := r.items[name]
	r.mu.RUnlock()
	if !ok || c == nil {
		return ""
	}
	return routingkey.CanonicalSerial(c.SystemInformation().KeySerial)
}

// List returns every registered unit sorted by name for stable
// iteration.
func (r *Registry) List() []*Unit {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]*Unit, 0, len(r.items))
	for _, c := range r.items {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// ConfiguredInterfaceIDs is the set of wire interface ids every registered
// central is configured with ([Unit.ConfiguredInterfaceIDs]). A restart that
// drops an interface registers a new unit without it, so the set follows the
// configuration the centrals run on, not the one they booted with.
func (r *Registry) ConfiguredInterfaceIDs() map[string]bool {
	out := map[string]bool{}
	if r == nil {
		return out
	}
	for _, u := range r.List() {
		for _, id := range u.ConfiguredInterfaceIDs() {
			out[id] = true
		}
	}
	return out
}

// Unregister atomically removes the central with the given name and runs every
// observer unwire attached to it, in reverse attach order. Returns true when an
// entry was found and removed, false when the name was not registered.
//
// The unwires run here and not at the call site because that is the only place
// that sees every observer: a removed central whose subscriptions stay live
// keeps publishing on planes it no longer belongs to.
func (r *Registry) Unregister(name string) bool {
	r.wireMu.Lock()
	defer r.wireMu.Unlock()

	r.mu.Lock()
	_, ok := r.items[name]
	if ok {
		delete(r.items, name)
	}
	r.mu.Unlock()
	if !ok {
		return false
	}

	attached := r.unwires[name]
	delete(r.unwires, name)
	for _, a := range slices.Backward(attached) {
		a.unwire()
	}
	return true
}

// Len returns the number of registered centrals. Safe for concurrent
// use.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.items)
}

// Names returns the registered central names in sorted order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.items))
	for n := range r.items {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// HubFor returns the [*hub.Hub] associated with the named central, or nil when
// the central is not registered or its HubModel is nil. This is the
// convenience shortcut for the common "look up a central, then get its hub"
// pattern that north-bound adapters use repeatedly.
func (r *Registry) HubFor(centralName string) *hub.Hub {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.items[centralName]
	if !ok || c == nil {
		return nil
	}
	return c.HubModel
}

// FeatureUnavailable reports whether the named central offers feature k:
// nil when it does or when no such central is registered, otherwise the
// *hmerr.FeatureUnavailableError naming the reason.
func (r *Registry) FeatureUnavailable(centralName string, k hmenum.Feature) error {
	r.mu.RLock()
	c, ok := r.items[centralName]
	r.mu.RUnlock()
	if !ok || c == nil {
		return nil
	}
	return c.Features().Require(centralName, k, nil)
}

// StartAll fans out Start to every registered unit. First error
// short-circuits; the caller should teardown via [StopAll].
func (r *Registry) StartAll(ctx context.Context) error {
	for _, u := range r.List() {
		if err := u.Start(ctx); err != nil {
			return err
		}
	}
	return nil
}

// StopAll tears down every unit. Errors are best-effort only.
func (r *Registry) StopAll() {
	for _, u := range r.List() {
		u.Stop()
	}
}
