// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package engine_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/SukramJ/openccu-loom/internal/alarm/engine"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

// This file covers the §11 code-policy port: per-verb requirement
// resolution (arm/disarm/silence), the operator-source bypass, duress
// passthrough, and the ErrInvalidCode refusal. harness.start() (see
// harness_test.go) never wires a CodeValidator, so these tests build
// their own engine on the harness's stores/fakes via
// startWithValidator.

// codeValidateCall records one CodeValidator.Validate invocation.
type codeValidateCall struct {
	zoneID, verb, code, source string
}

// codeResult is the scripted outcome for one code string.
type codeResult struct {
	identity string
	duress   bool
	err      error
	// onlyVerb limits the code to one verb.
	onlyVerb string
}

// fakeCodeValidator resolves a fixed set of code strings; any code not
// present in results is refused with engine.ErrInvalidCode, matching the
// CodeValidator contract for "a supplied code that does not
// authenticate".
// It also implements engine.DuressMatcher, the side-effect-free half
// of the port: MatchDuress resolves the same table but records its
// calls separately, so a test can tell which of the two the engine
// reached.
type fakeCodeValidator struct {
	mu           sync.Mutex
	results      map[string]codeResult
	calls        []codeValidateCall
	duressProbes []codeValidateCall
}

func newFakeCodeValidator(results map[string]codeResult) *fakeCodeValidator {
	return &fakeCodeValidator{results: results}
}

func (f *fakeCodeValidator) Validate(_ context.Context, zoneID, verb, code, source string) (identity string, duress bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, codeValidateCall{zoneID, verb, code, source})
	r, ok := f.results[code]
	if !ok || (r.onlyVerb != "" && r.onlyVerb != verb) {
		return "", false, engine.ErrInvalidCode
	}
	return r.identity, r.duress, r.err
}

func (f *fakeCodeValidator) MatchDuress(_ context.Context, zoneID, verb, code, source string) (identity string, duress bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.duressProbes = append(f.duressProbes, codeValidateCall{zoneID, verb, code, source})
	r, ok := f.results[code]
	if !ok || !r.duress || r.err != nil {
		return "", false
	}
	return r.identity, true
}

func (f *fakeCodeValidator) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakeCodeValidator) duressProbeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.duressProbes)
}

// plainCodeValidator implements only engine.CodeValidator, without the
// duress matcher, to pin what the engine does with a validator that
// cannot answer the pure question.
type plainCodeValidator struct {
	mu    sync.Mutex
	calls []codeValidateCall
}

func (p *plainCodeValidator) Validate(_ context.Context, zoneID, verb, code, source string) (identity string, duress bool, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, codeValidateCall{zoneID, verb, code, source})
	return "", false, engine.ErrInvalidCode
}

func (p *plainCodeValidator) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// startWithValidator builds and starts an engine on the harness's
// current stores and fakes with v wired as the CodeValidator, mirroring
// harness.start() (harness_test.go) but adding the code-policy port.
func (h *harness) startWithValidator(v engine.CodeValidator) {
	h.t.Helper()
	eng, err := engine.New(engine.Deps{
		Scheduler: h.sched, Zones: h.zones, Sensors: h.sensors,
		State: h.states, Incidents: h.incidents, Runtime: h.runtime,
		Outputs: h.outputs, Sink: h.sink, Journal: h.journal, SensorReader: h.reader,
		Validator: v,
	})
	if err != nil {
		h.t.Fatalf("engine.New: %v", err)
	}
	h.eng = eng
	if err := h.eng.Start(h.ctx); err != nil {
		h.t.Fatalf("engine.Start: %v", err)
	}
}

// codePolicyZoneConfig builds the standard two-mode test zone with an
// explicit CodePolicy.
func codePolicyZoneConfig(reqArm bool, reqDisarm *bool, reqSilence map[string]bool) engine.ZoneConfig {
	cfg := defaultZoneConfig()
	cfg.CodePolicy = engine.CodePolicy{RequireArm: reqArm, RequireDisarm: reqDisarm, RequireSilence: reqSilence}
	return cfg
}

