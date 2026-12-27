// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import "testing"

// TestChannelTypeLabelsFitTheCCU pins that every channel type label is
// ISO-8859-1. The link wizard puts the labels of both channels into the
// description it suggests for a new link, and the CCU transports refuse any
// other character.
func TestChannelTypeLabelsFitTheCCU(t *testing.T) {
	t.Parallel()
	translations, err := LoadTranslationsEmbedded()
	if err != nil {
		t.Fatalf("LoadTranslationsEmbedded: %v", err)
	}
	for _, locale := range []string{"en", "de"} {
		labels := translations.ChannelTypes[locale]
		if len(labels) == 0 {
			t.Fatalf("no channel type labels for %q", locale)
		}
		for channelType, label := range labels {
			for _, r := range label {
				if r > 0xFF {
					t.Errorf("%s label of %s contains %q: %q", locale, channelType, r, label)
				}
			}
		}
	}
}
