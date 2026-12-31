// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/callback"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	clientpkg "github.com/SukramJ/openccu-loom/internal/client"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/device"
	modevent "github.com/SukramJ/openccu-loom/internal/model/event"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// CallbackHandlers implements [callback.Handler] for one central. It routes
// every incoming CCU callback into the central's registry and notifies the
// matching data point through [wireValueSetter].
//
// NewDevices / DeleteDevices / UpdateDevice / ReplaceDevice / ReaddedDevice
// drive the device hot-plug path: new devices are ingested into the model and
// changed ones have their descriptions and paramsets re-pulled from the CCU
// (see the per-callback handlers below for the exact steps).
//
// Background goroutines (e.g. self-reload tasks spawned by
// [scheduleSelfReload]) are tracked with a [sync.WaitGroup] so [Stop] can
// block until all in-flight tasks complete.
type CallbackHandlers struct {
	unit   *central.Unit
	logger *slog.Logger
	// reports bounds the log lines about what the CCU reports.
	reports reportLog
	// wg tracks every background goroutine spawned by this handler.
	// Stop() blocks until all goroutines have returned. Every start goes
	// through [CallbackHandlers.goBackground], never through wg.Go
	// directly — see stopMu.
	wg sync.WaitGroup
	// stopMu orders goroutine starts against Stop. Deregistering a route
	// does not drain the callbacks already dispatched on it, so one of
	// them can still reach a wg.Go while Stop is parked in wg.Wait — the
	// Add-concurrent-with-Wait misuse the runtime panics on. Taking this
	// lock on both sides makes "started" and "stopping" mutually
	// exclusive: a start that wins the race is waited for, a start that
	// loses it does not happen.
	stopMu   sync.Mutex
	stopping bool
	// ctx / cancel control background tasks; Stop() cancels this context
	// so long-running tasks (e.g. reload fetches) can abort promptly.
	ctx    context.Context
	cancel context.CancelFunc
	// writer resolves the backend of an interface. A device callback naming
	// an interface it has no backend for is refused, so without a writer
	// every one of them is.
	writer *clientpkg.ValueWriter

	// selfReloadSem is a non-blocking semaphore (buffered channel) that
	// caps the number of concurrent self-reload goroutines at
	// selfReloadConcurrency. A value-flood from the CCU can otherwise
	// spawn many simultaneous direct LoadValue calls against the CCU. When the
	// semaphore is full the incoming reload is dropped with a debug log — the
	// UnobservedSweep or the next CCU push will fill in the gap.
	selfReloadSem chan struct{}

	// firmwareStatusDebounce is how long a firmwareUpdateStatusChanged
	// notification waits for the rest of its burst before the interface's
	// descriptions are re-pulled; firmwareStatusPending marks the
	// interfaces with a refresh already scheduled. linksDebounce and
	// linksPending are the same for an updateDevice about links. burstMu
	// guards both maps.
	firmwareStatusDebounce time.Duration
	firmwareStatusPending  map[hmtypes.WireInterfaceID]bool
	linksDebounce          time.Duration
	linksPending           map[hmtypes.WireInterfaceID]bool
	burstMu                sync.Mutex

	// inventoryMu guards inventory and building. inventory holds, per
	// interface, what the callbacks reported about devices and no listing
	// has confirmed yet; see callback_inventory.go. inventoryDelays is the
	// wait before each look at the listing.
	inventoryMu     sync.Mutex
	inventory       map[hmtypes.WireInterfaceID]*inventoryQueue
	inventoryDelays []time.Duration
	// building holds, per interface, the announced descriptions the running
	// ingest has not taken yet.
	building map[hmtypes.WireInterfaceID]*newDevicesBatch
}

// defaultFirmwareStatusDebounce collects the HmIP server's back-to-back
// firmwareUpdateStatusChanged calls — one per device of a finished
// background delivery — into one refresh.
const defaultFirmwareStatusDebounce = 2 * time.Second

// defaultLinksDebounce collects the updateDevice calls of one link change,
// which concerns both its ends, into one read of the links.
const defaultLinksDebounce = time.Second

// selfReloadConcurrency is the maximum number of concurrent self-reload
// goroutines per CallbackHandlers instance. Chosen large enough to absorb
// short burst events from the CCU (e.g. an initialisation wave) without
// queuing unbounded work against the CCU.
const selfReloadConcurrency = 16