// mustJournalEntry returns the first recorded entry with event, or fails.
func mustJournalEntry(t *testing.T, j *fakeJournal, event string) engine.JournalEntry {
	t.Helper()
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, e := range j.entries {
		if e.Event == event {
			return e
		}
	}
	t.Fatalf("missing %q journal entry; got %v", event, j.entries)
	return engine.JournalEntry{}
}

func TestCodePolicy_DisarmDefaultRequiresACodeWhenOneExists(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone() // zero-value CodePolicy: RequireDisarm defaults "true when codes exist"
		v := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Alice"}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", ""); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("err = %v, want ErrInvalidCode", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234"); err != nil {
			t.Fatalf("disarm with a valid code: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
	})
}

func TestCodePolicy_DisarmPermittedWithEmptyCodeWhenNoCodesConfigured(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone() // RequireDisarm defaults true, but no codes exist
		// The validator resolves the "codes exist" half of the effective
		// disarm rule (§11): an empty code is permitted when there is
		// nothing to check it against.
		v := newFakeCodeValidator(map[string]codeResult{"": {}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", ""); err != nil {
			t.Fatalf("disarm with an empty code and no configured codes: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
	})
}

func TestCodePolicy_ArmOnlyRequiresACodeWhenConfigured(t *testing.T) {
	v := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Alice"}})

	t.Run("RequireArm off: code-free arm succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(false, new(false), nil))
			h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
			h.startWithValidator(v)

			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester"}); err != nil {
				t.Fatalf("arm without a code: %v", err)
			}
		})
	})

	t.Run("RequireArm on: code-free arm is refused, a valid code succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(true, new(false), nil))
			h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
			h.startWithValidator(v)

			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester"}); !errors.Is(err, engine.ErrInvalidCode) {
				t.Fatalf("err = %v, want ErrInvalidCode", err)
			}
			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, Code: "1234"}); err != nil {
				t.Fatalf("arm with a valid code: %v", err)
			}
		})
	})
}

func TestCodePolicy_SilenceIsPerSourcePolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(false, new(false), map[string]bool{"mqtt": true}))
		h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
		v := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Alice"}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.SilenceWithCode(h.ctx, "eg", "", "mqtt", ""); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("mqtt silence without a code: err = %v, want ErrInvalidCode", err)
		}
		if err := h.eng.SilenceWithCode(h.ctx, "eg", "", "app", ""); err != nil {
			t.Fatalf("app silence without a code (S3 default off): %v", err)
		}
		if err := h.eng.SilenceWithCode(h.ctx, "eg", "", "mqtt", "1234"); err != nil {
			t.Fatalf("mqtt silence with a valid code: %v", err)
		}
	})
}

func TestCodePolicy_OperatorSourceBypassesTheRequirementWithoutConsultingTheValidator(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(true, new(true), map[string]bool{"rest-operator": true}))
		h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
		v := newFakeCodeValidator(nil)
		h.startWithValidator(v)
		// RequireArm is also true here, so arming must go through the same
		// operator bypass under test rather than the shared code-free
		// armFull() helper.
		if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester", Source: "rest-operator"}); err != nil {
			t.Fatalf("operator arm without a code: %v", err)
		}
		h.advance(30 * time.Second)
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		v.mu.Lock()
		v.calls = nil // reset call log: this test only asserts the disarm bypass below
		v.mu.Unlock()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "rest-operator", ""); err != nil {
			t.Fatalf("operator disarm without a code: %v", err)
		}
		if n := v.callCount(); n != 0 {
			t.Fatalf("validator calls = %d, want 0 (no code offered, the requirement is bypassed before the port is consulted)", n)
		}
	})
}

func TestCodePolicy_OperatorSourceWithAWrongCodeStillBypasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Alice"}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "rest-operator", "wrong"); err != nil {
			t.Fatalf("operator disarm with a wrong code must still succeed: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if n := v.callCount(); n != 1 {
			t.Fatalf("validator calls = %d, want 1 (a supplied code is still checked, only its failure is swallowed)", n)
		}
	})
}

