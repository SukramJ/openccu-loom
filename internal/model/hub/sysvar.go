// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package hub

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/model/naming"
	"github.com/SukramJ/openccu-loom/internal/payload"
	"github.com/SukramJ/openccu-loom/internal/routingkey"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// Sysvar is a CCU system variable. Its Go surface is typed through
// [hmtypes.ParamValue], which carries Bool / Int / Float / String
// List / None flavours. The [ValueType] field records the CCU's
// declared wire type so writers can coerce values on the way out.
//
// Sysvar embeds [HubDataPoint] and therefore satisfies [HubDataPointer]
// and [datapoint.BaseDataPoint]. The promoted Name and Description
// fields retain their previous call sites unchanged.
//
// Use [NewSysvar] to construct a properly wired instance.
type Sysvar struct {
	HubDataPoint // embeds Name, Description, EnabledDefault, BaseDataPointFields, StateUncertain
	Unit         string
	ValueList    []string
	ValueType    hmenum.HubValueType
	// Writer is the write backend. Replace it through [Sysvar.SetWriter]
	// rather than by assignment: the hub scan swaps it on every refresh
	// while command paths read it, and only the setter puts that swap on
	// the lock those reads take.
	Writer SysvarWriter

	// ValueNotifier is called by [OnValue] whenever the confirmed value
	// actually changes, and by [Sysvar.OnValueUnknown] with a none next
	// value when the backend stops knowing it. The hub coordinator wires
	// this to publish a SysvarChangedEvent on the internal bus. Nil means no
	// notification is sent (default until wired).
	ValueNotifier func(name string, old, next hmtypes.ParamValue)

	// Min / Max hold the declared lower and upper bound of the sysvar value
	// range as provided by the CCU's Rega `getSystemVariables` response. The
	// bounds are optional — the CCU may omit them for boolean or list variables.
	Min *hmtypes.ParamValue
	Max *hmtypes.ParamValue

	// Vid is the CCU-internal numeric variable ID. Used by some Rega write paths
	// that reference variables by ID rather than name.
	Vid int

	// LogicKey is the key of a variable an openccu-lite box's Logic add-on
	// serves without a usable ReGa id (ADR 0097, point 4); it keys the
	// variable while Vid is zero. Empty on a CCU.
	LogicKey string

	// IsExtended indicates whether the sysvar was registered as an
	// "extended" variable in the CCU (class-level constant
	// `_is_extended`, hub/data_point.py:139). Extended
	// sysvars support additional operations and are reported separately
	// from plain system variables.
	IsExtended bool
	// IsInternal mirrors the CCU's isInternal flag from SysVar.getAll.
	// Internal variables back CCU-internal bookkeeping; clients skip
	// them for HA entities unless explicitly opted in (the reference stack's
	// INTERNAL description marker).
	IsInternal bool
	// IsVisible mirrors the CCU's isVisible flag from SysVar.getAll — whether
	// the variable is shown in the CCU WebUI. IsLogged mirrors isLogged
	// (backed by the CCU-side DPArchive setting) — whether the CCU records
	// value changes to its measurement archive.
	IsVisible bool
	IsLogged  bool

	// ValueName0 / ValueName1 are the CCU-side value labels for a binary
	// (LOGIC / ALARM) sysvar: the operator-visible text for the false / true
	// state, reported by SysVar.getAll only for those two types. The CCU
	// defaults them to "false" / "true"; operators may rename them (e.g.
	// "closed" / "open"). Empty for non-binary variables.
	ValueName0 string
	ValueName1 string

	// ServiceRegistry implements the write-half of [payload.Source].
	// Each Sysvar instance gets its own registry so service methods are
	// registered per-instance without cross-instance double-registration.
	payload.ServiceRegistry

	mu               sync.RWMutex
	value            hmtypes.ParamValue  // confirmed value from CCU
	previousValue    *hmtypes.ParamValue // value before last confirmed write
	unconfirmedValue *hmtypes.ParamValue // optimistic write not yet confirmed
	refreshedAt      time.Time           // timestamp of last confirmed OnValue
	// modifiedAt is when the confirmed value changed: set by the first
	// observation (from the recalled record or the backend's write time
	// where [Sysvar.onValue] allows it) and by every observation whose value
	// differs from the one before; an observation repeating the value
	// leaves it.
	modifiedAt time.Time
	// recalled is the record a previous daemon run left for this variable
	// ([Hub.PrimeSysvar]). The first observation consumes it: a value equal
	// to the recalled one keeps the recalled change time.
	recalled *SysvarRecord
	// valueObservedAt is when the CCU held the recorded value: the start of
	// the request that read it. [Sysvar.OnValueObserved] drops a value read
	// before it, so a full refresh whose request started before a pushed
	// change does not put the older value back.
	valueObservedAt time.Time
	unconfirmedAt   time.Time // timestamp of last WriteUnconfirmedValue
	observed        bool
	// unknown records that the backend said it does not know the value
	// ([Sysvar.OnValueUnknown]), as opposed to a variable not observed yet.
	unknown         bool
	callbacks       []func(old, next hmtypes.ParamValue)
	removedHandlers []func()
	// explicitChannel is the channel address the operator explicitly
	// assigned to this variable in the CCU WebUI ("Kanalzuordnung"),
	// as reported by the sysvar-description ReGa script. It is stored
	// separately from the derived HubDataPoint channel link so refreshes
	// can distinguish the assignment source: the explicit assignment is
	// raw CCU input (it may reference a device that is filtered out or
	// lives on another central), while the effective link — resolved by
	// the southbound assignment pass with explicit-first precedence — is
	// what SetChannel stores. Empty when no explicit assignment exists.
	explicitChannel string
}

