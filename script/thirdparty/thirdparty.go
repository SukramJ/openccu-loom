// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package thirdparty renders licenses/THIRD-PARTY-LICENSES.txt: every
// component of others in the shipped binaries, with its version, its source,
// its licence and the unchanged text of its licence files.
//
// The Go half comes from what the linker gets (`go list -deps` for every
// shipped target), the npm half from what the bundler emits
// (assets/ui/scripts/bundle-packages.mjs). go.mod and package.json name more
// than that, and not all of it.
package thirdparty

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// File is the repository-relative path of the page.
const File = "licenses/THIRD-PARTY-LICENSES.txt"

// Component is one work of others in the binaries.
type Component struct {
	Name    string
	Version string
	Source  string
	License string // SPDX expression
	Texts   []Text
}

// Text is one licence file of a component, by its path in the component.
type Text struct {
	Path string
	Body string
}

const (
	goHeading     = "GO MODULES"
	npmHeading    = "NPM PACKAGES IN THE WEB INTERFACE"
	unusedHeading = "NPM PACKAGES INSTALLED FOR IT, NOT IN THE BUNDLE"
	componentMark = "######## "
	textMark      = "-------- "
)

// Page renders the whole file. root is the repository root.
func Page(ctx context.Context, root string) ([]byte, error) {
	mods, err := GoComponents(ctx, root)
	if err != nil {
		return nil, err
	}
	bundled, unused, err := NPMComponents(ctx, root)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	b.WriteString("THIRD-PARTY LICENCES\n\n" +
		"The components of others in the binaries of OpenCCU-Loom, each with the\n" +
		"unchanged text of its licence files. Written by `make third-party-licenses`;\n" +
		"do not edit by hand.\n\n")
	if err := renderSection(&b, goHeading, mods); err != nil {
		return nil, err
	}
	if err := renderSection(&b, npmHeading, bundled); err != nil {
		return nil, err
	}
	fmt.Fprintf(&b, "%s\n\n", unusedHeading)
	for _, c := range unused {
		fmt.Fprintf(&b, "%s %s\n", c.Name, c.Version)
	}
	return b.Bytes(), nil
}

