// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/coordinators"
	"github.com/SukramJ/openccu-loom/internal/client/backends"
	"github.com/SukramJ/openccu-loom/internal/model/hub"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmproto"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// openccu-lite's Logic add-on serves the box's system variables and
// programs as devices of its own interface (ADR 0097). A lite central does
// not ingest them as devices: the logic hub below turns them into the hub's
// system variables and programs, keyed as on the CCU they were imported
// from, and the device plane never sees them (ADR 0097, point 7).
//
// The add-on's wire shape is lite-addon-logic internal/rpciface at 0581dfb:
// addresses var-<key> and prg-<key>, values on channel :1, the visible and
// internal flags as that channel's FLAGS, the import origin as LOGIC_*
// fields of the device description (internal/rpciface/devices.go:34-62,161-269).

// logicInterface is the interface name the Logic add-on declares.
const logicInterface hmenum.Interface = "Logic"

// The Logic add-on's addresses, description fields and value-channel
// flags (lite-addon-logic internal/rpciface/devices.go:34-62).
const (
	logicPrefixVar        = "var-"
	logicPrefixPrg        = "prg-"
	logicValueChannel     = ":1"
	logicFieldRegaID      = "LOGIC_REGA_ID"
	logicFieldRegaSerial  = "LOGIC_REGA_SERIAL"
	logicFieldDescription = "LOGIC_DESCRIPTION"
	// logicFieldChannel is the channel a variable is assigned to, or the
	// channel of the device helper that keeps it, as
	// "<interface>.<address>:<channel>"; absent when there is none
	// (lite-addon-logic v1.0.0-beta.11 and later,
	// internal/rpciface/devices.go:62-65, internal/model/model.go:601-616).
	logicFieldChannel = "LOGIC_CHANNEL"
	logicFlagVisible  = 1
	logicFlagInternal = 2
)

// The Logic add-on's datapoints on the value channel
// (lite-addon-logic internal/rpciface/devices.go:179-231).
const (
	logicParamValue       = "VALUE"
	logicParamAcknowledge = "ACKNOWLEDGE"
	logicParamActive      = "ACTIVE"
	logicParamRun         = "RUN"
	logicParamRunThen     = "RUN_THEN"
	logicParamLastRun     = "LAST_RUN"
	// logicParamValueKnown tells whether a system value's VALUE is known;
	// only system values carry it (lite-addon-logic v1.0.0-beta.8
	// internal/rpciface/devices.go:221). getValue answers it as whether the
	// value is set (internal/rpciface/server.go:801), and a change
	// reaches the subscriber as VALUE then VALUE_KNOWN in one multicall
	// (internal/rpciface/server.go:290-293).
	logicParamValueKnown = "VALUE_KNOWN"
)

// logicCountersNotMapped are the system values Loom already carries from
// the radio interfaces or does not show on a CCU either (ADR 0097,
// point 5): alarm messages, service messages and the duty cycle.
var logicCountersNotMapped = map[string]bool{
	"alarm-messages":   true,
	"service-messages": true,
	"duty-cycle":       true,
}

// errLogicObjectUnknown reports a write to a hub object the Logic add-on
// does not serve (any more).
var errLogicObjectUnknown = errors.New("openccu-lite logic: no such object")

// logicObject is one Logic object as the hub carries it.
type logicObject struct {
	address string
	key     string
	program bool
	alarm   bool
	// valueKnown records that the variable carries VALUE_KNOWN: its VALUE
	// event is held until the VALUE_KNOWN of the same multicall says
	// whether it is a value at all.
	valueKnown bool
	sysvar     *hub.Sysvar
	prog       *hub.Program
}