// NewSysvar constructs a [Sysvar] with a fully initialised
// [datapoint.BaseDataPointFields] embedded in the [HubDataPoint] base.
//
// - central — the Unit name for UniqueID scoping (multi-CCU safe).
// - name — the CCU sysvar name (used as both Name field and KeyName).
// - description — optional human-readable description.
// - valueType — the CCU-declared wire type.
// - writer — the write backend; nil creates a read-only sysvar.
func NewSysvar(centralName, name, description string, valueType hmenum.HubValueType, writer SysvarWriter) *Sysvar {
	s := &Sysvar{
		HubDataPoint: NewHubDataPoint(centralName, name, description, true),
		ValueType:    valueType,
		Writer:       writer,
	}
	if writer != nil {
		s.registerSysvarServices()
	}
	return s
}

// registerSysvarServices wires Sysvar operations onto the embedded ServiceRegistry.
func (s *Sysvar) registerSysvarServices() {
	s.RegisterService("set_value", func(ctx context.Context, params map[string]any, _ hmenum.CommandPriority) error {
		raw, ok := params["value"]
		if !ok {
			return fmt.Errorf("%w: %q", payload.ErrServiceMissingParam, "value")
		}
		pv, err := sysvarParamValue(s.Meta().ValueType, raw)
		if err != nil {
			return err
		}
		return s.Set(ctx, pv)
	})
}

// excludedSysvarMarkers are the name substrings that mark a CCU
// calculation scratch value: it exists only so the CCU can diff against
// the previous reading, and is never hub data (the reference stack's
// model/hub/hub.py `_EXCLUDED`).
//
//   - "OldVal" — internal change-detection helper created by the CCU. The
//     name occurs throughout the CCU firmware, so this one is verified.
//   - "pcCCUID" — inherited from the reference stack's own exclusion list
//     (model/hub/hub.py). The name does not occur anywhere in the CCU
//     firmware tree, checked with a control (searching the same trees for
//     "OldVal" does find it), so what the variable is remains the
//     reference's claim rather than something established here. The entry
//     stays because excluding a name no CCU produces costs nothing; what is
//     removed is the assertion about its meaning.
var excludedSysvarMarkers = []string{
	"OldVal",
	"pcCCUID",
}

// excludedSysvarIDs are the fixed ISE IDs (alarm / service messages) that
// the daemon surfaces through dedicated hub singletons instead of as
// ordinary system variables (the reference stack's const.py
// `IGNORE_SYSVARS_BY_ID`). Matched by equality, never by substring: ID
// "401" is an ordinary variable and must not be swallowed by "40".
var excludedSysvarIDs = []string{
	"40",
	"41",
}

