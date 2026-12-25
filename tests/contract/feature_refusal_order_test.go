// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestRESTNamesTheMissingFeatureBeforeUnsupported pins that a REST handler
// asks for the feature refusal before it maps the unsupported sentinel. The
// refusal wraps that sentinel, so a handler that looks at the sentinel first
// answers 422 without the code, key and reason a client reads.
func TestRESTNamesTheMissingFeatureBeforeUnsupported(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(repoRoot(t), "internal", "north", "rest", "handlers")
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			refusal := token.NoPos
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch pkg, _ := sel.X.(*ast.Ident); {
				case sel.Sel.Name == "WriteFeatureUnavailable" && refusal == token.NoPos:
					refusal = sel.Pos()
				case sel.Sel.Name == "ErrUnsupported" && pkg != nil && (pkg.Name == "backends" || pkg.Name == "hmerr"):
					checked++
					if refusal == token.NoPos {
						t.Errorf("%s: %s maps ErrUnsupported without problem.WriteFeatureUnavailable before it", fset.Position(sel.Pos()), fn.Name.Name)
					}
				}
				return true
			})
		}
	}
	if checked < 10 {
		t.Fatalf("found %d uses of ErrUnsupported, want at least 10: the scan no longer sees the handlers", checked)
	}
}
