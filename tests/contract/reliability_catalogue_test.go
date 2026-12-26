// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"testing"

	hmrpc "sukramj.dev/go-hmrpc"
)

// TestReliabilityCatalogueTreatsDaemonWritesAsWrites pins the method
// catalogue the reliability stack classifies by. A write listed as a read
// would be coalesced with an identical write and paced in the read queue;
// a value write marked safe to repeat would be sent a second time after a
// lost reply and could switch a device twice.
func TestReliabilityCatalogueTreatsDaemonWritesAsWrites(t *testing.T) {
	t.Parallel()
	notRepeatable := map[string]bool{"setValue": true, "putParamset": true}
	for _, name := range []string{
		"setValue", "putParamset", "reportValueUsage", "addLink", "removeLink",
		"setLinkInfo", "setMetadata", "setInstallMode", "deleteDevice",
	} {
		info, ok := hmrpc.LookupMethod(name)
		if !ok {
			t.Errorf("%s: not in the go-hmrpc method catalogue", name)
			continue
		}
		if info.Effect != hmrpc.EffectWrite {
			t.Errorf("%s: catalogue effect %v, want write", name, info.Effect)
		}
		if notRepeatable[name] && info.ResendSafe {
			t.Errorf("%s: marked safe to resend after a lost reply", name)
		}
	}
}