// IsExcludedSysvar reports whether a CCU system variable never enters the
// hub model. It is the single definition of that rule: the fetch path
// applies it once, so every north-bound plane (REST, MQTT discovery,
// Matter, external clients) sees the same catalogue. Callers pass the
// wire values of both fields — SysVar.getAll carries an ID for every
// variable, so there is no name-only entry point to under-filter with.
func IsExcludedSysvar(name, id string) bool {
	if slices.Contains(excludedSysvarIDs, id) {
		return true
	}
	for _, marker := range excludedSysvarMarkers {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

// sysvarParamValue converts the raw JSON-decoded param value to the
// [hmtypes.ParamValue] kind expected for the given [hmenum.HubValueType].
//
// A string is carried through untouched rather than parsed here. The
// write path already owns that decision — [Sysvar.boolToWire],
// [Sysvar.floatToWire] and [Sysvar.intToWire] are what actually reach the
// CCU — and the copies that used to stand here disagreed with it in both
// directions: the boolean set was case-sensitive and did not know "yes"
// or "t", while the numeric ones used fmt.Sscanf, which reads "12abc" as
// 12 and applies no bounds. So a caller could be refused a value the
// daemon would have written, or have a malformed one accepted.
func sysvarParamValue(vt hmenum.HubValueType, raw any) (hmtypes.ParamValue, error) { //nolint:gocyclo,funlen // wire/dispatch table over many attribute/opcode cases
	switch vt {
	case hmenum.HubValueTypeLogic:
		switch v := raw.(type) {
		case bool:
			return hmtypes.BoolValue(v), nil
		case float64:
			return hmtypes.BoolValue(v != 0), nil
		case string:
			return hmtypes.StringValue(v), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q expects boolean", payload.ErrServiceInvalidParam, "value")
	case hmenum.HubValueTypeFloat:
		switch v := raw.(type) {
		case float64:
			return hmtypes.FloatValue(v), nil
		case float32:
			return hmtypes.FloatValue(float64(v)), nil
		case int:
			return hmtypes.FloatValue(float64(v)), nil
		case int64:
			return hmtypes.FloatValue(float64(v)), nil
		case string:
			return hmtypes.StringValue(v), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q expects float", payload.ErrServiceInvalidParam, "value")
	case hmenum.HubValueTypeInteger:
		switch v := raw.(type) {
		case float64:
			return hmtypes.IntValue(int(v)), nil
		case int:
			return hmtypes.IntValue(v), nil
		case int64:
			return hmtypes.IntValue(int(v)), nil
		case string:
			return hmtypes.StringValue(v), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q expects integer", payload.ErrServiceInvalidParam, "value")
	case hmenum.HubValueTypeString:
		switch v := raw.(type) {
		case string:
			return hmtypes.StringValue(v), nil
		case bool, int, float64:
			return hmtypes.StringValue(fmt.Sprintf("%v", v)), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q expects string", payload.ErrServiceInvalidParam, "value")
	case hmenum.HubValueTypeList:
		// LIST sysvars hold a []string of the selected option(s).
		// JSON decodes arrays as []any; we accept either form.
		switch v := raw.(type) {
		case []string:
			return hmtypes.ListValue(v), nil
		case []any:
			ss := make([]string, len(v))
			for i, el := range v {
				ss[i] = fmt.Sprintf("%v", el)
			}
			return hmtypes.ListValue(ss), nil
		case string:
			return hmtypes.ListValue([]string{v}), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q expects list (array of strings)", payload.ErrServiceInvalidParam, "value")
	default:
		// Fallback: infer the type from the raw Go value when the HubValueType
		// is unknown or zero. This handles CCU sysvars whose type descriptor
		// has not been populated yet, mirroring the old_value-based type inference
		// in _convert_value (hub/data_point.py:231-247).
		switch v := raw.(type) {
		case bool:
			return hmtypes.BoolValue(v), nil
		case float64:
			return hmtypes.FloatValue(v), nil
		case int:
			return hmtypes.IntValue(v), nil
		case string:
			return hmtypes.StringValue(v), nil
		}
		return hmtypes.ParamValue{}, fmt.Errorf("%w: %q unsupported value type", payload.ErrServiceInvalidParam, "value")
	}
}

// ExplicitChannel returns the channel address explicitly assigned to this
// variable on the CCU ("Kanalzuordnung"), or "" when the variable carries no
// assignment. This is the raw CCU-side input to the southbound assignment
// pass, NOT the effective device link — read [HubDataPoint.Channel] for the
// resolved association.
func (s *Sysvar) ExplicitChannel() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.explicitChannel
}

// SetExplicitChannel records the CCU-side explicit channel assignment (or ""
// to clear it). Called by the southbound sysvar scan on every load/refresh so
// an assignment added, changed, or removed in the CCU WebUI propagates on the
// next refresh cycle.
func (s *Sysvar) SetExplicitChannel(channel string) {
	s.mu.Lock()
	s.explicitChannel = channel
	s.mu.Unlock()
}

// TranslationKey returns "sysvar" as the HA entity translation key.
// The base HubDataPoint stub returns "" — Sysvar overrides it so
// platform adapters can look up a human-readable display name without
// hard-coding the entity kind.
func (s *Sysvar) TranslationKey() string { return "sysvar" }

// Extended reports whether this sysvar was created as an "extended"
// (editable) variable. In Go the flag is set by the coordinator when the wire
// data marks the variable as extended; WrapSysvar uses this flag to select
// the correct wrapper type.
//
// Mirrors the Python reference hub/sysvar.py — is_extended property.
//
// IsExtended is rewritten in place by [ApplyMeta] on every hub scan, so it is
// read under the sysvar lock rather than off the field.
func (s *Sysvar) Extended() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.IsExtended
}

// Internal reports whether the CCU keeps this variable for its own
// bookkeeping, so north-bound listings can omit it.
//
// The flag is refreshed in place by [SetInternal] on every hub scan while
// readers walk the same live objects, so it is read under the sysvar lock
// rather than off the field.
func (s *Sysvar) Internal() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.IsInternal
}

// SetInternal records the CCU's isInternal flag for this variable. Every
// hub scan calls it for every known variable, which is why it takes the
// lock the readers take.
func (s *Sysvar) SetInternal(internal bool) {
	s.mu.Lock()
	s.IsInternal = internal
	s.mu.Unlock()
}

// SysvarMeta is a point-in-time copy of a sysvar's mutable CCU-side
// descriptor. The hub scan rewrites every one of these fields in place on
// each refresh (see the adapter's upsertSysvar), while north-bound readers —
// the REST /sysvars summary, the MQTT discovery fan-out, the payload
// projections — walk the same live objects from other goroutines. A string
// or slice-header field read without synchronisation against that rewrite is
// a torn read. Readers therefore take one whole-descriptor snapshot through
// [Sysvar.Meta] and the refresh writes the whole descriptor through
// [Sysvar.ApplyMeta]; both hold s.mu, so a reader never observes a half-
// updated descriptor.
//
// ValueList / Min / Max are shared by reference rather than deep-copied: the
// refresh replaces each wholesale (a fresh slice, a freshly allocated bound)
// and never mutates the backing array or pointee in place, so a reader that
// captured the header under the lock holds an immutable snapshot.
type SysvarMeta struct {
	Unit           string
	ValueType      hmenum.HubValueType
	ValueList      []string
	Description    string
	EnabledDefault bool
	IsExtended     bool
	IsVisible      bool
	IsLogged       bool
	ValueName0     string
	ValueName1     string
	Min            *hmtypes.ParamValue
	Max            *hmtypes.ParamValue
	Vid            int
	LogicKey       string
}

// Meta returns a consistent snapshot of the sysvar's mutable metadata, read
// under the sysvar lock so it cannot straddle a concurrent [Sysvar.ApplyMeta]
// from the hub refresh.
func (s *Sysvar) Meta() SysvarMeta {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return SysvarMeta{
		Unit:           s.Unit,
		ValueType:      s.ValueType,
		ValueList:      s.ValueList,
		Description:    s.Description,
		EnabledDefault: s.EnabledDefault,
		IsExtended:     s.IsExtended,
		IsVisible:      s.IsVisible,
		IsLogged:       s.IsLogged,
		ValueName0:     s.ValueName0,
		ValueName1:     s.ValueName1,
		Min:            s.Min,
		Max:            s.Max,
		Vid:            s.Vid,
		LogicKey:       s.LogicKey,
	}
}

// ApplyMeta rewrites the sysvar's mutable metadata as one guarded update.
// The hub refresh routes every in-place descriptor assignment through here so
// the write lands on the same lock [Sysvar.Meta] reads under. Writer,
// internal, explicit-channel and value updates keep their own dedicated
// guarded setters ([SetWriter], [SetInternal], [SetExplicitChannel],
// [OnValue]) and are not part of this snapshot.
func (s *Sysvar) ApplyMeta(m SysvarMeta) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Unit = m.Unit
	s.ValueType = m.ValueType
	s.ValueList = m.ValueList
	s.Description = m.Description
	s.EnabledDefault = m.EnabledDefault
	s.IsExtended = m.IsExtended
	s.IsVisible = m.IsVisible
	s.IsLogged = m.IsLogged
	s.ValueName0 = m.ValueName0
	s.ValueName1 = m.ValueName1
	s.Min = m.Min
	s.Max = m.Max
	s.Vid = m.Vid
	s.LogicKey = m.LogicKey
}

// SysvarBoundAsFloat coerces a declared numeric bound (a Sysvar Min / Max) to
// the float64 form the north-bound number surfaces (REST summary, WS
// descriptor, MQTT number discovery) want. The bound is type-aware: an
// INTEGER-typed sysvar carries its bound in [hmtypes.ParamValue.Int] and a
// FLOAT-typed one in .Float, so reading .Float unconditionally reports 0 for
// every INTEGER variable. Returns nil when the bound is nil, absent, or carries
// a non-numeric kind (e.g. a LIST sysvar's spurious bound).
func SysvarBoundAsFloat(pv *hmtypes.ParamValue) *float64 {
	if pv == nil || pv.IsNone() {
		return nil
	}
	switch pv.Kind {
	case hmtypes.ValueKindFloat:
		v := pv.Float
		return &v
	case hmtypes.ValueKindInt:
		v := float64(pv.Int)
		return &v
	default:
		return nil
	}
}

// EnabledByDefault shadows the promoted [HubDataPoint.EnabledByDefault] so the
// EnabledDefault field — which the hub refresh rewrites through [ApplyMeta]
// under s.mu — is read under the same lock. The forced-usage delegation is
// preserved; ForcedUsage takes the separate BaseDataPointFields lock, so there
// is no re-entrancy against s.mu.
func (s *Sysvar) EnabledByDefault() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.HubDataPoint.EnabledByDefault()
}

// Value returns the effective sysvar value. When an unconfirmed (optimistic)
// value was written after the last confirmed value arrived, the unconfirmed
// value is returned instead.
func (s *Sysvar) Value() (hmtypes.ParamValue, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.unconfirmedValue != nil && !s.unconfirmedAt.Before(s.refreshedAt) {
		return *s.unconfirmedValue, true
	}
	return s.value, s.observed
}

// ConfirmedValue returns the last confirmed (non-optimistic) value
// from the CCU, ignoring any pending unconfirmed write.
func (s *Sysvar) ConfirmedValue() (hmtypes.ParamValue, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value, s.observed
}

// OnValue records an incoming sysvar change from the CCU.
// Clears [HubDataPoint.StateUncertain] on first observation, mirroring
// Write_value behaviour.
// When the value changes the previous value is stored and accessible
// via [PreviousValue]. Also resets any pending unconfirmed value so
// The confirmed CCU state wins.
// (hub/data_point.py:176) and write_value (hub/data_point.py:216-229).
func (s *Sysvar) OnValue(v hmtypes.ParamValue) {
	s.onValue(SysvarObservation{Value: v, ObservedAt: time.Now()}, false)
}

// OnValueObserved records v as the value the CCU held at observedAt, the
// start of the request that read it, unless a value observed later is
// already recorded; it reports whether v was recorded. Two sources report
// a variable's value: the periodic full refresh and the pushed changes of
// the long poll. A change pushed while a refresh request is in flight is
// newer than what that refresh brings back, and recording the refresh's
// value would undo it until the next change or refresh.
func (s *Sysvar) OnValueObserved(v hmtypes.ParamValue, observedAt time.Time) bool {
	return s.onValue(SysvarObservation{Value: v, ObservedAt: observedAt}, true)
}

// SysvarObservation is one value a refresh read from the backend.
type SysvarObservation struct {
	// Value is the value the backend held.
	Value hmtypes.ParamValue
	// ObservedAt is the start of the request that read Value; a value
	// observed later is kept (see [Sysvar.OnValueObserved]).
	ObservedAt time.Time
	// WrittenAt is the backend's time of the variable's last write, on the
	// daemon's clock; zero when the backend does not report one. A write is
	// the only way a value changes, and a later write or the backend's load
	// re-stamp only moves this time forward, so it is never earlier than
	// the value's last change. It refines the change time of a value that
	// changed while the daemon was not observing; see [Sysvar.Observe].
	WrittenAt time.Time
}

// Observe records o like [Sysvar.OnValueObserved] does. On the first
// observation after a restart, when o.Value differs from the recalled
// record, the change happened after the record was last seen and no later
// than o.WrittenAt; the variable's change time then becomes o.WrittenAt
// instead of the observation time, provided it lies between the record's
// last sighting, less one second for the whole-second resolution backends
// stamp at, and now. Any other WrittenAt is ignored.
func (s *Sysvar) Observe(o SysvarObservation) bool {
	return s.onValue(o, true)
}

func (s *Sysvar) onValue(o SysvarObservation, ordered bool) bool {
	v, observedAt := o.Value, o.ObservedAt
	now := time.Now()
	s.mu.Lock()
	if ordered && observedAt.Before(s.valueObservedAt) {
		s.mu.Unlock()
		return false
	}
	if observedAt.After(s.valueObservedAt) {
		s.valueObservedAt = observedAt
	}
	prev := s.value
	was := s.observed
	if was {
		cp := prev
		s.previousValue = &cp
	}
	switch {
	case was && prev.Equal(v):
	case !was && s.recalled != nil && s.recalled.Value.Equal(v):
		s.modifiedAt = s.recalled.LastChangedAt
	case !was && s.recalled != nil && writtenWithin(o.WrittenAt, s.recalled.LastSeenAt, now):
		s.modifiedAt = o.WrittenAt
	default:
		s.modifiedAt = now
	}
	s.recalled = nil
	s.value = v
	s.observed = true
	s.unknown = false
	s.refreshedAt = now
	s.unconfirmedValue = nil // confirmed value clears optimistic write
	cbs := make([]func(old, next hmtypes.ParamValue), len(s.callbacks))
	copy(cbs, s.callbacks)
	notifier := s.ValueNotifier
	s.mu.Unlock()
	// The name is guarded by the embedded data point's lock, not by the
	// value lock released above — a concurrent rename would otherwise race
	// with this read.
	name := s.LegacyName()
	s.markCertain()
	if was && prev.Equal(v) {
		return true
	}
	for _, cb := range cbs {
		if cb != nil {
			cb(prev, v)
		}
	}
	if notifier != nil {
		notifier(name, prev, v)
	}
	return true
}

// OnValueUnknown records that the backend no longer knows the variable's
// value as of observedAt, the start of the request or the receipt of the
// event that said so: a value observed later is kept, as with
// [Sysvar.OnValueObserved]. The variable returns to the state before its
// first observation: [Sysvar.Value] and [Sysvar.Record] report no value,
// so no surface shows the last value as current and no later daemon run
// recalls it. The value it held becomes the previous value, the change time
// moves to now, and the change handlers and the notifier see a none next
// value; a variable that holds no value already only records the unknown
// ([Sysvar.ValueUnknown]). It reports whether the variable changed.
func (s *Sysvar) OnValueUnknown(observedAt time.Time) bool {
	now := time.Now()
	s.mu.Lock()
	if observedAt.Before(s.valueObservedAt) {
		s.mu.Unlock()
		return false
	}
	s.valueObservedAt = observedAt
	s.unknown = true
	if !s.observed {
		s.mu.Unlock()
		return false
	}
	prev := s.value
	cp := prev
	s.previousValue = &cp
	s.modifiedAt = now
	s.recalled = nil
	s.value = hmtypes.NoneValue()
	s.observed = false
	s.refreshedAt = now
	s.unconfirmedValue = nil
	s.unconfirmedAt = time.Time{}
	cbs := make([]func(old, next hmtypes.ParamValue), len(s.callbacks))
	copy(cbs, s.callbacks)
	notifier := s.ValueNotifier
	s.mu.Unlock()
	name := s.LegacyName()
	s.markUncertain()
	for _, cb := range cbs {
		if cb != nil {
			cb(prev, hmtypes.NoneValue())
		}
	}
	if notifier != nil {
		notifier(name, prev, hmtypes.NoneValue())
	}
	return true
}

// ValueUnknown reports whether the backend said it does not know the
// value: false for a variable that holds a value and for one not observed
// yet. A surface that keeps a value of its own across daemon runs, such as
// a retained MQTT topic, clears it on this, where a variable not observed
// yet leaves it to the first observation.
func (s *Sysvar) ValueUnknown() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.unknown
}

// writtenWithin reports whether a backend write time can bound a change
// that happened after lastSeen: it lies between lastSeen, less one second
// for the whole-second resolution the backend stamps at, and now.
func writtenWithin(writtenAt, lastSeen, now time.Time) bool {
	return !writtenAt.IsZero() &&
		!writtenAt.Before(lastSeen.Add(-time.Second)) &&
		!writtenAt.After(now)
}

// LastChangedAt reports when the confirmed value changed last; zero before
// the first observation. A value that changed while the daemon was not
// observing is stamped with the backend's last write time when the backend
// reports one ([SysvarObservation.WrittenAt]), else with the first
// observation after the restart; either is no earlier than the change
// (the backend's write time to the whole second it stamps at).
func (s *Sysvar) LastChangedAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.modifiedAt
}

