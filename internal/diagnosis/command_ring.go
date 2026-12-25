// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	hmrpc "sukramj.dev/go-hmrpc"
	"sukramj.dev/go-hmrpc/occulited"
	rpcrel "sukramj.dev/go-hmrpc/reliability"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmerr"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// maxCommands bounds the write-outcome ring of one central. A write entry
// is a few hundred bytes; the bound keeps the newest writes of a busy
// installation for well beyond the default report window.
const maxCommands = 1024

// Outcomes of a write that signal record v1 has no value for. They are
// shown in a report, but a write that ended so is not classified: the CCU
// was never asked, so nothing about the CCU or the device follows.
const (
	// OutcomeCancelled is a write its caller cancelled.
	OutcomeCancelled CommandOutcome = "cancelled"
	// OutcomeError is any other error, the interface client's own refusal
	// of a disabled or closed interface among them.
	OutcomeError CommandOutcome = "error"
)

// Confirmation states of a write as the ring tracks them. The record's
// three values are among them; pending and contradicted are the ring's
// own.
const (
	// confirmationPending is a set_value the CCU accepted and no event
	// has settled yet. Whether the data point kept an optimistic value for
	// it is not known until an event settles it or a rollback names it.
	confirmationPending Confirmation = "pending"
	// confirmationContradicted is a set_value whose settling event carried
	// another value than the one written.
	confirmationContradicted Confirmation = "contradicted"
)

// Write is one south-bound write as the interface client resolved it,
// handed to [Recorder.ObserveWrite].
type Write struct {
	// InterfaceID is the central-scoped interface id the write went to.
	InterfaceID string
	// Interface is the interface the write went to.
	Interface hmenum.Interface
	// Method and Params are the wire call exactly as the backend made it.
	Method string
	Params []any
	// Started and Duration time the call through the interface client.
	Started  time.Time
	Duration time.Duration
	// Err is the call's error; nil when the CCU answered without a fault.
	Err error
	// Surface is the north-bound surface the write came from.
	Surface hmenum.Surface
}

// DeviceFlags is what the device model knows about a write's target device.
type DeviceFlags struct {
	// Name is the device's operator-assigned name.
	Name         string
	Model        string
	ProductGroup hmenum.ProductGroup
	// RxMode is the RX_MODE bit set of the device description; 0 when it
	// carries none.
	RxMode int
	// Unreach and ConfigPending are UNREACH and CONFIG_PENDING on the
	// device's channel 0; false when the device has no such parameter.
	Unreach       bool
	ConfigPending bool
	// DutyCycle is DUTY_CYCLE on channel 0; nil when the device has none.
	DutyCycle *bool
}

// DeviceLookup reads a device's flags from the central's device model.
// The address is the device address, without a channel.
type DeviceLookup func(interfaceID, address string) (DeviceFlags, bool)

// commandEntry is one write in the ring. Fields after confirmation change
// after the write; every field is guarded by the ring's lock.
type commandEntry struct {
	at          time.Time
	duration    time.Duration
	interfaceID string
	family      InterfaceFamily
	// address is the wire address written; device and channel split it.
	address    string
	device     string
	channel    *int
	method     WriteMethod
	paramset   ParamsetKind
	key        string
	parameters []string
	rxSent     RxModeSent
	rxRaw      string
	surface    hmenum.Surface
	outcome    CommandOutcome
	faultCode  *int
	faultText  string
	errText    string
	// flagsAtWrite is the device model's view when the write resolved;
	// known is false when the device was not in the model.
	flagsAtWrite DeviceFlags
	known        bool

	confirmation Confirmation
}

// commandRing is the write-outcome ring of one central.
type commandRing struct {
	mu      sync.Mutex
	entries *ring[*commandEntry]
	// rose is when UNREACH or CONFIG_PENDING last turned true on a
	// device's channel 0, by interface id and device address.
	rose map[flagKey]time.Time
	// early holds settles that found no pending write. The CCU may push
	// the event a write caused before it answers the write, and the
	// interface client reports a write only once it is answered, so the
	// settle can come first; the write takes it up when it is added.
	early map[hmtypes.DataPointKey][]earlySettle
}

