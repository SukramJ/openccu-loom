// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rega

import "strings"

// CleanupScriptForSessionRecorder reduces a ReGa script body to its first line
// (the script's name header) plus the lines that declare a parameter (prefix
// "!# param:"), a short form that still identifies the script and its inputs.
//
// An empty script yields the empty string. No production code calls it.
func CleanupScriptForSessionRecorder(script string) string {
	lines := strings.Split(script, "\n")
	if len(lines) == 0 {
		return ""
	}
	// A trailing newline makes strings.Split yield an empty last element;
	// trim it.
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return ""
	}
	result := make([]string, 0, len(lines))
	// Keep the first line (script name / identifier header).
	result = append(result, lines[0])
	// Keep any subsequent lines that declare a parameter.
	for _, line := range lines[1:] {
		if strings.HasPrefix(line, "!# param:") {
			result = append(result, line)
		}
	}
	return strings.Join(result, "\n")
}
