// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/openccu-loom/script/thirdparty"
)

// packageLicences is what every package holds: three files and the directory
// of the licence texts.
var packageLicences = []string{"LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.md", "licenses"}

// TestEveryReleaseArchiveHoldsTheLicences reads the archives and the image
// contexts of the release configuration.
func TestEveryReleaseArchiveHoldsTheLicences(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Archives []struct {
			ID    string   `yaml:"id"`
			Files []string `yaml:"files"`
		} `yaml:"archives"`
		Dockers []struct {
			ID         string   `yaml:"id"`
			ExtraFiles []string `yaml:"extra_files"`
		} `yaml:"dockers"`
	}
	raw, err := os.ReadFile("../../.goreleaser.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Archives) == 0 || len(cfg.Dockers) == 0 {
		t.Fatal(".goreleaser.yaml: no archives or no images found")
	}
	for _, want := range packageLicences {
		inArchive := want
		if want == "licenses" {
			inArchive = "licenses/*"
		}
		for _, a := range cfg.Archives {
			if !slices.Contains(a.Files, inArchive) {
				t.Errorf(".goreleaser.yaml: archive %s does not hold %s", a.ID, inArchive)
			}
		}
		for _, d := range cfg.Dockers {
			if !slices.Contains(d.ExtraFiles, want) {
				t.Errorf(".goreleaser.yaml: the context of image %s does not hold %s", d.ID, want)
			}
		}
	}
}

// TestEveryImageHoldsTheLicences reads every Dockerfile of the tree. Only the
// last stage counts: what an earlier one copies is not in the image.
func TestEveryImageHoldsTheLicences(t *testing.T) {
	t.Parallel()
	out, err := exec.Command("git", "-C", "../..", "ls-files", "*Dockerfile*").Output()
	if err != nil {
		t.Fatal(err)
	}
	files := strings.Fields(string(out))
	if len(files) < 4 {
		t.Fatalf("found %d Dockerfiles, want the four known ones at least", len(files))
	}
	for _, name := range files {
		raw, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		held := imageLicences(string(raw))
		for _, want := range packageLicences {
			if !slices.Contains(held, want) {
				t.Errorf("%s: the image does not hold %s", name, want)
			}
		}
	}
}

// imageLicences are the entries of packageLicences the last stage of a
// Dockerfile copies to a place of the same name. A copied directory loses its
// name, so the target of licenses has to repeat it.
func imageLicences(dockerfile string) (held []string) {
	for line := range strings.Lines(dockerfile) {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == "FROM" {
			held = nil
		}
		if f[0] != "COPY" {
			continue
		}
		args := slices.DeleteFunc(f[1:], func(a string) bool { return strings.HasPrefix(a, "--") })
		if len(args) < 2 {
			continue
		}
		target := args[len(args)-1]
		for _, src := range args[:len(args)-1] {
			base := path.Base(src)
			if !slices.Contains(packageLicences, base) || !strings.HasSuffix(target, "/") {
				continue
			}
			if (base == "licenses") == (path.Base(target) == "licenses") {
				held = append(held, base)
			}
		}
	}
	return held
}

// TestCCUAddonHoldsAndInstallsTheLicences builds the add-on bundle with
// placeholders for the binaries, unpacks it and runs its install script
// against a directory in place of /usr/local.
func TestCCUAddonHoldsAndInstallsTheLicences(t *testing.T) {
	t.Parallel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	binary := filepath.Join(tmp, "binary")
	if err := os.WriteFile(binary, []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("bash", filepath.Join(root, "script", "build_ccu_addon.sh"), "0.0.0")
	build.Env = append(os.Environ(), "OUT="+tmp, "BIN_AMD64="+binary, "BIN_ARM64="+binary)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build_ccu_addon.sh: %v\n%s", err, out)
	}
	bundle := filepath.Join(tmp, "bundle")
	if err := os.Mkdir(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("tar", "-C", bundle, "-xzf", filepath.Join(tmp, "openccu-loom-ccu-0.0.0.tar.gz")).CombinedOutput(); err != nil {
		t.Fatalf("tar: %v\n%s", err, out)
	}
	requireLicences(t, root, filepath.Join(bundle, "addon"), "the bundle")

	usrLocal := filepath.Join(tmp, "local")
	raw, err := os.ReadFile(filepath.Join(bundle, "update_script"))
	if err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(string(raw), "/usr/local", usrLocal)
	stubs := filepath.Join(tmp, "stubs")
	if err := os.Mkdir(stubs, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"mount": updateScriptStub, "sync": updateScriptStub, "uname": updateScriptUnameStub} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte(body), 0o700); err != nil { //nolint:gosec // a stub has to be executable
			t.Fatal(err)
		}
	}
	install := exec.Command("sh", "-c", script, "update_script", "CCU3")
	install.Dir = bundle
	install.Env = append(os.Environ(), "PATH="+stubs+":"+os.Getenv("PATH"))
	out, err := install.CombinedOutput()
	if code := install.ProcessState.ExitCode(); code != 10 {
		t.Fatalf("update_script ended with %d, want 10: %v\n%s", code, err, out)
	}
	requireLicences(t, root, filepath.Join(usrLocal, "addons", "openccu-loom"), "the installed add-on")
}

// requireLicences compares what dir holds with the tree, byte by byte, the
// texts of the linked modules and the bundled packages among it.
func requireLicences(t *testing.T, root, dir, what string) {
	t.Helper()
	var files []string
	for _, want := range packageLicences {
		err := filepath.WalkDir(filepath.Join(root, want), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			files = append(files, rel)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Contains(files, filepath.FromSlash(thirdparty.File)) {
		t.Errorf("the tree does not hold %s", thirdparty.File)
	}
	for _, f := range files {
		want, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Errorf("%s does not hold %s", what, f)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s holds another %s than the tree", what, f)
		}
	}
}

// TestTheLicenceOfTheCCUDataIsShipped holds the text of the licence the
// embedded CCU data is under to the one OpenCCU-Base carries. The licence asks
// for its text in every copy, and the module that brings the data only refers
// to it.
func TestTheLicenceOfTheCCUDataIsShipped(t *testing.T) {
	t.Parallel()
	const (
		file = "licenses/HMSL-2.0.txt"
		// licenses/HMSL2.txt of OpenCCU-Base at ced2a13b.
		want = "aa9639372555d45bf15b818ae303075ce0c27874a11e1276e48f120718bcb912"
	)
	text, err := os.ReadFile("../../" + file)
	if err != nil {
		t.Fatal(err)
	}
	if sum := sha256.Sum256(text); hex.EncodeToString(sum[:]) != want {
		t.Errorf("%s is not the text OpenCCU-Base carries", file)
	}
	notice, err := os.ReadFile("../../NOTICE")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(notice, []byte(file)) {
		t.Errorf("NOTICE does not name %s", file)
	}
}