// logicHub maps the Logic add-on's objects onto the hub of one bring-up
// generation of a lite central.
type logicHub struct {
	unit     *central.Unit
	name     string
	backends *liteBackendSet
	opts     hubScanOptions
	logger   *slog.Logger
	// stateChanged is told when the interface comes up or goes down; the
	// profile derives the hub features from it.
	stateChanged func(up bool)

	// reloadMu serialises the reads of the add-on, so a refresh and an
	// event-driven reload never interleave their hub writes.
	reloadMu sync.Mutex

	// ctx bounds the reloads a callback or a reconnect starts; they run on
	// goroutines of their own so the callback returns at once. close
	// cancels ctx and waits for them.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu      sync.Mutex
	objects map[string]*logicObject // by device address
	// held is the VALUE event of a variable with VALUE_KNOWN, by device
	// address, until the VALUE_KNOWN that follows it. It is kept apart from
	// the objects, which a reload replaces between the two events.
	held   map[string]any
	names  map[string]string // metadata names, by device address
	up     bool
	loaded bool
	// attached records that the interface reported a state: the box
	// lists the add-on, running or not.
	attached bool
}

func newLogicHub(unit *central.Unit, name string, set *liteBackendSet, opts hubScanOptions, logger *slog.Logger, stateChanged func(up bool)) *logicHub {
	ctx, cancel := context.WithCancel(context.Background())
	return &logicHub{
		unit: unit, name: name, backends: set, opts: opts, logger: logger, stateChanged: stateChanged,
		objects: make(map[string]*logicObject), names: make(map[string]string), held: make(map[string]any),
		ctx: ctx, cancel: cancel,
	}
}

// close stops the hub's reloads and waits for a running one to end.
func (l *logicHub) close() {
	l.cancel()
	l.wg.Wait()
}

// reloadAsync reads the add-on's objects again on a goroutine the hub's
// close waits for. A reload asked for after close is dropped.
func (l *logicHub) reloadAsync(reason string) {
	if l.ctx.Err() != nil {
		return
	}
	l.wg.Add(1)
	SafeGo("lite.logic.reload."+l.name, func() {
		defer l.wg.Done()
		ctx, cancel := context.WithTimeout(l.ctx, liteInterfacesTimeout)
		defer cancel()
		l.reload(ctx, reason)
	})
}

// servesInterface implements [addonHub].
func (*logicHub) servesInterface(iface hmenum.Interface) bool { return iface == logicInterface }

// ingestInterface implements [addonHub]: the first load of the add-on's
// objects, in place of the device ingest.
func (l *logicHub) ingestInterface(ctx context.Context, _ hmenum.Interface, backend backends.Operations) error {
	return l.reloadFrom(ctx, backend)
}

// interfaceState implements [addonHub]. An interface that comes back after
// it was down is read again: what changed meanwhile arrived on no stream.
func (l *logicHub) interfaceState(_ hmenum.Interface, to hmenum.ClientState) {
	up := to == hmenum.ClientStateConnected
	l.mu.Lock()
	// The first state, up or not, tells that the box lists the interface.
	first := !l.attached
	l.attached = true
	changed := l.up != up
	l.up = up
	reload := up && changed && l.loaded
	l.mu.Unlock()
	if (changed || first) && l.stateChanged != nil {
		l.stateChanged(up)
	}
	if reload {
		l.reloadAsync("reconnected")
	}
}

// reload reads the add-on's objects again, logging a failure.
func (l *logicHub) reload(ctx context.Context, reason string) {
	b := l.backends.get(logicInterface)
	if b == nil {
		return
	}
	if err := l.reloadFrom(ctx, b); err != nil && ctx.Err() == nil {
		l.logger.Warn("lite.logic.reload_failed",
			slog.String("central", l.name), slog.String("reason", reason), slog.String("err", err.Error()))
	}
}

// refresh is the hub's periodic system-variable and program read: a
// reconciliation of the pushed state, a no-op while the add-on is down.
func (l *logicHub) refresh(ctx context.Context) error {
	l.mu.Lock()
	up := l.up
	l.mu.Unlock()
	if !up {
		return nil
	}
	b := l.backends.get(logicInterface)
	if b == nil {
		return nil
	}
	return l.reloadFrom(ctx, b)
}

// logicRead is one object as the add-on describes it.
type logicRead struct {
	desc     hmproto.DeviceDescription
	flags    int
	params   map[string]hmproto.ParameterData
	values   map[string]any
	observed time.Time
}

