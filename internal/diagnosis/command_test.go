// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"slices"
	"testing"
)

func loadCommandFixtures(t *testing.T) map[string]fixtureOf[CommandSignals] {
	t.Helper()
	return loadFixturesOf(t, KindCommand, (*CommandSignals).validate)
}

// TestCommandClassifierPassesEverySharedFixture runs every shared fixture
// of kind command whose code this daemon produces through the classifier
// and the catalogue: the code and its responsibility must be the
// fixture's.
func TestCommandClassifierPassesEverySharedFixture(t *testing.T) {
	t.Parallel()
	cat := mustCatalog(t)
	for name, f := range loadCommandFixtures(t) {
		got := ClassifyCommand(f.Signals)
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

// TestEveryCommandCodeIsEmittedByTheClassifier is the emitted-code guard of
// ADR 0098 for kind command: every catalogue code of the kind with origin
// `loom` or `both` is the classifier's answer to at least one shared
// fixture and has a rule; every rule names a catalogue code.
func TestEveryCommandCodeIsEmittedByTheClassifier(t *testing.T) {
	t.Parallel()
	cat := mustCatalog(t)
	emitted := map[string]bool{}
	for _, f := range loadCommandFixtures(t) {
		if code := ClassifyCommand(f.Signals); code != "" {
			emitted[code] = true
		}
	}
	for code, e := range cat.codes {
		if !producedHere(e.Origin) || !slices.Contains(e.Kinds, KindCommand) {
			continue
		}
		if !emitted[code] {
			t.Errorf("catalogue code %q (origin %s) is emitted by no classifier run over the shared fixtures", code, e.Origin)
		}
		if !hasCommandRule(code) {
			t.Errorf("catalogue code %q (origin %s) has no rule in the classifier's precedence", code, e.Origin)
		}
	}
	for _, r := range commandRules {
		if _, ok := cat.entry(r.code); !ok {
			t.Errorf("classifier rule %q names a code the catalogue does not carry", r.code)
		}
	}
}
