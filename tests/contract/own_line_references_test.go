// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// A line number into a file of this repository is right on the day it is
// written and points elsewhere after the next edit above it. A function or
// test name moves with the code, and a rename shows up in a search.
//
// A line number into another project's source, read at a pinned revision,
// stays right. The two are told apart by the path: a path that resolves to a
// Go file here is ours. A comment on another repository's file therefore
// writes the path from that repository's root, which also tells the reader
// where to look.

var (
	// goFileLineRe matches `x.go:12`, `x.go:~12`, `x.go#L12`, `x.go line 12`,
	// `x.go, lines 12-20` and `x.go (line 12)`.
	goFileLineRe = regexp.MustCompile("([\\w./-]*[\\w-]\\.go)`?(?::|#L|,? \\(?(?:at )?lines? )~?\\d+")

	// lineOfGoFileRe matches the other order: `line 12 of x.go`.
	lineOfGoFileRe = regexp.MustCompile("\\blines?\\s+~?\\d[\\d\\s,–-]*(?:(?:and|to)\\s+\\d+[\\d\\s,–-]*)?(?:of|in)\\s+`?([\\w./-]*[\\w-]\\.go)\\b")

	// bareLineRe matches a parenthesised line number with no file beside it.
	bareLineRe = regexp.MustCompile(`\(lines?\s+~?\d+[^)]*\)`)

	// sourceFileRe finds the file a parenthesised line number can belong to.
	sourceFileRe = regexp.MustCompile(`[\w./-]*[\w-]\.(?:ts|js|mjs|py|cc?|cpp|h|hpp|tcl|cgi|fn|htm|html|xml|sh|proto|go|md|json|ya?ml)\b`)
)

const ownLineRemedy = "a line number goes stale with the next edit: name the function or the test instead. " +
	"For a file of another repository, write its path from that repository's root and the revision it was read at"

// ownGoFiles indexes the Go files of this repository by every path suffix.
type ownGoFiles map[string]bool

func (o ownGoFiles) add(rel string) {
	for p := rel; ; {
		o[p] = true
		_, rest, ok := strings.Cut(p, "/")
		if !ok {
			return
		}
		p = rest
	}
}

func (o ownGoFiles) has(ref string) bool {
	for strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../") {
		_, ref, _ = strings.Cut(ref, "/")
	}
	return o[ref]
}

// ownLineRefs returns every reference in text to a line of a file in own.
// text is one comment group, or one line of a file that is not Go.
func ownLineRefs(text string, own ownGoFiles) []string {
	// A reference may be wrapped: join the lines of the group first.
	joined := strings.Join(strings.Fields(strings.NewReplacer("\n//", "\n", "\n\t//", "\n").Replace(text)), " ")
	var hits []string
	for _, re := range []*regexp.Regexp{goFileLineRe, lineOfGoFileRe} {
		for _, m := range re.FindAllStringSubmatch(joined, -1) {
			if own.has(m[1]) {
				hits = append(hits, strings.TrimSpace(m[0]))
			}
		}
	}
	if len(hits) == 0 {
		for _, m := range bareLineRe.FindAllString(joined, -1) {
			foreign := false
			for _, f := range sourceFileRe.FindAllString(joined, -1) {
				foreign = foreign || !own.has(f)
			}
			if !foreign {
				hits = append(hits, m)
			}
		}
	}
	return hits
}

// collectOwnSources lists the files below root the guard reads, relative to
// root. A directory that is a repository of its own is left out: the contract
// job checks openccu-loom-client out inside this tree, and its files are not
// this repository's to hold to the rule.
func collectOwnSources(root string) (own ownGoFiles, goPaths, textPaths []string, err error) {
	own = ownGoFiles{}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", ".claude", ".idea", "node_modules", "spa_dist", "bin", "dist", "site", "var", ".venv":
				return filepath.SkipDir
			}
			if path != root {
				// .git is a directory in a clone, a file in a worktree or submodule.
				if _, err := os.Lstat(filepath.Join(path, ".git")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		switch filepath.Ext(path) {
		case ".go":
			own.add(filepath.ToSlash(rel))
			goPaths = append(goPaths, rel)
		case ".ts", ".svelte", ".js", ".mjs", ".py", ".sh", ".yml", ".yaml":
			textPaths = append(textPaths, rel)
		}
		if d.Name() == "Makefile" {
			textPaths = append(textPaths, rel)
		}
		return nil
	})
	return own, goPaths, textPaths, err
}

