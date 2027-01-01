// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestIssueFormsNameTheUIAsItIsLabelled pins that the click paths in the issue
// forms use the SPA's own words. A reporter who does not know the daemon looks
// for exactly the word the form prints; a renamed page leaves them searching
// for a menu entry that does not exist, and the issue arrives without data.
func TestIssueFormsNameTheUIAsItIsLabelled(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "ui", "src", "lib", "i18n.ts"))
	if err != nil {
		t.Fatalf("read i18n.ts: %v", err)
	}
	src := string(raw)
	deStart := strings.Index(src, "const DE")
	if deStart < 0 {
		t.Fatal("i18n.ts: 'const DE' catalogue marker not found")
	}
	keys := []string{
		"sidebar.cluster.diagnose",
		"nav.diagnostics",
		"nav.logs",
		"nav.reports",
		"logs.default_level",
		"logs.download",
		"diagnostics.download_dump",
		"diagnostics.recordings.new_title",
		"diagnostics.recordings.type.rpc",
		"diagnostics.recordings.start",
		"diagnostics.recordings.section_title",
		"diagnostics.recordings.format_golden",
		"diagnostics.rpc_recording.stop",
		"reports.download_json",
		"reports.open_issue",
	}
	for _, c := range []struct{ form, catalogue string }{
		{"bug_report.yml", src[:deStart]},
		{"bug_report_de.yml", src[deStart:]},
	} {
		form, err := os.ReadFile(filepath.Join("..", "..", ".github", "ISSUE_TEMPLATE", c.form))
		if err != nil {
			t.Fatalf("read form: %v", err)
		}
		for _, key := range keys {
			m := regexp.MustCompile(`"` + regexp.QuoteMeta(key) + `":\s*"([^"]+)"`).FindStringSubmatch(c.catalogue)
			if m == nil {
				t.Errorf("%s: %s is not in the catalogue", c.form, key)
				continue
			}
			if !strings.Contains(string(form), "**"+m[1]+"**") {
				t.Errorf("%s: the form does not name %s as the UI does: **%s**", c.form, key, m[1])
			}
		}
	}
}
