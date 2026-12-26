// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package thirdparty

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Target is one binary of a release.
type Target struct{ Main, OS, Arch string }

// Targets are the binaries of the archives, the images and the add-ons. None
// is built with tags. TestTargetsAreTheReleaseBuilds holds the list to the
// release configuration.
var Targets = []Target{
	{"./cmd/hmcli", "linux", "amd64"},
	{"./cmd/openccu-loom", "linux", "amd64"},
	{"./cmd/openccu-loom", "linux", "arm64"},
	{"./cmd/openccu-loom-remote", "linux", "amd64"},
}

const (
	mainModule = "github.com/SukramJ/openccu-loom"
	goName     = "Go standard library and runtime"
)

type listedPackage struct {
	ImportPath string
	Dir        string
	Standard   bool
	EmbedFiles []string
	Module     *struct {
		Path, Version, Dir string
		Replace            *struct{ Path string }
	}
}

var goVersion = regexp.MustCompile(`(?m)^go (\d+\.\d+(?:\.\d+)?)$`)

// GoComponents are the modules linked into the targets and the standard
// library, in the version go.mod names.
func GoComponents(ctx context.Context, root string) ([]Component, error) {
	mod, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // the repository's own go.mod
	if err != nil {
		return nil, err
	}
	version := goVersion.FindSubmatch(mod)
	if version == nil {
		return nil, errors.New("go.mod names no go version")
	}
	// Pinned: another toolchain on the host links another standard library.
	toolchain := "GOTOOLCHAIN=go" + string(version[1])
	goroot, err := runGo(ctx, root, []string{toolchain}, "env", "GOROOT")
	if err != nil {
		return nil, err
	}

	type module struct {
		version, dir string
		used         []string
	}
	modules := map[string]*module{goName: {version: "go" + string(version[1]), dir: strings.TrimSpace(string(goroot))}}
	for _, t := range Targets {
		out, err := runGo(ctx, root, []string{toolchain, "CGO_ENABLED=0", "GOOS=" + t.OS, "GOARCH=" + t.Arch, "GOFLAGS=-mod=readonly"},
			"list", "-deps", "-json=ImportPath,Dir,Standard,EmbedFiles,Module", t.Main)
		if err != nil {
			return nil, err
		}
		for dec := json.NewDecoder(bytes.NewReader(out)); ; {
			var p listedPackage
			if err := dec.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("go list: %w", err)
			}
			if p.ImportPath == "unsafe" {
				continue
			}
			name := goName
			if !p.Standard {
				if p.Module == nil {
					return nil, fmt.Errorf("%s belongs to no module", p.ImportPath)
				}
				if p.Module.Path == mainModule {
					continue
				}
				if p.Module.Replace != nil {
					return nil, fmt.Errorf("%s is replaced: its source is not the one its version names", p.Module.Path)
				}
				name = p.Module.Path
				if modules[name] == nil {
					modules[name] = &module{version: p.Module.Version, dir: p.Module.Dir}
				}
			}
			m := modules[name]
			dir, err := filepath.Rel(m.dir, p.Dir)
			if err != nil {
				return nil, err
			}
			m.used = append(m.used, dir)
			for _, f := range p.EmbedFiles {
				m.used = append(m.used, filepath.Dir(filepath.Join(dir, f)))
			}
		}
	}

	var out []Component
	for name, m := range modules {
		texts, license, err := collect(name, m.dir, m.used)
		if err != nil {
			return nil, err
		}
		source := "https://pkg.go.dev/" + name + "@" + m.version
		if name == goName {
			source = "https://go.dev/dl/" + m.version + ".src.tar.gz"
		}
		out = append(out, Component{Name: name, Version: m.version, Source: source, License: license, Texts: texts})
	}
	slices.SortFunc(out, func(a, b Component) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func runGo(ctx context.Context, root string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // the arguments are this file's
	cmd.Dir = root
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, stderr.Bytes())
	}
	return out, nil
}