// earlySettle is a settle kept until its write arrives.
type earlySettle struct {
	state Confirmation
	at    time.Time
}

// earlySettleTTL bounds how long a settle waits for its write, so the map
// cannot grow without end. No call timeout of the interface client
// guarantees a write is answered within it: go-hmrpc builds the HTTP
// client of the interface calls without one (sukramj.dev/go-hmrpc
// ccu/connection.go:143) and only the caller's context bounds a write. A
// write the CCU answers later than this finds no settle and stays
// pending.
const earlySettleTTL = time.Minute

type flagKey struct {
	interfaceID, device string
	parameter           hmenum.Parameter
}

func newCommandRing() *commandRing {
	return &commandRing{
		entries: newRing[*commandEntry](maxCommands),
		rose:    map[flagKey]time.Time{},
		early:   map[hmtypes.DataPointKey][]earlySettle{},
	}
}

// entryOf turns a write into a ring entry; ok is false for a call that is
// not a write.
func entryOf(w *Write) (*commandEntry, bool) {
	e := &commandEntry{
		at:          w.Started,
		duration:    w.Duration,
		interfaceID: w.InterfaceID,
		family:      familyOf(w.Interface),
		surface:     w.Surface,
	}
	if e.surface == "" {
		e.surface = hmenum.SurfaceUnknown
	}
	str := func(i int) string {
		if i < len(w.Params) {
			s, _ := w.Params[i].(string)
			return s
		}
		return ""
	}
	e.address = str(0)
	switch w.Method {
	case "setValue":
		e.method, e.paramset, e.key = MethodSetValue, ParamsetValues, string(hmenum.ParamsetKeyValues)
		if p := str(1); p != "" {
			e.parameters = []string{p}
		}
	case "putParamset":
		e.method, e.key = MethodPutParamset, str(1)
		switch hmenum.ParamsetKey(e.key) {
		case hmenum.ParamsetKeyValues:
			e.paramset = ParamsetValues
		case hmenum.ParamsetKeyMaster:
			e.paramset = ParamsetMaster
		default:
			// Any other key of a putParamset is a link partner's address.
			e.paramset = ParamsetLink
		}
		if len(w.Params) > 2 {
			if m, ok := w.Params[2].(map[string]any); ok {
				for k := range m {
					e.parameters = append(e.parameters, k)
				}
				slices.Sort(e.parameters)
			}
		}
	default:
		return nil, false
	}
	// The receive mode is the fourth wire parameter when the backend passed
	// one (backends/wire_shared.go).
	e.rxRaw = str(3)
	e.rxSent = rxSentOf(e.rxRaw)
	e.device, e.channel = splitAddress(e.address)
	e.outcome, e.faultCode, e.faultText = outcomeOf(w.Err)
	if w.Err != nil {
		e.errText = w.Err.Error()
	}
	e.confirmation = ConfirmationNone
	if e.outcome == OutcomeOK && e.method == MethodSetValue {
		e.confirmation = confirmationPending
	}
	return e, true
}

// familyOf maps an interface onto the record's daemon families.
func familyOf(iface hmenum.Interface) InterfaceFamily {
	switch iface {
	case hmenum.InterfaceBidCosRF:
		return FamilyBidCosRF
	case hmenum.InterfaceBidCosWired:
		return FamilyBidCosWired
	case hmenum.InterfaceHmIPRF:
		// HmIP-Wired devices share the HmIP-RF interface
		// (hmenum/interface.go); [commandRing.add] refines the family from
		// the device's product group.
		return FamilyHmIPRF
	default:
		return FamilyOther
	}
}

// rxSentOf maps the receive mode passed on the wire onto the record.
func rxSentOf(raw string) RxModeSent {
	switch hmenum.CommandRxMode(raw) {
	case hmenum.CommandRxModeUnset:
		return RxSentNone
	case hmenum.CommandRxModeWakeup:
		return RxSentWakeup
	case hmenum.CommandRxModeBurst:
		return RxSentBurst
	default:
		return RxSentOther
	}
}

