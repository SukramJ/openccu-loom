// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build ignore

// gen_third_party_licenses — write licenses/THIRD-PARTY-LICENSES.txt from the
// modules the shipped binaries link and the packages the bundler puts into the
// web interface. Needs assets/ui/node_modules as `npm ci` leaves it. Run from
// the repo root:
//
//	go run ./script/gen_third_party_licenses.go
//
// TestFileMatchesTheModules and TestFileMatchesThePackageLock fail while the
// checked-in file differs from go.mod or package-lock.json.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/SukramJ/openccu-loom/script/thirdparty"
)

func main() {
	page, err := thirdparty.Page(context.Background(), ".")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.FromSlash(thirdparty.File), page, 0o644); err != nil {
		log.Fatal(err)
	}
}
