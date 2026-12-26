// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package auth

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestPersonalSchemes says for every scheme whether it stands for a person
// who logged in. The schemes are read from the source, so a new one fails
// here until somebody decides about it.
func TestPersonalSchemes(t *testing.T) {
	t.Parallel()
	want := map[Scheme]bool{
		SchemeBasic:         true,
		SchemeSession:       true,
		SchemeOIDC:          true,
		SchemeIngress:       true,
		SchemeOcculite:      true,
		SchemeBearer:        false,
		SchemeOcculiteToken: false,
	}
	declared := declaredSchemes(t)
	if got, listed := slices.Sorted(slices.Values(declared)), slices.Sorted(maps.Keys(want)); !slices.Equal(got, listed) {
		t.Errorf("declared schemes = %q, decided here = %q", got, listed)
	}
	for scheme, personal := range want {
		if scheme.Personal() != personal {
			t.Errorf("%q: Personal() = %v, want %v", scheme, !personal, personal)
		}
	}
	for _, scheme := range []Scheme{"", "unheard-of", "Basic", "basic "} {
		if scheme.Personal() {
			t.Errorf("%q: Personal() = true, want false for a scheme nobody declared", scheme)
		}
	}
}

// declaredSchemes returns the value of every constant of type Scheme in the
// package.
func declaredSchemes(t *testing.T) []Scheme {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("list the package: %d files, %v", len(files), err)
	}
	var out []Scheme
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			// Every declaration of a scheme has the type and one literal, or
			// this test does not see it and must not pass.
			if typ, ok := spec.Type.(*ast.Ident); !ok || typ.Name != "Scheme" {
				if strings.HasPrefix(spec.Names[0].Name, "Scheme") {
					t.Errorf("%s: %s has no explicit type Scheme", name, spec.Names[0].Name)
				}
				return true
			}
			for _, v := range spec.Values {
				lit, ok := v.(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: %s is not a literal", name, spec.Names[0].Name)
					continue
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				out = append(out, Scheme(value))
			}
			return true
		})
	}
	return out
}