// NewCallbackHandlers wires the adapter for c.
func NewCallbackHandlers(u *central.Unit, logger *slog.Logger) *CallbackHandlers {
	if logger == nil {
		logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &CallbackHandlers{
		unit:          u,
		logger:        logger,
		ctx:           ctx,
		cancel:        cancel,
		selfReloadSem: make(chan struct{}, selfReloadConcurrency),

		firmwareStatusDebounce: defaultFirmwareStatusDebounce,
		firmwareStatusPending:  make(map[hmtypes.WireInterfaceID]bool),
		linksDebounce:          defaultLinksDebounce,
		linksPending:           make(map[hmtypes.WireInterfaceID]bool),

		inventory:       make(map[hmtypes.WireInterfaceID]*inventoryQueue),
		inventoryDelays: defaultInventoryDelays,
		building:        make(map[hmtypes.WireInterfaceID]*newDevicesBatch),
	}
}

// SetWriter wires the south-bound ValueWriter so UpdateDevice, ReplaceDevice,
// and ReaddedDevice can resolve per-interface backends for fresh description
// fetches.
func (h *CallbackHandlers) SetWriter(w *clientpkg.ValueWriter) {
	h.writer = w
}

// DelayNewDeviceCreation reports the current setting, so a config reload
// can tell an actual change from a no-op rather than re-applying and
// re-releasing on every edit.
func (h *CallbackHandlers) DelayNewDeviceCreation() bool {
	return h.unit.Devices.HoldNewDevices()
}

// SetDelayNewDeviceCreation toggles deferred ingest of newly-paired
// devices for this central. When true, NewDevices stores the
// descriptions for the manual-accept flow but does not create the
// entities immediately. The setting is the central's, kept by the device
// coordinator, which decides about every path a new device arrives on.
func (h *CallbackHandlers) SetDelayNewDeviceCreation(delay bool) {
	h.unit.Devices.SetHoldNewDevices(delay)
}

// canonicalInterfaceID maps the interface_id the CCU echoes in a callback
// envelope (the [InitInterfaceID] form `loom-<instance>-<central>-<iface>`)
// back to the canonical host-independent [WireInterfaceID]
// (`<central>-<iface>`) used by the stamped devices, the Clients registry, and
// DataPointKeys. Every inbound callback entry runs this before touching the
// model so the echoed id matches the internal id. Nil-safe.
func (h *CallbackHandlers) canonicalInterfaceID(interfaceID string) string {
	if h == nil || h.unit == nil {
		return interfaceID
	}
	return CanonicalInterfaceID(h.unit.InstanceName(), h.unit.Name(), interfaceID)
}

// truncateWireID bounds an untrusted interface id before it reaches a log
// record. The XML-RPC body limit is 10 MiB, so an id echoed into a log line
// verbatim would let any caller of the callback listener write log records of
// arbitrary size. Byte-sliced first so a huge id is never fully copied.
func truncateWireID(s string) string {
	const maxBytes = 64
	if len(s) <= maxBytes {
		return s
	}
	return strings.ToValidUTF8(s[:maxBytes], "") + "…"
}

// truncateCallbackMessage bounds an untrusted free-text field of a callback
// before it is logged, published on the bus or recorded for a diagnosis.
// The same reasoning as [truncateWireID] applies, with a limit generous
// enough to keep every real CCU error text intact. Byte-sliced first so a
// huge message is never fully copied.
func truncateCallbackMessage(s string) string {
	const maxBytes = 512
	if len(s) <= maxBytes {
		return s
	}
	return strings.ToValidUTF8(s[:maxBytes], "") + "…"
}

// Stop cancels all in-flight background goroutines and waits for them to
// finish. Safe to call multiple times. After it returns, no callback can
// start a new background goroutine on this handler.
func (h *CallbackHandlers) Stop() {
	h.stopMu.Lock()
	h.stopping = true
	h.stopMu.Unlock()
	h.cancel()
	h.wg.Wait()
}

// goBackground runs fn on the handler's WaitGroup and reports whether it
// started. It does not start after Stop has begun; the handler context is
// cancelled by then, so the work would abort on its first ctx check anyway.
// Callers that hold a resource for fn release it when the start is refused.
// A panic of fn is logged and ends fn alone; a worker that goes on afterwards
// guards each piece of its work itself.
func (h *CallbackHandlers) goBackground(fn func()) bool {
	h.stopMu.Lock()
	defer h.stopMu.Unlock()
	if h.stopping {
		return false
	}
	h.wg.Go(func() { runSafely(h.logger, "callback", fn) })
	return true
}

// NoteAlive stamps callback liveness on the client of interfaceID without an
// event. It is meant for an event source whose transport carries its own
// heartbeat, where a quiet interface would otherwise look dead once the
// callback freshness window passes; no production code calls it. interfaceID
// is in the form the system echoes back (the id announced at init), exactly as
// [CallbackHandlers.Event] receives it. It reports whether the central brought
// that interface up; an interface it did not is never stamped.
func (h *CallbackHandlers) NoteAlive(interfaceID string) bool {
	return h.noteAlive(h.canonicalInterfaceID(interfaceID))
}

// noteAlive is [CallbackHandlers.NoteAlive] for an already canonical id.
func (h *CallbackHandlers) noteAlive(interfaceID string) bool {
	if h.unit == nil || h.unit.Clients == nil {
		return false
	}
	entry, ok := h.unit.Clients.Get(interfaceID)
	if !ok || entry == nil {
		return false
	}
	if entry.Client != nil {
		entry.Client.NotifyCallback()
	}
	return true
}

// Event routes a CCU value-change callback onto the matching data point.
// Missing devices/channels/parameters are silently ignored — the CCU
// occasionally emits events for entities we deliberately don't mirror.
//
// Combined parameters (`COMBINED_PARAMETER`, `LEVEL_COMBINED`) are
// decomposed into updates of their constituents (LEVEL, LEVEL_2,
// LEVEL_SLATS) before being routed, so the model layer always sees real
// parameters, never the wire shorthand.
//
// As a final step the event is also forwarded to the central's
// EventCoordinator. The coordinator owns the dynamic value cache and
// publishes [hmevent.DataPointValueChangedEvent] on the central bus
// without that publish the EventBridge (REST/WS/MQTT) sees nothing
// and downstream topics never appear at the broker.
//
// Every value is stamped with the time its telegram arrived
// ([receivedAt]), not the time it is processed: the CCU sends the events
// queued for a client as one system.multicall, and the values of one
// telegram, the data point's stamp and the bus event's time must agree.
func (h *CallbackHandlers) Event(ctx context.Context, interfaceID, channelAddress, parameter string, v value.Value) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	at := receivedAt(ctx)

	// Stamp liveness before the device-existence guard below: every inbound
	// callback, an event for a device we do not mirror included, is proof
	// the callback channel is alive. Keep-alive PONGs never arrive here;
	// the go-hmrpc connection takes them out before its handler runs.
	h.noteAlive(interfaceID)

	deviceAddr := deviceAddressOf(channelAddress)
	dev, ok := h.unit.ModelRegistry.Get(deviceAddr)
	if !ok {
		return nil
	}
	// The interface id is part of the key every consumer behind this point
	// files the value under. Only the device's own interface reports its
	// values, so any other id would open a second entry for the same data
	// point: in the value cache, the health tracker and at the broker.
	if dev.InterfaceID != interfaceID {
		h.logger.Debug("callback.event.foreign_interface",
			slog.String("interface", truncateWireID(interfaceID)),
			slog.String("device", deviceAddr))
		return nil
	}
	ch := dev.Channel(channelAddress)
	if ch == nil {
		return nil
	}
	if backends.IsCombinedParameter(parameter) {
		h.dispatchCombined(at, interfaceID, channelAddress, parameter, v)
		// Combined-parameter values are decomposed and dispatched on
		// the model side; the EventCoordinator sees nothing because
		// the wire never carries the constituent parameters as their
		// own events. Skip the bus publish for the combined value.
		return nil
	}
	// Status-pair handling: "<X>_STATUS" carries the MEASUREMENT STATUS of
	// "<X>" (NORMAL / UNKNOWN / OVERFLOW, wire value 0/1/2), not a value
	// echo. Record the status on the BASE data point via
	// UpdateStatusFromWire — regardless of whether a dedicated _STATUS DP
	// exists (it usually does; openccu-loom creates a DP for every wire
	// parameter, so the former dp==nil-only fallback almost never fired).
	// Routing the event into the base DP's OnWireValue wrote the STATUS
	// INDEX (usually 0) over the real measurement: every CCU burst then
	// published the true value AND a bogus 0 within ~1 ms, and whichever
	// landed last won (HA sensors oscillated between 19.6 and 0).
	if base, isPair := hmenum.Parameter(parameter).BasePair(); isPair {
		if baseDP := ch.Parameter(base); baseDP != nil {
			h.logger.Debug("callback.event.status_pair",
				slog.String("interface", interfaceID),
				slog.String("channel", channelAddress),
				slog.String("status_param", parameter),
				slog.String("base_param", string(base)))
			if su, ok := baseDP.(interface{ UpdateStatusFromWire(any) }); ok {
				su.UpdateStatusFromWire(xmlRPCValueToGo(v))
			}
		}
	}
	dp := ch.Parameter(hmenum.Parameter(parameter))
	if dp == nil {
		// A parameter with no data point is normally noise — an unknown name,
		// or one this build does not model — and dropping it is right.
		//
		// Two event families are the exception, and they are not edge cases:
		// the resolver deliberately creates no data point for an impulse
		// (SEQUENCE_OK) or a device error (ERROR*, SENSOR_ERROR*), because
		// they are events rather than state. Returning here dropped exactly
		// those before they reached the coordinator, so a reported fault
		// produced nothing anywhere — no device-trigger event, no WebSocket
		// broadcast, and no record on the channel's event group. Only a
		// keypress ever arrived, because a PRESS_* parameter is writable and
		// therefore does have a data point.
		h.forwardDataPointLessEvent(ctx, at, interfaceID, channelAddress, parameter, v)
		return nil
	}
	goValue := xmlRPCValueToGo(v)
	if h.logger.Enabled(ctx, slog.LevelDebug) {
		// Text can identify the installation (an access point reports its
		// IP address), and recordings end up in public issues.
		logged := goValue
		if s, isText := goValue.(string); isText {
			logged = fmt.Sprintf("<text, %d bytes>", len(s))
		}
		h.logger.Debug("callback.event.value",
			slog.String("interface", interfaceID),
			slog.String("channel", channelAddress),
			slog.String("parameter", parameter),
			slog.Any("value", logged))
	}
	// CCU quirk: for a numeric (INTEGER/FLOAT) descriptor the CCU
	// sometimes ships an empty string instead of the numeric default.
	// That's an "absent value" sentinel, not a coerce failure — skip
	// the DP update + the self-reload retry silently. Observed live
	// on HmIP-BDT channel 3 SECTION during dim-program transitions:
	// descriptor TYPE=INTEGER, wire value "".
	if s, isString := goValue.(string); isString && s == "" {
		if pd, ok := dp.(interface{ ParameterData() hmproto.ParameterData }); ok {
			t := pd.ParameterData().Type
			if t == hmenum.ParameterTypeInteger || t == hmenum.ParameterTypeFloat {
				return nil
			}
		}
	}
	var coerced bool
	if setter, ok := dp.(wireValueSetter); ok {
		coerced = setter.OnWireValueAt(goValue, at)
		if !coerced {
			h.logger.Debug("callback.event.coerce_failed",
				slog.String("interface", interfaceID),
				slog.String("channel", channelAddress),
				slog.String("parameter", parameter),
				// Capture the decoded wire type + value so the exact
				// mismatch is identifiable (e.g. go_type=<nil> ⇒ a
				// NilValue "absent" push, go_type=string ⇒ a non-numeric
				// payload for a numeric descriptor).
				slog.String("go_type", fmt.Sprintf("%T", goValue)),
				slog.Any("value", goValue))
			// Self-reload: the wire value did not coerce — most commonly because the
			// descriptor's expected type and the CCU's serialised payload disagree
			// (e.g. CCU shipped a string for an integer field). A single direct
			// LoadValue refresh fetches the canonical value via getValue, which
			// returns the type the descriptor claims. Best-effort, fire-and-forget;
			// runs in a fresh goroutine so the callback dispatch never blocks on
			// network I/O.
			//
			// Skip the reload for write-only DPs (PRESS_*, ACTION, COMMAND
			// triggers): getValue on those returns `Unknown Parameter`
			// (code -5), trips the circuit breaker, and the value will
			// never become "canonical" anyway — the callback IS the only
			// observation point. Filter via the Read operations bit.
			if pd, ok := dp.(interface{ ParameterData() hmproto.ParameterData }); ok {
				if pd.ParameterData().Operations&hmenum.OperationsRead == 0 {
					return nil
				}
			}
			h.scheduleSelfReload(dev, channelAddress, parameter) //nolint:contextcheck // scheduleSelfReload has no ctx param; its goroutine uses h.ctx (handler lifetime) not the short-lived callback ctx
		}
	}
	// Clear the command tracker's entry once the CCU has pushed a value
	// for the parameter: the write it stood for is answered. Without this
	// the tracker keeps the entry until its TTL expires, and the metrics
	// aggregator's `command_tracker` size gauge counts writes the CCU has
	// long confirmed. Best-effort: a missing client
	// entry or absent tracker is a no-op (test fixtures, lifecycle edges).
	dpk := hmtypes.DataPointKey{
		InterfaceID:    interfaceID,
		ChannelAddress: channelAddress,
		ParamsetKey:    hmenum.ParamsetKeyValues,
		Parameter:      parameter,
	}
	if coerced && h.unit.Clients != nil {
		if entry, ok := h.unit.Clients.Get(interfaceID); ok && entry != nil && entry.Client != nil {
			entry.Client.CommandTracker().ClearForKey(dpk)
		}
	}
	// Forward to the EventCoordinator. Without this call the model is
	// updated silently and no broker topic is ever published.
	if h.unit.Events != nil {
		h.unit.Events.HandleRawEventNormalized(ctx, at, interfaceID, channelAddress, parameter, ParamValueFromWire(v))
	}
	return nil
}