// reloadFrom lists the add-on's objects and brings the hub in line: new
// objects are added, known ones updated in place, vanished ones removed.
// A failed read leaves the hub as it was.
func (l *logicHub) reloadFrom(ctx context.Context, b backends.Operations) error {
	l.reloadMu.Lock()
	defer l.reloadMu.Unlock()
	observed := time.Now()
	descs, err := b.ListDevices(ctx)
	if err != nil {
		return fmt.Errorf("openccu-lite logic: list devices: %w", err)
	}
	channelFlags := make(map[string]int, len(descs))
	for i := range descs {
		if descs[i].Parent != "" {
			channelFlags[descs[i].Address] = descs[i].Flags
		}
	}
	reads := make(map[string]*logicRead, len(descs))
	for i := range descs {
		d := descs[i]
		if d.Parent != "" || logicKeyOf(d.Address) == "" {
			continue
		}
		if logicCountersNotMapped[logicKeyOf(d.Address)] {
			continue
		}
		ch := d.Address + logicValueChannel
		params, err := b.GetParamsetDescription(ctx, ch, hmenum.ParamsetKeyValues)
		if err != nil {
			return fmt.Errorf("openccu-lite logic: describe %s: %w", ch, err)
		}
		values, err := b.GetParamset(ctx, ch, hmenum.ParamsetKeyValues)
		if err != nil {
			return fmt.Errorf("openccu-lite logic: read %s: %w", ch, err)
		}
		reads[d.Address] = &logicRead{desc: d, flags: channelFlags[ch], params: params, values: values, observed: observed}
	}
	l.apply(reads)
	// The radio interfaces load on their own goroutines, so the devices may
	// be there before these objects: their own pass found nothing to link.
	assignHubChannels(l.unit, l.logger)
	// With the sysvar scan off the hub carries no variables; storing that
	// set would delete the central's records, which the CCU path, where the
	// scan does not run at all, keeps.
	if h := l.unit.HubModel; h != nil && l.opts.enableSysvarScan {
		if err := h.StoreSysvars(ctx); err != nil {
			l.logger.Warn("hub.sysvars.history_store", slog.String("central", h.CentralName), slog.String("err", err.Error()))
		}
	}
	l.mu.Lock()
	l.loaded = true
	l.mu.Unlock()
	return nil
}

// apply brings the hub in line with one complete read.
func (l *logicHub) apply(reads map[string]*logicRead) {
	h := l.unit.HubModel
	if h == nil {
		return
	}
	h.SetIncludeInternalProgramsDefault(l.opts.includeInternalPrograms || hasInternalMarker(l.opts.programMarkers))
	l.mu.Lock()
	names := maps.Clone(l.names)
	l.mu.Unlock()
	// The central's scan switches apply as on a CCU: a switched-off kind
	// is not carried, so its objects leave the hub like vanished ones.
	for addr, r := range reads {
		switch program := strings.HasPrefix(addr, logicPrefixPrg); {
		case program && !l.opts.enableProgramScan, !program && !l.opts.enableSysvarScan:
			delete(reads, addr)
		case program:
			l.applyProgram(h, addr, r, names[addr])
		default:
			l.applySysvar(h, addr, r, names[addr])
		}
	}
	l.mu.Lock()
	var gone []*logicObject
	for addr, obj := range l.objects {
		if _, ok := reads[addr]; !ok {
			gone = append(gone, obj)
			delete(l.objects, addr)
		}
	}
	l.mu.Unlock()
	for _, obj := range gone {
		l.removeFromHub(h, obj)
	}
	h.MarkSysvarsObserved()
	h.MarkProgramsObserved()
}

// removeFromHub drops an object's hub entity.
func (*logicHub) removeFromHub(h *hub.Hub, obj *logicObject) {
	switch {
	case obj.prog != nil:
		h.RemoveProgram(obj.prog.ID)
	case obj.sysvar != nil:
		h.RemoveSysvar(obj.sysvar.LegacyName())
	}
}

