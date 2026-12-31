// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type releaseWorkflow struct {
	Permissions map[string]string     `yaml:"permissions"`
	Env         map[string]string     `yaml:"env"`
	Jobs        map[string]releaseJob `yaml:"jobs"`
}

type releaseJob struct {
	Environment string            `yaml:"environment"`
	Permissions map[string]string `yaml:"permissions"`
	Steps       []releaseStep     `yaml:"steps"`
}

type releaseStep struct {
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

var (
	commitPinnedAction = regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40}$`)
	makeCall           = regexp.MustCompile(`(?m)\bmake\s+([a-z][a-z0-9-]*)`)
	fetchedTool        = regexp.MustCompile(`(?:\bgo|\$\(GO\))\s+(?:run|install)\s+\S+@|\bnpx\s|\bnpm\s+(?:exec|x|install)\b|\b(?:curl|wget)\b`)
	makeVariable       = regexp.MustCompile(`\$\(([A-Z_]+)\)`)
	toolVersion        = regexp.MustCompile(`(?:run|install)\s+[\w./-]+@(\S+)`)
	exactVersion       = regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	pinnedImage        = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
)

// releaseStepWith names the action inputs that keep a floating tool or a cache
// out of a release, per action: the input has to be set to the value.
var releaseStepWith = map[string]map[string]string{
	"actions/checkout":           {"persist-credentials": "false"},
	"actions/setup-go":           {"cache": "false"},
	"actions/setup-node":         {"package-manager-cache": "false", "cache": ""},
	"docker/setup-buildx-action": {"cache-binary": "false"},
	"aquasecurity/trivy-action":  {"cache": "false"},
}

// TestReleaseWorkflowPublishesFromPinnedTools pins what may run in a release.
// The job with write rights builds and publishes what users install, so a tool
// that floats on the newest release, or a cache another workflow wrote, would
// reach every installation with nobody having looked at it. That job therefore
// runs no tool fetched by hand, the versions of the tools it gets from actions
// are fixed, and no job restores a cache. The SPA is built with its locked npm
// tree in a job of its own; the base images of the containers are not covered.
func TestReleaseWorkflowPublishesFromPinnedTools(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatalf("read workflow: %v", err)
	}
	var wf releaseWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatalf("parse workflow: %v", err)
	}
	makefile, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	if len(wf.Permissions) == 0 || hasWrite(wf.Permissions) {
		t.Errorf("the workflow's default permissions are %v, want read rights only", wf.Permissions)
	}
	env := func(s string) string {
		for k, v := range wf.Env {
			s = strings.ReplaceAll(s, "${{ env."+k+" }}", v)
		}
		return s
	}

	var writers []string
	for name, job := range wf.Jobs {
		writes := hasWrite(job.Permissions)
		if writes {
			writers = append(writers, name)
		}
		for _, step := range job.Steps {
			scripts := []string{step.Run}
			for _, m := range makeCall.FindAllStringSubmatch(step.Run, -1) {
				recipe := makeRecipe(string(makefile), m[1])
				if recipe == "" {
					t.Errorf("job %s calls make %s, which the Makefile does not define", name, m[1])
				}
				scripts = append(scripts, recipe)
			}
			script := strings.Join(scripts, "\n")
			for _, m := range toolVersion.FindAllStringSubmatch(expandMake(string(makefile), script), -1) {
				if !exactVersion.MatchString(m[1]) {
					t.Errorf("job %s fetches a tool at %q, want an exact version:\n%s", name, m[1], script)
				}
			}
			if writes && fetchedTool.MatchString(script) {
				t.Errorf("job %s has write rights and runs a tool it fetches:\n%s", name, script)
			}
			if step.Uses == "" {
				continue
			}
			if !commitPinnedAction.MatchString(step.Uses) {
				t.Errorf("job %s uses %q, want a commit hash", name, step.Uses)
			}
			action, _, _ := strings.Cut(step.Uses, "@")
			for input, want := range releaseStepWith[action] {
				if got := step.With[input]; got != want {
					t.Errorf("job %s: %s has %s=%q, want %q", name, action, input, got, want)
				}
			}
			switch action {
			case "actions/cache", "actions/cache/restore", "docker/setup-qemu-action":
				t.Errorf("job %s uses %s: no caches, and QEMU runs a floating image with full rights", name, action)
			case "goreleaser/goreleaser-action":
				if v := env(step.With["version"]); !exactVersion.MatchString(v) {
					t.Errorf("goreleaser version %q, want an exact one", v)
				}
			case "aquasecurity/trivy-action":
				if v := env(step.With["version"]); writes || !exactVersion.MatchString(v) {
					t.Errorf("Trivy version %q in job %s, want an exact one in a job without write rights", v, name)
				}
			case "docker/setup-buildx-action":
				if o := env(step.With["driver-opts"]); !pinnedImage.MatchString(o) {
					t.Errorf("BuildKit image %q, want one with a digest", o)
				}
			}
		}
	}
	if !slices.Equal(writers, []string{"goreleaser"}) {
		t.Errorf("jobs with write rights = %v, want only goreleaser", writers)
	}
}

// TestEditorSigningKeyStaysInItsJob pins where the release may read the private
// key of the editor signature: in the one step that signs, in a job that is
// bound to the protected environment, cannot write and runs no npm; and that
// the job that publishes checks the signature first.
func TestEditorSigningKeyStaysInItsJob(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	var wf releaseWorkflow
	if err := yaml.Unmarshal(raw, &wf); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "secrets.EDITOR_SIGNING_KEY"); n != 1 {
		t.Errorf("the signing key is read %d times, want once", n)
	}
	for name, job := range wf.Jobs {
		if (job.Environment == "editor-signing") != (name == "sign-editor") {
			t.Errorf("job %s has the environment %q; only sign-editor may use editor-signing, and must", name, job.Environment)
		}
	}
	job := wf.Jobs["sign-editor"]
	if hasWrite(job.Permissions) || len(job.Permissions) == 0 {
		t.Errorf("sign-editor has the permissions %v, want read rights only", job.Permissions)
	}
	signs := 0
	for _, step := range job.Steps {
		if step.Env["EDITOR_SIGNING_KEY"] != "" {
			signs++
		}
		if step.Run != "" && step.Run != `go run ./script/editor_signature.go sign "$RUNNER_TEMP/spa/component"` {
			t.Errorf("sign-editor runs %q beside the signing script", step.Run)
		}
		if strings.HasPrefix(step.Uses, "actions/setup-node@") {
			t.Error("sign-editor sets up Node")
		}
	}
	if signs != 1 {
		t.Errorf("%d steps of sign-editor have the key, want one", signs)
	}
	checked := false
	for _, step := range wf.Jobs["goreleaser"].Steps {
		if strings.Contains(step.Run, "editor_signature.go verify internal/north/ui/spa_dist/component") {
			checked = true
		}
		if strings.HasPrefix(step.Uses, "goreleaser/goreleaser-action@") && !checked {
			t.Error("goreleaser builds before the editor signature is checked")
		}
	}
	if !checked {
		t.Error("the release does not check the editor signature")
	}
}

func hasWrite(permissions map[string]string) bool {
	for _, level := range permissions {
		if level != "read" && level != "none" {
			return true
		}
	}
	return false
}

// expandMake replaces the variables in s that the Makefile assigns with `:=`.
// One that the environment can override (`?=`) stays as it is, so it does not
// count as a fixed version.
func expandMake(makefile, s string) string {
	return makeVariable.ReplaceAllStringFunc(s, func(ref string) string {
		name := makeVariable.FindStringSubmatch(ref)[1]
		if m := regexp.MustCompile(`(?m)^` + name + `\s*:=\s*(\S+)\s*$`).FindStringSubmatch(makefile); m != nil {
			return m[1]
		}
		return ref
	})
}

// makeRecipe returns the recipe lines of target, or "" when it has none.
func makeRecipe(makefile, target string) string {
	_, rest, ok := strings.Cut(makefile, "\n"+target+":")
	if !ok {
		return ""
	}
	var recipe []string
	for _, line := range strings.Split(rest, "\n")[1:] {
		if !strings.HasPrefix(line, "\t") {
			break
		}
		recipe = append(recipe, line)
	}
	return strings.Join(recipe, "\n")
}