// wireValueSetter is the data point side of a pushed value: it records the
// value with the time its telegram arrived.
type wireValueSetter interface {
	OnWireValueAt(v any, at time.Time) bool
}

// receivedAt is when the telegram carrying the call in ctx arrived, as the
// go-hmrpc receive path stamped it: once per request, so every value of one
// system.multicall shares it, and on openccu-lite the box's own event time.
// A call outside a receive path (a test, an internal replay) is stamped now.
func receivedAt(ctx context.Context) time.Time {
	if at, ok := hmrpc.ReceivedAt(ctx); ok {
		return at
	}
	return time.Now()
}

// dispatchCombined parses a combined-parameter wire value and fans
// the resulting (parameter, value) pairs onto the channel's
// individual data points. Unparseable payloads are silently dropped
// at DEBUG level — the model layer never observes a partial/garbled
// combined update. Every constituent is stamped with at, the time the
// telegram arrived.
func (h *CallbackHandlers) dispatchCombined(at time.Time, interfaceID, channelAddress, parameter string, v value.Value) {
	raw, err := value.AsString(v)
	if err != nil || raw == "" {
		h.logger.Debug("callback.event.combined.non_string",
			slog.String("interface", interfaceID),
			slog.String("channel", channelAddress),
			slog.String("parameter", parameter))
		return
	}
	parsed, parsedOK := backends.ParseCombinedParameter(parameter, raw)
	if !parsedOK {
		h.logger.Debug("callback.event.combined.unparseable",
			slog.String("interface", interfaceID),
			slog.String("channel", channelAddress),
			slog.String("parameter", parameter),
			slog.String("value", raw))
		return
	}
	deviceAddr := deviceAddressOf(channelAddress)
	dev, _ := h.unit.ModelRegistry.Get(deviceAddr)
	if dev == nil {
		return
	}
	ch := dev.Channel(channelAddress)
	if ch == nil {
		return
	}
	for subParam, subValue := range parsed {
		dp := ch.Parameter(hmenum.Parameter(subParam))
		if dp == nil {
			continue
		}
		setter, ok := dp.(wireValueSetter)
		if !ok {
			continue
		}
		if !setter.OnWireValueAt(subValue, at) {
			h.logger.Debug("callback.event.combined.coerce_failed",
				slog.String("interface", interfaceID),
				slog.String("channel", channelAddress),
				slog.String("parameter", subParam),
				slog.String("go_type", fmt.Sprintf("%T", subValue)),
				slog.Any("value", subValue))
		}
	}
}