// LastSeenAt reports when the daemon last observed the confirmed value, a
// repeated value included; zero before the first observation.
func (s *Sysvar) LastSeenAt() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.observed {
		return time.Time{}
	}
	return s.refreshedAt
}

// Record returns the confirmed value with its two times, the state a later
// daemon run recalls through [Hub.PrimeSysvar]. ok is false before the
// first observation.
func (s *Sysvar) Record() (SysvarRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.observed {
		return SysvarRecord{}, false
	}
	return SysvarRecord{Value: s.value, LastSeenAt: s.refreshedAt, LastChangedAt: s.modifiedAt}, true
}

// recall hands the variable the record of a previous daemon run. It has
// no effect once a value was observed.
func (s *Sysvar) recall(r SysvarRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.observed {
		return
	}
	s.recalled = &r
}

// PreviousValue returns the sysvar value that was observed before the last
// [OnValue] call, together with a boolean that is false when no prior value
// exists (first observation).
func (s *Sysvar) PreviousValue() (hmtypes.ParamValue, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.previousValue == nil {
		return hmtypes.ParamValue{}, false
	}
	return *s.previousValue, true
}

// WriteUnconfirmedValue stores an optimistic value that will shadow the
// confirmed value until the next [OnValue] call from the CCU confirms or
// overrides it. Marks [HubDataPoint.StateUncertain] to indicate an in- flight
// write.
func (s *Sysvar) WriteUnconfirmedValue(v hmtypes.ParamValue) {
	now := time.Now()
	s.mu.Lock()
	s.unconfirmedValue = &v
	s.unconfirmedAt = now
	s.mu.Unlock()
	s.markUncertain()
}

