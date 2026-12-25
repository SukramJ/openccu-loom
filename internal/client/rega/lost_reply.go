// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rega

import "github.com/SukramJ/openccu-loom/pkg/hmenum"

// readOnlyScripts lists the ReGa scripts that are safe to run again after a
// lost reply. Each entry is judged on the script's body under
// scripts/, never on its name: they only walk ReGa
// objects and Write() the result, and their system.Exec calls only read
// (get_backend_info: version file, time configuration, hostname,
// environment; get_serial: board serial files).
//
// Not listed although named like reads: get_system_update_info runs
// /bin/checkFirmwareUpdate.sh, and create_backup_status removes the
// backup's pid file once it reports the run as completed or failed, so
// running it twice turns a "failed" answer into "idle".
var readOnlyScripts = map[hmenum.RegaScript]struct{}{
	hmenum.RegaScriptFetchAllDeviceData:            {},
	hmenum.RegaScriptGetAlarmMessages:              {},
	hmenum.RegaScriptGetBackendInfo:                {},
	hmenum.RegaScriptGetInboxDevices:               {},
	hmenum.RegaScriptGetProgramDescriptions:        {},
	hmenum.RegaScriptGetSerial:                     {},
	hmenum.RegaScriptGetServiceMessages:            {},
	hmenum.RegaScriptGetSystemVariableDescriptions: {},
	hmenum.RegaScriptGetUserLevel:                  {},
	hmenum.RegaScriptPollComTest:                   {},
	hmenum.RegaScriptUsageBySysvar:                 {},
}

// repeatableAfterLostReply reports whether a script may run again after its
// reply was lost: the request went out, the connection broke, and whether
// the CCU executed it is unknown. True only for a script listed in
// readOnlyScripts; a script that is not listed — every new one until
// someone has read it — runs once.
func repeatableAfterLostReply(script hmenum.RegaScript) bool {
	_, ok := readOnlyScripts[script]
	return ok
}