// scheduleSelfReload kicks off a background LoadValue(direct=true) for the
// given (channel, parameter) tuple. Used when the inline OnWireValue coercion
// fails — the callback dispatch goroutine is not blocked, and a single
// canonical fetch via getValue resolves the type-mismatch in the next moment.
//
// The goroutine is registered with [h.wg] so [Stop] can wait for it. The
// [h.ctx] cancellation is honoured so a daemon shutdown aborts in-flight
// fetches promptly.
//
// Concurrency is bounded by [selfReloadSem]: at most [selfReloadConcurrency]
// goroutines may run simultaneously. A non-blocking try-acquire is used; if
// the semaphore is full the reload is dropped with a debug log. The
// UnobservedSweep reconciler or the next CCU push will fill in the gap.
//
// The reload is best-effort: a load failure leaves the DP in its previous
// (possibly empty) state, no further retries.
func (h *CallbackHandlers) scheduleSelfReload(d *device.Device, channelAddress, parameter string) {
	if d == nil || d.ValueLoader() == nil {
		return
	}
	// Non-blocking acquire: if the semaphore is full, drop this reload
	// and debug-log so the operator can see pressure without blocking.
	select {
	case h.selfReloadSem <- struct{}{}:
	default:
		h.logger.Debug("callback.event.self_reload_dropped",
			slog.String("channel", channelAddress),
			slog.String("parameter", parameter),
			slog.Int("cap", selfReloadConcurrency))
		return
	}
	dpk := hmtypes.DataPointKey{
		InterfaceID:    d.InterfaceID,
		ChannelAddress: channelAddress,
		ParamsetKey:    hmenum.ParamsetKeyValues,
		Parameter:      parameter,
	}
	started := h.goBackground(func() { //nolint:contextcheck // background reload uses h.ctx, not the caller's ctx which may be short-lived
		defer func() { <-h.selfReloadSem }()
		ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
		defer cancel()
		if _, _, err := d.LoadValue(ctx, dpk, hmenum.CallSourceManualOrScheduled, true); err != nil {
			h.logger.Debug("callback.event.self_reload_failed",
				slog.String("channel", channelAddress),
				slog.String("parameter", parameter),
				slog.String("err", err.Error()))
		}
	})
	if !started {
		// The goroutine that would have released the permit never ran.
		<-h.selfReloadSem
	}
}