// ResetUnconfirmedValue clears the optimistic unconfirmed value slot. Called
// by [OnValue] automatically; also available for callers that want to cancel
// a pending optimistic write.
func (s *Sysvar) ResetUnconfirmedValue() {
	s.mu.Lock()
	s.unconfirmedValue = nil
	s.unconfirmedAt = time.Time{}
	s.mu.Unlock()
}

// Set writes a new sysvar value. The value is coerced based on the variable's
// [ValueType] when possible, then delegated to the writer. The optimistic
// (unconfirmed) value is stored only after the CCU call succeeds, so a failed
// write never causes a transient cache flash for readers.
func (s *Sysvar) Set(ctx context.Context, v hmtypes.ParamValue) error {
	// The name addresses the variable on the wire and can be rewritten by a
	// concurrent rename, so it is read once through the data point's lock and
	// the same value is used for the write and its error message.
	name := s.LegacyName()
	// One snapshot of the writer for the whole call: the hub scan replaces
	// it in place, and a nil check against one field read followed by a
	// call against another is a torn read away from a nil dereference.
	writer := s.sysvarWriter()
	if writer == nil {
		return fmt.Errorf("sysvar %q: no writer configured", name)
	}
	wireValue, err := s.toWire(v)
	if err != nil {
		return err
	}
	if err := writer.SetSysvar(ctx, name, wireValue); err != nil {
		return err
	}
	// Apply optimistic value only after a successful backend write.
	s.WriteUnconfirmedValue(v)
	return nil
}

