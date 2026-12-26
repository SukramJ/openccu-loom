// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import (
	"strings"
	"testing"
)

// TestEmbeddedProfilesCarryNoHTMLReferences pins that the raw profile
// documents handed to the SPA are plain text. The archives are lifted from
// the CCU WebUI, where display strings are HTML fragments
// ("Bew&auml;sserungsaktor"); the UI renders them verbatim, so an undecoded
// reference is shown to the operator.
func TestEmbeddedProfilesCarryNoHTMLReferences(t *testing.T) {
	t.Parallel()
	store, err := LoadProfilesEmbedded()
	if err != nil {
		t.Fatalf("LoadProfilesEmbedded: %v", err)
	}
	if len(store.Receivers) == 0 {
		t.Fatal("no receiver documents loaded")
	}
	// Both reference classes present in the archive: the named entity and
	// the ampersand.
	for _, ref := range []string{"&auml;", "&Auml;", "&ouml;", "&uuml;", "&szlig;", "&amp;"} {
		for receiver, raw := range store.Receivers {
			if strings.Contains(string(raw), ref) {
				t.Errorf("receiver %s still carries %q in its raw document", receiver, ref)
				break
			}
		}
	}
}

// TestEmbeddedProfilesDecodePercentSequences reads a document through the lookup
// the UI-schema adapter uses. The archive spells the word "Bet%E4tigung".
func TestEmbeddedProfilesDecodePercentSequences(t *testing.T) {
	t.Parallel()
	store, err := LoadProfilesEmbedded()
	if err != nil {
		t.Fatalf("LoadProfilesEmbedded: %v", err)
	}
	raw, ok := store.Resolve("SWITCH_VIRTUAL_RECEIVER")
	if !ok {
		t.Fatal("no profile document for SWITCH_VIRTUAL_RECEIVER")
	}
	if !strings.Contains(string(raw), "Betätigung") {
		t.Error("the document does not contain the decoded word \"Betätigung\"")
	}
}
