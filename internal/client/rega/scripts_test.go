// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rega

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestEveryRegaScriptIsLoadable iterates over every constant in
// hmenum.AllRegaScripts and verifies that loadScript returns a
// non-empty, non-error body. This documents the 1:1 mapping between
// enum value and embedded .fn file.
func TestEveryRegaScriptIsLoadable(t *testing.T) {
	t.Parallel()
	for _, s := range hmenum.AllRegaScripts {
		t.Run(string(s), func(t *testing.T) {
			t.Parallel()
			body, err := loadScript(s)
			if err != nil {
				t.Fatalf("loadScript(%q) returned error: %v", s, err)
			}
			if strings.TrimSpace(body) == "" {
				t.Fatalf("loadScript(%q) returned empty body", s)
			}
		})
	}
}

// TestLoadScriptUnknownReturnsError verifies that requesting a script
// whose name has no matching embedded .fn file returns an error rather
// than silently succeeding with an empty body.
func TestLoadScriptUnknownReturnsError(t *testing.T) {
	t.Parallel()
	_, err := loadScript(hmenum.RegaScript("nonexistent_script"))
	if err == nil {
		t.Fatal("expected an error for unknown script name, got nil")
	}
}

// TestEveryScriptIsValidUTF8AndHasNoBOM pins the actual CCU behaviour
// observed against a live OpenCCU host: scripts MUST be sent WITHOUT
// a UTF-8 BOM. The correct behaviour is
// inverted from an early assumption — a BOM-prefixed body causes the
// CCU to return an empty `result` string. Sending the raw body works.
//
// The empirical test:
//
//	WriteLine("hello-bom-test"); → result "hello-bom-test\r\n"
//	"\xef\xbb\xbf" + same script → result ""
//
// Therefore Runner.Run is correct in passing the body through verbatim,
// and this tripwire ensures nobody accidentally adds a BOM (e.g. via an
// editor with auto-BOM, or a future generator script).
func TestEveryScriptIsValidUTF8AndHasNoBOM(t *testing.T) {
	t.Parallel()
	for _, s := range hmenum.AllRegaScripts {
		t.Run(string(s), func(t *testing.T) {
			t.Parallel()
			body, err := loadScript(s)
			if err != nil {
				t.Fatalf("loadScript(%q) error: %v", s, err)
			}
			if !utf8.ValidString(body) {
				t.Errorf("script %q body is not valid UTF-8", s)
			}
			if strings.HasPrefix(body, "\xef\xbb\xbf") {
				t.Errorf("script %q starts with UTF-8 BOM — CCU returns empty result for BOM-prefixed scripts (verified 2026-04-28)", s)
			}
		})
	}
}

// TestScriptFileCountMatchesEnumCount verifies that the number of .fn
// files embedded in scriptFS equals the number of constants in
// hmenum.AllRegaScripts. A mismatch means a file was added without a
// corresponding constant, or vice-versa.
func TestScriptFileCountMatchesEnumCount(t *testing.T) {
	t.Parallel()
	entries, err := fs.ReadDir(scriptFS, "scripts")
	if err != nil {
		t.Fatalf("ReadDir(scriptFS, \"scripts\"): %v", err)
	}
	var fnCount int
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".fn") {
			fnCount++
		}
	}
	enumCount := len(hmenum.AllRegaScripts)
	if fnCount != enumCount {
		t.Errorf("embedded .fn file count = %d, hmenum.AllRegaScripts count = %d; they must match",
			fnCount, enumCount)
	}
}

// TestScriptBodyContainsExpectedPlaceholders spot-checks three scripts
// that carry template parameters and asserts their body contains the
// expected ##NAME## tokens. This protects against accidental template
// erasure during edits.
func TestScriptBodyContainsExpectedPlaceholders(t *testing.T) {
	t.Parallel()

	cases := []struct {
		script      hmenum.RegaScript
		mustContain []string
	}{
		{
			script:      hmenum.RegaScriptSetSystemVariable,
			mustContain: []string{"##name##", "##value##"},
		},
		{
			script:      hmenum.RegaScriptAcceptDeviceInInbox,
			mustContain: []string{"##device_address##"},
		},
		{
			script:      hmenum.RegaScriptSetProgramState,
			mustContain: []string{"##id##", "##state##"},
		},
		{
			script:      hmenum.RegaScriptDeleteProgram,
			mustContain: []string{"##id##"},
		},
		{
			script: hmenum.RegaScriptUsageBySysvar,
			// References are resolved out of the program rules; the CCU's
			// own usage index is not consulted, because it is empty on
			// some installations and reports no error when it is.
			mustContain: []string{"##name##", "ID_PROGRAMS", "ivtSystemId"},
		},
		{
			script: hmenum.RegaScriptSetCCUPosition,
			// The read-back is what lets the caller confirm the CCU
			// accepted the write instead of trusting a bare ack.
			mustContain: []string{"##longitude##", "##latitude##", "system.Longitude(", "system.Latitude("},
		},
	}

	for _, tc := range cases {
		t.Run(string(tc.script), func(t *testing.T) {
			t.Parallel()
			body, err := loadScript(tc.script)
			if err != nil {
				t.Fatalf("loadScript(%q): %v", tc.script, err)
			}
			for _, token := range tc.mustContain {
				if !strings.Contains(body, token) {
					t.Errorf("script %q does not contain expected placeholder %q", tc.script, token)
				}
			}
		})
	}
}

