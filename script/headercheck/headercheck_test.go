// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package headercheck holds what the tree says of its origin to the
// committed lists beside it (notes/contributor/provenance.md):
//
//   - works.tsv: the projects a file may have portions of, each with the
//     notice a head gives it, the licence and the texts that go with it, and
//     the expression a comment names it by;
//   - unheaded.tsv: the files without a head, by path or pattern, with the
//     work they are of ("-" for none) and the reason;
//   - decided.tsv: the files whose comments name a work and that have no
//     portion of it, with what was read;
//   - labelled.tsv: the files and directories that may have the numbers of
//     working papers, with the reason.
//
// Everything but TestSpecificationText runs offline and reads the tracked
// files only.
package headercheck

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	root     = "../.."
	dir      = "script/headercheck/"
	notices  = "THIRD-PARTY-NOTICES.md"
	spdx     = "SPDX-License-Identifier: Apache-2.0"
	portions = " Portions derived from "
	// worksHeading opens the part of the notices page that lists the works.
	worksHeading = "## Works with portions in this tree"
)

// work is a row of works.tsv.
type work struct {
	name, notice, licence string
	texts                 []string
	named                 *regexp.Regexp
}

// tree is the tracked files with the three lists.
type tree struct {
	files    map[string]string // text files, by path
	works    []work
	unheaded []row
	decided  []row
	labelled []row
}

// row is a row of a list; labelled.tsv has no work.
type row struct{ path, work, reason string }

// own is the copyright line of a file without a portion: the project's
// authors, whom AUTHORS names, after the last part of the module's path.
var own = func() string {
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		panic(err)
	}
	line, _, _ := strings.Cut(string(mod), "\n")
	return "Copyright (C) 2026 The " + path.Base(strings.TrimPrefix(line, "module ")) + " Authors."
}()

func readRows(t *testing.T, name string, columns int) [][]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, dir, name))
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for i, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		cols := strings.Split(line, "\t")
		if len(cols) != columns || slices.Contains(cols, "") {
			t.Fatalf("%s%s:%d: want %d columns, separated by tabs", dir, name, i+1, columns)
		}
		out = append(out, cols)
	}
	return out
}

func readTree(t *testing.T) *tree {
	t.Helper()
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		t.Skipf("no git checkout: %v", err)
	}
	tr := &tree{files: map[string]string{}}
	for name := range strings.SplitSeq(string(out), "\x00") {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		// Deleted and not yet committed, or, with the trailing slash, a
		// repository of its own inside the tree.
		if name == "" || os.IsNotExist(err) || strings.HasSuffix(name, "/") {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.IndexByte(raw, 0) < 0 && utf8.Valid(raw) {
			tr.files[name] = string(raw)
		} else {
			tr.files[name] = ""
		}
	}
	for _, c := range readRows(t, "works.tsv", 5) {
		tr.works = append(tr.works, work{c[0], c[1], c[2], strings.Split(c[3], ","), regexp.MustCompile(c[4])})
	}
	for _, c := range readRows(t, "unheaded.tsv", 3) {
		tr.unheaded = append(tr.unheaded, row{c[0], c[1], c[2]})
	}
	for _, c := range readRows(t, "decided.tsv", 3) {
		tr.decided = append(tr.decided, row{c[0], c[1], c[2]})
	}
	for _, c := range readRows(t, "labelled.tsv", 2) {
		tr.labelled = append(tr.labelled, row{path: c[0], reason: c[1]})
	}
	return tr
}

