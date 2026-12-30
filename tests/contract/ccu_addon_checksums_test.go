// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestCCUAddonCarriesChecksumsWhereTheInstallerLooks builds the add-on archive
// and checks it as the CCU's installer does: `sha256sum -c` on every *.sha256
// at the top level, run from there. It passes on the archive as built and fails
// once a binary is damaged.
func TestCCUAddonCarriesChecksumsWhereTheInstallerLooks(t *testing.T) {
	t.Parallel()
	check := []string{"sha256sum", "-c"}
	if _, err := exec.LookPath("sha256sum"); err != nil {
		if _, err := exec.LookPath("shasum"); err != nil {
			t.Skip("neither sha256sum nor shasum is installed")
		}
		check = []string{"shasum", "-a", "256", "-c"}
	}
	script, err := filepath.Abs("../../script/build_ccu_addon.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "daemon")
	if err := os.WriteFile(bin, []byte("binary"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.CommandContext(t.Context(), "bash", script, "0.0.0")
	build.Env = append(os.Environ(), "OUT="+dir, "BIN_AMD64="+bin, "BIN_ARM64="+bin)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the add-on: %v\n%s", err, out)
	}
	unpacked := filepath.Join(dir, "unpacked")
	if err := os.Mkdir(unpacked, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.CommandContext(t.Context(), "tar", "-C", unpacked, "-xzf", filepath.Join(dir, "openccu-loom-ccu-0.0.0.tar.gz")).CombinedOutput(); err != nil {
		t.Fatalf("unpack: %v\n%s", err, out)
	}
	sums, err := filepath.Glob(filepath.Join(unpacked, "*.sha256"))
	if err != nil || len(sums) == 0 {
		t.Fatalf("no *.sha256 at the top level of the archive (%v)", err)
	}
	verify := func() error {
		for _, sum := range sums {
			cmd := exec.CommandContext(t.Context(), check[0], append(check[1:], filepath.Base(sum))...) //nolint:gosec // fixed commands
			cmd.Dir = unpacked
			if err := cmd.Run(); err != nil {
				return err
			}
		}
		return nil
	}
	if err := verify(); err != nil {
		t.Fatalf("the archive as built fails its own check: %v", err)
	}
	for _, name := range []string{"openccu-loom.amd64", "openccu-loom.arm64"} {
		path := filepath.Join(unpacked, "addon", name)
		if err := os.WriteFile(path, []byte("binarX"), 0o600); err != nil {
			t.Fatal(err)
		}
		if verify() == nil {
			t.Errorf("a damaged %s passes the check", name)
		}
		if err := os.WriteFile(path, []byte("binary"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