func TestCodePolicy_ErrInvalidCodeOnANonOperatorSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"1234": {identity: "Alice"}})
		h.startWithValidator(v)
		h.armFull()

		err := h.eng.DisarmWithCode(h.ctx, "eg", "", "keypad", "wrong")
		if !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("err = %v, want ErrInvalidCode", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
	})
}

func TestCodePolicy_DuressCodeActsNormallyAndFiresASilentEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"9999": {identity: "Bob", duress: true}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "keypad", "9999"); err != nil {
			t.Fatalf("duress disarm: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		// Visible journal: only the ordinary disarmed entry, attributed to
		// the duress code's identity — no visible trace of duress.
		visible := mustJournalEntry(t, h.journal, "disarmed")
		if visible.Actor != "Bob" || visible.Hidden {
			t.Fatalf("visible disarm entry = %+v, want Actor=Bob Hidden=false", visible)
		}

		// The hidden fan-out: a Hidden journal row plus a dedicated bus event.
		duress := mustJournalEntry(t, h.journal, "duress")
		if !duress.Hidden || duress.Actor != "Bob" {
			t.Fatalf("duress journal entry = %+v, want Hidden=true Actor=Bob", duress)
		}

		h.sink.mu.Lock()
		var found bool
		for _, ev := range h.sink.events {
			if de, ok := ev.(hmevent.AlarmDuressEvent); ok {
				found = true
				if de.By != "Bob" || de.Verb != "disarm" || de.ZoneID != "eg" {
					t.Fatalf("duress event = %+v, want By=Bob Verb=disarm ZoneID=eg", de)
				}
			}
		}
		h.sink.mu.Unlock()
		if !found {
			t.Fatal("expected an AlarmDuressEvent on the sink")
		}
	})
}

// TestCodePolicy_DuressCodeOnAnAlreadyDisarmedZoneStillFiresDuress
// covers the state coercion actually produces. An attacker disarms the
// zone first and then makes the resident "disarm" it at the keypad; if
// the verb short-circuits on the already-disarmed zone before the code
// is seen, the covert channel is unavailable in exactly the situation
// it exists for — no hidden journal row, no event, no webhook.
//
// The verb stays an idempotent no-op: state, journal-visible outcome,
// and return value are unchanged, only the duress fan-out is added.
func TestCodePolicy_DuressCodeOnAnAlreadyDisarmedZoneStillFiresDuress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"9999": {identity: "Bob", duress: true}})
		h.startWithValidator(v)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "keypad", "9999"); err != nil {
			t.Fatalf("duress disarm on a disarmed zone: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		duress := mustJournalEntry(t, h.journal, "duress")
		if !duress.Hidden || duress.Actor != "Bob" {
			t.Fatalf("duress journal entry = %+v, want Hidden=true Actor=Bob", duress)
		}
		h.sink.mu.Lock()
		var found bool
		for _, ev := range h.sink.events {
			if de, ok := ev.(hmevent.AlarmDuressEvent); ok {
				found = true
				if de.By != "Bob" || de.Verb != "disarm" || de.ZoneID != "eg" {
					t.Fatalf("duress event = %+v, want By=Bob Verb=disarm ZoneID=eg", de)
				}
			}
		}
		h.sink.mu.Unlock()
		if !found {
			t.Fatal("expected an AlarmDuressEvent on the sink")
		}
		// The no-op half: a disarm of a disarmed zone still journals no
		// state change.
		if h.journal.has("disarmed") {
			t.Errorf("a no-op disarm journalled a state change; got %v", h.journal.events())
		}
	})
}

// TestCodePolicy_WrongCodeOnAnAlreadyDisarmedZoneStaysANoop keeps the
// other half of that decision explicit: the idempotent no-op must not
// turn into a refusal, or a probe learns which codes exist from the
// zone that needs no security decision at all.
//
// It also pins how the code is looked at: through the pure duress
// matcher, never through the validator. The validator is the surface
// that consumes the source's rate-limit budget and journals faults, so
// running it here would let anyone able to publish a disarm lock the
// code plane out for every zone by aiming wrong codes at a disarmed
// one.
func TestCodePolicy_WrongCodeOnAnAlreadyDisarmedZoneStaysANoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"9999": {identity: "Bob", duress: true}})
		h.startWithValidator(v)

		const attempts = 10
		for i := range attempts {
			if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "0000"); err != nil {
				t.Fatalf("attempt %d: wrong code on a disarmed zone = %v, want nil (idempotent no-op)", i, err)
			}
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if h.journal.has("duress") {
			t.Errorf("a non-duress code fired duress; got %v", h.journal.events())
		}
		if got := v.callCount(); got != 0 {
			t.Errorf("Validate called %d times on a no-op disarm; want 0 — the no-op path must not touch the rate limiter or the fault journal", got)
		}
		if got := v.duressProbeCount(); got != attempts {
			t.Errorf("MatchDuress called %d times; want %d — the code is still checked for duress", got, attempts)
		}
	})
}