func (tr *tree) names() []string {
	names := make([]string, 0, len(tr.files))
	for n := range tr.files {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// covers reports whether a row's path is of name: a directory ending in "/",
// or a pattern of the path, of its last parts when it begins with "*/", and of
// the base name when it has no "/".
func (r row) covers(name string) bool {
	if strings.HasSuffix(r.path, "/") {
		return strings.HasPrefix(name, r.path)
	}
	have := strings.Split(name, "/")
	if parts := strings.Count(r.path, "/") + 1; len(have) >= parts && (parts == 1 || strings.HasPrefix(r.path, "*/")) {
		name = strings.Join(have[len(have)-parts:], "/")
	}
	ok, err := path.Match(r.path, name)
	return ok && err == nil
}

// signs are what a line of the head stands between, by extension or base name:
// a file of another kind has no head.
var signs = map[string][2]string{
	".go": {"// "}, ".ts": {"// "}, ".js": {"// "}, ".mjs": {"// "},
	".sh": {"# "}, ".py": {"# "}, ".yaml": {"# "}, ".yml": {"# "},
	".cgi": {"# "}, ".conf": {"# "}, ".cfg": {"# "}, ".env": {"# "}, ".sql": {"-- "}, ".fn": {"!# "},
	".svelte": {"<!-- ", " -->"}, ".css": {"/* ", " */"},
	"Dockerfile": {"# "}, "Dockerfile.goreleaser": {"# "}, "Makefile": {"# "},
	"update_script": {"# "}, "openccu-loom": {"# "}, "run": {"# "}, "pre-commit": {"# "},
}

func signOf(name string) (sign [2]string, ok bool) {
	if sign, ok = signs[path.Ext(name)]; !ok {
		sign, ok = signs[path.Base(name)]
	}
	return sign, ok
}

// headOf reads the two lines of a head: ok is false without them. The first
// may follow an interpreter line, a build constraint, a directive of Docker or
// the line with the name of a ReGa script.
func headOf(name, text string) (copyright string, ok bool) {
	sign, ok := signOf(name)
	if !ok {
		return "", false
	}
	lines := strings.SplitN(text, "\n", 6)
	for i := 0; i+1 < len(lines) && i < 4; i++ {
		if lines[i] == sign[0]+spdx+sign[1] {
			line, opens := strings.CutPrefix(lines[i+1], sign[0])
			line, closes := strings.CutSuffix(line, sign[1])
			return line, opens && closes
		}
	}
	return "", false
}

// stated are the works a copyright line names, each by the notice of its row.
func (tr *tree) stated(copyright string) ([]string, error) {
	rest, ok := strings.CutPrefix(copyright, own)
	if !ok {
		return nil, fmt.Errorf("the copyright line does not begin with %q", own)
	}
	var out []string
	for rest != "" {
		claim, ok := strings.CutPrefix(rest, portions)
		if !ok {
			return nil, fmt.Errorf("%q is no notice", rest)
		}
		at := slices.IndexFunc(tr.works, func(w work) bool { return strings.HasPrefix(claim, w.notice+".") })
		if at < 0 {
			return nil, fmt.Errorf("%q begins with no notice of works.tsv", claim)
		}
		out = append(out, tr.works[at].name)
		rest = claim[len(tr.works[at].notice)+1:]
	}
	return out, nil
}

// comments are the comment blocks of a file, each as one line.
func comments(name, text string) ([]string, error) {
	var out []string
	if strings.HasSuffix(name, ".go") {
		f, err := parser.ParseFile(token.NewFileSet(), name, text, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, g := range f.Comments {
			out = append(out, strings.Join(strings.Fields(g.Text()), " "))
		}
		return out, nil
	}
	line := "//"
	if sign, _ := signOf(name); sign[1] == "" {
		line = strings.TrimSpace(sign[0])
	}
	if line == "//" || strings.HasSuffix(name, ".css") {
		for _, m := range blockComment.FindAllString(text, -1) {
			words := strings.Fields(strings.NewReplacer("<!--", " ", "-->", " ", "/*", " ", "*/", " ").Replace(m))
			out = append(out, strings.Join(slices.DeleteFunc(words, func(w string) bool { return w == "*" || w == "**" }), " "))
		}
	}
	var block []string
	for l := range strings.SplitSeq(text+"\n", "\n") {
		if c, ok := strings.CutPrefix(strings.TrimSpace(l), line); ok {
			block = append(block, strings.TrimSpace(c))
		} else if len(block) > 0 {
			out, block = append(out, strings.Join(block, " ")), nil
		}
	}
	return out, nil
}

// blockComment is a comment between two marks, over lines or not.
var blockComment = regexp.MustCompile(`(?s)<!--.*?-->|/\*.*?\*/`)

var (
	// takenOver is a statement that a file has something of another project.
	takenOver = regexp.MustCompile(`(?i)\b(?:port(?:s|ed)? (?:of|from)|portions? (?:of|from)|(?:translated|transcribed|adapted|copied|derived|taken(?: over)?) from|copy of|verbatim)\b`)
	denied    = regexp.MustCompile(`(?i)\b(?:no|not|nothing|never|none)\b`)
	structure = regexp.MustCompile(`^Structure: parallel to (\S+) \(([^)]+)\) — (.+)\.$`)
	// isStructure is what a declaration begins with, well formed or not.
	isStructure = regexp.MustCompile(`^Structure:`)
	sentenceEnd = regexp.MustCompile(`[.;] `)
)

// claims are the works a file has something of by its own words, each with the
// sentence. A test has something of every work it names.
func (tr *tree) claims(name, text string) (map[string]string, error) {
	// Without the head, which a comment may follow without a line between.
	lines := strings.SplitAfterN(text, "\n", 7)
	for i, l := range lines[:len(lines)-1] {
		if strings.Contains(l, spdx) || strings.Contains(l, own) {
			lines[i] = "\n"
		}
	}
	blocks, err := comments(name, strings.Join(lines, ""))
	if err != nil {
		return nil, err
	}
	isTest := strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".test.") || strings.Contains(name, ".spec.") || strings.Contains(name, "/testdata/")
	out := map[string]string{}
	for _, b := range blocks {
		if isStructure.MatchString(b) {
			m := structure.FindStringSubmatch(b)
			if m == nil {
				return nil, fmt.Errorf("%q: want \"Structure: parallel to <path> (<work>) — <reason>.\"", b)
			}
			out[m[2]] = b
			continue
		}
		for _, s := range sentenceEnd.Split(b, -1) {
			at := takenOver.FindStringIndex(s)
			if states := len(at) == 2 && !denied.MatchString(s[:at[0]]); !isTest && !states {
				continue
			}
			for _, w := range tr.works {
				if w.named.MatchString(s) {
					out[w.name] = s
				}
			}
		}
	}
	return out, nil
}

// checkHeads holds every file to its head, and the head to what the file
// says. used are the works the heads and unheaded.tsv name, each with the files
// or the rows that name it.
func (tr *tree) checkHeads() (problems []string, used map[string][]string) {
	used = map[string][]string{}
	bad := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	rows, reads := make([]bool, len(tr.unheaded)), make([]bool, len(tr.decided))
	for _, name := range tr.names() {
		text := tr.files[name]
		if at := slices.IndexFunc(tr.unheaded, func(r row) bool { return r.covers(name) }); at >= 0 {
			rows[at] = true
			if _, ok := headOf(name, text); ok {
				bad("%s has a head: %s of unheaded.tsv does not hold for it", name, tr.unheaded[at].path)
			}
			continue
		}
		if _, ok := signOf(name); !ok {
			bad("%s has no head and no row of unheaded.tsv", name)
			continue
		}
		line, ok := headOf(name, text)
		if !ok {
			bad("%s does not open with the two lines of the head", name)
			continue
		}
		have, err := tr.stated(line)
		if err != nil {
			bad("%s: %v", name, err)
			continue
		}
		for _, w := range have {
			used[w] = append(used[w], name)
		}
		claims, err := tr.claims(name, text)
		if err != nil {
			bad("%s: %v", name, err)
		}
		for w, sentence := range claims {
			at := slices.IndexFunc(tr.decided, func(r row) bool { return r.path == name && r.work == w })
			switch {
			case at >= 0 && slices.Contains(have, w):
				bad("decided.tsv: %s has the notice of %s, the row is not needed", name, w)
			case at < 0 && !slices.Contains(have, w):
				bad("%s names %s, its copyright line does not: %q", name, w, sentence)
			}
			if at >= 0 {
				reads[at] = true
			}
		}
	}
	for i, r := range tr.unheaded {
		if !rows[i] {
			bad("unheaded.tsv: %s is no tracked file", r.path)
		}
		if r.work != "-" {
			for w := range strings.SplitSeq(r.work, ",") {
				used[w] = append(used[w], r.path)
			}
		}
	}
	for i, r := range tr.decided {
		if !reads[i] {
			bad("decided.tsv: %s names %s nowhere", r.path, r.work)
		}
	}
	for w := range used {
		if !slices.ContainsFunc(tr.works, func(o work) bool { return o.name == w }) {
			bad("%s is no work of works.tsv", w)
		}
	}
	return problems, used
}

// filesMark opens the list of the files in the part of a work.
const filesMark = "- Files: "

// listed are the files the part of a work lists.
var listed = regexp.MustCompile("`([^`]+)`")

// checkNotices holds the notices page to the works the files name: a section
// for each, with its notice, its texts and its files, and none for another.
func (tr *tree) checkNotices(used map[string][]string) (problems []string) {
	bad := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	_, part, ok := strings.Cut(tr.files[notices], "\n"+worksHeading+"\n")
	if !ok {
		return []string{notices + " has no part " + worksHeading}
	}
	part, _, _ = strings.Cut(part, "\n## ")
	sections := map[string]string{}
	for _, s := range strings.Split(part, "\n### ")[1:] {
		title, body, _ := strings.Cut(s, "\n")
		sections[title] = strings.Join(strings.Fields(body), " ")
	}
	for _, w := range tr.works {
		title := w.name + " — " + w.licence
		body, has := sections[title]
		delete(sections, title)
		if named := len(used[w.name]) > 0; has != named {
			bad("%s: listed is %t in %s, named by a file is %t", w.name, has, notices, named)
			continue
		}
		if !has {
			continue
		}
		_, list, _ := strings.Cut(body, filesMark)
		list, _, _ = strings.Cut(list, " - ")
		var files []string
		for _, m := range listed.FindAllStringSubmatch(list, -1) {
			files = append(files, m[1])
			if !slices.Contains(used[w.name], m[1]) {
				bad("%s: the part of %s lists %s, which does not name it", notices, w.name, m[1])
			}
		}
		for _, f := range used[w.name] {
			if !slices.Contains(files, f) {
				bad("%s: the part of %s does not list %s", notices, w.name, f)
			}
		}
		if !strings.Contains(body, w.notice) {
			bad("%s: the part of %s does not give its notice %q", notices, w.name, w.notice)
		}
		for _, f := range w.texts {
			if tr.files[f] == "" {
				bad("%s: its text %s is not in the tree", w.name, f)
			}
			if !strings.Contains(body, "]("+f+")") {
				bad("%s: the part of %s does not link %s", notices, w.name, f)
			}
		}
	}
	for title := range sections {
		bad("%s: %q is no work of works.tsv", notices, title)
	}
	return problems
}

func TestHeads(t *testing.T) {
	problems, _ := readTree(t).checkHeads()
	for _, p := range problems {
		t.Error(p)
	}
}

// checkPackages holds the notices page of a package that ships apart, one in a
// directory below, to the works its files name: each with its holder.
func (tr *tree) checkPackages() (problems []string) {
	for page, text := range tr.files {
		at, ok := strings.CutSuffix(page, "/"+notices)
		if !ok || strings.HasPrefix(page, "licenses/") {
			continue
		}
		has := strings.ReplaceAll(strings.Join(strings.Fields(text), " "), "Copyright (c) ", "Copyright ")
		part := &tree{files: map[string]string{}, works: tr.works}
		for name, text := range tr.files {
			if strings.HasPrefix(name, at+"/") {
				part.files[name] = text
			}
		}
		for _, r := range tr.unheaded {
			if strings.HasPrefix(r.path, at+"/") {
				part.unheaded = append(part.unheaded, r)
			}
		}
		_, used := part.checkHeads()
		for _, w := range tr.works {
			_, holder, _ := strings.Cut(strings.TrimSuffix(w.notice, ", "+w.licence), w.name+", ")
			if len(used[w.name]) > 0 && (!strings.Contains(has, w.name) || !strings.Contains(has, holder)) {
				problems = append(problems, fmt.Sprintf("%s does not name %s with its holder", page, w.name))
			}
		}
	}
	return problems
}

func TestNotices(t *testing.T) {
	tr := readTree(t)
	_, used := tr.checkHeads()
	for _, p := range slices.Concat(tr.checkNotices(used), tr.checkPackages()) {
		t.Error(p)
	}
}

// label is a number of a working paper: of a brief, a question or a finding. The
// text says what holds and why instead. The numbered decisions of an ADR are
// none: that document is in the tree.
var label = regexp.MustCompile(`\b[A-Z]{2}-P\d+-[A-Za-z0-9]+-?\d+|` +
	`(?i:\b(?:briefs?|bundles?|waves?|questions?|findings?|review)[ -](?:#?v?\d{1,3}(?:\.\d+)?|[A-Z]{1,2}\d{1,2}[a-z]?|[A-Z]\.\d+)\b)|` +
	`\b[Cc]oncept (?:v\d+|[A-Z]\d)|\bno brief\b`)

// labelWords are what a line with a label, or with the begin of one, has of it.
var labelWords = []string{"-p", "brief", "bundle", "wave", "question", "finding", "review", "concept"}

// checkLabels holds every file without a row of labelled.tsv to have no label,
// and every row to have one.
func (tr *tree) checkLabels() (problems []string) {
	used := make([]bool, len(tr.labelled))
	for _, name := range tr.names() {
		found := labels(name, tr.files[name])
		at := slices.IndexFunc(tr.labelled, func(r row) bool { return r.covers(name) })
		if at < 0 {
			problems = append(problems, found...)
		} else if len(found) > 0 {
			used[at] = true
		}
	}
	for i, r := range tr.labelled {
		if !used[i] {
			problems = append(problems, fmt.Sprintf("labelled.tsv: %s has no label", r.path))
		}
	}
	return problems
}

func labels(name, text string) (problems []string) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lower := strings.ToLower(line)
		if !slices.ContainsFunc(labelWords, func(w string) bool { return strings.Contains(lower, w) }) {
			continue
		}
		m := label.FindString(line)
		if m == "" && i+1 < len(lines) {
			// A label over the end of a line.
			end := len(line)
			joined := line + " " + strings.TrimLeft(lines[i+1], " \t/#*")
			for _, at := range label.FindAllStringIndex(joined, -1) {
				if at[0] < end && at[1] > end+1 {
					m = joined[at[0]:at[1]]
				}
			}
		}
		if m != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: %q is a label of a working paper: say what holds and why", name, i+1, m))
		}
	}
	return problems
}

