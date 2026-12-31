// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rega

import (
	"errors"
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmerr"
)

func TestCheckMethodText(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "Küche Fenster", `Tür "Garten"`, "50 %; a/b", "it's", "a\u0080"} {
		if err := CheckMethodText(ok); err != nil {
			t.Errorf("CheckMethodText(%q) = %v, want it accepted", ok, err)
		}
	}
	for _, bad := range []string{`a\b`, "a\nb", "a\x00", "a\x7f", "5 €", "a\u0122"} {
		if err := CheckMethodText("fine", bad); !errors.Is(err, hmerr.ErrUnencodableString) {
			t.Errorf("CheckMethodText(%q) = %v, want ErrUnencodableString", bad, err)
		}
	}
}