// TestCodePolicy_DisarmedZoneWithoutADuressMatcherNeverValidates pins
// the fallback: a validator that cannot answer the pure question loses
// duress detection on the no-op path and gains nothing else. Falling
// back to Validate there would reintroduce the side effects the
// matcher exists to avoid.
func TestCodePolicy_DisarmedZoneWithoutADuressMatcherNeverValidates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := &plainCodeValidator{}
		h.startWithValidator(v)

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "0000"); err != nil {
			t.Fatalf("wrong code on a disarmed zone = %v, want nil (idempotent no-op)", err)
		}
		if got := v.callCount(); got != 0 {
			t.Errorf("Validate called %d times on a no-op disarm; want 0", got)
		}
	})
}

func TestCodePolicy_OperatorSourceDuressCodeStillFiresDuress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := newFakeCodeValidator(map[string]codeResult{"9999": {identity: "Bob", duress: true}})
		h.startWithValidator(v)
		h.armFull()

		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "rest-operator", "9999"); err != nil {
			t.Fatalf("operator duress disarm: %v", err)
		}
		if !h.journal.has("duress") {
			t.Fatalf("expected a duress journal entry even for an operator-session disarm; got %v", h.journal.events())
		}
	})
}

func TestCodePolicy_KeypadAndRemoteSourcesBypassDisarmCodeRequirement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone() // zero-value CodePolicy: RequireDisarm defaults "true when codes exist"
		v := newFakeCodeValidator(nil)
		h.startWithValidator(v)

		h.armFull()
		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "keypad", ""); err != nil {
			t.Fatalf("keypad disarm without a code: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if n := v.callCount(); n != 0 {
			t.Fatalf("validator calls = %d, want 0 (keypad is pre-authenticated)", n)
		}

		h.armFull()
		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "remote", ""); err != nil {
			t.Fatalf("remote disarm without a code: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if n := v.callCount(); n != 0 {
			t.Fatalf("validator calls = %d, want 0 (remote is pre-authenticated)", n)
		}

		// Contrast: mqtt carries no hardware binding, so it stays code-gated
		// and does consult the validator.
		h.armFull()
		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", ""); !errors.Is(err, engine.ErrInvalidCode) {
			t.Fatalf("mqtt disarm without a code: err = %v, want ErrInvalidCode", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)
		if n := v.callCount(); n != 1 {
			t.Fatalf("validator calls = %d, want 1 (mqtt is not pre-authenticated)", n)
		}
	})
}

func TestCodePolicy_KeypadSourceBypassesArmCodeRequirement(t *testing.T) {
	v := newFakeCodeValidator(nil)

	t.Run("keypad arm without a code succeeds without consulting the validator", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(true, new(false), nil))
			h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
			h.startWithValidator(v)

			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester", Source: "keypad"}); err != nil {
				t.Fatalf("keypad arm without a code: %v", err)
			}
			if n := v.callCount(); n != 0 {
				t.Fatalf("validator calls = %d, want 0 (keypad is pre-authenticated)", n)
			}
		})
	})

	t.Run("mqtt arm without a code is refused", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newHarness(t)
			h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(true, new(false), nil))
			h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
			h.startWithValidator(v)

			if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester", Source: "mqtt"}); !errors.Is(err, engine.ErrInvalidCode) {
				t.Fatalf("err = %v, want ErrInvalidCode", err)
			}
		})
	})
}