// SetWriter installs the write backend.
//
// The hub scan refreshes every sysvar in place on each pass, so the writer
// is replaced while commands are in flight. Going through this setter keeps
// that replacement on the same lock [Sysvar.sysvarWriter] reads under.
// Mirrors [Program.UpdateMetadata], which does the same for the program
// half.
func (s *Sysvar) SetWriter(w SysvarWriter) {
	s.mu.Lock()
	s.Writer = w
	s.mu.Unlock()
}

// sysvarWriter returns the currently installed write backend.
//
// An interface value is two words wide, so reading the field directly
// while the hub scan replaces it can observe one half of the old value and
// one of the new. Every path that needs the writer therefore takes one
// snapshot through this accessor and uses it for the whole call.
func (s *Sysvar) sysvarWriter() SysvarWriter {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Writer
}

// Writable reports whether a write backend is installed. Read through the
// same lock the refresh writes under, so the answer cannot straddle a
// replacement.
func (s *Sysvar) Writable() bool {
	return s.sysvarWriter() != nil
}

// OnUpdate registers a change handler and returns an idempotent
// unsubscribe closure. A none next value means the backend stopped knowing
// the value ([Sysvar.OnValueUnknown]).
func (s *Sysvar) OnUpdate(fn func(old, next hmtypes.ParamValue)) func() {
	s.mu.Lock()
	s.callbacks = append(s.callbacks, fn)
	idx := len(s.callbacks) - 1
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if idx < len(s.callbacks) {
				s.callbacks[idx] = nil
			}
		})
	}
}

// OnRemoved registers a lifecycle hook fired when [Sysvar.NotifyRemoved] is
// called (typically from [Hub.RemoveSysvar]). Returns an idempotent
// unsubscribe closure. Mirrors [Program.OnRemoved].
func (s *Sysvar) OnRemoved(fn func()) func() {
	s.mu.Lock()
	s.removedHandlers = append(s.removedHandlers, fn)
	idx := len(s.removedHandlers) - 1
	s.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if idx < len(s.removedHandlers) {
				s.removedHandlers[idx] = nil
			}
		})
	}
}

// NotifyRemoved fires every registered removal hook. Called by
// [Hub.RemoveSysvar] right before the entry is dropped, so subscribers can
// retract the MQTT discovery configs and any other retained footprint of a
// variable the operator deleted on the CCU. Without it a deleted variable
// keeps its retained discovery config — and therefore its Home Assistant
// entity — for the life of the broker.
func (s *Sysvar) NotifyRemoved() {
	s.mu.Lock()
	cbs := make([]func(), len(s.removedHandlers))
	copy(cbs, s.removedHandlers)
	s.removedHandlers = nil
	s.mu.Unlock()
	for _, cb := range cbs {
		if cb != nil {
			cb()
		}
	}
}

