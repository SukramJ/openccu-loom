// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package coordinators

import (
	"context"
	"maps"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/client/reliability"
	"github.com/SukramJ/openccu-loom/internal/store/session"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// CacheSizeProvider is the narrow contract a coordinator/registry must
// satisfy to feed the [CacheCoordinator]'s metrics provider. The
// description registries (`*registry.DeviceDescriptionRegistry`,
// `*registry.ParamsetRegistry`) all expose Len() — capturing the
// pattern in this interface keeps the metrics provider decoupled from
// the concrete registry implementations and makes the coordinator
// usable from tests with cheap fakes.
type CacheSizeProvider interface {
	// Len returns the current number of entries.
	Len() int
}

// DataCacheEntry is a single cached data-point value.
type DataCacheEntry struct {
	Value       hmtypes.ParamValue
	LastUpdated time.Time
	Source      string
}

// CachePersister is the contract for loading and saving the data-point
// value cache to persistent storage. Implementations delegate to the
// SQLite store layer. Pass a nil persister to disable persistence.
type CachePersister interface {
	// LoadDataCache loads cached data-point values from storage into
	// entries. Returns nil when there is no stored data.
	LoadDataCache(ctx context.Context) (map[hmtypes.DataPointKey]DataCacheEntry, error)
	// SaveDataCache persists the provided entries.
	SaveDataCache(ctx context.Context, entries map[hmtypes.DataPointKey]DataCacheEntry) error
}

// CacheCoordinator owns the in-memory data cache: the last value the
// callback path received per data point, with its timestamp. The
// [EventCoordinator] is its reader and compares against it to decide
// whether a value changed; the values the north-bound surfaces serve live
// on the data points of the model.
//
// The coordinator counts hits, misses and evictions, and reports them with
// the entry count through the MetricsDataCache* methods. The metrics
// aggregator renders them as the `data_cache` block of its cache snapshot.
//
// Two optional fields are wired at boot, and nil disables either:
//
//   - [*session.Recorder], the RPC session trace, set with
//     [CacheCoordinator.SetSessionRecorder] and fed through
//     [CacheCoordinator.RecordSession].
//   - [reliability.IncidentRecorder], set with
//     [CacheCoordinator.SetIncidentRecorder] and read back with
//     [CacheCoordinator.GetIncidentRecorder], which nothing in the daemon
//     calls.
type CacheCoordinator struct {
	mu      sync.RWMutex
	entries map[hmtypes.DataPointKey]DataCacheEntry

	// Counters — atomic so [Get] takes only the read lock and concurrent
	// readers do not queue behind each other.
	hits      atomic.Int64
	misses    atomic.Int64
	evictions atomic.Int64

	// Optional size providers wired by the central. Each is
	// dereferenced lazily via [Len], so a nil provider is treated as
	// "size unknown" → 0.
	deviceDescriptions   CacheSizeProvider
	paramsetDescriptions CacheSizeProvider
	visibilityCache      CacheSizeProvider

	// persister is the optional storage back-end. Nil = in-memory only,
	// which is how the daemon runs: nothing there calls SetPersister, and
	// the persistent values cache is a store of its own
	// (internal/store/sqlite/values_cache.go).
	persister CachePersister

	// dirty is true when entries have changed since the last SaveAll.
	dirty bool

	// initializationComplete is set by SetDataCacheInitializationComplete
	// to signal that the cold-start device creation pass has finished.
	// The cache has no expiry, so the flag changes nothing in here; only
	// [ClearOnStop] and [IsDataCacheInitializationComplete] read it, and
	// nothing in the daemon sets it.
	initializationComplete bool

	// bus is the event bus used for event subscriptions and emissions.
	// Nil = no subscriptions, no emissions.
	bus *events.Bus

	// centralName scopes emitted events (CacheInvalidatedEvent) to the
	// owning [Unit]. Empty when not wired — emitted events lose
	// their multi-CCU scope but are still observable.
	centralName string

	// unsubs holds the cleanup functions for bus subscriptions.
	unsubs []func()

	// sessionRecorder is the optional session recorder. Nil = disabled.
	// Wire via SetSessionRecorder; passthrough via RecordSession.
	sessionRecorder *session.Recorder

	// incidentRecorder is the optional incident recorder. Nil = disabled.
	// Wire via SetIncidentRecorder; read via GetIncidentRecorder.
	incidentRecorder reliability.IncidentRecorder
}

// NewCacheCoordinator returns an empty cache.
func NewCacheCoordinator() *CacheCoordinator {
	return &CacheCoordinator{entries: make(map[hmtypes.DataPointKey]DataCacheEntry)}
}

// SetSizeProviders wires the description-registry size accessors used
// by the metrics provider. Pass nil for any unwired registry; the
// metrics provider then reports size 0 for that field.
//
// Multi-CCU safe: each [Unit] owns its own
// [CacheCoordinator] and wires its own registries — there is no
// shared global state.
func (c *CacheCoordinator) SetSizeProviders(deviceDescriptions, paramsetDescriptions, visibility CacheSizeProvider) {
	c.mu.Lock()
	c.deviceDescriptions = deviceDescriptions
	c.paramsetDescriptions = paramsetDescriptions
	c.visibilityCache = visibility
	c.mu.Unlock()
}

// Set stores v under key with LastUpdated = now.
func (c *CacheCoordinator) Set(key hmtypes.DataPointKey, v hmtypes.ParamValue, source string) {
	c.SetAt(key, v, source, time.Now())
}

// SetAt stores v under key with LastUpdated = at, the time the value was
// received.
func (c *CacheCoordinator) SetAt(key hmtypes.DataPointKey, v hmtypes.ParamValue, source string, at time.Time) {
	c.mu.Lock()
	c.entries[key] = DataCacheEntry{Value: v, LastUpdated: at, Source: source}
	c.dirty = true
	c.mu.Unlock()
}

// Get returns the entry for key. Bumps the hit / miss counter.
//
// Takes the read lock only, with counter increments going through
// [atomic.Int64]. Map mutation (Set / Delete / eviction) needs the write
// lock.
func (c *CacheCoordinator) Get(key hmtypes.DataPointKey) (DataCacheEntry, bool) {
	c.mu.RLock()
	e, ok := c.entries[key]
	c.mu.RUnlock()
	if ok {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
	return e, ok
}

// Delete removes key. Returns true when the entry existed; in that
// case the eviction counter is bumped so the metrics provider can
// surface cache churn.
func (c *CacheCoordinator) Delete(key hmtypes.DataPointKey) bool {
	c.mu.Lock()
	if _, ok := c.entries[key]; !ok {
		c.mu.Unlock()
		return false
	}
	delete(c.entries, key)
	c.dirty = true
	c.mu.Unlock()
	c.evictions.Add(1)
	return true
}

// Len reports the total entry count.
func (c *CacheCoordinator) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

// --- Metrics provider surface ------------------------------------------

// MetricsDataCacheSize reports the current value-cache entry count.
func (c *CacheCoordinator) MetricsDataCacheSize() int { return c.Len() }

// MetricsDataCacheHits returns the cumulative hit counter.
func (c *CacheCoordinator) MetricsDataCacheHits() int {
	return int(c.hits.Load())
}

// MetricsDataCacheMisses returns the cumulative miss counter.
func (c *CacheCoordinator) MetricsDataCacheMisses() int {
	return int(c.misses.Load())
}

// MetricsDataCacheEvictions returns the cumulative eviction counter.
func (c *CacheCoordinator) MetricsDataCacheEvictions() int {
	return int(c.evictions.Load())
}

// MetricsDeviceDescriptionsSize reports the number of cached device
// descriptions. Returns 0 when no provider is wired.
func (c *CacheCoordinator) MetricsDeviceDescriptionsSize() int {
	c.mu.RLock()
	p := c.deviceDescriptions
	c.mu.RUnlock()
	if p == nil {
		return 0
	}
	return p.Len()
}

// MetricsParamsetDescriptionsSize reports the number of cached paramset
// descriptions. Returns 0 when no provider is wired.
func (c *CacheCoordinator) MetricsParamsetDescriptionsSize() int {
	c.mu.RLock()
	p := c.paramsetDescriptions
	c.mu.RUnlock()
	if p == nil {
		return 0
	}
	return p.Len()
}

// MetricsVisibilityCacheSize reports the size of the visibility-rule
// memoization cache. Returns 0 when no provider is wired.
//
// A [*visibility.ParameterDecider] or [*visibility.Registry] satisfies
// [CacheSizeProvider]. The central wires neither, because the visibility
// registry is daemon-global, so the value is 0 in the daemon.
func (c *CacheCoordinator) MetricsVisibilityCacheSize() int {
	c.mu.RLock()
	p := c.visibilityCache
	c.mu.RUnlock()
	if p == nil {
		return 0
	}
	return p.Len()
}

// --- Persistence methods ------------------------------------
//
// The daemon calls none of SetPersister, LoadAll, SaveAll, SaveIfChanged and
// their described variants; see the persister field.

// SetPersister wires the storage back-end. Nil disables persistence.
// Returns the receiver for chaining.
func (c *CacheCoordinator) SetPersister(p CachePersister) *CacheCoordinator {
	c.mu.Lock()
	c.persister = p
	c.mu.Unlock()
	return c
}

// LoadAll loads data-point values from the wired persister into the in-memory
// cache. No-op when no persister is wired.
func (c *CacheCoordinator) LoadAll(ctx context.Context) error {
	c.mu.RLock()
	p := c.persister
	c.mu.RUnlock()
	if p == nil {
		return nil
	}
	loaded, err := p.LoadDataCache(ctx)
	if err != nil {
		return err
	}
	if len(loaded) == 0 {
		return nil
	}
	c.mu.Lock()
	maps.Copy(c.entries, loaded)
	c.dirty = false
	c.mu.Unlock()
	return nil
}

// SaveAllWithDescription is [SaveAll] with a label naming the reason of the
// save. The label is not used: it is neither logged nor stored.
func (c *CacheCoordinator) SaveAllWithDescription(ctx context.Context, description string) error {
	_ = description // consumed only at the logging level — no schema change needed.
	return c.SaveAll(ctx)
}

// SaveIfChangedWithDescription is [SaveIfChanged] with a label naming the
// reason of the save. The label is not used.
func (c *CacheCoordinator) SaveIfChangedWithDescription(ctx context.Context, description string) error {
	_ = description
	return c.SaveIfChanged(ctx)
}

// ClearOnStop clears the cache with reason [hmenum.CacheInvalidationReasonShutdown]
// and reports whether initialization had been completed. [Unit.Stop] calls
// it, so late readers find no values of a central that is gone.
func (c *CacheCoordinator) ClearOnStop() bool {
	c.mu.RLock()
	complete := c.initializationComplete
	c.mu.RUnlock()
	c.ClearAllWithReason(hmenum.CacheInvalidationReasonShutdown)
	return complete
}

// SaveAll persists all data-point values via the wired persister. No-op when
// no persister is wired.
func (c *CacheCoordinator) SaveAll(ctx context.Context) error {
	c.mu.RLock()
	p := c.persister
	// Take a snapshot while under the read lock.
	snapshot := make(map[hmtypes.DataPointKey]DataCacheEntry, len(c.entries))
	maps.Copy(snapshot, c.entries)
	c.mu.RUnlock()
	if p == nil {
		return nil
	}
	if err := p.SaveDataCache(ctx, snapshot); err != nil {
		return err
	}
	c.mu.Lock()
	c.dirty = false
	c.mu.Unlock()
	return nil
}

// SaveIfChanged persists the cache only when the dirty bit is set,
// avoiding unnecessary I/O when no values have changed since the last
// save.
func (c *CacheCoordinator) SaveIfChanged(ctx context.Context) error {
	c.mu.RLock()
	isDirty := c.dirty
	c.mu.RUnlock()
	if !isDirty {
		return nil
	}
	return c.SaveAll(ctx)
}

// ClearAll drops every in-memory value-cache entry and resets the
// counters. The dirty bit is cleared with them, so an emptied cache is
// never saved over the stored one.
// Emits a [hmevent.CacheInvalidatedEvent] with reason
// [hmenum.CacheInvalidationReasonManual] when an event bus is wired.
func (c *CacheCoordinator) ClearAll() {
	c.ClearAllWithReason(hmenum.CacheInvalidationReasonManual)
}

// ClearAllWithReason is the explicit-reason variant of [ClearAll]. Use
// [hmenum.CacheInvalidationReasonShutdown] when called during the daemon stop
// sequence so subscribers can distinguish operator-initiated clears from
// lifecycle-driven ones.
func (c *CacheCoordinator) ClearAllWithReason(reason hmenum.CacheInvalidationReason) {
	c.mu.Lock()
	affected := len(c.entries)
	c.entries = make(map[hmtypes.DataPointKey]DataCacheEntry)
	c.hits.Store(0)
	c.misses.Store(0)
	c.evictions.Store(0)
	c.dirty = false
	bus := c.bus
	centralName := c.centralName
	c.mu.Unlock()
	if bus == nil {
		return
	}
	bus.Publish(hmevent.CacheInvalidatedEvent{
		Base:            hmevent.NewBase(),
		CentralName:     centralName,
		CacheType:       hmenum.CacheTypeData,
		Reason:          reason,
		EntriesAffected: affected,
	})
}

// SetCentralName scopes future emitted events ([CacheInvalidatedEvent])
// to the owning [Unit]. Wire this once at bootstrap from
// `central.go`; safe to call multiple times.
func (c *CacheCoordinator) SetCentralName(name string) {
	c.mu.Lock()
	c.centralName = name
	c.mu.Unlock()
}

// SetDataCacheInitializationComplete marks data-cache initialization as
// complete. The cache has no expiry, so this is a marker a caller may
// observe with [IsDataCacheInitializationComplete]; the cache itself
// behaves the same before and after. Safe to call multiple times. Nothing in
// the daemon calls it.
func (c *CacheCoordinator) SetDataCacheInitializationComplete() {
	c.mu.Lock()
	if !c.initializationComplete {
		c.initializationComplete = true
	}
	c.mu.Unlock()
}

// IsDataCacheInitializationComplete reports whether initialization has
// been marked complete via [SetDataCacheInitializationComplete].
func (c *CacheCoordinator) IsDataCacheInitializationComplete() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.initializationComplete
}

// --- Event bus subscriptions -------------------------------------

// SubscribeToBus wires the coordinator to an event bus so it can
// maintain its caches in response to domain events. Specifically:
//
//   - [hmevent.DeviceRemovedEvent]: evicts all data-point cache entries
//     for the removed device (match on the device part of ChannelAddress).
//   - [hmevent.DataFetchCompletedEvent]: sets the dirty bit, so a wired
//     persister saves the state after the fetch on the next SaveIfChanged.
//
// Calling SubscribeToBus a second time first unsubscribes the previous
// subscriptions. Safe to call before or after operations on the cache.
func (c *CacheCoordinator) SubscribeToBus(bus *events.Bus) {
	// Detach any previous subscriptions. Each unsubscribe is a barrier that
	// waits for an in-flight dispatch of that handler to finish, and the
	// handlers here (evictDevice / dirty-mark) take c.mu — so the unsubscribes
	// must run with c.mu released, otherwise the barrier would deadlock against
	// a concurrent dispatch blocked on c.mu.
	c.mu.Lock()
	prev := c.unsubs
	c.unsubs = nil
	c.bus = bus
	c.mu.Unlock()
	for _, unsub := range prev {
		unsub()
	}

	if bus == nil {
		return
	}

	unsub1 := bus.Subscribe(func(e hmevent.DeviceRemovedEvent) {
		c.evictDevice(e.Address)
	})
	unsub2 := bus.Subscribe(func(_ hmevent.DataFetchCompletedEvent) {
		c.mu.Lock()
		c.dirty = true
		c.mu.Unlock()
	})

	c.mu.Lock()
	c.unsubs = append(c.unsubs, unsub1, unsub2)
	c.mu.Unlock()
}

// UnsubscribeAll removes all bus subscriptions installed by
// [SubscribeToBus]. Call on shutdown to prevent goroutine leaks.
func (c *CacheCoordinator) UnsubscribeAll() {
	// Snapshot and clear under the lock, then run the unsubscribe barriers with
	// c.mu released: the handlers take c.mu, so calling the blocking unsubscribe
	// while holding it would deadlock against an in-flight dispatch.
	c.mu.Lock()
	prev := c.unsubs
	c.unsubs = nil
	c.mu.Unlock()
	for _, unsub := range prev {
		unsub()
	}
}

// --- Session-recorder and IncidentRecorder ---------------------------

// SetSessionRecorder wires the optional session recorder. Pass nil to disable
// recording. Returns the receiver for chaining.
func (c *CacheCoordinator) SetSessionRecorder(rec *session.Recorder) *CacheCoordinator {
	c.mu.Lock()
	c.sessionRecorder = rec
	c.mu.Unlock()
	return c
}

// RecordSession forwards an RPC request/response pair to the wired session
// recorder. No-op when no recorder is wired or the recorder is inactive.
// rpcType must be [session.RPCTypeXML] or [session.RPCTypeJSON]; method is
// the RPC method name; params and response are the wire-decoded call
// arguments and result.
func (c *CacheCoordinator) RecordSession(rpcType session.RPCType, method string, params, response any) {
	c.mu.RLock()
	rec := c.sessionRecorder
	c.mu.RUnlock()
	if rec == nil {
		return
	}
	rec.RecordResponse(rpcType, method, params, response)
}

// SetIncidentRecorder wires the optional incident recorder. Pass nil to
// disable incident recording. Returns the receiver for chaining.
func (c *CacheCoordinator) SetIncidentRecorder(rec reliability.IncidentRecorder) *CacheCoordinator {
	c.mu.Lock()
	c.incidentRecorder = rec
	c.mu.Unlock()
	return c
}

// GetIncidentRecorder returns the wired incident recorder, or nil when none
// has been set. Nothing in the daemon calls it.
func (c *CacheCoordinator) GetIncidentRecorder() reliability.IncidentRecorder {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.incidentRecorder
}

// evictDevice removes every cache entry whose ChannelAddress has
// deviceAddress as the device part (before the first ':') or equals
// deviceAddress exactly. Called on DeviceRemovedEvent.
func (c *CacheCoordinator) evictDevice(deviceAddress string) {
	if deviceAddress == "" {
		return
	}
	c.mu.Lock()
	for k := range c.entries {
		addr := k.ChannelAddress
		// ChannelAddress is "DEVICE:N" or just "DEVICE". The prefix match
		// below is what [hmtypes.DeviceAddress] computes for every address
		// a CCU produces; it is spelled out here rather than delegated
		// because the two diverge on an address with more than one colon,
		// and no source says which half such an address would name.
		match := addr == deviceAddress
		if !match && len(addr) > len(deviceAddress) {
			match = addr[:len(deviceAddress)] == deviceAddress && addr[len(deviceAddress)] == ':'
		}
		if match {
			delete(c.entries, k)
			c.evictions.Add(1)
		}
	}
	c.dirty = true
	c.mu.Unlock()
}