func TestNoLabels(t *testing.T) {
	for _, p := range readTree(t).checkLabels() {
		t.Error(p)
	}
}

// TestAuthors: the line of every head names the authors, AUTHORS lists them.
func TestAuthors(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(root, "AUTHORS"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(raw)) {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			return
		}
	}
	t.Error("AUTHORS names nobody")
}

// TestGuardRefuses plants one case for each rule: a guard that finds nothing
// proves nothing by itself.
func TestGuardRefuses(t *testing.T) {
	head := "// " + spdx + "\n// " + own
	lib := work{"lib", "lib, Copyright 2020 Lib Authors, MIT", "MIT", []string{"licenses/lib"}, regexp.MustCompile(`\blib\b`)}
	other := work{"other", "other, Copyright 2021 Other, MIT", "MIT", []string{"licenses/other"}, regexp.MustCompile(`\bother\b`)}
	page := "\n" + worksHeading + "\n\n### lib — MIT\n\nlib, Copyright\n2020 Lib Authors, MIT: [text](licenses/lib)\n\n- Files:\n  `a.go`.\n"
	for _, c := range []struct {
		about, name, text, page, want string
	}{
		{"own", "a.go", head + "\n\npackage a\n", "\n" + worksHeading + "\n", ""},
		{"portion", "a.go", head + portions + lib.notice + ".\n\n// F is a port of lib.\npackage a\n", page, ""},
		{"no head", "a.go", "package a\n", "\n" + worksHeading + "\n", "does not open with"},
		{"no head, no row", "a.svg", "<svg/>", "\n" + worksHeading + "\n", "no row of unheaded.tsv"},
		{"notice of no row", "a.go", head + portions + "lib, MIT.\n\npackage a\n", page, "no notice of works.tsv"},
		{"port unsaid", "a.go", head + "\n\npackage a\n\n// F is a port of lib.\nvar F int\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"port denied", "a.go", head + "\n\npackage a\n\n// F is no port of lib.\nvar F int\n", "\n" + worksHeading + "\n", ""},
		{"port in a script", "a.sh", "#!/bin/sh\n# " + spdx + "\n# " + own + "\n\n# adapted\n# from lib\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"port in a migration", "a.sql", "-- " + spdx + "\n-- " + own + "\n-- +goose Up\n-- Taken from lib.\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"port in a ReGa script", "a.fn", "!# name: a.fn\n!# " + spdx + "\n!# " + own + "\n!# Adapted\n!# from lib.\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"head of an add-on's script", "x/update_script", "#!/bin/sh\n# " + spdx + "\n# " + own + "\n", "\n" + worksHeading + "\n", ""},
		{"port in a component", "a.svelte", "<!-- " + spdx + " -->\n<!-- " + own + " -->\n<!-- Ported\n  from lib. -->\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"portion in a component", "a.svelte", "<!-- " + spdx + " -->\n<!-- " + own + portions + lib.notice + ". -->\n<script>\n  /** Ported from lib. */\n</script>\n", strings.Replace(page, "a.go", "a.svelte", 1), ""},
		{"port in a script of the page", "a.ts", head + "\n// Ported from\n// lib.\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"structure unsaid", "a.go", head + "\n\n// Structure: parallel to x.ts (lib) — pins.\n\npackage a\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"structure malformed", "a.go", head + "\n\n// Structure: as x.ts.\n\npackage a\n", "\n" + worksHeading + "\n", "want \"Structure: parallel"},
		{"test names it", "a_test.go", head + "\n\npackage a\n\n// The value is that of lib.\nvar F int\n", "\n" + worksHeading + "\n", "names lib, its copyright line does not"},
		{"page without the work", "a.go", head + portions + lib.notice + ".\n\npackage a\n", "\n" + worksHeading + "\n", "lib: listed is false"},
		{"page with another", "a.go", head + "\n\npackage a\n", page, "lib: listed is true"},
		{"page with an unknown", "a.go", head + "\n\npackage a\n", "\n" + worksHeading + "\n\n### foo — MIT\n", "\"foo — MIT\" is no work"},
		{"page without the notice", "a.go", head + portions + lib.notice + ".\n\npackage a\n", "\n" + worksHeading + "\n\n### lib — MIT\n\n[text](licenses/lib)\n", "does not give its notice"},
		{"page without the file", "a.go", head + portions + lib.notice + ".\n\npackage a\n", strings.Replace(page, "a.go", "b.go", 1), "does not list a.go"},
		{"page with a file too many", "a.go", head + portions + lib.notice + ".\n\npackage a\n", strings.Replace(page, "a.go", "a.go`, `b.go", 1), "lists b.go, which does not name it"},
		{"page without the text", "a.go", head + portions + lib.notice + ".\n\npackage a\n", "\n" + worksHeading + "\n\n### lib — MIT\n\n" + lib.notice + "\n", "does not link licenses/lib"},
		{"text not in the tree", "a.go", head + portions + other.notice + ".\n\npackage a\n", "\n" + worksHeading + "\n\n### other — MIT\n\n" + other.notice + " [text](licenses/other)\n", "licenses/other is not in the tree"},
	} {
		tr := &tree{
			files:    map[string]string{c.name: c.text, notices: c.page, "licenses/lib": "MIT"},
			works:    []work{lib, other},
			unheaded: []row{{notices, "-", "a page"}, {"licenses/", "-", "texts"}},
		}
		found, used := tr.checkHeads()
		found = append(found, tr.checkNotices(used)...)
		if c.want == "" && len(found) > 0 || c.want != "" && !strings.Contains(strings.Join(found, "\n"), c.want) {
			t.Errorf("%s: want %q, got %q", c.about, c.want, found)
		}
	}
	for text, want := range map[string]int{
		"(SR-P1-sup-19)": 1, "finding F6": 1, "now (question\n// 30): those": 1, "a bump, no brief": 1, "review finding #127": 1, "brief S13 §2": 1, "concept v8 B.1": 1, "docs/concept-u2-controller.md": 0, "HR-P3-sup-47": 1, "UR-P4-test-322": 1,
		"the finding says so": 0, "ADR 0083 decision 3": 0, "schema version 15": 0, "notes/parity/by_design.md": 0,
	} {
		tr := &tree{files: map[string]string{"a.md": text, "b/c.md": "finding 1"}, labelled: []row{{path: "b/"}}}
		if got := tr.checkLabels(); len(got) != want {
			t.Errorf("the labels of %q are %q, want %d", text, got, want)
		}
	}
	shipped := &tree{works: []work{lib, other}, files: map[string]string{
		"ui/a.go": head + portions + lib.notice + ".\n\npackage a\n", "ui/b.go": head + portions + other.notice + ".\n\npackage a\n",
		"ui/" + notices: "other, Copyright (c)\n2021 Other",
	}}
	if got := shipped.checkPackages(); len(got) != 1 || !strings.Contains(got[0], "does not name lib") {
		t.Errorf("the page of a package: %q, want lib missing", got)
	}
	if got := (&tree{labelled: []row{{path: "b/"}}}).checkLabels(); len(got) != 1 {
		t.Errorf("a row without a label: %q", got)
	}
}
