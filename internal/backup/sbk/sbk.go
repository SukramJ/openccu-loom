// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package sbk inspects CCU system-backup archives.
//
// A .sbk is an uncompressed tar with four members every CCU writes:
// usr_local.tar.gz carries the configuration, signature is its signature,
// firmware_version holds the firmware's KEY=VALUE version data, and
// key_index records which system key signed it. OpenCCU builds it in
// buildroot-external/overlay/base-openccu/bin/createBackup.sh:75-109, adds
// signature.sha256 with the members' checksums and writes the VERSION line
// alone into firmware_version.
//
// The daemon cannot verify the signature — that needs the CCU's key
// material — so this package deliberately checks only what it can check
// honestly: that the archive is a readable tar carrying the members a
// restore needs, and what firmware it came from. That is enough to catch
// the failure this exists for, which is an operator uploading the wrong
// file. The CCU's own restore check reads the same members before it offers
// the restore (../OpenCCU-Base/src/webui/www/config/cp_security.cgi:373-410).
//
// An openccu-lite box whose owner switched backup encryption on serves its
// archive age-encrypted (".sbk.age"): the tar above, sealed to the box's own
// key. The daemon never holds that key, so it cannot look inside — it can
// only recognise the file as encrypted, which [Inspect] reports as
// [ErrEncrypted], and leave the decision to the box that can open it. The
// box itself decides by content, not by file name, so the daemon does too.
package sbk

import (
	"archive/tar"
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Extension is the filename suffix of a CCU system-backup archive. It is the
// one place the daemon decides what a backup file is called: the filesystem
// store recognises stored archives by it and builds their paths with it, and
// it is the suffix of both filenames that leave the daemon — the HTTP
// download name and the restore multipart name.
const Extension = ".sbk"

// Member names inside the archive, as written by the CCU.
const (
	memberConfig    = "usr_local.tar.gz"
	memberSignature = "signature"
	memberFirmware  = "firmware_version"
	memberKeyIndex  = "key_index"
)

// maxFirmwareVersionBytes bounds how much of firmware_version is read. The
// real file is at most a handful of KEY=VALUE lines; anything larger is malformed
// and must not be pulled into memory just to be parsed.
const maxFirmwareVersionBytes = 4 << 10

// ErrNotAnArchive reports input that is not a readable tar at all — the
// common case being a .tar.gz, an image, or a truncated download.
var ErrNotAnArchive = errors.New("sbk: not a readable tar archive")

// ErrEncrypted reports an age-encrypted archive. It is deliberately not a
// form of [ErrNotAnArchive]: the file is very likely a genuine backup, just
// one only the openccu-lite system holding its key can open, so callers
// decide what to do with it rather than refusing it as the wrong file.
var ErrEncrypted = errors.New("sbk: archive is encrypted")

// EncryptedSuffix is the filename suffix an encrypted archive carries after
// [Extension]. It names the file for an operator; detection never relies on
// it — see [IsEncrypted].
const EncryptedSuffix = ".age"

// The two forms an age file starts with: the binary header line and the
// ASCII-armored begin marker. They are the whole detection — nothing past
// them can be read without the key.
var encryptedPrefixes = [][]byte{
	[]byte("age-encryption.org/v1"),
	[]byte("-----BEGIN AGE ENCRYPTED FILE-----"),
}

// maxEncryptedPrefixLen is how many leading bytes [IsEncrypted] needs.
var maxEncryptedPrefixLen = func() int {
	n := 0
	for _, p := range encryptedPrefixes {
		n = max(n, len(p))
	}
	return n
}()

// IsEncrypted reports whether data — the whole archive or at least its
// leading bytes — starts like an age-encrypted file.
func IsEncrypted(data []byte) bool {
	for _, p := range encryptedPrefixes {
		if bytes.HasPrefix(data, p) {
			return true
		}
	}
	return false
}

// ErrIncomplete reports a readable tar that is missing a member the CCU's
// restore requires.
var ErrIncomplete = errors.New("sbk: archive is missing a required member")

// Info describes an inspected archive.
type Info struct {
	// FirmwareVersion is the VERSION= value from firmware_version, e.g.
	// "3.89.8.20260719". Empty when the member is absent or unparseable —
	// it is informational, not a gate.
	FirmwareVersion string
	// Product is the PRODUCT= value from firmware_version (e.g. "ova",
	// "HM-CCU3"). Empty when the archive does not carry it, which is the
	// case for one an OpenCCU wrote.
	Product string
	// Members lists the archive's top-level entries in the order found,
	// so a rejection message can say what was actually inside.
	Members []string
}

// Inspect validates that r carries a CCU system backup and reports what it
// found. It reads the archive once and streams it, so the caller's copy is
// the only full copy in memory.
//
// It returns [ErrEncrypted] when the input is an age-encrypted archive,
// [ErrNotAnArchive] when it is not a tar, and [ErrIncomplete] when the
// configuration archive or its signature is missing. A missing
// firmware_version is tolerated: the version is reported, never enforced.
func Inspect(r io.Reader) (Info, error) {
	var info Info
	br := bufio.NewReader(r)
	// Peek reports a short read for an input shorter than the prefix; what
	// it did return is still the input's start, which is all that matters.
	head, _ := br.Peek(maxEncryptedPrefixLen)
	if IsEncrypted(head) {
		return Info{}, ErrEncrypted
	}
	tr := tar.NewReader(br)
	var sawConfig, sawSignature bool
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			// A tar reader fails on the first header when the input is
			// something else entirely, which is the case worth naming.
			if len(info.Members) == 0 {
				return Info{}, fmt.Errorf("%w: %w", ErrNotAnArchive, err)
			}
			return Info{}, fmt.Errorf("sbk: reading archive: %w", err)
		}
		name := normaliseMember(hdr.Name)
		if name == "" {
			continue
		}
		info.Members = append(info.Members, name)
		switch name {
		case memberConfig:
			sawConfig = true
		case memberSignature:
			sawSignature = true
		case memberFirmware:
			info.FirmwareVersion, info.Product = parseFirmwareVersion(io.LimitReader(tr, maxFirmwareVersionBytes))
		case memberKeyIndex:
			// Recorded in Members; its content is the CCU's own key
			// bookkeeping and means nothing here.
		}
	}
	switch {
	case len(info.Members) == 0:
		return Info{}, fmt.Errorf("%w: archive is empty", ErrNotAnArchive)
	case !sawConfig:
		return Info{}, fmt.Errorf("%w: %s", ErrIncomplete, memberConfig)
	case !sawSignature:
		return Info{}, fmt.Errorf("%w: %s", ErrIncomplete, memberSignature)
	}
	return info, nil
}

// InspectBytes is [Inspect] over an in-memory archive.
func InspectBytes(data []byte) (Info, error) { return Inspect(bytes.NewReader(data)) }

// normaliseMember strips the leading "./" tar writers sometimes emit so a
// member matches regardless of how the archive was produced.
func normaliseMember(name string) string {
	return strings.TrimPrefix(strings.TrimSpace(name), "./")
}

// parseFirmwareVersion pulls VERSION= and PRODUCT= out of the CCU's
// /boot/VERSION copy. Unparseable content yields empty strings rather than
// an error: the version is reported to the operator, never enforced.
func parseFirmwareVersion(r io.Reader) (version, product string) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return "", ""
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "VERSION":
			version = value
		case "PRODUCT":
			product = value
		}
	}
	return version, product
}
