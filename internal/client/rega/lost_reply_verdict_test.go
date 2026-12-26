// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rega

import (
	"testing"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// Every ReGa script carries an explicit verdict here, so a new script fails
// this test until someone has read its body and decided whether running it
// twice is harmless. The verdicts are the script bodies under
// scripts/, not their names.
func TestEveryRegaScriptHasALostReplyVerdict(t *testing.T) {
	t.Parallel()
	repeatable := map[hmenum.RegaScript]bool{
		hmenum.RegaScriptAcknowledgeMessage:            false,
		hmenum.RegaScriptAcknowledgeAllServiceMessages: false,
		hmenum.RegaScriptAcknowledgeAllAlarmMessages:   false,
		hmenum.RegaScriptFetchAllDeviceData:            true,
		hmenum.RegaScriptGetAlarmMessages:              true,
		hmenum.RegaScriptGetBackendInfo:                true,
		hmenum.RegaScriptGetProgramDescriptions:        true,
		hmenum.RegaScriptGetSerial:                     true,
		hmenum.RegaScriptGetServiceMessages:            true,
		// Runs /bin/checkFirmwareUpdate.sh.
		hmenum.RegaScriptGetSystemUpdateInfo:           false,
		hmenum.RegaScriptGetSystemVariableDescriptions: true,
		hmenum.RegaScriptSetProgramState:               false,
		hmenum.RegaScriptExecuteProgramConditional:     false,
		hmenum.RegaScriptDeleteProgram:                 false,
		hmenum.RegaScriptSetSystemVariable:             false,
		hmenum.RegaScriptCreateSystemVariable:          false,
		hmenum.RegaScriptUpdateSystemVariable:          false,
		hmenum.RegaScriptSetDeviceRooms:                false,
		hmenum.RegaScriptSetDeviceFunctions:            false,
		hmenum.RegaScriptStartComTest:                  false,
		hmenum.RegaScriptPollComTest:                   true,
		hmenum.RegaScriptGetUserLevel:                  true,
		hmenum.RegaScriptCreateRoom:                    false,
		hmenum.RegaScriptRenameRoom:                    false,
		hmenum.RegaScriptDeleteRoom:                    false,
		hmenum.RegaScriptCreateFunction:                false,
		hmenum.RegaScriptRenameFunction:                false,
		hmenum.RegaScriptDeleteFunction:                false,
		hmenum.RegaScriptAcceptDeviceInInbox:           false,
		hmenum.RegaScriptGetInboxDevices:               true,
		hmenum.RegaScriptTriggerFirmwareUpdate:         false,
		hmenum.RegaScriptRebootCCU:                     false,
		hmenum.RegaScriptSetCCUPosition:                false,
		hmenum.RegaScriptPoweroffCCU:                   false,
		hmenum.RegaScriptCreateBackupStart:             false,
		// Removes the backup's pid file once it reports completed or failed.
		hmenum.RegaScriptCreateBackupStatus: false,
		hmenum.RegaScriptUsageBySysvar:      true,
	}
	for _, s := range hmenum.AllRegaScripts {
		want, ok := repeatable[s]
		if !ok {
			t.Errorf("%s has no lost-reply verdict: read its body, then add it here and, if it only reads, to readOnlyScripts", s)
			continue
		}
		if got := repeatableAfterLostReply(s); got != want {
			t.Errorf("repeatableAfterLostReply(%s) = %v, want %v", s, got, want)
		}
	}
	if len(repeatable) != len(hmenum.AllRegaScripts) {
		t.Errorf("verdict table has %d scripts, AllRegaScripts %d", len(repeatable), len(hmenum.AllRegaScripts))
	}
}
