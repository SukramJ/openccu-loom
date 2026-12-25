// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package thirdparty

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const uiDir = "assets/ui"

// buildPackages are the packages the lock file counts among the tools and that
// leave code of theirs in the bundle: the runtime of Svelte, the stylesheet of
// Tailwind and the helpers of the bundler.
var buildPackages = []string{"rolldown", "svelte", "tailwindcss", "vite"}

type lockedPackage struct {
	Version  string `json:"version"`
	Resolved string `json:"resolved"`
	License  string `json:"license"`
	Dev      bool   `json:"dev"`
}

// readLock are the packages of the lock file by their path below assets/ui,
// without the tools that leave nothing in the bundle.
func readLock(root string) (map[string]lockedPackage, error) {
	raw, err := os.ReadFile(filepath.Join(root, uiDir, "package-lock.json")) //nolint:gosec // the repository's own lock file
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]lockedPackage `json:"packages"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, fmt.Errorf("package-lock.json: %w", err)
	}
	out := map[string]lockedPackage{}
	for path, p := range lock.Packages {
		if path == "" || p.Dev && !slices.Contains(buildPackages, packageName(path)) {
			continue
		}
		out[path] = p
	}
	return out, nil
}

// packageName is the name of the package at a path of the lock file.
func packageName(path string) string {
	const dir = "node_modules/"
	return path[strings.LastIndex(path, dir)+len(dir):]
}

// NPMComponents are the packages in the bundle and, by name and version only,
// those installed for the web interface that leave nothing in it.
func NPMComponents(ctx context.Context, root string) (bundled, unused []Component, err error) {
	lock, err := readLock(root)
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, "node", "--disable-warning=DEP0205", "scripts/bundle-packages.mjs")
	cmd.Dir = filepath.Join(root, uiDir)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	raw, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("bundle-packages.mjs: %w\n%s", err, stderr.Bytes())
	}
	var packages []struct{ Path, Name, Version string }
	if err := json.Unmarshal(raw, &packages); err != nil {
		return nil, nil, fmt.Errorf("bundle-packages.mjs: %w", err)
	}
	inBundle := map[string]bool{}
	for _, p := range packages {
		locked, ok := lock[p.Path]
		if !ok {
			return nil, nil, fmt.Errorf("%s is in the bundle and in the lock file only as a tool: add it to buildPackages", p.Path)
		}
		if locked.Version != p.Version {
			return nil, nil, fmt.Errorf("%s: %s is installed, the lock file has %s: run npm ci", p.Path, p.Version, locked.Version)
		}
		inBundle[p.Path] = true
		texts, license, err := collect(p.Name, filepath.Join(root, uiDir, filepath.FromSlash(p.Path)), nil)
		if err != nil {
			return nil, nil, err
		}
		if locked.License != "" && !slices.Contains(strings.Split(license, " AND "), locked.License) {
			return nil, nil, fmt.Errorf("%s: declares %s, its text is %s", p.Name, locked.License, license)
		}
		bundled = append(bundled, Component{Name: p.Name, Version: p.Version, Source: locked.Resolved, License: license, Texts: texts})
	}
	for path, p := range lock {
		if inBundle[path] {
			continue
		}
		if p.Dev {
			return nil, nil, fmt.Errorf("%s is in buildPackages and not in the bundle", path)
		}
		unused = append(unused, Component{Name: packageName(path), Version: p.Version})
	}
	return sortedOnce(bundled), sortedOnce(unused), nil
}

// sortedOnce sorts by name and version; two copies of one version are one.
func sortedOnce(c []Component) []Component {
	slices.SortFunc(c, func(a, b Component) int {
		return strings.Compare(a.Name+" "+a.Version, b.Name+" "+b.Version)
	})
	return slices.CompactFunc(c, func(a, b Component) bool { return a.Name == b.Name && a.Version == b.Version })
}