// splitAddress splits a wire address into its device address and, for a
// channel address, the channel number.
func splitAddress(address string) (device string, channel *int) {
	dev, ch, found := strings.Cut(address, ":")
	if !found {
		return address, nil
	}
	n, err := strconv.Atoi(ch)
	if err != nil {
		return dev, nil
	}
	return dev, &n
}

// outcomeOf maps a write's error onto the record's outcome. The order
// matters where sentinels nest: a lost reply wraps the connection failure,
// and a refused scope matches the permission denial.
func outcomeOf(err error) (outcome CommandOutcome, faultCode *int, faultText string) {
	if err == nil {
		return OutcomeOK, nil, ""
	}
	// A tier refusal of an openccu-lite box reaches the interface client as
	// a plain fault; the lite backend classifies it only above the client.
	err = occulited.ClassifyFault(err)
	var fault *hmrpc.Fault
	switch {
	case errors.Is(err, hmerr.ErrPermissionDenied):
		return OutcomePermissionDenied, nil, ""
	case errors.Is(err, hmerr.ErrCircuitBreakerOpen):
		return OutcomeCircuitOpen, nil, ""
	case errors.Is(err, rpcrel.ErrSuperseded), errors.Is(err, rpcrel.ErrQueueFull), errors.Is(err, rpcrel.ErrThrottleClosed):
		return OutcomeShed, nil, ""
	case errors.Is(err, hmerr.ErrReplyLost):
		return OutcomeReplyLost, nil, ""
	case errors.Is(err, context.Canceled):
		return OutcomeCancelled, nil, ""
	case hmerr.ExceptionToFailureReason(err) == hmenum.FailureReasonTimeout:
		return OutcomeTimeout, nil, ""
	case errors.Is(err, hmerr.ErrNoConnection):
		return OutcomeNoConnection, nil, ""
	case errors.As(err, &fault):
		code := int(fault.Code)
		return OutcomeFault, &code, fault.Message
	default:
		return OutcomeError, nil, ""
	}
}