// PathData returns the set/state routing paths for this sysvar keyed by its
// numeric Vid. Vid is rewritten in place by [ApplyMeta] on every hub scan
// while the query facade lists state paths, so it is read through the guarded
// snapshot rather than off the field.
func (s *Sysvar) PathData() naming.PathData {
	m := s.Meta()
	if m.Vid > 0 {
		return naming.NewSysvarPathData(strconv.Itoa(m.Vid))
	}
	return naming.NewSysvarPathData(routingkey.LogicKeySegment(m.LogicKey))
}

// KeySegment is the identity segment of the variable's key: its ReGa id,
// else its Logic key, else its name's slug ([routingkey.SysvarKeySegment]).
func (s *Sysvar) KeySegment() string {
	m := s.Meta()
	return routingkey.SysvarKeySegment(m.Vid, m.LogicKey, s.LegacyName())
}

// MQTTTopics implements [payload.MQTTAddressable] — the canonical
// ADR-0011 sysvar topology. The model owns the topic decision; the
// bridge is a pass-through that only fills in `base` and `central`.
// There is no second, mirrored topology: the legacy-alias opt-in this
// comment used to defer to was never reachable and has been removed
// (see ADR 0006's amendment).
func (s *Sysvar) MQTTTopics(base, centralName string) payload.MQTTTopicSet {
	// One read of the name for the whole topic set: a rename between the
	// state and the command topic would otherwise publish a pair that does
	// not belong to the same variable.
	name := s.LegacyName()
	if name == "" {
		return payload.MQTTTopicSet{}
	}
	set := payload.MQTTTopicSet{
		State: naming.MQTTHubSysvarState(base, centralName, name),
	}
	if s.Writable() {
		set.Set = naming.MQTTHubSysvarCommand(base, centralName, name)
	}
	return set
}

// toWire renders v as a bare Go value the writer can serialise. The
// declared sysvar type — not the caller's payload shape — decides the
// Go type handed to the writer, because the writer's wire dispatch
// keys on that type (bool → SysVar.setBool, numeric → SysVar.setFloat,
// string → the string-only Rega script): an un-normalised value picks
// the wrong wire method and the CCU drops or rejects the write.
// Mirrors Python `support.parse_sys_var` (support/__init__.py:116-126),
// which fixes the raw value to the declared HubValueType up front.
// Range validation stays minimal — the CCU itself rejects out-of-range
// values, and range bounds are not exposed on the sysvar descriptor.
//
// HubValueTypeList carries a symmetry constraint: the publish path
// renders the integer CCU index as a label string (see
// adapter/hub_mqtt_publisher.go::sysvarStateForMQTT), so HA's `select`
// entity round-trips that label back on the command topic. Without
// the inverse mapping here CCU receives the raw string and the Rega
// `setSystemVariable` call silently fails. Mirrors Python
// `SysvarDpSelect.send_variable` (model/hub/select.py:34-42).
func (s *Sysvar) toWire(v hmtypes.ParamValue) (any, error) {
	if v.Kind == hmtypes.ValueKindNone {
		return nil, fmt.Errorf("sysvar %q: cannot write NoneValue", s.LegacyName())
	}
	// One snapshot of the declared type and value list for the whole call: the
	// hub scan rewrites both in place through [ApplyMeta] while a command is in
	// flight, so reading them field-by-field could pick the type from one
	// refresh and the list from the next.
	m := s.Meta()
	switch m.ValueType { //nolint:exhaustive // unknown/absent descriptor types fall through to the kind passthrough
	case hmenum.HubValueTypeList:
		if len(m.ValueList) > 0 {
			if idx, ok := resolveListIndex(v, m.ValueList); ok {
				return idx, nil
			}
			return nil, fmt.Errorf("sysvar %q: value %s not in value list", s.LegacyName(), v.AsString())
		}
		// No labels on the descriptor: the write still needs a numeric index.
		return s.intToWire(v)
	case hmenum.HubValueTypeLogic, hmenum.HubValueTypeAlarm:
		return s.boolToWire(v)
	case hmenum.HubValueTypeFloat, hmenum.HubValueTypeNumber:
		return s.floatToWire(v)
	case hmenum.HubValueTypeInteger:
		return s.intToWire(v)
	case hmenum.HubValueTypeString:
		return s.stringToWire(v)
	}
	// Unknown or absent descriptor type: pass the caller's kind through.
	switch v.Kind { //nolint:exhaustive // ValueKindNone rejected above
	case hmtypes.ValueKindBool:
		return v.Bool, nil
	case hmtypes.ValueKindInt:
		return v.Int, nil
	case hmtypes.ValueKindFloat:
		return v.Float, nil
	case hmtypes.ValueKindString:
		return v.String, nil
	case hmtypes.ValueKindList:
		return v.List, nil
	}
	return nil, fmt.Errorf("sysvar %q: unsupported value kind %s", s.LegacyName(), v.Kind)
}