// NewDevices acknowledges a hot-plug announcement. It hands the incoming
// device descriptions to the hot-plug ingestor in the background so the full
// domain device (channels, data points, custom DPs, values) exists without
// waiting for a daemon restart. When deferred creation is configured they go
// to the DeviceCoordinator's pending-accept inbox instead, and no entity is
// created until the operator accepts them.
//
// The materialisation runs detached: the CCU blocks its event channel
// until this callback returns, while a full hydration round-trips the
// CCU several times per new channel. The ingestor dedups against the
// ModelRegistry, so the full-inventory announcement the CCU sends after
// every reconnect (our listDevices reply is deliberately empty) no-ops.
// HandleNewDevices — and with it the DeviceCreatedEvent — runs after the
// ingest so north-bound subscribers (MQTT discovery, Matter reassembly)
// resolve the device in the model when the event fires. It dedups against
// the device registry on the same grounds, so the re-announcement passes
// through it without emitting an event per device.
//
// What the announcement brought is compared with the interface's listing
// afterwards; see [CallbackHandlers.lookAtInventory].
func (h *CallbackHandlers) NewDevices(_ context.Context, interfaceID string, descs []value.Value) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.new_devices",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.Int("count", len(descs)))
	if len(descs) == 0 {
		return nil
	}
	raw := make([]any, len(descs))
	for i, v := range descs {
		raw[i] = xmlRPCValueToGo(v)
	}
	h.ingestDescriptions(interfaceID, backends.ParseDeviceDescriptions(raw)) //nolint:contextcheck // the ingest outlives the callback and runs on the handlers' own context — the request ctx dies with the RPC response
	return nil
}

// IngestDescriptions hands already typed device descriptions to the same
// path a newDevices callback takes: parked on the inbox while deferred
// creation is on, materialised in the background otherwise. It is meant for
// an event source that learns descriptions some other way than inside the
// callback — by fetching them for an announced address; no production code
// calls it. interfaceID is in
// the form the system echoes back, as for [CallbackHandlers.NewDevices].
func (h *CallbackHandlers) IngestDescriptions(_ context.Context, interfaceID string, descriptions []hmproto.DeviceDescription) error {
	h.ingestDescriptions(h.canonicalInterfaceID(interfaceID), descriptions) //nolint:contextcheck // the ingest outlives the caller and runs on the handlers' own context
	return nil
}

// ingestDescriptions is the shared tail of [CallbackHandlers.NewDevices] and
// [CallbackHandlers.IngestDescriptions] for a canonical interface id.
//
// An interface without a backend is refused: the descriptions are stored
// under its id, and nothing would ever compare or remove what was stored for
// an interface the central does not have. No announcement is lost that way,
// the connection registers an interface only after its backend.
func (h *CallbackHandlers) ingestDescriptions(interfaceID string, descriptions []hmproto.DeviceDescription) {
	if len(descriptions) == 0 {
		return
	}
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	if _, ok := h.backendOf(iface, "callback.new_devices"); !ok || h.unit.Devices == nil {
		return
	}
	descriptions, doubted := h.doubtAnnounced(iface, descriptions)
	if len(descriptions) == 0 {
		return
	}
	baselined := h.unit.Devices.InventoryBaselined(iface)
	//nolint:contextcheck // the queue's SQLite write outlives the callback: the request ctx is cancelled the moment the RPC response is written, which would abort the very row that makes this a gate
	descriptions, held := admitDevices(h.ctx, h.unit, iface, descriptions)
	if len(held) > 0 {
		h.logger.Info("callback.new_devices.deferred",
			slog.String("interface", interfaceID),
			slog.Int("held", len(held)),
			slog.Int("building", len(descriptions)))
	}
	if len(descriptions) == 0 {
		h.checkAnnounced(iface, doubted)
		return
	}
	h.buildAnnounced(iface, descriptions, doubted, !baselined)
}