func renderSection(b *bytes.Buffer, heading string, components []Component) error {
	fmt.Fprintf(b, "%s\n\n", heading)
	for _, c := range components {
		fmt.Fprintf(b, "%s%s %s\n", componentMark, c.Name, c.Version)
		fmt.Fprintf(b, "Source:  %s\nLicence: %s\n\n", c.Source, c.License)
		for _, t := range c.Texts {
			for line := range strings.Lines(t.Body) {
				if strings.HasPrefix(line, componentMark) || strings.HasPrefix(line, textMark) {
					return fmt.Errorf("%s: %s has a line that opens a part of this page: %q", c.Name, t.Path, line)
				}
			}
			fmt.Fprintf(b, "%s%s\n\n%s", textMark, t.Path, t.Body)
			if !strings.HasSuffix(t.Body, "\n") {
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}
	}
	return nil
}

// licenceFile matches the names of files that hold a licence or a notice.
// Sources of that name (license.go) are none.
var (
	licenceFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|copyright|notice|patents|third-party)`)
	sourceFile  = regexp.MustCompile(`(?i)\.(go|[cm]?js|[cm]?ts|svelte|json|tsv|ya?ml|html|py|sh|map)$`)
	mainFile    = regexp.MustCompile(`(?i)^(licen[cs]e|copying)(\.(txt|md))?$`)
)

// collect reads the licence files of a component: those in its root dir, in
// every directory between it and a used one, and everything in a licenses
// directory beside those, where a notice puts the texts it points at. used are the directories, relative to dir, whose content is in
// the binaries; a licence elsewhere covers what is not.
func collect(name, dir string, used []string) (texts []Text, license string, err error) {
	dirs := map[string]bool{".": true}
	for _, u := range used {
		for d := filepath.Clean(u); d != "."; d = filepath.Dir(d) {
			if d == ".." || strings.HasPrefix(d, ".."+string(filepath.Separator)) || filepath.IsAbs(d) {
				return nil, "", fmt.Errorf("%s: %s lies outside the component", name, u)
			}
			dirs[d] = true
		}
	}
	for d := range dirs {
		found, err := readTexts(dir, d)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		more, err := readTree(dir, filepath.Join(d, licencesDir))
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", name, err)
		}
		texts = append(append(texts, found...), more...)
	}
	if len(texts) == 0 {
		return nil, "", fmt.Errorf("%s: no licence text in %s", name, dir)
	}
	slices.SortFunc(texts, func(a, b Text) int { return strings.Compare(a.Path, b.Path) })
	texts = slices.CompactFunc(texts, func(a, b Text) bool { return a.Path == b.Path })

	if err := pointsAtAll(name, texts); err != nil {
		return nil, "", err
	}

	var ids []string
	for _, t := range texts {
		if err := refuse(name, t); err != nil {
			return nil, "", err
		}
		if mainFile.MatchString(t.Path) {
			ids = append(ids, identify(t.Body)...)
		}
	}
	for _, a := range partLicences {
		if a.component != name {
			continue
		}
		if !slices.ContainsFunc(texts, func(t Text) bool { return t.Path == a.file && strings.Contains(plain(t.Body), a.quote) }) {
			return nil, "", fmt.Errorf("%s: %s does not say %q any more", name, a.file, a.quote)
		}
		ids = append(ids, a.id)
	}
	if len(ids) == 0 {
		return nil, "", fmt.Errorf("%s: its licence file is missing or of no known licence", name)
	}
	slices.Sort(ids)
	return texts, strings.Join(slices.Compact(ids), " AND "), nil
}

// readTexts reads the licence files directly in dir/sub.
func readTexts(dir, sub string) (texts []Text, err error) {
	entries, err := os.ReadDir(filepath.Join(dir, sub))
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() || !licenceFile.MatchString(e.Name()) || sourceFile.MatchString(e.Name()) {
			continue
		}
		t, err := readText(dir, filepath.Join(sub, e.Name()))
		if err != nil {
			return nil, err
		}
		texts = append(texts, t)
	}
	return texts, nil
}

// licencesDir is the directory a component keeps the texts of others in.
const licencesDir = "licenses"

// readTree reads every text in dir/sub and below, whatever its name; none when
// there is no such directory.
func readTree(dir, sub string) (texts []Text, err error) {
	root := filepath.Join(dir, sub)
	if info, err := os.Stat(root); os.IsNotExist(err) || err == nil && !info.IsDir() {
		return nil, nil
	}
	err = filepath.WalkDir(root, func(path string, e os.DirEntry, err error) error {
		if err != nil || e.IsDir() || sourceFile.MatchString(e.Name()) {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		t, err := readText(dir, rel)
		texts = append(texts, t)
		return err
	})
	return texts, err
}

func readText(dir, rel string) (Text, error) {
	raw, err := os.ReadFile(filepath.Join(dir, rel)) //nolint:gosec // a path below the component's directory
	return Text{Path: filepath.ToSlash(rel), Body: string(raw)}, err
}

// pointer matches a path into a licenses directory, not one in a URL.
var pointer = regexp.MustCompile(`(?:^|[\s(\x60"'])(?:\./)?(licenses/[\w./-]*\w\.(?:txt|md))\b`)

// pointedElsewhere are the paths a licence file names in another repository,
// in the words it does.
var pointedElsewhere = map[[3]string]string{
	{"sukramj.dev/go-hmrpc", "THIRD-PARTY-NOTICES.md", "licenses/licenses.md"}: "its `licenses/licenses.md` places the webui under the apache license 2.0",
	{"sukramj.dev/go-openccu-data", "NOTICE.md", "licenses/licenses.md"}:       "per openccu-base's `licenses/licenses.md`",
	{"sukramj.dev/go-openccu-data", "NOTICE.md", "licenses/HMSL2.txt"}:         "unchanged from openccu-base's `licenses/hmsl2.txt`",
}

// pointsAtAll reports a text a licence file points at and the component does
// not bring.
func pointsAtAll(name string, texts []Text) error {
	for _, t := range texts {
		for _, m := range pointer.FindAllStringSubmatch(t.Body, -1) {
			if words := pointedElsewhere[[3]string{name, t.Path, m[1]}]; words != "" && strings.Contains(plain(t.Body), words) {
				continue
			}
			if !slices.ContainsFunc(texts, func(o Text) bool { return o.Path == m[1] || strings.HasSuffix(o.Path, "/"+m[1]) }) {
				return fmt.Errorf("%s: %s points at %s, which it does not bring", name, t.Path, m[1])
			}
		}
	}
	return nil
}

// partLicences are licences a component has for a part of it besides the one
// of its licence file, with the file and the words that say so.
var partLicences = []struct{ component, id, file, quote string }{
	{"go.yaml.in/yaml/v4", "MIT", "NOTICE", "still covered by their original mit license"},
	{"modernc.org/libc", "MIT", "LICENSE-3RD-PARTY.md", "musl as a whole is licensed under the following standard mit license"},
	{"modernc.org/sqlite", "LicenseRef-SQLite-Public-Domain", "LICENSE-SQLITE", "sqlite is public domain"},
	{"sukramj.dev/go-ha-catalog", "Apache-2.0", "NOTICE.md", "extracted vocabulary (apache license 2.0)"},
	{"sukramj.dev/go-openccu-data", "LicenseRef-HMSL-2.0", "NOTICE.md", "extracted data artifacts (eq-3 homematic software license)"},
	{"sukramj.dev/go-openccu-data", "Apache-2.0", "NOTICE.md", "puts them under the apache license 2.0"},
	{"thingfabric.dev/go-fabric", "BSD-3-Clause", "NOTICE", "licensed under the bsd-3-clause licence, reproduced in licenses/"},
	{"thingfabric.dev/go-fabric", "MIT", "NOTICE", "licensed under the mit license, reproduced in licenses/"},
	{"thingfabric.dev/go-fabric-ui", "ISC", "licenses/npm/lucide-svelte.txt", "isc license"},
	{"thingfabric.dev/go-fabric-ui", "MIT", "THIRD-PARTY-NOTICES.md", "shadcn/ui, copyright 2023 shadcn, mit"},
	{"@thingfabric/fabric-ui", "MIT", "THIRD-PARTY-NOTICES.md", "shadcn/ui — mit"},
}

// plain is a text in lower case with single spaces.
func plain(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// identify names the licences a text grants, by the sentences that grant them.
func identify(body string) (ids []string) {
	s := plain(body)
	has := func(phrase string) bool { return strings.Contains(s, phrase) }
	if has("apache license version 2.0") || has("licensed under the apache license, version 2.0") {
		ids = append(ids, "Apache-2.0")
	}
	if has("permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files") ||
		has("licensed under the mit license") {
		ids = append(ids, "MIT")
	}
	if has("permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted") {
		ids = append(ids, "ISC")
	}
	if has("redistribution and use in source and binary forms") {
		if has("to endorse or promote products derived from") {
			ids = append(ids, "BSD-3-Clause")
		} else {
			ids = append(ids, "BSD-2-Clause")
		}
	}
	return ids
}

// restricted matches the licences this project does not ship.
var restricted = regexp.MustCompile(`gnu (lesser |library |affero )?general public|mozilla public license|non-?commercial`)

// restrictedKnown are the files that name such a licence and may, with the
// reason.
var restrictedKnown = map[[2]string]string{
	{"modernc.org/sqlite", "LICENSE-3RD-PARTY.md"}: "names the MPL for github.com/hashicorp/golang-lru, which it lists as compiled into nothing; linked, it would be a component of its own here and stop the program",
	{"sukramj.dev/go-openccu-data", "NOTICE.md"}:   "the CCU data archives, ADR 0003",
}

// bothUses is how a permissive licence puts it.
var bothUses = regexp.MustCompile(`commercial (and|or) non-commercial`)

func refuse(name string, t Text) error {
	s := bothUses.ReplaceAllString(plain(t.Body), "")
	if m := restricted.FindString(s); m != "" && restrictedKnown[[2]string{name, t.Path}] == "" {
		return fmt.Errorf("%s: %s names a licence that is not shipped: %q", name, t.Path, m)
	}
	return nil
}
