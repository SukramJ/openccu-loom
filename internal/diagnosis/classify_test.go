// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"bytes"
	"encoding/json"
	"path"
	"slices"
	"strings"
	"testing"

	openccudata "sukramj.dev/go-openccu-data"
)

// fixtureOf is one file under the data module's diagnosis_fixtures/<kind>/,
// S being the kind's signal record.
type fixtureOf[S any] struct {
	Name    string `json:"name"`
	Signals S      `json:"signals"`
	Expect  struct {
		Code           *string `json:"code"`
		Responsibility *string `json:"responsibility"`
	} `json:"expect"`
}

// fixture is a shared fixture of kind ccu-reachability.
type fixture = fixtureOf[Signals]

// loadFixtures decodes every shared fixture of kind ccu-reachability.
func loadFixtures(t *testing.T, kind string) map[string]fixture {
	t.Helper()
	return loadFixturesOf(t, kind, (*Signals).validate)
}

// loadFixturesOf decodes every shared fixture of kind, strictly: a field
// the record does not define, or a value outside its vocabulary, fails the
// load instead of being read as absent.
func loadFixturesOf[S any](t *testing.T, kind string, validate func(*S) error) map[string]fixtureOf[S] {
	t.Helper()
	dir := path.Join("diagnosis_fixtures", kind)
	names, err := openccudata.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%s): %v", dir, err)
	}
	out := map[string]fixtureOf[S]{}
	for _, name := range names {
		if !strings.HasSuffix(name, ".json") {
			continue
		}
		raw, err := openccudata.ReadFile(path.Join(dir, name))
		if err != nil {
			t.Fatalf("ReadFile(%s): %v", name, err)
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		var f fixtureOf[S]
		if err := dec.Decode(&f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := validate(&f.Signals); err != nil {
			t.Fatalf("%s: signal outside record v1: %v", name, err)
		}
		out[name] = f
	}
	if len(out) == 0 {
		t.Fatalf("no fixtures under %s: the walk is broken and every check below would pass vacuously", dir)
	}
	return out
}

func mustCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestClassifierPassesEverySharedFixture runs every shared fixture of
// kind ccu-reachability whose code this daemon produces through the
// classifier and the catalogue: the code and its responsibility must be
// the fixture's.
func TestClassifierPassesEverySharedFixture(t *testing.T) {
	t.Parallel()
	cat := mustCatalog(t)
	for name, f := range loadFixtures(t, KindCCUReachability) {
		got := Classify(f.Signals)
		if f.Expect.Code == nil {
			if got != "" {
				t.Errorf("%s (%s): classified %q, want no diagnosis", name, f.Name, got)
			}
			continue
		}
		want := *f.Expect.Code
		e, known := cat.entry(want)
		if !known {
			t.Errorf("%s: expects code %q the catalogue does not carry", name, want)
			continue
		}
		if !producedHere(e.Origin) {
			continue
		}
		if got != want {
			t.Errorf("%s (%s): classified %q, want %q", name, f.Name, got, want)
			continue
		}
		if f.Expect.Responsibility == nil || e.Responsibility != *f.Expect.Responsibility {
			t.Errorf("%s: catalogue responsibility %q, fixture expects %v", name, e.Responsibility, f.Expect.Responsibility)
		}
	}
}

// TestEveryProducedCodeIsEmittedByTheClassifier is the emitted-code guard
// of ADR 0098: every catalogue code of kind ccu-reachability with origin
// `loom` or `both` is the classifier's answer to at least one shared
// fixture. A code the catalogue promises from this daemon that nothing
// here emits would be a text Home Assistant ships for a condition that
// never arrives.
func TestEveryProducedCodeIsEmittedByTheClassifier(t *testing.T) {
	t.Parallel()
	cat := mustCatalog(t)
	emitted := map[string]bool{}
	for _, f := range loadFixtures(t, KindCCUReachability) {
		if code := Classify(f.Signals); code != "" {
			emitted[code] = true
		}
	}
	for code, e := range cat.codes {
		if !producedHere(e.Origin) || !slices.Contains(e.Kinds, KindCCUReachability) {
			continue
		}
		if !emitted[code] {
			t.Errorf("catalogue code %q (origin %s) is emitted by no classifier run over the shared fixtures", code, e.Origin)
		}
		if !slices.Contains(precedence, code) {
			t.Errorf("catalogue code %q (origin %s) has no rule in the classifier's precedence", code, e.Origin)
		}
	}
	for _, code := range precedence {
		if _, ok := cat.entry(code); !ok {
			t.Errorf("classifier rule %q names a code the catalogue does not carry", code)
		}
	}
}

// producedHere reports whether a catalogue origin names this daemon.
func producedHere(origin string) bool { return origin == "loom" || origin == "both" }

// TestClassifierPrecedenceOrdersTwoFailingSignals pins the order between
// signals the shared fixtures never combine.
func TestClassifierPrecedenceOrdersTwoFailingSignals(t *testing.T) {
	t.Parallel()
	notServing, accepted := MarkerNotServing, InitAccepted
	op := StopOperator
	cases := []struct {
		name string
		s    Signals
		want string
	}{
		{"booting beats a network failure", Signals{FailureReason: FailureNetwork, ReGaMarker: &notServing, ListenerBound: true}, CodeCCUBooting},
		{"an unbound listener beats booting", Signals{FailureReason: FailureNone, ReGaMarker: &notServing}, CodeCallbackPortUnavailable},
		{"a stop beats everything", Signals{FailureReason: FailureAuth, Stop: &op}, CodeCancelled},
		{"a call failure beats overdue PONGs", Signals{FailureReason: FailureTimeout, Init: &accepted, PongMissed: 2, ListenerBound: true}, CodeCCUNotAnswering},
		{"a CCU error beats overdue PONGs", Signals{FailureReason: FailureNone, Init: &accepted, PongMissed: 2, ListenerBound: true, CCUError: &CCUError{Code: -1}}, CodeCCUReportedError},
		{"overdue PONGs need an accepted init", Signals{FailureReason: FailureNone, PongMissed: 2, ListenerBound: true}, ""},
	}
	for _, c := range cases {
		if got := Classify(c.s); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
