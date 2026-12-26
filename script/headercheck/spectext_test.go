// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package headercheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"
)

// specEnv names the directory with the text of the Matter specification, which
// is not in the repository. No output shows a word of it.
const specEnv = "MATTER_SPEC_TEXT"

// specWords is the shortest run of words in a row that counts, specNumbers how
// many of them may be numbers.
const (
	specWords   = 8
	specNumbers = 2
)

// specTitles are the documents, by the name on their title pages.
var specTitles = []string{
	"Matter-1.6.1-Core-Specification", "Matter-1.6.1-Application-Cluster-Specification",
	"Matter-1.6.1-Device-Library-Specification", "Matter-1.6.1-Standard-Namespaces",
}

var (
	specWord    = regexp.MustCompile(`[\pL\pN]+`)
	specHeading = regexp.MustCompile(`^\s*(\d+(?:\.\d+)+)\.?\s+\p{Lu}`)
)

// eachRun calls f with every specWords words in a row and the line of the
// first. A comment sign is no word, so a sentence is found however it is
// wrapped.
func eachRun(text string, f func(run string, line int)) {
	var words []string
	var lines []int
	for i, line := range strings.Split(strings.ReplaceAll(text, "\u00ad", ""), "\n") {
		for _, w := range specWord.FindAllString(strings.ToLower(line), -1) {
			words, lines = append(words, w), append(lines, i+1)
		}
	}
	for i := range max(0, len(words)-specWords+1) {
		run, numbers := words[i:i+specWords], 0
		for _, w := range run {
			if !strings.ContainsFunc(w, unicode.IsLetter) {
				numbers++
			}
		}
		if numbers <= specNumbers {
			f(strings.Join(run, " "), lines[i])
		}
	}
}

// specIndex is the place in the specification of every run of its words.
type specIndex map[string]string

func (x specIndex) add(title, text string) {
	lines := strings.Split(text, "\n")
	sections := make([]string, len(lines))
	at := "front matter"
	for i, line := range lines {
		if m := specHeading.FindStringSubmatch(line); m != nil {
			at = "§" + m[1]
		}
		sections[i] = at
	}
	eachRun(text, func(run string, line int) { x[run] = title + " " + sections[line-1] })
}

// find are the lines of a text that have a run, each once.
func (x specIndex) find(name, text string) (out []string) {
	last := 0
	eachRun(text, func(run string, line int) {
		if where := x[run]; where != "" && line != last {
			out, last = append(out, fmt.Sprintf("%s:%d: %d words or more of %s", name, line, specWords, where)), line
		}
	})
	return out
}

// TestSpecificationText compares the tracked text with the specification's:
// the tree cites sections and names and has no sentence of it. `make
// spectext-check` runs it and fails without the texts.
func TestSpecificationText(t *testing.T) {
	from := os.Getenv(specEnv)
	if from == "" {
		t.Skipf("%s names no directory with the text of the specification: not compared", specEnv)
	}
	files, err := filepath.Glob(filepath.Join(from, "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	x := specIndex{}
	var read []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, title := range specTitles {
			if strings.Contains(text[:min(len(text), 1000)], title) && !slices.Contains(read, title) {
				read = append(read, title)
				x.add(title, text)
			}
		}
	}
	if len(read) != len(specTitles) {
		t.Fatalf("%s has %v, want %v", from, read, specTitles)
	}
	tr, compared := readTree(t), 0
	verbatim := readRows(t, "verbatim.tsv", 2)
	for _, name := range tr.names() {
		if tr.files[name] == "" || slices.ContainsFunc(verbatim, func(c []string) bool { return row{path: c[0]}.covers(name) }) {
			continue
		}
		compared++
		for _, p := range x.find(name, tr.files[name]) {
			t.Error(p)
		}
	}
	t.Logf("%d files compared with %d runs of %d documents", compared, len(x), len(read))
}

// TestSpecificationTextFinds plants a sentence of a stand-in text.
func TestSpecificationTextFinds(t *testing.T) {
	x := specIndex{}
	x.add("Doc", "1.2. Lamps\n\nThe lamp turns green when seven\nbirds have crossed the old bridge.\n")
	for text, want := range map[string]int{
		"// The lamp turns green when\n// seven birds have crossed it.\n": 1,
		"var s = \"the lamp turns green when seven birds have\"\n":        1,
		"// Seven birds cross, and the lamp is green (1.2).\n":            0,
		"// The lamp turns green when seven birds.\n":                     0,
	} {
		got := x.find("a.go", text)
		if len(got) != want || want > 0 && got[0] != "a.go:1: 8 words or more of Doc §1.2" {
			t.Errorf("find(%q) = %q, want %d", text, got, want)
		}
	}
}