// admitDevices asks the device coordinator which of the reported devices to
// build and publishes the queue when any is held: without that a held device
// exists on the CCU, has no data points here, and nothing tells anyone it is
// waiting.
func admitDevices(ctx context.Context, u *central.Unit, iface hmtypes.WireInterfaceID, descs []hmproto.DeviceDescription) (build, held []hmproto.DeviceDescription) {
	build, held = u.Devices.AdmitDevices(ctx, iface, descs)
	if len(held) > 0 {
		PublishPendingDevices(u)
	}
	return build, held
}

// newDevicesIngestTimeout bounds one background hot-plug materialisation.
// A single device needs a handful of paramset reads plus one ReGa call;
// the generous bound only reaps a hung CCU connection.
const newDevicesIngestTimeout = 2 * time.Minute

// DeleteDevices handles the CCU's report that devices were deleted. The
// report is not acted on by itself: a device leaves the model and the
// registries, and with them its operator settings and its Matter endpoint
// numbers, once the interface's own listing no longer carries it; see
// [CallbackHandlers.lookAtInventory]. An address the interface does not hold
// is ignored.
//
// The report names a device and each of its channels
// (../OpenCCU-Base/src/rfd/RFManager.cpp:797-806); the device stands for
// both.
func (h *CallbackHandlers) DeleteDevices(_ context.Context, interfaceID string, addresses []string) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.delete_devices",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.Int("count", len(addresses)))
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	if _, ok := h.backendOf(iface, "callback.delete_devices"); !ok {
		return nil
	}
	for _, addr := range addresses {
		root := deviceAddressOf(addr)
		if h.holds(iface, root) {
			h.noteInventory(iface, inventoryKey{kind: inventoryDeleted, address: root}) //nolint:contextcheck // the look at the listing outlives the callback and runs on the handlers' own context
		}
	}
	return nil
}

// dropUnlisted removes devices the caller has compared with the interface's
// listing itself.
func (h *CallbackHandlers) dropUnlisted(ctx context.Context, iface hmtypes.WireInterfaceID, addresses []string) {
	for _, addr := range addresses {
		h.dropDevice(ctx, iface, addr)
	}
}

// dropDevice removes one address from the model and from every registry that
// mirrors it, including the persisted rows the registries' sinks own.
//
// The model device goes only when it belongs to iface. The same address can
// be registered under another interface by an announcement naming the wrong
// one, and clearing that up must not reach the real device.
func (h *CallbackHandlers) dropDevice(ctx context.Context, iface hmtypes.WireInterfaceID, address string) {
	// Snapshot the channels before RemoveDevice tears them down — the
	// description and paramset registries carry one entry per CHANNEL, not one
	// per device, so the device address alone matches only the root entry.
	var channels []*device.Channel
	if dev, ok := h.unit.ModelRegistry.Get(address); ok && dev != nil && dev.InterfaceID == string(iface) {
		channels = dev.Channels()
		h.unit.RemoveDevice(address)
	}
	h.unit.DeviceRegistry.Remove(iface, address)
	h.unit.DescRegistry.Delete(iface, address)
	h.unit.ParamsetReg.DeleteChannel(iface, address)
	for _, ch := range channels {
		h.unit.DescRegistry.Delete(iface, ch.Address)
		h.unit.ParamsetReg.DeleteChannel(iface, ch.Address)
	}
	// The model may not have built the device, or not with every channel
	// that is described.
	for _, described := range h.unit.DescRegistry.GetAddresses(iface) {
		if deviceAddressOf(described) == address {
			h.unit.DescRegistry.Delete(iface, described)
			h.unit.ParamsetReg.DeleteChannel(iface, described)
		}
	}
	// The deferred-creation queue mirrors the same device and is not part
	// of the model, so clearing the registries alone left a parked device
	// on the inbox surface after the CCU had already deleted it. Only the
	// boot pull sweeps those rows, so a running daemon never recovered.
	if h.unit.Devices != nil && h.unit.Devices.DropPending(ctx, iface, address) {
		PublishPendingDevices(h.unit)
		PublishAwaitingRelease(h.unit)
	}
}

// UpdateDevice handles the CCU's notification that a device changed. hint=0
// means anything about it may have changed, as after a firmware update;
// hint=1 means its link partners did
// (../OpenCCU-Base/src/libhsscomm/HSSManager.h:46-47). For hint=0 the device's
// descriptions and paramset descriptions are read again in the background;
// see [CallbackHandlers.lookAtInventory]. For hint=1 the links of the
// interface are read again.
func (h *CallbackHandlers) UpdateDevice(_ context.Context, interfaceID, address string, hint int) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.update_device",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.String("address", truncateWireID(address)),
		slog.Int("hint", hint))
	const hintFirmware, hintLinks = 0, 1
	if hint != hintFirmware && hint != hintLinks {
		return nil
	}
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	b, ok := h.backendOf(iface, "callback.update_device")
	if !ok || h.unit.Devices == nil {
		return nil
	}
	if hint == hintLinks {
		h.oncePerBurst(h.linksPending, iface, h.linksDebounce, func(ctx context.Context) { //nolint:contextcheck // background refresh uses h.ctx, not the caller's ctx which may be short-lived
			refreshLinkPeers(ctx, h.unit, interfaceID, b, h.logger)
		})
		return nil
	}
	h.noteInventory(iface, inventoryKey{kind: inventoryChanged, address: address}) //nolint:contextcheck // the look at the listing outlives the callback and runs on the handlers' own context
	return nil
}