// boolToWire coerces v to the bool a LOGIC/ALARM sysvar writes. String
// forms cover what MQTT command payloads and HA templates emit; an
// unrecognised token is an error rather than a silent false — flipping
// an alarm variable off on a typo would mask real alerts.
func (s *Sysvar) boolToWire(v hmtypes.ParamValue) (any, error) {
	switch v.Kind { //nolint:exhaustive // remaining kinds fall through to the error below
	case hmtypes.ValueKindBool:
		return v.Bool, nil
	case hmtypes.ValueKindInt:
		switch v.Int {
		case 0:
			return false, nil
		case 1:
			return true, nil
		}
	case hmtypes.ValueKindFloat:
		switch v.Float {
		case 0:
			return false, nil
		case 1:
			return true, nil
		}
	case hmtypes.ValueKindString:
		switch strings.ToLower(v.String) {
		case "true", "t", "yes", "y", "on", "1":
			return true, nil
		case "false", "f", "no", "n", "off", "0":
			return false, nil
		}
	}
	return nil, fmt.Errorf("sysvar %q: value %s is not a boolean", s.LegacyName(), v.AsString())
}

// floatToWire coerces v to the float64 a FLOAT/NUMBER sysvar writes.
func (s *Sysvar) floatToWire(v hmtypes.ParamValue) (any, error) {
	switch v.Kind { //nolint:exhaustive // remaining kinds fall through to the error below
	case hmtypes.ValueKindFloat:
		return v.Float, nil
	case hmtypes.ValueKindInt:
		return float64(v.Int), nil
	case hmtypes.ValueKindString:
		if f, err := strconv.ParseFloat(v.String, 64); err == nil {
			return f, nil
		}
	}
	return nil, fmt.Errorf("sysvar %q: value %s is not numeric", s.LegacyName(), v.AsString())
}

// intToWire coerces v to the int an INTEGER (or label-less LIST) sysvar
// writes. Fractional floats are rejected instead of truncated — silently
// writing 3 for 3.7 hides a caller bug.
func (s *Sysvar) intToWire(v hmtypes.ParamValue) (any, error) {
	switch v.Kind { //nolint:exhaustive // remaining kinds fall through to the error below
	case hmtypes.ValueKindInt:
		return v.Int, nil
	case hmtypes.ValueKindFloat:
		// Same int32 bounding rationale as resolveListIndex: int32's
		// limits are exactly representable as float64, so the narrowing
		// below cannot overflow. The redundant-looking integer-level
		// bounds check keeps the narrowing provably safe for static
		// analysis (CodeQL go/incorrect-integer-conversion).
		if v.Float >= math.MinInt32 && v.Float <= math.MaxInt32 && v.Float == math.Trunc(v.Float) {
			if i := int64(v.Float); i >= math.MinInt32 && i <= math.MaxInt32 {
				return int(i), nil
			}
		}
	case hmtypes.ValueKindString:
		// bitSize 32 bounds the parse so the int conversion is safe on
		// 32-bit builds (armv7) too. The redundant-looking integer-level
		// bounds check keeps the narrowing provably safe for static
		// analysis (CodeQL go/incorrect-integer-conversion), matching the
		// float case above.
		if n, err := strconv.ParseInt(v.String, 10, 32); err == nil && n >= math.MinInt32 && n <= math.MaxInt32 {
			return int(n), nil
		}
	}
	return nil, fmt.Errorf("sysvar %q: value %s is not an integer", s.LegacyName(), v.AsString())
}

// stringToWire coerces v to the string a STRING sysvar writes; scalar
// payloads stringify, lists do not.
func (s *Sysvar) stringToWire(v hmtypes.ParamValue) (any, error) {
	switch v.Kind { //nolint:exhaustive // remaining kinds fall through to the error below
	case hmtypes.ValueKindString:
		return v.String, nil
	case hmtypes.ValueKindBool, hmtypes.ValueKindInt, hmtypes.ValueKindFloat:
		return v.AsString(), nil
	}
	return nil, fmt.Errorf("sysvar %q: value kind %s cannot write a string sysvar", s.LegacyName(), v.Kind)
}

// resolveListIndex maps a write-side value onto a zero-based index into
// valueList (a snapshot of [Sysvar.ValueList] captured under the lock).
// Accepts integer indices directly and looks up string labels
// case-sensitively. Returns (idx, true) on a valid match; (0, false)
// otherwise (caller emits a descriptive error). Float values coerce to int.
func resolveListIndex(v hmtypes.ParamValue, valueList []string) (int, bool) {
	switch v.Kind {
	case hmtypes.ValueKindInt:
		if v.Int >= 0 && v.Int < len(valueList) {
			return v.Int, true
		}
	case hmtypes.ValueKindFloat:
		// Bound to the int32 range before narrowing: int32's limits are
		// exactly representable as float64 and safely inside the platform
		// int range, so int(v.Float) cannot overflow (float64(math.MaxInt)
		// rounds up to 2^63 and would leave the conversion unsound). A
		// list index never approaches int32; the range check below
		// validates the resulting index.
		if v.Float < 0 || v.Float > math.MaxInt32 {
			return 0, false
		}
		// Narrow through int64 with an explicit integer-level bound so the
		// conversion is provably safe for static analysis (CodeQL
		// go/incorrect-integer-conversion), matching toWire's float branch.
		if i := int64(v.Float); i >= 0 && i <= math.MaxInt32 {
			idx := int(i)
			if idx >= 0 && idx < len(valueList) {
				return idx, true
			}
		}
	case hmtypes.ValueKindString:
		for i, label := range valueList {
			if label == v.String {
				return i, true
			}
		}
	case hmtypes.ValueKindNone, hmtypes.ValueKindBool, hmtypes.ValueKindList:
		// These kinds do not map to a list index.
	}
	return 0, false
}
