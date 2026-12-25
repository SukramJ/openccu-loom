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
// every directory between it and a used one, and in a licenses directory
// beside those. used are the directories, relative to dir, whose content is in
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
		for _, sub := range []string{d, filepath.Join(d, "licenses")} {
			found, err := readTexts(dir, sub)
			if err != nil && (sub == d || !os.IsNotExist(err)) {
				return nil, "", fmt.Errorf("%s: %w", name, err)
			}
			texts = append(texts, found...)
		}
	}
	if len(texts) == 0 {
		return nil, "", fmt.Errorf("%s: no licence text in %s", name, dir)
	}
	slices.SortFunc(texts, func(a, b Text) int { return strings.Compare(a.Path, b.Path) })
	texts = slices.CompactFunc(texts, func(a, b Text) bool { return a.Path == b.Path })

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
		raw, err := os.ReadFile(filepath.Join(dir, sub, e.Name())) //nolint:gosec // a path below the component's directory
		if err != nil {
			return nil, err
		}
		texts = append(texts, Text{Path: filepath.ToSlash(filepath.Join(sub, e.Name())), Body: string(raw)})
	}
	return texts, nil
}

// partLicences are licences a component has for a part of it besides the one
// of its licence file, with the file and the words that say so.
var partLicences = []struct{ component, id, file, quote string }{
	{"sukramj.dev/go-ha-catalog", "Apache-2.0", "NOTICE.md", "extracted vocabulary (apache license 2.0)"},
	{"sukramj.dev/go-openccu-data", "LicenseRef-HMSL-2.0", "NOTICE.md", "extracted data artifacts (eq-3 homematic software license)"},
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