// TestSysvarDescriptionsScriptReportsTheWriteAge pins how the description
// script reports a variable's last write: as an age on the CCU's own clock,
// with both accessors assigned to typed locals. An accessor inline in a
// Write() concatenation makes ReGa drop the enclosing if, which no test
// against the simulator would notice.
func TestSysvarDescriptionsScriptReportsTheWriteAge(t *testing.T) {
	t.Parallel()
	body, err := loadScript(hmenum.RegaScriptGetSystemVariableDescriptions)
	if err != nil {
		t.Fatalf("loadScript: %v", err)
	}
	for _, token := range []string{
		`integer iNow = system.Date("%s").ToInteger();`,
		"iWritten = oVar.TimestampSeconds();",
		"iWriteAge = iNow - iWritten;",
		`"last_write_age_seconds":' # iWriteAge # '}`,
	} {
		if !strings.Contains(body, token) {
			t.Errorf("script does not contain %q", token)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, "Write(") && strings.Contains(line, "Seconds()") {
			t.Errorf("accessor called inline in a Write(): %s", strings.TrimSpace(line))
		}
	}
}

// TestRebootCCUScriptBody verifies the reboot script is registered and its
// body persists runtime state before triggering the reboot. A reboot without
// the preceding system.Save() would lose unsaved CCU state.
func TestRebootCCUScriptBody(t *testing.T) {
	t.Parallel()
	body, err := loadScript(hmenum.RegaScriptRebootCCU)
	if err != nil {
		t.Fatalf("loadScript(reboot_ccu): %v", err)
	}
	for _, token := range []string{"system.Save()", "/sbin/reboot"} {
		if !strings.Contains(body, token) {
			t.Errorf("reboot_ccu script does not contain %q", token)
		}
	}
	// Save must precede the reboot so state is persisted first.
	if strings.Index(body, "system.Save()") > strings.Index(body, "/sbin/reboot") {
		t.Error("reboot_ccu must call system.Save() before /sbin/reboot")
	}
}

// TestCreateSystemVariableScriptHasAlarmBranch pins the ALARM branch of
// the create_system_variable script. An alarm line must be backed by an
// OT_ALARMDP object (not the OT_VARDP every other type uses), wire up the
// binary alarm condition, and be marked a system alarm — otherwise the
// created variable is not a real, acknowledgeable alarm on the CCU.
func TestCreateSystemVariableScriptHasAlarmBranch(t *testing.T) {
	t.Parallel()
	body, err := loadScript(hmenum.RegaScriptCreateSystemVariable)
	if err != nil {
		t.Fatalf("loadScript(create_system_variable): %v", err)
	}
	for _, token := range []string{
		"##type##",
		"OT_ALARMDP",
		"AlSetBinaryCondition()",
		"ValueSubType(istAlarm)",
		"AlType(atSystem)",
		"AlArm(true)",
	} {
		if !strings.Contains(body, token) {
			t.Errorf("create_system_variable script missing ALARM-branch token %q", token)
		}
	}
}

// TestScriptsWithoutPlaceholdersAreParamFree verifies that scripts
// known to have no template parameters can be loaded and contain no
// ##NAME## tokens — protecting against accidental placeholder insertion
// that would cause Run to fail at substitute time.
func TestScriptsWithoutPlaceholdersAreParamFree(t *testing.T) {
	t.Parallel()

	noParamScripts := []hmenum.RegaScript{
		hmenum.RegaScriptPoweroffCCU,
		hmenum.RegaScriptGetSerial,
		hmenum.RegaScriptGetBackendInfo,
		hmenum.RegaScriptGetAlarmMessages,
		hmenum.RegaScriptGetServiceMessages,
		hmenum.RegaScriptGetSystemUpdateInfo,
		hmenum.RegaScriptGetSystemVariableDescriptions,
		hmenum.RegaScriptGetProgramDescriptions,
		hmenum.RegaScriptGetInboxDevices,
		hmenum.RegaScriptCreateBackupStart,
		hmenum.RegaScriptCreateBackupStatus,
	}

	for _, s := range noParamScripts {
		t.Run(string(s), func(t *testing.T) {
			t.Parallel()
			body, err := loadScript(s)
			if err != nil {
				t.Fatalf("loadScript(%q): %v", s, err)
			}
			if _, err := substitute(body, nil, nil); err != nil {
				t.Errorf("script %q unexpectedly contains ##NAME## placeholders: %v", s, err)
			}
		})
	}
}

