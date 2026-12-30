// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestWorkflowsAreReadOnlyAndPinned pins two rules for every workflow: it
// starts with read rights, a job that writes says so itself, and every action
// from outside the owner's repositories is named by commit, so that a moved tag
// changes nothing here.
func TestWorkflowsAreReadOnlyAndPinned(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("../../.github/workflows/*.yml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no workflows found (%v)", err)
	}
	uses := regexp.MustCompile(`(?m)^\s*(?:-\s+)?uses:\s*(\S+)`)
	for _, file := range files {
		raw, err := os.ReadFile(file) //nolint:gosec // a path below the repository
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(file)
		var wf struct {
			Permissions map[string]string `yaml:"permissions"`
		}
		if err := yaml.Unmarshal(raw, &wf); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(wf.Permissions) == 0 || hasWrite(wf.Permissions) {
			t.Errorf("%s: default permissions %v, want read rights only and write rights per job", name, wf.Permissions)
		}
		for _, m := range uses.FindAllStringSubmatch(string(raw), -1) {
			if !strings.HasPrefix(m[1], "SukramJ/") && !commitPinnedAction.MatchString(m[1]) {
				t.Errorf("%s: %s is not named by commit", name, m[1])
			}
		}
	}
}

// TestDependabotMergesOnlyKnownSmallUpdates pins the condition of the automatic
// merge: a type that is known to be minor or patch, and neither an action nor a
// base image.
func TestDependabotMergesOnlyKnownSmallUpdates(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../.github/workflows/dependabot-auto-merge.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		Jobs map[string]struct {
			If    string `yaml:"if"`
			Steps []struct {
				If  string `yaml:"if"`
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	merges := 0
	for _, job := range wf.Jobs {
		if !strings.Contains(job.If, "github.event.pull_request.user.login == 'dependabot[bot]'") {
			t.Errorf("the job does not check the author of the pull request: %q", job.If)
		}
		for _, step := range job.Steps {
			if !strings.Contains(step.Run, "gh pr merge") {
				continue
			}
			merges++
			for _, want := range []string{
				"(steps.meta.outputs.update-type == 'version-update:semver-minor' ||",
				"steps.meta.outputs.update-type == 'version-update:semver-patch') &&",
				"steps.meta.outputs.package-ecosystem != 'github_actions' &&",
				"steps.meta.outputs.package-ecosystem != 'docker' &&",
			} {
				if !strings.Contains(step.If, want) {
					t.Errorf("the merge condition lacks %q: %s", want, step.If)
				}
			}
			if strings.Contains(step.If, "semver-major") {
				t.Errorf("the merge condition names what it refuses, so an unknown type passes: %s", step.If)
			}
		}
	}
	if merges != 1 {
		t.Fatalf("%d merge steps, want 1", merges)
	}
}

// TestBaseImagesArePinnedAndWatched pins that every image a container here is
// built on is named by digest, in a file Dependabot reads: a digest nobody
// raises would miss every security update.
func TestBaseImagesArePinnedAndWatched(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../.github/dependabot.yml")
	if err != nil {
		t.Fatal(err)
	}
	var bot struct {
		Updates []struct {
			Ecosystem   string   `yaml:"package-ecosystem"`
			Directories []string `yaml:"directories"`
		} `yaml:"updates"`
	}
	if err := yaml.Unmarshal(raw, &bot); err != nil {
		t.Fatal(err)
	}
	watched := map[string]bool{}
	for _, u := range bot.Updates {
		if u.Ecosystem == "docker" {
			for _, d := range u.Directories {
				watched[filepath.Clean("../../"+d)] = true
			}
		}
	}
	files := []string{"../../Dockerfile", "../../Dockerfile.goreleaser"}
	addons, err := filepath.Glob("../../packaging/ha-addon/*/Dockerfile")
	if err != nil || len(addons) == 0 {
		t.Fatalf("no add-on Dockerfiles found (%v)", err)
	}
	from := regexp.MustCompile(`(?m)^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)
	for _, file := range append(files, addons...) {
		raw, err := os.ReadFile(file) //nolint:gosec // a path below the repository
		if err != nil {
			t.Fatal(err)
		}
		if !watched[filepath.Clean(filepath.Dir(file))] {
			t.Errorf("Dependabot does not watch the base images of %s", file)
		}
		stages := map[string]bool{}
		for _, m := range from.FindAllStringSubmatch(string(raw), -1) {
			// The add-ons copy the daemon out of the release image of their own
			// version, which the release has just built.
			own := m[1] == "${OPENCCU_LOOM_IMAGE}:${BUILD_VERSION}"
			if !own && !stages[m[1]] && !pinnedImage.MatchString(m[1]) {
				t.Errorf("%s: base image %s has no digest", file, m[1])
			}
			stages[m[2]] = m[2] != ""
		}
	}
}