// backendOf returns the backend of an interface of this central. An
// interface without one is none the central brought up; the refusal is logged
// under event.
func (h *CallbackHandlers) backendOf(iface hmtypes.WireInterfaceID, event string) (backends.Operations, bool) {
	if h.unit == nil || h.writer == nil {
		return nil, false
	}
	b, ok := h.writer.Backend(h.unit.Name(), iface)
	if !ok {
		h.logReport(slog.LevelWarn, event+".no_backend",
			slog.String("interface", truncateWireID(string(iface))))
	}
	return b, ok
}

// FirmwareUpdateStatusChanged handles the HmIP server's notification that
// a device's firmware-update state moved — sent once per device when a
// background firmware delivery finishes. It answers at once and schedules
// one description refresh of the interface per burst, which brings every
// device's FIRMWARE_UPDATE_STATE (and so the update entity) up to date.
// Nothing is invalidated: the firmware is only ready, not installed, so the
// paramset descriptions still hold.
func (h *CallbackHandlers) FirmwareUpdateStatusChanged(_ context.Context, interfaceID, address string, status int) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.firmware_update_status_changed",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.String("address", truncateWireID(address)),
		slog.Int("status", status))
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	b, ok := h.backendOf(iface, "callback.firmware_update_status_changed")
	if !ok || h.unit.Devices == nil {
		return nil
	}
	fetcher := &callbackDescFetcher{ops: b}
	h.oncePerBurst(h.firmwareStatusPending, iface, h.firmwareStatusDebounce, func(ctx context.Context) { //nolint:contextcheck // background refresh uses h.ctx, not the caller's ctx which may be short-lived
		if err := h.unit.Devices.RefreshDeviceDescriptionsAndCreateMissingDevices(ctx, fetcher, iface); err != nil {
			h.logger.Warn("callback.firmware_update_status_changed.refresh_failed",
				slog.String("interface", interfaceID),
				slog.String("err", err.Error()))
		}
	})
	return nil
}

// oncePerBurst runs refresh in the background, debounce after the first of a
// burst of notifications for iface. pending marks the interfaces whose
// refresh is already scheduled and is guarded by burstMu.
func (h *CallbackHandlers) oncePerBurst(
	pending map[hmtypes.WireInterfaceID]bool, iface hmtypes.WireInterfaceID, debounce time.Duration, refresh func(ctx context.Context),
) {
	h.burstMu.Lock()
	scheduled := pending[iface]
	pending[iface] = true
	h.burstMu.Unlock()
	if scheduled {
		return
	}
	done := func() {
		h.burstMu.Lock()
		delete(pending, iface)
		h.burstMu.Unlock()
	}
	started := h.goBackground(func() {
		timer := time.NewTimer(debounce)
		defer timer.Stop()
		select {
		case <-h.ctx.Done():
			return
		case <-timer.C:
		}
		// Clear the mark before refreshing, so a notification arriving
		// during the refresh schedules another one instead of being lost.
		done()
		ctx, cancel := context.WithTimeout(h.ctx, deviceRefreshTimeout)
		defer cancel()
		refresh(ctx)
	})
	if !started {
		done()
	}
}

// ReplaceDevice handles the CCU's report that newAddress took the place of
// oldAddress. The old device is evicted and the replacement ingested through
// [coordinators.DeviceCoordinator.ReplaceDevice] once the interface's listing
// shows the swap; see [CallbackHandlers.lookAtInventory]. An old device the
// interface no longer holds, as after a replacement started in this daemon,
// leaves only the new one to be read again.
func (h *CallbackHandlers) ReplaceDevice(_ context.Context, interfaceID, oldAddress, newAddress string) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.replace_device",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.String("old", truncateWireID(oldAddress)),
		slog.String("new", truncateWireID(newAddress)))
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	if _, ok := h.backendOf(iface, "callback.replace_device"); !ok || h.unit.Devices == nil {
		return nil
	}
	if h.holds(iface, oldAddress) {
		h.noteInventory(iface, inventoryKey{kind: inventoryReplaced, address: oldAddress, replacement: newAddress}) //nolint:contextcheck // the look at the listing outlives the callback and runs on the handlers' own context
		return nil
	}
	h.noteInventory(iface, inventoryKey{kind: inventoryChanged, address: newAddress}) //nolint:contextcheck // as above
	return nil
}

// ReaddedDevice handles devices that re-pair via install mode: each is
// announced on the bus, and its descriptions and paramset descriptions are
// read again in the background; see [CallbackHandlers.lookAtInventory].
func (h *CallbackHandlers) ReaddedDevice(_ context.Context, interfaceID string, addresses []string) error {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logReport(slog.LevelInfo, "callback.readded_device",
		slog.String("interface", truncateWireID(interfaceID)),
		slog.Int("count", len(addresses)))
	iface := hmtypes.ParseWireInterfaceID(interfaceID)
	if _, ok := h.backendOf(iface, "callback.readded_device"); !ok || h.unit.Devices == nil {
		return nil
	}
	h.publishReadded(interfaceID, addresses)
	for _, addr := range addresses {
		h.noteInventory(iface, inventoryKey{kind: inventoryChanged, address: addr}) //nolint:contextcheck // the look at the listing outlives the callback and runs on the handlers' own context
	}
	return nil
}

