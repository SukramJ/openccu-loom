// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"strings"
	"testing"
)

// TestYAMLErrorsQuoteNothingFromTheFile pins that a configuration that does not
// parse is reported with the line and without the text that stands there, by
// both readers of the file.
func TestYAMLErrorsQuoteNothingFromTheFile(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ yaml, line string }{
		"key twice":              {"north:\n  rest:\n    auth:\n      tokens:\n        S3cret: a\n        S3cret: b\n", "line 6"},
		"key twice, with quotes": {"north:\n  rest:\n    auth:\n      tokens:\n        'S3\"cret': a\n        'S3\"cret': b\n", "line 6"},
		"text for a number":      {"callback:\n  port: S3cret\n", "line 2"},
		"backtick in the value":  {"callback:\n  port: 'S3`cret'\n", "line 2"},
		"number by its tag":      {"callback:\n  port: !!int S3cret\n", ""},
		"tag of its own":         {"callback:\n  port: !S3cret 5x\n", "line 2"},
		"unknown anchor":         {"north:\n  mqtt:\n    password: *S3cret\n", ""},
	} {
		_, errFull := Parse([]byte(tc.yaml))
		if errFull == nil {
			t.Errorf("%s: Parse accepted it", name)
			continue
		}
		_, errBoot := ParseBootstrap([]byte(tc.yaml))
		for _, err := range []error{errFull, errBoot} {
			if err == nil {
				continue // the bootstrap reader does not know every field
			}
			msg := err.Error()
			if strings.Contains(msg, "cret") || strings.Contains(msg, "S3") {
				t.Errorf("%s: %q quotes the file", name, msg)
			}
			if !strings.Contains(msg, tc.line) {
				t.Errorf("%s: %q does not name %s", name, msg, tc.line)
			}
		}
	}
	if _, err := Parse([]byte("a: [1, 2\nb: 3\n")); err == nil || !strings.Contains(err.Error(), "',' or ']'") {
		t.Errorf("syntax error = %v, want what was expected", err)
	}
	if _, err := Parse([]byte("a:\n\t- b\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("syntax error = %v, want the line", err)
	}
}