func TestCodePolicy_NilValidatorDisablesEveryPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedZone("eg", "Erdgeschoss", codePolicyZoneConfig(true, new(true), map[string]bool{"mqtt": true}))
		h.seedSensor("window", "eg", hmenum.AlarmSensorTypeWindow, engine.SensorConfig{Modes: []hmenum.AlarmMode{hmenum.AlarmModeFull}})
		h.start() // no Validator wired

		if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: hmenum.AlarmModeFull, By: "tester"}); err != nil {
			t.Fatalf("arm with codes disabled: %v", err)
		}
		if err := h.eng.SilenceWithCode(h.ctx, "eg", "", "mqtt", ""); err != nil {
			t.Fatalf("mqtt silence with codes disabled: %v", err)
		}
		if err := h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", ""); err != nil {
			t.Fatalf("disarm with codes disabled: %v", err)
		}
	})
}

// blockingCodeValidator holds Validate inside the call until it is
// released, standing in for the argon2id derivations a real validator
// runs — one per enabled code, hundreds of milliseconds each.
type blockingCodeValidator struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingCodeValidator) Validate(_ context.Context, _, _, code, _ string) (identity string, duress bool, err error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	if code == "1234" {
		return "Alice", false, nil
	}
	return "", false, engine.ErrInvalidCode
}

// TestCodeValidationDoesNotStallSensorEvents pins where the code
// verification happens relative to the engine's single mutex.
//
// That mutex serialises every mutating entry point: the verbs, the
// sensor activations, the entry/exit countdown fires. Verifying under it
// froze the whole alarm system for the duration — measured in seconds
// once a household has a handful of codes, because a wrong code is
// checked against every one of them. The moment it froze was the worst
// available: somebody standing in the doorway mistyping their PIN with
// the entry delay running, while the intrusion that the window contact
// would have reported waits behind the hash.
//
// The assertion is the effect, not the return: the activation must reach
// the state machine and drive the zone to triggered while the validator
// is still inside its call.
func TestCodeValidationDoesNotStallSensorEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := &blockingCodeValidator{entered: make(chan struct{}), release: make(chan struct{})}
		h.startWithValidator(v)
		h.armFull()

		disarmed := make(chan error, 1)
		go func() { disarmed <- h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234") }()
		select {
		case <-v.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the disarm never reached the code validator")
		}

		handled := make(chan struct{})
		go func() {
			defer close(handled)
			h.eng.HandleSensorEvent(h.ctx, "window", true)
		}()
		select {
		case <-handled:
		case <-time.After(2 * time.Second):
			close(v.release)
			<-disarmed
			t.Fatal("a sensor activation did not reach the state machine while a code was being verified: " +
				"every zone's sensors and countdowns wait behind the hash derivation")
		}
		h.wantState("eg", hmenum.AlarmZoneStateTriggered)

		// The verb that was waiting still applies, against the state the
		// zone reached in the meantime.
		close(v.release)
		if err := <-disarmed; err != nil {
			t.Fatalf("disarm after the validator returned: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
	})
}

// duressBlockingValidator blocks inside MatchDuress — the probe an
// already-disarmed zone runs — while answering Validate immediately.
type duressBlockingValidator struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once

	mu            sync.Mutex
	validateCalls int
}

func (d *duressBlockingValidator) Validate(_ context.Context, _, _, code, _ string) (identity string, duress bool, err error) {
	d.mu.Lock()
	d.validateCalls++
	d.mu.Unlock()
	if code == "1234" {
		return "Alice", false, nil
	}
	return "", false, engine.ErrInvalidCode
}

func (d *duressBlockingValidator) MatchDuress(_ context.Context, _, _, _, _ string) (identity string, duress bool) {
	d.once.Do(func() { close(d.entered) })
	<-d.release
	return "", false
}

func (d *duressBlockingValidator) validateCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.validateCalls
}

