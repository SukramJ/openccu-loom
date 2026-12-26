// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package thirdparty

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const repoRoot = "../.."

// page is the checked-in file, cut at its three headings.
type page struct{ goPart, npmPart, unusedPart string }

func cut(t *testing.T, text string) page {
	t.Helper()
	_, rest, a := strings.Cut(text, "\n"+goHeading+"\n\n")
	goPart, rest, b := strings.Cut(rest, "\n"+npmHeading+"\n\n")
	npmPart, unused, c := strings.Cut(rest, "\n"+unusedHeading+"\n\n")
	if !a || !b || !c {
		t.Fatalf("%s: a heading is missing", File)
	}
	return page{goPart, npmPart, unused}
}

func readPage(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, File))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

var componentLine = regexp.MustCompile(`(?m)^#{8} (.+)\nSource: +(.+)$`)

// goProblems compares the Go half with what the program finds now, by
// component first and then byte by byte.
func goProblems(part string, now []Component) (problems []string) {
	matches := componentLine.FindAllStringSubmatch(part, -1)
	listed, found := make([]string, 0, len(matches)), make([]string, 0, len(now))
	for _, m := range matches {
		listed = append(listed, m[1])
	}
	for _, c := range now {
		found = append(found, c.Name+" "+c.Version)
	}
	problems = diff(listed, found)
	if len(problems) > 0 {
		return problems
	}
	var b bytes.Buffer
	if err := renderSection(&b, goHeading, now); err != nil {
		return []string{err.Error()}
	}
	if strings.TrimSpace(strings.TrimPrefix(b.String(), goHeading)) != strings.TrimSpace(part) {
		return []string{"the texts of the Go modules are not those of the modules"}
	}
	return nil
}

// npmProblems compares the npm half with the lock file. Which of the packages
// the bundle holds is the bundler's answer, and there is no bundler here: every
// package the lock file installs for the web interface has to stand in one of
// the two lists, so a new, a gone or an updated one is found, and the version
// names its text. The spa job of the pipeline, which has the packages, writes
// the file again and compares it whole.
func npmProblems(p page, lock map[string]lockedPackage) (problems []string) {
	locked := make([]string, 0, len(lock))
	var listed []string
	for _, m := range componentLine.FindAllStringSubmatch(p.npmPart, -1) {
		listed = append(listed, m[1]+" "+m[2])
	}
	bundled := len(listed)
	for line := range strings.Lines(p.unusedPart) {
		name, version, _ := strings.Cut(strings.TrimSpace(line), " ")
		if name == "" {
			continue
		}
		entry := name + " " + version
		for path, l := range lock {
			if packageName(path) == name && l.Version == version {
				entry = strings.Join([]string{name, version, l.Resolved}, " ")
				break
			}
		}
		listed = append(listed, entry)
	}
	for path, l := range lock {
		locked = append(locked, packageName(path)+" "+l.Version+" "+l.Resolved)
		if l.Dev && !slices.Contains(listed[:bundled], packageName(path)+" "+l.Version+" "+l.Resolved) {
			problems = append(problems, packageName(path)+" "+l.Version+" is not listed as in the bundle")
		}
	}
	return append(problems, diff(listed, locked)...)
}

func diff(listed, found []string) (problems []string) {
	for _, f := range found {
		if !slices.Contains(listed, f) {
			problems = append(problems, f+" is missing")
		}
	}
	for _, l := range listed {
		if !slices.Contains(found, l) {
			problems = append(problems, l+" is not used")
		}
	}
	return problems
}

const renew = "run `make third-party-licenses` (needs `npm ci` in assets/ui)"

