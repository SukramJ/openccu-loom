// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"errors"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// Tag and value in "cannot unmarshal !!str `value` into int" and
	// "cannot decode !!str `value` as a !!int". A tag can come from the file: a
	// value that begins with an exclamation mark is one.
	yamlScalar = regexp.MustCompile("(?s)(cannot (?:unmarshal|decode)) .*?(?: `.*`)? (into|as an?) ")
	// A key in "mapping key \"key\" already defined" and the like.
	yamlDoubleQuoted = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)
	// A name in "unknown anchor 'name' referenced"; the punctuation in "did not
	// find expected ',' or ']'" is none.
	yamlSingleQuoted = regexp.MustCompile(`'[\w-]{2,}'`)
)

// withoutValues returns an error of the YAML decoder without what it quotes
// from the file. That can be a secret: a password that is no number where one
// is expected, or an API token, which is a key in its map. The line numbers
// stay.
func withoutValues(err error) error {
	var te *yaml.TypeError
	if errors.As(err, &te) {
		clean := make([]string, len(te.Errors))
		for i, msg := range te.Errors {
			clean[i] = maskQuoted(msg)
		}
		return &yaml.TypeError{Errors: clean}
	}
	if strings.HasPrefix(err.Error(), "yaml: ") {
		return errors.New(maskQuoted(err.Error()))
	}
	return err
}

func maskQuoted(msg string) string {
	msg = yamlScalar.ReplaceAllString(msg, "$1 the value $2 ")
	msg = yamlDoubleQuoted.ReplaceAllString(msg, "(not shown)")
	return yamlSingleQuoted.ReplaceAllString(msg, "(not shown)")
}
