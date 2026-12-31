// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// updateScriptStub is a POSIX-sh no-op replacement for a system command the
// CCU add-on's update_script shells out to. Written once per test run into a
// directory prepended to PATH so the real system utilities are never
// invoked — the script's own file operations (mkdir/cp/chmod/sync) target
// /usr/local, which is neither writable nor desirable to touch from a test.
const updateScriptStub = "#!/bin/sh\nexit 0\n"

// updateScriptUnameStub reports a CPU architecture the script's `case`
// selector recognizes (aarch64 → openccu-loom.arm64), so the ARCH-detection
// step never hits the "Unsupported architecture" exit 1 branch and the
// platform-identifier branch under test ($1) is the only thing that
// determines the exit code.
const updateScriptUnameStub = "#!/bin/sh\ncase \"$1\" in\n  -m) echo aarch64 ;;\n  *) echo unknown ;;\nesac\nexit 0\n"

// updateScriptUname32BitStub reports a 32-bit ARM CPU, for which the
// add-on ships no binary.
const updateScriptUname32BitStub = "#!/bin/sh\ncase \"$1\" in\n  -m) echo armv7l ;;\n  *) echo unknown ;;\nesac\nexit 0\n"

// TestCCUAddonUpdateScriptExitCodeContract locks the exit-code contract
// OpenCCU's /bin/install_addon relies on: 0 means "installed
// without reboot", 10 means "reboot required" and anything else means the
// platform identifier ($1) was rejected outright. This is the exact
// contract that regressed in the 0.27.1 bugfix (see CHANGELOG.md) — a
// silent flip between 0 and 10 reboots CCU3 needlessly or leaves a
// OpenCCU install half-started.
//
// The subprocess environment is hermetic: PATH is pointed at stub
// replacements for every external command the script invokes
// (uname/mount/lcdtool/cp/mkdir/chmod/sync) so the real filesystem under
// /usr/local is never touched, and the script's own relative source
// directories (addon/, rc.d/, www/, etc/) are seeded as empty fixtures in a
// scratch working directory.
func TestCCUAddonUpdateScriptExitCodeContract(t *testing.T) {
	t.Parallel()

	scriptPath, err := filepath.Abs("../../packaging/ccu-addon/ccu/update_script")
	if err != nil {
		t.Fatalf("resolve update_script path: %v", err)
	}
	if _, err := os.Stat(scriptPath); err != nil {
		t.Fatalf("update_script not found at %s: %v", scriptPath, err)
	}

	stubDir := writeUpdateScriptStubs(t)
	workDir := writeUpdateScriptFixtures(t)

	cases := []struct {
		// name documents the platform identifier the CCU/OpenCCU
		// installer passes as $1.
		name     string
		arg      string
		wantCode int
	}{
		{name: "unset platform identifier is rejected", arg: "", wantCode: 1},
		{name: "CCU2 is unsupported", arg: "CCU2", wantCode: 1},
		{name: "OpenCCU installs inline, no reboot", arg: "HM-RASPBERRYMATIC", wantCode: 0},
		{name: "stock CCU3 requires a reboot", arg: "CCU3", wantCode: 10},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var cmd *exec.Cmd
			if tc.arg == "" {
				cmd = exec.Command("sh", scriptPath)
			} else {
				cmd = exec.Command("sh", scriptPath, tc.arg)
			}
			cmd.Dir = workDir
			cmd.Env = append(os.Environ(), "PATH="+stubDir+":"+os.Getenv("PATH"))

			out, runErr := cmd.CombinedOutput()
			gotCode := exitCodeOf(t, runErr)
			if gotCode != tc.wantCode {
				t.Fatalf("update_script %q exit code = %d, want %d\noutput:\n%s", tc.arg, gotCode, tc.wantCode, out)
			}
		})
	}
}

// TestCCUAddonUpdateScriptRefuses32Bit locks that the add-on, which ships
// only 64-bit binaries, refuses a 32-bit system with exit 1 on a platform
// identifier that would otherwise install.
func TestCCUAddonUpdateScriptRefuses32Bit(t *testing.T) {
	t.Parallel()

	scriptPath, err := filepath.Abs("../../packaging/ccu-addon/ccu/update_script")
	if err != nil {
		t.Fatalf("resolve update_script path: %v", err)
	}
	stubDir := writeUpdateScriptStubs(t)
	writeExecutable(t, filepath.Join(stubDir, "uname"), updateScriptUname32BitStub)
	workDir := writeUpdateScriptFixtures(t)

	cmd := exec.Command("sh", scriptPath, "HM-RASPBERRYMATIC")
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "PATH="+stubDir+":"+os.Getenv("PATH"))
	out, runErr := cmd.CombinedOutput()
	if got := exitCodeOf(t, runErr); got != 1 {
		t.Fatalf("update_script on armv7l exit code = %d, want 1\noutput:\n%s", got, out)
	}
	if !strings.Contains(string(out), "Unsupported architecture: armv7l") {
		t.Fatalf("update_script on armv7l did not name the architecture\noutput:\n%s", out)
	}
}

// exitCodeOf extracts the process exit code from the error returned by
// exec.Cmd.CombinedOutput/Run — nil means exit 0, an *exec.ExitError
// carries any other code, and any other error type fails the calling test
// (a launch failure, not an exit-code mismatch).
func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("running update_script: %v", err)
	}
	return exitErr.ExitCode()
}

// writeUpdateScriptStubs materializes no-op replacements for every external
// command update_script shells out to (besides POSIX-sh builtins) into a
// fresh directory and returns its path for PATH-prepending.
func writeUpdateScriptStubs(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"mount", "lcdtool", "cp", "mkdir", "chmod", "sync"} {
		writeExecutable(t, filepath.Join(dir, name), updateScriptStub)
	}
	writeExecutable(t, filepath.Join(dir, "uname"), updateScriptUnameStub)
	return dir
}

// writeUpdateScriptFixtures materializes the relative source directories
// update_script's (stubbed) cp calls reference, so the working directory
// looks like the unpacked add-on tarball the CCU installer extracts before
// invoking this script.
func writeUpdateScriptFixtures(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, sub := range []string{"addon", "addon/assets", "rc.d", "www", "etc"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatalf("mkdir fixture %s: %v", sub, err)
		}
	}
	for _, f := range []string{
		"addon/openccu-loom.arm64",
		"addon/VERSION",
		"rc.d/openccu-loom",
		"www/placeholder",
		"etc/placeholder",
	} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte("fixture\n"), 0o644); err != nil {
			t.Fatalf("write fixture %s: %v", f, err)
		}
	}
	return dir
}

// writeExecutable writes content to path and marks it executable, failing
// the test on any error.
func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", path, err)
	}
}

// TestCCUAddonDataDirIsClosedToOthers pins the mode of the data directory: the
// database lies there, and other users of the CCU may pass through only.
func TestCCUAddonDataDirIsClosedToOthers(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../packaging/ccu-addon/ccu/update_script")
	if err != nil {
		t.Fatal(err)
	}
	var modes []string
	for line := range strings.Lines(string(raw)) {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "chmod" && f[2] == "${ADDON_DIR}/var" {
			modes = append(modes, f[1])
		}
	}
	if len(modes) != 1 || modes[0] != "711" {
		t.Errorf("modes set on the data directory: %v, want 711 once", modes)
	}
}