func TestFileMatchesTheModules(t *testing.T) {
	t.Parallel()
	now, err := GoComponents(context.Background(), repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	text := readPage(t)
	for _, p := range goProblems(cut(t, text).goPart, now) {
		t.Errorf("%s: %s; %s", File, p, renew)
	}

	first := now[1]
	line := componentMark + first.Name + " " + first.Version
	for name, plant := range map[string]struct{ text, want string }{
		"a missing module": {strings.Replace(text, line, "gone", 1), first.Name + " " + first.Version + " is missing"},
		"another version":  {strings.Replace(text, line, componentMark+first.Name+" v0.0.0", 1), first.Name + " v0.0.0 is not used"},
		"one too many":     {strings.Replace(text, line, componentMark+"x.org/y v1.0.0\nSource:  z\n\n"+line, 1), "x.org/y v1.0.0 is not used"},
		"another text":     {strings.Replace(text, "Permission is hereby granted", "Permission is granted", 1), "the texts of the Go modules are not those of the modules"},
	} {
		if got := goProblems(cut(t, plant.text).goPart, now); !slices.Contains(got, plant.want) {
			t.Errorf("%s: found %q, want %q", name, got, plant.want)
		}
	}
}

func TestFileMatchesThePackageLock(t *testing.T) {
	t.Parallel()
	lock, err := readLock(repoRoot)
	if err != nil {
		t.Fatal(err)
	}
	text := readPage(t)
	for _, p := range npmProblems(cut(t, text), lock) {
		t.Errorf("%s: %s; %s", File, p, renew)
	}

	clsx, svelte := lock["node_modules/clsx"], lock["node_modules/svelte"]
	for name, plant := range map[string]struct{ text, want string }{
		"a missing package": {strings.Replace(text, componentMark+"clsx ", "gone ", 1), "clsx " + clsx.Version + " " + clsx.Resolved + " is missing"},
		"another version":   {strings.Replace(text, componentMark+"clsx "+clsx.Version, componentMark+"clsx 0.0.0", 1), "clsx 0.0.0 " + clsx.Resolved + " is not used"},
		"one too many":      {text + "left-pad 1.0.0\n", "left-pad 1.0.0 is not used"},
		"a runtime unnamed": {strings.Replace(text, componentMark+"svelte ", "gone ", 1), "svelte " + svelte.Version + " is not listed as in the bundle"},
	} {
		if got := npmProblems(cut(t, plant.text), lock); !slices.Contains(got, plant.want) {
			t.Errorf("%s: found %q, want %q", name, got, plant.want)
		}
	}
}

// TestTargetsAreTheReleaseBuilds holds Targets to the release configuration,
// and the source builds to its binaries. A build tag would change what is
// linked; none is in use.
func TestTargetsAreTheReleaseBuilds(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join(repoRoot, ".goreleaser.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Builds []struct {
			Main   string   `yaml:"main"`
			GOOS   []string `yaml:"goos"`
			GOARCH []string `yaml:"goarch"`
		} `yaml:"builds"`
	}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	var built []string
	for _, b := range cfg.Builds {
		for _, o := range b.GOOS {
			for _, a := range b.GOARCH {
				built = append(built, b.Main+" "+o+"/"+a)
			}
		}
	}
	targets := make([]string, 0, len(Targets))
	for _, target := range Targets {
		targets = append(targets, target.Main+" "+target.OS+"/"+target.Arch)
	}
	for _, p := range diff(targets, built) {
		t.Errorf("Targets against .goreleaser.yaml: %s", p)
	}

	command := regexp.MustCompile(`\./cmd/[\w-]+`)
	for _, name := range []string{".goreleaser.yaml", "Dockerfile", "script/build_ccu_addon.sh"} {
		text, err := os.ReadFile(filepath.Join(repoRoot, name))
		if err != nil {
			t.Fatal(err)
		}
		if regexp.MustCompile(`(?m)\s-tags\b|^\s*tags:`).Match(text) {
			t.Errorf("%s builds with tags: Targets has to know them", name)
		}
		for _, c := range command.FindAllString(string(text), -1) {
			if !slices.ContainsFunc(Targets, func(target Target) bool { return target.Main == c }) {
				t.Errorf("%s builds %s, which is not in Targets", name, c)
			}
		}
	}
}

func TestCollect(t *testing.T) {
	t.Parallel()
	const (
		mit = "Permission is hereby granted, free of charge, to any person obtaining a copy\nof this software and associated documentation files"
		gpl = "GNU Lesser General\nPublic License"
	)
	cases := []struct {
		name  string
		files map[string]string
		used  []string
		texts []string
		err   string
	}{
		{"no text", map[string]string{"a.go": "x"}, nil, nil, "no licence text"},
		{"unknown licence", map[string]string{"LICENSE": "be nice"}, nil, nil, "of no known licence"},
		{"notice alone", map[string]string{"NOTICE": mit}, nil, nil, "of no known licence"},
		{"copyleft", map[string]string{"LICENSE": gpl}, nil, nil, "is not shipped"},
		{"copyleft in a used directory", map[string]string{"LICENSE": mit, "in/COPYING": gpl}, []string{"in/deep"}, nil, "is not shipped"},
		{"copyleft in an unused one", map[string]string{"LICENSE": mit, "testdata/COPYING": gpl}, []string{"in/deep"}, []string{"LICENSE"}, ""},
		{"all kinds", map[string]string{
			"license.md": mit, "PATENTS": "p", "NOTICE": "n", "license.go": "x", "licenses/LICENSE-b.txt": "b", "in/LICENCE": "i",
		}, []string{"in/deep"}, []string{"NOTICE", "PATENTS", "in/LICENCE", "license.md", "licenses/LICENSE-b.txt"}, ""},
		{"texts a notice points at", map[string]string{
			"LICENSE": mit, "NOTICE": "see licenses/MIT.txt and [b](./licenses/npm/b.txt), not https://x.org/licenses/c.txt",
			"licenses/MIT.txt": "m", "licenses/npm/b.txt": "b", "licenses/build.go": "x",
		}, nil, []string{"LICENSE", "NOTICE", "licenses/MIT.txt", "licenses/npm/b.txt"}, ""},
		{"a text that is not there", map[string]string{"LICENSE": mit, "NOTICE": "see (licenses/MIT.txt)"}, nil, nil, "points at licenses/MIT.txt"},
		{"copyleft in the licenses directory", map[string]string{"LICENSE": mit, "licenses/npm/c.txt": gpl}, nil, nil, "is not shipped"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, u := range c.used {
				if err := os.MkdirAll(filepath.Join(dir, u), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for f, body := range c.files {
				if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(f)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			texts, _, err := collect("lib", dir, c.used)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) || !strings.Contains(err.Error(), "lib") {
					t.Fatalf("error %v, want one that names lib and says %q", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, text := range texts {
				got = append(got, text.Path)
				if text.Body != c.files[text.Path] {
					t.Errorf("%s is changed", text.Path)
				}
			}
			if !slices.Equal(got, c.texts) {
				t.Errorf("texts %q, want %q", got, c.texts)
			}
		})
	}
}