// TestDisarmAuthenticatesAgainWhenTheZoneArmsDuringTheDuressProbe pins
// the state race that resolving a code outside the lock opens.
//
// A disarm of an already-disarmed zone is a no-op that still looks at the
// code, for duress only — a probe that authenticates nothing. If the zone
// is armed while that probe runs (a schedule, a keypad, a second
// surface), applying the no-op branch to the now-armed zone would either
// leave the operator's disarm silently unapplied or disarm on a code
// nothing verified. It has to resolve the code for real instead.
func TestDisarmAuthenticatesAgainWhenTheZoneArmsDuringTheDuressProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		h.seedStandardZone()
		v := &duressBlockingValidator{entered: make(chan struct{}), release: make(chan struct{})}
		h.startWithValidator(v)
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)

		disarmed := make(chan error, 1)
		go func() { disarmed <- h.eng.DisarmWithCode(h.ctx, "eg", "", "mqtt", "1234") }()
		select {
		case <-v.entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the disarm of a disarmed zone never reached the duress probe")
		}

		// Another surface arms the zone while the probe is still running.
		if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{
			Mode: hmenum.AlarmModeFull, SkipDelay: true, By: "schedule", Source: "schedule",
		}); err != nil {
			t.Fatalf("arm while the duress probe runs: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateArmed)

		close(v.release)
		if err := <-disarmed; err != nil {
			t.Fatalf("disarm: %v", err)
		}
		h.wantState("eg", hmenum.AlarmZoneStateDisarmed)
		if v.validateCount() == 0 {
			t.Fatal("the zone was disarmed without the code being validated: a duress probe resolves nothing " +
				"and must never stand in for the authentication an armed zone requires")
		}
	})
}

// stateChangingValidator accepts every code, and changes the zone while it
// checks the first one.
type stateChangingValidator struct {
	fakeCodeValidator
	once   sync.Once
	change func()
}

func (v *stateChangingValidator) Validate(ctx context.Context, zoneID, verb, code, source string) (identity string, duress bool, err error) {
	v.once.Do(v.change)
	return v.fakeCodeValidator.Validate(ctx, zoneID, verb, code, source)
}

// TestAnArmThatBecomesAModeChangeNeedsTheDisarmCode arms the zone from
// another surface while the code of an arm is being checked. When that check
// began the zone was disarmed; when it ends the arm would change the mode, so
// the check of an arm is not enough any more.
func TestAnArmThatBecomesAModeChangeNeedsTheDisarmCode(t *testing.T) {
	for name, tc := range map[string]struct {
		to      hmenum.AlarmMode
		verbs   []string
		refused bool
	}{
		"another mode": {to: hmenum.AlarmModePerimeter, verbs: []string{engine.CodeVerbArm, engine.CodeVerbDisarm}, refused: true},
		"the same one": {to: hmenum.AlarmModeFull, verbs: []string{engine.CodeVerbArm}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(t)
				h.seedStandardZone()
				cfg := defaultZoneConfig()
				cfg.Modes[hmenum.AlarmModePerimeter] = engine.ModeConfig{}
				h.seedZone("eg", "Erdgeschoss", cfg)
				v := &stateChangingValidator{fakeCodeValidator: fakeCodeValidator{
					results: map[string]codeResult{"1234": {identity: "anna", onlyVerb: engine.CodeVerbArm}},
				}}
				v.change = func() {
					if _, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{
						Mode: hmenum.AlarmModeFull, SkipDelay: true, Source: engine.CodeSourceKeypad,
					}); err != nil {
						t.Errorf("arm meanwhile: %v", err)
					}
				}
				h.startWithValidator(v)
				_, err := h.eng.Arm(h.ctx, "eg", engine.ArmRequest{Mode: tc.to, SkipDelay: true, Source: "mqtt", Code: "1234"})
				if tc.refused != errors.Is(err, engine.ErrInvalidCode) {
					t.Errorf("Arm: %v, want refused = %v", err, tc.refused)
				}
				if snap := h.mustSnapshot("eg"); snap.Mode != hmenum.AlarmModeFull {
					t.Errorf("mode = %s, want full", snap.Mode)
				}
				verbs := make([]string, 0, len(v.calls))
				for _, c := range v.calls {
					verbs = append(verbs, c.verb)
				}
				if !slices.Equal(verbs, tc.verbs) {
					t.Errorf("checked the code for %v, want %v", verbs, tc.verbs)
				}
			})
		})
	}
}