// add records an entry, sampling the device model.
func (c *commandRing) add(e *commandEntry, lookup DeviceLookup) {
	if lookup != nil {
		e.flagsAtWrite, e.known = lookup(e.interfaceID, e.device)
	}
	if e.family == FamilyHmIPRF && e.flagsAtWrite.ProductGroup == hmenum.ProductGroupHmIPW {
		e.family = FamilyHmIPWired
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.confirmation == confirmationPending {
		c.takeEarlySettle(e)
	}
	c.entries.add(e)
}

// takeEarlySettle hands e the oldest kept settle of its data point that
// came after e was sent; older ones belong to no write still to come and
// are dropped.
func (c *commandRing) takeEarlySettle(e *commandEntry) {
	key := e.valuesKey()
	kept := c.early[key]
	for len(kept) > 0 && kept[0].at.Before(e.at) {
		kept = kept[1:]
	}
	if len(kept) > 0 {
		e.confirmation = kept[0].state
		kept = kept[1:]
	}
	if len(kept) == 0 {
		delete(c.early, key)
		return
	}
	c.early[key] = kept
}

// valuesKey is the data point a single-parameter set_value writes.
func (e *commandEntry) valuesKey() hmtypes.DataPointKey {
	k := hmtypes.DataPointKey{InterfaceID: e.interfaceID, ChannelAddress: e.address, ParamsetKey: hmenum.ParamsetKeyValues}
	if len(e.parameters) == 1 {
		k.Parameter = e.parameters[0]
	}
	return k
}

// settle marks the oldest pending set_value of key as confirmed or
// contradicted: a data point settles its pending sends in order. A settle
// with no pending write is kept for the write it came ahead of.
func (c *commandRing) settle(key hmtypes.DataPointKey, matched bool, at time.Time) {
	state := ConfirmationConfirmed
	if !matched {
		state = confirmationContradicted
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries.items() {
		if e.confirmation == confirmationPending && e.matches(key) {
			e.confirmation = state
			return
		}
	}
	if key.ParamsetKey != hmenum.ParamsetKeyValues {
		return
	}
	c.pruneEarly(at)
	c.early[key] = append(c.early[key], earlySettle{state: state, at: at})
}

// pruneEarly drops the kept settles older than [earlySettleTTL].
func (c *commandRing) pruneEarly(now time.Time) {
	for k, kept := range c.early {
		for len(kept) > 0 && now.Sub(kept[0].at) > earlySettleTTL {
			kept = kept[1:]
		}
		if len(kept) == 0 {
			delete(c.early, k)
			continue
		}
		c.early[k] = kept
	}
}

// rollback marks every pending set_value of key unconfirmed when the data
// point's optimistic window closed: the rollback drops every pending send
// of the data point at once.
func (c *commandRing) rollback(key hmtypes.DataPointKey, reason hmenum.RollbackReason) {
	if reason != hmenum.RollbackReasonTimeout {
		// A send error is the write's own failure, already recorded.
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries.items() {
		if e.confirmation == confirmationPending && e.matches(key) {
			e.confirmation = ConfirmationUnconfirmed
		}
	}
}

// flagRose records that UNREACH or CONFIG_PENDING turned true on a device.
func (c *commandRing) flagRose(interfaceID, device string, p hmenum.Parameter, at time.Time) {
	c.mu.Lock()
	c.rose[flagKey{interfaceID: interfaceID, device: device, parameter: p}] = at
	c.mu.Unlock()
}

func (e *commandEntry) matches(key hmtypes.DataPointKey) bool {
	return e.method == MethodSetValue && e.interfaceID == key.InterfaceID &&
		e.address == key.ChannelAddress && len(e.parameters) == 1 && e.parameters[0] == key.Parameter &&
		key.ParamsetKey == hmenum.ParamsetKeyValues
}

// commandView is an entry as one cut sees it: copied out of the ring, with
// the flags resolved against the cut.
type commandView struct {
	commandEntry
	unreach       bool
	configPending bool
	code          string
}

// window returns the entries of device (every device when empty, the
// channel's only when channel is set) between start and end, oldest
// first, classified with the device flags at the cut.
func (c *commandRing) window(device string, channel *int, start, end time.Time, now DeviceLookup) []commandView {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []commandView
	for _, e := range c.entries.items() {
		if e.at.Before(start) || e.at.After(end) {
			continue
		}
		if device != "" && e.device != device {
			continue
		}
		if channel != nil && (e.channel == nil || *e.channel != *channel) {
			continue
		}
		v := commandView{commandEntry: *e}
		v.parameters = append([]string(nil), e.parameters...)
		var atCut DeviceFlags
		if now != nil {
			atCut, _ = now(e.interfaceID, e.device)
		}
		// UNREACH counts when it was true at the write or turned true within
		// the window; CONFIG_PENDING when it was true after the write.
		rose := func(p hmenum.Parameter) bool {
			t, ok := c.rose[flagKey{interfaceID: e.interfaceID, device: e.device, parameter: p}]
			return ok && !t.Before(e.at) && !t.After(end)
		}
		v.unreach = e.flagsAtWrite.Unreach || atCut.Unreach || rose(hmenum.ParameterUnreach)
		v.configPending = atCut.ConfigPending || rose(hmenum.ParameterConfigPending)
		if s, ok := v.signals(); ok {
			v.code = ClassifyCommand(s)
		}
		out = append(out, v)
	}
	return out
}

// signals is the entry's signal record v1; ok is false for an outcome the
// record has no value for.
func (v *commandView) signals() (CommandSignals, bool) {
	if v.outcome == OutcomeCancelled || v.outcome == OutcomeError {
		return CommandSignals{}, false
	}
	conf := v.confirmation
	if conf == confirmationPending || conf == confirmationContradicted {
		// The only rule that reads the confirmation asks for unconfirmed;
		// a pending or contradicted write is not that, whatever the
		// record would call it.
		conf = ConfirmationNone
	}
	s := CommandSignals{
		Outcome:       v.outcome,
		FaultCode:     v.faultCode,
		Interface:     v.family,
		Method:        v.method,
		Paramset:      v.paramset,
		RxModeSent:    v.rxSent,
		DeviceRxMode:  v.flagsAtWrite.RxMode,
		Unreach:       v.unreach,
		ConfigPending: v.configPending,
		Confirmation:  conf,
	}
	return s, s.validate() == nil
}
