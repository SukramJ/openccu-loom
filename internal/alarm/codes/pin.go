// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package codes

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters (notes/concepts/alarm-concept.md §11):
// time=1, memory=64 MiB, 4 threads, a 16-byte salt and a 32-byte
// derived key. VerifyPIN re-derives with the parameters embedded in
// the stored hash rather than these constants, so a future parameter
// bump never invalidates already-issued codes.
const (
	argon2Time    = 1
	argon2Memory  = 64 * 1024 // KiB
	argon2Threads = 4
	argon2SaltLen = 16
	argon2KeyLen  = 32
)

// Bounds of the parameters a stored hash may carry. They leave room for a
// stronger HashPIN and keep a damaged or edited row from driving the
// derivation: argon2 panics without a pass or a thread, a short or empty key
// is easy to match, and memory and passes are what a derivation costs.
const (
	argon2MaxTime    = 16
	argon2MaxMemory  = 256 * 1024 // KiB
	argon2MaxThreads = 16
	argon2MinSaltLen = 8
	argon2MaxSaltLen = 64
	argon2MinKeyLen  = 16
	argon2MaxKeyLen  = 64
)

// HashPIN derives an argon2id hash of pin using a fresh random salt and
// returns it in the standard PHC encoded form:
//
//	$argon2id$v=19$m=65536,t=1,p=4$<salt>$<hash>
//
// The encoded string carries everything VerifyPIN needs; nothing else
// is stored alongside a pin-kind alarm_codes row.
func HashPIN(pin string) (string, error) {
	salt := make([]byte, argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("codes: generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(pin), salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argon2Memory, argon2Time, argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(key),
	), nil
}

// VerifyPIN reports whether pin matches encoded, an argon2id hash
// produced by HashPIN. Comparison of the derived key against the
// stored key is constant-time; a malformed encoded value never
// matches. An empty encoded hash (non-pin code kinds) never matches.
func VerifyPIN(encoded, pin string) bool {
	if encoded == "" {
		return false
	}
	h, err := decodePINHash(encoded)
	if err != nil {
		return false
	}
	got := argon2.IDKey([]byte(pin), h.salt, h.time, h.memory, h.threads, uint32(len(h.key))) //nolint:gosec // G115: key length bound to a small hash size
	return subtle.ConstantTimeCompare(got, h.key) == 1
}

// decodedPINHash is the parsed form of a PHC-style argon2id encoding:
// the salt, the derived key, and the parameters used to derive it.
type decodedPINHash struct {
	salt, key    []byte
	time, memory uint32
	threads      uint8
}

// decodePINHash parses the PHC-style argon2id encoding HashPIN produces and
// refuses everything a derivation must not be started with.
func decodePINHash(encoded string) (decodedPINHash, error) {
	parts := strings.Split(encoded, "$")
	// parts[0] is the empty string before the leading '$'.
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return decodedPINHash{}, errors.New("codes: not an argon2id hash")
	}
	if v, ok := parseParam(parts[2], "v="); !ok || v != argon2.Version {
		return decodedPINHash{}, fmt.Errorf("codes: unsupported argon2 version %q", parts[2])
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return decodedPINHash{}, fmt.Errorf("codes: malformed hash parameters %q", parts[3])
	}
	m, mOK := parseParam(params[0], "m=")
	t, tOK := parseParam(params[1], "t=")
	p, pOK := parseParam(params[2], "p=")
	// RFC 9106 section 3.1 wants at least eight blocks of memory a thread.
	if !mOK || !tOK || !pOK || t < 1 || t > argon2MaxTime ||
		p < 1 || p > argon2MaxThreads || m < 8*p || m > argon2MaxMemory {
		return decodedPINHash{}, fmt.Errorf("codes: hash parameters out of bounds %q", parts[3])
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return decodedPINHash{}, fmt.Errorf("codes: decode salt: %w", err)
	}
	if len(salt) < argon2MinSaltLen || len(salt) > argon2MaxSaltLen {
		return decodedPINHash{}, fmt.Errorf("codes: salt of %d bytes", len(salt))
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return decodedPINHash{}, fmt.Errorf("codes: decode key: %w", err)
	}
	if len(key) < argon2MinKeyLen || len(key) > argon2MaxKeyLen {
		return decodedPINHash{}, fmt.Errorf("codes: key of %d bytes", len(key))
	}
	return decodedPINHash{salt: salt, key: key, time: t, memory: m, threads: uint8(p)}, nil
}

// parseParam extracts the unsigned integer value of a "<prefix><n>"
// PHC parameter fragment (e.g. "m=65536").
func parseParam(field, prefix string) (uint32, bool) {
	if !strings.HasPrefix(field, prefix) {
		return 0, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(field, prefix), 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(n), true
}