// publishReadded announces each re-paired address on the central's bus.
// The CCU's report is the fact; whether the descriptions can be read again
// afterwards is another matter, so the announcement does not wait for it.
func (h *CallbackHandlers) publishReadded(interfaceID string, addresses []string) {
	if h.unit == nil || h.unit.EventBus == nil {
		return
	}
	for _, addr := range addresses {
		h.unit.EventBus.Publish(hmevent.DeviceReaddedEvent{
			Base:        hmevent.NewBase(),
			CentralName: h.unit.Name(),
			InterfaceID: interfaceID,
			Address:     addr,
		})
	}
}

// deviceRefreshTimeout bounds one callback-triggered background refresh:
// one listDevices plus three getParamsetDescription reads (VALUES, MASTER,
// LINK) per address of every affected device. A very large re-pair batch
// can still outgrow it; addresses behind the cut are repaired by the
// periodic client-data refresh, which reloads missing paramset
// descriptions (see wireLoadAndRefresh).
const deviceRefreshTimeout = 2 * time.Minute

// reloadDeviceParamsets re-pulls the paramset descriptions of one device
// after its descriptions were refreshed, and logs a failure under logPrefix.
func (h *CallbackHandlers) reloadDeviceParamsets(
	ctx context.Context, fetcher coordinators.ChannelParamsetFetcher,
	iface hmtypes.WireInterfaceID, logPrefix, address string,
) {
	if err := h.unit.Devices.ReloadDeviceParamsets(ctx, fetcher, iface, address); err != nil {
		h.logger.Warn(logPrefix+".paramset_reload_failed",
			slog.String("interface", string(iface)),
			slog.String("address", address),
			slog.String("err", err.Error()))
	}
}

// callbackDescFetcher wraps a [backends.Operations] as a
// [coordinators.DeviceDescriptionFetcher] for use in callback-triggered
// refresh goroutines.
type callbackDescFetcher struct {
	ops backends.Operations
}

// ListDevices implements [coordinators.DeviceDescriptionFetcher].
func (f *callbackDescFetcher) ListDevices(ctx context.Context, _ hmtypes.WireInterfaceID) ([]hmproto.DeviceDescription, error) {
	return f.ops.ListDevices(ctx)
}

// ensure callbackDescFetcher satisfies the interface at compile time.
var _ coordinators.DeviceDescriptionFetcher = (*callbackDescFetcher)(nil)

// ListDevices is the CCU's request for the daemon's view of devices.
// The CCU compares the answer with its own devices and announces those the
// client does not name (../OpenCCU-Base/src/libhsscomm/HSSManager.cpp:197-225),
// so an empty array makes it announce everything via NewDevices.
func (h *CallbackHandlers) ListDevices(_ context.Context, interfaceID string) ([]value.Value, error) {
	interfaceID = h.canonicalInterfaceID(interfaceID)
	h.logger.Debug("callback.list_devices",
		slog.String("interface", interfaceID))
	return value.Array{}, nil
}

// Error logs the failure the CCU reports, hands it to the central's
// diagnosis recorder, and publishes it on the central event bus as a
// [hmevent.SystemStatusChangedEvent]. It returns nothing: a failed local
// handler must not break the callback channel.
func (h *CallbackHandlers) Error(ctx context.Context, interfaceID string, errorCode int, msg string) {
	interfaceID = truncateWireID(h.canonicalInterfaceID(interfaceID))
	// Both strings arrive from the callback listener, which takes no
	// authentication and whose source-IP allow-list can be off. Bound
	// them before they reach the log, the bus and the diagnosis recorder — the
	// request body limit alone allows a 10 MiB message per call.
	msg = truncateCallbackMessage(msg)
	h.logReport(slog.LevelWarn, "callback.error",
		slog.String("interface", interfaceID),
		slog.Int("error_code", errorCode),
		slog.String("msg", msg))
	if h.unit == nil {
		return
	}
	centralName := h.unit.Name()
	h.unit.Diagnoses.ObserveCCUError(interfaceID, errorCode, msg)
	bus := h.unit.EventBus
	if bus != nil {
		bus.Publish(hmevent.SystemStatusChangedEvent{
			Base:        hmevent.NewBase(),
			CentralName: centralName,
			Component:   "rpc-server:" + interfaceID,
			Healthy:     false,
			Reason:      msg,
			InterfaceID: interfaceID,
			ErrorCode:   errorCode,
		})
	}
}

// Compile-time interface check.
var _ callback.Handler = (*CallbackHandlers)(nil)

// forwardDataPointLessEvent publishes the device-trigger event for a
// parameter that has no data point but does classify as one of the CCU's
// event families.
//
// It publishes the trigger alone rather than routing through the
// coordinator's full raw-event path on purpose. That path also emits a
// value-change event, which the north-bound planes turn into a per-parameter
// state topic — and a parameter the resolver refused to model as a data
// point should not acquire one through the back door. The trigger is the
// whole content of these events.
//
// A parameter that classifies as nothing is dropped, exactly as before.
func (h *CallbackHandlers) forwardDataPointLessEvent(
	ctx context.Context,
	at time.Time,
	interfaceID, channelAddress, parameter string,
	v value.Value,
) {
	if h.unit == nil || h.unit.Events == nil {
		return
	}
	kind, isEvent := modevent.Classify(hmenum.Parameter(parameter))
	if !isEvent {
		return
	}
	deviceAddress, channelNo := deviceAddrAndChannel(channelAddress)
	h.unit.Events.PublishDeviceTriggerEvent(
		ctx, at,
		interfaceID, deviceAddress, channelNo,
		hmenum.DeviceTriggerEventType(kind), parameter, ParamValueFromWire(v),
	)
}