// logicIdentity is the key decision of ADR 0097, points 3 and 4: an
// imported object keys on its ReGa id when its source serial is absent or
// is the central's key anchor, every other object on its Logic key.
func logicIdentity(desc hmproto.DeviceDescription, anchor string) (regaID int, logicKey string) {
	key := logicKeyOf(desc.Address)
	id, ok := logicRegaID(desc.Extra[logicFieldRegaID])
	if !ok || id <= 0 {
		return 0, key
	}
	if serial := logicString(desc.Extra[logicFieldRegaSerial]); serial != "" &&
		!strings.EqualFold(routingkey.CanonicalSerial(strings.TrimSpace(serial)), routingkey.CanonicalSerial(anchor)) {
		return 0, key
	}
	return id, ""
}

// logicKeyOf is the Logic key of a device address, empty for an address
// the add-on does not make.
func logicKeyOf(address string) string {
	if k, ok := strings.CutPrefix(address, logicPrefixVar); ok {
		return k
	}
	if k, ok := strings.CutPrefix(address, logicPrefixPrg); ok {
		return k
	}
	return ""
}

// logicRegaID decodes LOGIC_REGA_ID, an integer.
func logicRegaID(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n json.Number
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	id, err := strconv.Atoi(n.String())
	if err != nil {
		return 0, false
	}
	return id, true
}

