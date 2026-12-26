// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package alarm

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// A system variable whose backend stops knowing its value reports a none
// value; that is no mode, so the mirror takes no inbound intent from it.
func TestSysvarValueIndexRefusesAnUnknownValue(t *testing.T) {
	t.Parallel()
	if i, ok := sysvarValueIndex(hmtypes.NoneValue()); ok {
		t.Errorf("sysvarValueIndex(none) = %d, true; want no index", i)
	}
	if i, ok := sysvarValueIndex(hmtypes.IntValue(2)); !ok || i != 2 {
		t.Errorf("sysvarValueIndex(2) = %d, %v; want 2, true", i, ok)
	}
}