// TestBackupScriptsAgreeOnTheirMarkerFiles pins the one coupling between
// the two backup scripts that nothing else can catch: create_backup_status
// answers "completed" from marker files it writes when it cleans up the
// archive, and create_backup_start has to remove exactly those markers
// before a new run — a stale pair would report the previous backup as this
// run's result for as long as this one takes.
//
// This is a text check, and it is worth being explicit about its limit: it
// proves the two scripts name the same paths, not that either runs
// correctly on a CCU. Nothing in this repository can prove the latter —
// the simulator does not evaluate script bodies — so the behaviour is
// verified against a real CCU.
func TestBackupScriptsAgreeOnTheirMarkerFiles(t *testing.T) {
	t.Parallel()
	status, err := loadScript(hmenum.RegaScriptCreateBackupStatus)
	if err != nil {
		t.Fatalf("status script: %v", err)
	}
	start, err := loadScript(hmenum.RegaScriptCreateBackupStart)
	if err != nil {
		t.Fatalf("start script: %v", err)
	}

	markers := []string{
		"/usr/local/tmp/backup.done",
		"/usr/local/tmp/backup.done.size",
	}
	for _, m := range markers {
		if !strings.Contains(status, m) {
			t.Fatalf("create_backup_status no longer mentions %s; the completion marker moved", m)
		}
		if !strings.Contains(start, m) {
			t.Fatalf("create_backup_start does not clear %s; a finished backup would answer for the next run too", m)
		}
	}
	// The cleanup is what the whole change is for: without it the archive
	// stays on the CCU until the next backup overwrites it.
	if !strings.Contains(status, "rm -f /usr/local/tmp/last_backup.sbk") {
		t.Fatal("create_backup_status no longer removes the archive it just described")
	}
}

// TestBackupStatusPidCheckIsWordAnchored pins the liveness probe in
// create_backup_status: the PID read from backup.pid must be matched as a
// whole word against the `ps` output. An unanchored `grep <pid>` matches any
// PID that merely contains those digits (312 matches 3120, 1312, 13124), so a
// stale backup.pid left behind by a killed backup reports "running" forever
// and the finished archive is never reported or removed.
//
// Like TestBackupScriptsAgreeOnTheirMarkerFiles this is a text check: nothing
// in this repository evaluates a ReGa body, so the runtime behaviour is
// verified against a real CCU.
func TestBackupStatusPidCheckIsWordAnchored(t *testing.T) {
	t.Parallel()
	status, err := loadScript(hmenum.RegaScriptCreateBackupStatus)
	if err != nil {
		t.Fatalf("status script: %v", err)
	}
	if !strings.Contains(status, "ps -o pid | grep -w ") {
		t.Fatal("create_backup_status matches the backup PID unanchored; a substring match reports a dead backup as running")
	}
}

// TestSystemUpdateInfoTreatsExitCodesAboveThreeAsFailure pins how the script
// reads the exit code of OpenCCU's update check. That script documents 0 to 3 as
// results and everything above 3 as an error, and it exits with 4 when the
// update server cannot be reached
// (../OpenCCU/buildroot-external/overlay/base-openccu/bin/checkFirmwareUpdate.sh:35-40).
//
// ReGa code does not run here, so the check reads the comparison from the text.
func TestSystemUpdateInfoTreatsExitCodesAboveThreeAsFailure(t *testing.T) {
	t.Parallel()
	body, err := loadScript(hmenum.RegaScriptGetSystemUpdateInfo)
	if err != nil {
		t.Fatalf("loadScript: %v", err)
	}
	m := regexp.MustCompile(`if \(iExit < (\d+)\) \{\s*bCheckScriptAvailable = true;`).FindAllStringSubmatch(body, -1)
	if len(m) != 1 {
		t.Fatalf("found %d exit-code comparisons guarding check_script_available, want 1", len(m))
	}
	if m[0][1] != "4" {
		t.Errorf("exit codes below %s count as a working check, want below 4", m[0][1])
	}
}

// TestNoScriptNamesAPlaceholderInAComment pins that a value is put into string
// literals only. In a comment line [EscapeString] protects nothing.
func TestNoScriptNamesAPlaceholderInAComment(t *testing.T) {
	t.Parallel()
	files, err := scriptFS.ReadDir("scripts")
	if err != nil || len(files) == 0 {
		t.Fatalf("read scripts: %d, %v", len(files), err)
	}
	for _, f := range files {
		body, err := scriptFS.ReadFile("scripts/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(body), "\n") {
			if _, comment, found := strings.Cut(line, "!"); found && strings.Contains(comment, "##") {
				t.Errorf("%s:%d: placeholder in a comment: %s", f.Name(), i+1, line)
			}
		}
	}
}
