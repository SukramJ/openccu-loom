// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// privateFile is a file under construction that only its owner can read. It
// takes the name it is meant for when it is complete.
type privateFile struct {
	*os.File
	dest string // "" when the target is written directly
	done bool
}

// createPrivateFile starts the file dest. What is written goes to a temporary
// file beside it, mode 0600, which Commit renames onto dest: opening an existing
// dest would keep that file's mode. A link is followed, and a target that is no
// regular file, such as /dev/stdout, is written directly.
func createPrivateFile(dest string) (*privateFile, error) {
	info, err := os.Stat(dest)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	case !info.Mode().IsRegular():
		f, err := os.OpenFile(dest, os.O_WRONLY, 0) //nolint:gosec // operator-controlled destination path
		if err != nil {
			return nil, err
		}
		return &privateFile{File: f}, nil
	default:
		if dest, err = filepath.EvalSymlinks(dest); err != nil {
			return nil, err
		}
	}
	f, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".tmp-*")
	if err != nil {
		return nil, err
	}
	return &privateFile{File: f, dest: dest}, nil
}

// Commit closes the file and gives it its name.
func (p *privateFile) Commit() error {
	if err := p.Close(); err != nil {
		return err
	}
	if p.dest != "" {
		if err := os.Rename(p.Name(), p.dest); err != nil {
			return err
		}
	}
	p.done = true
	return nil
}

// Abort drops a file that was not committed; after Commit it does nothing.
func (p *privateFile) Abort() {
	if p.done {
		return
	}
	p.done = true
	_ = p.Close()
	if p.dest != "" {
		_ = os.Remove(p.Name())
	}
}