// logicString decodes a string description field; anything else is empty.
func logicString(raw json.RawMessage) string {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// logicChannel is the channel address in a LOGIC_CHANNEL field, without its
// interface; empty when the variable has none.
func logicChannel(raw json.RawMessage) string {
	_, address, _ := strings.Cut(logicString(raw), ".")
	return address
}

// anchor is the central's key anchor (ADR 0096).
func (l *logicHub) anchor() string { return l.unit.SystemInformation().KeySerial }

// applySysvar creates or updates the system variable of one Logic variable.
func (l *logicHub) applySysvar(h *hub.Hub, addr string, r *logicRead, metaName string) {
	internal := r.flags&logicFlagInternal != 0
	if internal && !l.opts.includeInternalSysvars && !hasInternalMarker(l.opts.sysvarMarkers) {
		l.dropObject(h, addr)
		return
	}
	pd, ok := r.params[logicParamValue]
	if !ok {
		l.dropObject(h, addr)
		return
	}
	_, alarm := r.params[logicParamAcknowledge]
	_, valueKnown := r.params[logicParamValueKnown]
	vt := logicValueType(pd.Type, alarm)
	vid, logicKey := logicIdentity(r.desc, l.anchor())
	rawDesc := logicString(r.desc.Extra[logicFieldDescription])
	desc, isExtended := parseSysvarDescription(rawDesc)
	var writer hub.SysvarWriter
	if pd.Operations&hmenum.OperationsWrite != 0 {
		writer = l
	}

	l.mu.Lock()
	obj := l.objects[addr]
	l.mu.Unlock()
	name := l.sysvarName(h, obj, addr, metaName)
	sv := (*hub.Sysvar)(nil)
	if obj != nil {
		sv = obj.sysvar
	}
	fresh := sv == nil
	if fresh {
		sv = hub.NewSysvar(h.CentralName, name, desc, vt, writer)
	} else if old := sv.LegacyName(); old != name {
		h.RenameSysvar(old, name)
	}
	var valueList []string
	if vt == hmenum.HubValueTypeList {
		valueList = pd.ValueList
	}
	sv.ApplyMeta(hub.SysvarMeta{
		Unit:           pd.Unit,
		ValueType:      vt,
		ValueList:      valueList,
		Description:    desc,
		EnabledDefault: hubEnabledDefault(internal, rawDesc, l.opts.sysvarMarkers),
		IsExtended:     isExtended,
		IsVisible:      r.flags&logicFlagVisible != 0,
		ValueName0:     logicLabel(vt, pd.ValueList, 0),
		ValueName1:     logicLabel(vt, pd.ValueList, 1),
		Min:            sysvarBound(vt, pd.Min),
		Max:            sysvarBound(vt, pd.Max),
		Vid:            vid,
		LogicKey:       logicKey,
	})
	sv.SetWriter(writer)
	sv.SetInternal(internal)
	sv.SetExplicitChannel(logicChannel(r.desc.Extra[logicFieldChannel]))
	if fresh {
		h.PrimeSysvar(sv)
	}
	if known, ok := r.values[logicParamValueKnown].(bool); valueKnown && ok && !known {
		sv.OnValueUnknown(r.observed)
	} else if pv, ok := logicSysvarValue(vt, r.values[logicParamValue]); ok {
		sv.OnValueObserved(pv, r.observed)
	}
	if fresh {
		h.PutSysvar(sv)
	}
	l.mu.Lock()
	l.objects[addr] = &logicObject{address: addr, key: logicKeyOf(addr), alarm: alarm, valueKnown: valueKnown, sysvar: sv}
	l.mu.Unlock()
}

// sysvarName is the hub name of a Logic variable: its name in the box's
// metadata, or its key while it has none. The hub holds system variables
// by name, so a name another variable already holds falls back to the key.
func (*logicHub) sysvarName(h *hub.Hub, obj *logicObject, addr, metaName string) string {
	key := logicKeyOf(addr)
	want := strings.TrimSpace(metaName)
	if want == "" {
		want = key
	}
	if holder, ok := h.Sysvar(want); ok && (obj == nil || holder != obj.sysvar) {
		return key
	}
	return want
}

// applyProgram creates or updates the program of one Logic program.
func (l *logicHub) applyProgram(h *hub.Hub, addr string, r *logicRead, metaName string) {
	internal := r.flags&logicFlagInternal != 0
	regaID, logicKey := logicIdentity(r.desc, l.anchor())
	id := routingkey.LogicKeySegment(logicKey)
	if regaID > 0 {
		id = strconv.Itoa(regaID)
	}
	name := strings.TrimSpace(metaName)
	if name == "" {
		name = logicKeyOf(addr)
	}
	rawDesc := logicString(r.desc.Extra[logicFieldDescription])
	desc := ""
	if len(l.opts.programMarkers) > 0 {
		desc = rawDesc
	}
	l.mu.Lock()
	obj := l.objects[addr]
	l.mu.Unlock()
	prog := (*hub.Program)(nil)
	if obj != nil && obj.prog != nil && obj.prog.ID == id {
		prog = obj.prog
	} else if obj != nil {
		// The id moved (an import replaced the origin): the old entity
		// goes, a new one takes its place under the new key.
		l.removeFromHub(h, obj)
	}
	fresh := prog == nil
	if fresh {
		prog = hub.NewProgram(h.CentralName, id, name, desc, internal, l)
	} else {
		prog.UpdateMetadata(name, internal, l)
	}
	prog.SetEnabledDefault(hubEnabledDefault(internal, rawDesc, l.opts.programMarkers))
	if active, ok := r.values[logicParamActive].(bool); ok {
		prog.OnActive(active)
	}
	if fresh {
		h.PutProgram(prog)
	}
	l.mu.Lock()
	l.objects[addr] = &logicObject{address: addr, key: logicKeyOf(addr), program: true, prog: prog}
	l.mu.Unlock()
}

// dropObject removes an object the hub no longer carries.
func (l *logicHub) dropObject(h *hub.Hub, addr string) {
	l.mu.Lock()
	obj := l.objects[addr]
	delete(l.objects, addr)
	l.mu.Unlock()
	if obj != nil {
		l.removeFromHub(h, obj)
	}
}

// logicValueType maps VALUE's description type onto the hub's: BOOL is a
// logic variable or, with ACKNOWLEDGE beside it, an alarm; ENUM a list by
// index (lite-addon-logic internal/rpciface/devices.go:186-211).
func logicValueType(t hmenum.ParameterType, alarm bool) hmenum.HubValueType {
	switch strings.ToUpper(string(t)) {
	case "BOOL":
		if alarm {
			return hmenum.HubValueTypeAlarm
		}
		return hmenum.HubValueTypeLogic
	case "FLOAT":
		return hmenum.HubValueTypeFloat
	case "INTEGER":
		return hmenum.HubValueTypeInteger
	case "ENUM":
		return hmenum.HubValueTypeList
	default:
		return hmenum.HubValueTypeString
	}
}

// logicLabel is a bool's own text for false (0) or true (1): a BOOL VALUE
// carries them as a list of two (internal/rpciface/devices.go:188-191).
func logicLabel(vt hmenum.HubValueType, list []string, i int) string {
	if vt != hmenum.HubValueTypeLogic && vt != hmenum.HubValueTypeAlarm {
		return ""
	}
	if len(list) != 2 {
		return ""
	}
	return list[i]
}

// logicSysvarValue coerces a VALUE the add-on reports through the same
// rule a CCU's variable value takes.
func logicSysvarValue(vt hmenum.HubValueType, v any) (hmtypes.ParamValue, bool) {
	if v == nil {
		return hmtypes.ParamValue{}, false
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return hmtypes.ParamValue{}, false
	}
	return parseSysvarValue(vt, raw)
}

// setNames takes the names the box's metadata holds for the add-on's
// objects, by device address, and renames what the hub carries. It runs
// under reloadMu: a reload names what it adds from the names it read at
// its start, so names that arrive meanwhile must wait for it to finish
// and then see every object it added.
func (l *logicHub) setNames(names map[string]string) {
	l.reloadMu.Lock()
	defer l.reloadMu.Unlock()
	l.mu.Lock()
	if maps.Equal(l.names, names) {
		l.mu.Unlock()
		return
	}
	l.names = names
	objs := make([]*logicObject, 0, len(l.objects))
	for _, o := range l.objects {
		objs = append(objs, o)
	}
	l.mu.Unlock()
	h := l.unit.HubModel
	if h == nil {
		return
	}
	for _, o := range objs {
		switch {
		case o.prog != nil:
			name := strings.TrimSpace(names[o.address])
			if name == "" {
				name = o.key
			}
			if o.prog.LegacyName() != name {
				o.prog.UpdateMetadata(name, o.prog.Internal(), l)
			}
		case o.sysvar != nil:
			name := l.sysvarName(h, o, o.address, names[o.address])
			if old := o.sysvar.LegacyName(); old != name {
				h.RenameSysvar(old, name)
			}
		}
	}
	// A name may carry the address of the channel the object belongs to.
	assignHubChannels(l.unit, l.logger)
}

// event takes a value event of the add-on's interface.
func (l *logicHub) event(address, parameter string, v any) {
	dev, ch, ok := strings.Cut(address, ":")
	if !ok || ":"+ch != logicValueChannel {
		return
	}
	l.mu.Lock()
	obj := l.objects[dev]
	l.mu.Unlock()
	if obj == nil {
		return
	}
	switch {
	case obj.sysvar != nil && parameter == logicParamValue && obj.valueKnown:
		l.mu.Lock()
		l.held[dev] = v
		l.mu.Unlock()
	case obj.sysvar != nil && parameter == logicParamValue:
		l.applySysvarValue(obj.sysvar, v)
	case obj.sysvar != nil && parameter == logicParamValueKnown:
		l.mu.Lock()
		held, ok := l.held[dev]
		delete(l.held, dev)
		l.mu.Unlock()
		known, isBool := v.(bool)
		switch {
		case !isBool:
		case !known:
			obj.sysvar.OnValueUnknown(time.Now())
		case ok:
			l.applySysvarValue(obj.sysvar, held)
		}
	case obj.prog != nil && parameter == logicParamActive:
		if active, ok := v.(bool); ok {
			obj.prog.OnActive(active)
		}
	case obj.prog != nil && parameter == logicParamLastRun:
		// LAST_RUN is the block that ran, not a time; the event is when it
		// ran. Recorded like a CCU program run the daemon did not start.
		obj.prog.SeedLastExecution(time.Now())
	}
}

// applySysvarValue records a VALUE event of a variable.
func (*logicHub) applySysvarValue(sv *hub.Sysvar, v any) {
	if pv, ok := logicSysvarValue(sv.Meta().ValueType, v); ok {
		sv.OnValue(pv)
	}
}

// devicesChanged takes newDevices, deleteDevices and updateDevice of the
// add-on's interface: the objects are read again.
func (l *logicHub) devicesChanged(reason string) {
	l.reloadAsync(reason)
}

// object resolves a hub object to the Logic object behind it.
func (l *logicHub) object(match func(*logicObject) bool) (*logicObject, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, o := range l.objects {
		if match(o) {
			return o, nil
		}
	}
	return nil, errLogicObjectUnknown
}

// write sends one value to an object's value channel.
func (l *logicHub) write(ctx context.Context, feature hmenum.Feature, legacy error, address, parameter string, v any) error {
	if err := l.unit.Features().Require(l.name, feature, legacy); err != nil {
		return err
	}
	b := l.backends.get(logicInterface)
	if b == nil {
		return fmt.Errorf("openccu-lite logic: interface not attached: %w", errLogicObjectUnknown)
	}
	return b.SetValue(ctx, address+logicValueChannel, hmenum.Parameter(parameter), v, hmenum.CommandPriorityHigh, hmenum.CommandRxModeUnset)
}

// SetSysvar implements [hub.SysvarWriter] and
// [coordinators.SysvarValueWriter]. An alarm written false is acknowledged,
// which is what writing false to an alarm variable does on the CCU
// (lite-addon-logic internal/engine/variables.go:282-301).
func (l *logicHub) SetSysvar(ctx context.Context, name string, value any) error {
	if err := l.unit.Features().Require(l.name, hmenum.FeatureHubSysvars, coordinators.ErrNoSysvarWriter); err != nil {
		return err
	}
	obj, err := l.object(func(o *logicObject) bool { return o.sysvar != nil && o.sysvar.LegacyName() == name })
	if err != nil {
		return fmt.Errorf("sysvar %q: %w", name, err)
	}
	if b, ok := value.(bool); ok && obj.alarm && !b {
		return l.write(ctx, hmenum.FeatureHubSysvars, coordinators.ErrNoSysvarWriter, obj.address, logicParamAcknowledge, true)
	}
	return l.write(ctx, hmenum.FeatureHubSysvars, coordinators.ErrNoSysvarWriter, obj.address, logicParamValue, value)
}

// program resolves a program id. A central whose feature set lacks
// programs is refused with that reason before any lookup.
func (l *logicHub) program(id string) (*logicObject, error) {
	if err := l.unit.Features().Require(l.name, hmenum.FeatureHubPrograms, coordinators.ErrNoProgramExecutor); err != nil {
		return nil, err
	}
	obj, err := l.object(func(o *logicObject) bool { return o.prog != nil && o.prog.ID == id })
	if err != nil {
		return nil, fmt.Errorf("program %q: %w", id, err)
	}
	return obj, nil
}

// ExecuteProgram implements [hub.ProgramWriter] and
// [coordinators.ProgramExecutor]: RUN_THEN, the program's first THEN
// without its conditions (lite-addon-logic internal/rpciface/backend.go:73-79).
func (l *logicHub) ExecuteProgram(ctx context.Context, id string) error {
	obj, err := l.program(id)
	if err != nil {
		return err
	}
	return l.write(ctx, hmenum.FeatureHubPrograms, coordinators.ErrNoProgramExecutor, obj.address, logicParamRunThen, true)
}

// ExecuteProgramConditional implements [hub.ConditionalProgramWriter]:
// RUN, the program with its conditions. The add-on does not answer whether
// the conditions held, so an accepted run reports executed.
func (l *logicHub) ExecuteProgramConditional(ctx context.Context, id string) (bool, error) {
	obj, err := l.program(id)
	if err != nil {
		return false, err
	}
	if err := l.write(ctx, hmenum.FeatureHubPrograms, coordinators.ErrNoProgramExecutor, obj.address, logicParamRun, true); err != nil {
		return false, err
	}
	return true, nil
}

// SetProgramEnabled implements [hub.ProgramWriter]: ACTIVE.
func (l *logicHub) SetProgramEnabled(ctx context.Context, id string, enabled bool) error {
	obj, err := l.program(id)
	if err != nil {
		return err
	}
	return l.write(ctx, hmenum.FeatureHubPrograms, coordinators.ErrNoProgramStateWriter, obj.address, logicParamActive, enabled)
}