// TestNoLineNumbersIntoOwnGoFiles rejects a comment that cites a Go file of
// this repository by line number. It reads the comments of every Go file and
// every line of the scripts, workflows and SPA sources.
func TestNoLineNumbersIntoOwnGoFiles(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)

	own, goPaths, textPaths, err := collectOwnSources(root)
	if err != nil {
		t.Fatalf("walk: %v", err)
	}

	groups := 0
	for _, rel := range goPaths {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, filepath.Join(root, rel), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		if rel == filepath.Join("tests", "contract", "own_line_references_test.go") {
			continue // spells the shapes it looks for
		}
		for _, g := range f.Comments {
			groups++
			for _, hit := range ownLineRefs(commentSource(g), own) {
				t.Errorf("%s:%d: %q — %s", rel, fset.Position(g.Pos()).Line, hit, ownLineRemedy)
			}
		}
	}
	for _, rel := range textPaths {
		raw, err := os.ReadFile(filepath.Join(root, rel)) //nolint:gosec // G304: a path of the repository's own tree
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			for _, m := range goFileLineRe.FindAllStringSubmatch(line, -1) {
				if own.has(m[1]) {
					t.Errorf("%s:%d: %q — %s", rel, i+1, m[0], ownLineRemedy)
				}
			}
		}
	}
	if groups == 0 || len(textPaths) == 0 {
		t.Fatalf("read %d comment groups and %d other files; the walk found nothing to check", groups, len(textPaths))
	}
}

func commentSource(g *ast.CommentGroup) string {
	lines := make([]string, 0, len(g.List))
	for _, c := range g.List {
		lines = append(lines, c.Text)
	}
	return strings.Join(lines, "\n")
}

// TestOwnLineReferenceShapes holds the extraction to the shapes a line
// reference is written in, and to the ones that are none.
func TestOwnLineReferenceShapes(t *testing.T) {
	t.Parallel()
	own := ownGoFiles{}
	own.add("internal/north/mqtt/discovery.go")
	own.add("cmd/openccu-loom/daemon.go")

	for text, want := range map[string]int{
		"// see discovery.go:559":                                         1,
		"// see internal/north/mqtt/discovery.go:559-570":                 1,
		"// (`mqtt/discovery.go:559`) and daemon.go:12":                   2,
		"// covers daemon.go lines 1323-1329":                             1,
		"// at lines 97-99 of discovery.go":                               1,
		"// at lines 97 and 101 in\n// discovery.go":                      1,
		"// the nil path (line 70)":                                       1,
		"// daemon.go: the nil path (lines 70-72)":                        1,
		"// go-fabric node/factory_reset.go:42":                           0,
		"// lite-addon-logic internal/rpciface/discovery.go:559":          0,
		"// packages/node/src/Server.ts sets it (line 578)":               0,
		"// a placeholder inside a comment on line 2":                     0,
		"// see DefaultDiscoveryBuilder.decide in discovery.go":           0,
		"// matter.js packages/model/src/standard/switch.element.ts:48\n": 0,
	} {
		if got := ownLineRefs(text, own); len(got) != want {
			t.Errorf("ownLineRefs(%q) = %q, want %d", text, got, want)
		}
	}
}

// TestOwnSourcesLeaveNestedRepositoriesOut builds a tree with a clone and a
// worktree inside it, the two shapes of `.git`.
func TestOwnSourcesLeaveNestedRepositoriesOut(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for name, body := range map[string]string{
		".git/HEAD":                 "",
		"internal/a.go":             "package a",
		"script/a.py":               "",
		"client/.git/HEAD":          "",
		"client/b.py":               "",
		"client/internal/client.go": "package b",
		"tree/.git":                 "gitdir: elsewhere",
		"tree/c.go":                 "package c",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	own, goPaths, textPaths, err := collectOwnSources(root)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join("internal", "a.go")}; !slices.Equal(goPaths, want) {
		t.Errorf("Go files = %q, want %q", goPaths, want)
	}
	if want := []string{filepath.Join("script", "a.py")}; !slices.Equal(textPaths, want) {
		t.Errorf("other files = %q, want %q", textPaths, want)
	}
	if own.has("client.go") {
		t.Error("a Go file of the nested repository counts as one of ours")
	}
}
