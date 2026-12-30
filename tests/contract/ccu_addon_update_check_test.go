// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCCUAddonUpdateCheckVerifiesTheServer pins that the add-on page's version
// check asks GitHub with certificate verification.
func TestCCUAddonUpdateCheckVerifiesTheServer(t *testing.T) {
	t.Parallel()
	if strings.Contains(readAddonFile(t, "packaging/ccu-addon/ccu/www/update-check.cgi"), "no-check-certificate") {
		t.Error("update-check.cgi asks for the latest version without checking the server's certificate")
	}
}

// TestCCUAddonUpdateCheckAnswersOnlyAVersion runs the CGI with a wget of its
// own: the CCU's add-on page puts the answer into its markup, so everything
// that is not a version number has to come out as N/A.
func TestCCUAddonUpdateCheckAnswersOnlyAVersion(t *testing.T) {
	t.Parallel()
	tclsh, err := exec.LookPath("tclsh")
	if err != nil {
		t.Skip("tclsh is not installed")
	}
	cgi, err := filepath.Abs(filepath.Join("..", "..", "packaging", "ccu-addon", "ccu", "www", "update-check.cgi"))
	if err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string]string{
		"v0.129.0":        "0.129.0",
		"v0.129.0-beta.1": "0.129.0-beta.1",
		"<b>1.2.3</b>":    "N/A",
		"v1.2.3<b>":       "N/A",
		"latest":          "N/A",
	} {
		dir := t.TempDir()
		stub := "#!/bin/sh\ncat <<'END'\n{\"tag_name\": \"" + tag + "\"}\nEND\n"
		if err := os.WriteFile(filepath.Join(dir, "wget"), []byte(stub), 0o700); err != nil { //nolint:gosec // the stub has to be executable
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), tclsh, cgi)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "QUERY_STRING=cmd=check_version", "OPENCCU_LOOM_UPDATE_CACHE=" + filepath.Join(dir, "latest")}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: run the CGI: %v", tag, err)
		}
		_, body, _ := strings.Cut(string(out), "\r\n\r\n")
		if got := strings.TrimSpace(body); got != want {
			t.Errorf("tag %q: answer %q, want %q", tag, got, want)
		}
	}
}

// TestCCUAddonUpdateCheckKeepsItsAnswer pins that the version check, which
// needs no login, asks GitHub once and answers the next requests from the kept
// answer, a failed one included, and that a request has a time limit.
func TestCCUAddonUpdateCheckKeepsItsAnswer(t *testing.T) {
	t.Parallel()
	tclsh, err := exec.LookPath("tclsh")
	if err != nil {
		t.Skip("tclsh is not installed")
	}
	cgi, err := filepath.Abs(filepath.Join("..", "..", "packaging", "ccu-addon", "ccu", "www", "update-check.cgi"))
	if err != nil {
		t.Fatal(err)
	}
	for tag, want := range map[string]string{"v0.129.0": "0.129.0", "broken": "N/A"} {
		dir := t.TempDir()
		calls := filepath.Join(dir, "calls")
		stub := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\necho '{\"tag_name\": \"" + tag + "\"}'\n"
		if err := os.WriteFile(filepath.Join(dir, "wget"), []byte(stub), 0o700); err != nil { //nolint:gosec // the stub has to be executable
			t.Fatal(err)
		}
		for range 3 {
			cmd := exec.CommandContext(t.Context(), tclsh, cgi)
			cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "QUERY_STRING=cmd=check_version", "OPENCCU_LOOM_UPDATE_CACHE=" + filepath.Join(dir, "latest")}
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: run the CGI: %v", tag, err)
			}
			if _, body, _ := strings.Cut(string(out), "\r\n\r\n"); strings.TrimSpace(body) != want {
				t.Errorf("tag %q: answer %q, want %q", tag, strings.TrimSpace(body), want)
			}
		}
		asked, err := os.ReadFile(calls)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(asked), "\n"); n != 1 {
			t.Errorf("tag %q: GitHub was asked %d times for three requests, want once", tag, n)
		}
		if !strings.Contains(string(asked), "-T 10") {
			t.Errorf("tag %q: wget ran without a time limit: %s", tag, asked)
		}
	}
}
