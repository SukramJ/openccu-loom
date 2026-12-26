// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package codes

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

// TestVerifyPINRefusesParametersOutsideTheBounds gives VerifyPIN hashes that
// a damaged or edited database can hold. None may match, crash the daemon or
// make it derive with more memory or passes than the bounds allow. Where the
// value can be derived with, the hash is the right one for the PIN, so that
// only the bound refuses it.
func TestVerifyPINRefusesParametersOutsideTheBounds(t *testing.T) {
	t.Parallel()
	const pin = "1234"
	b64 := base64.RawStdEncoding.EncodeToString
	encode := func(version int, m, t, p uint32, salt, key []byte) string {
		return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", version, m, t, p, b64(salt), b64(key))
	}
	derived := func(m, t, p uint32, saltLen, keyLen int) string {
		salt := make([]byte, saltLen)
		return encode(argon2.Version, m, t, p, salt, argon2.IDKey([]byte(pin), salt, t, m, uint8(p), uint32(keyLen))) //nolint:gosec // G115: small test values
	}
	salt, key := make([]byte, 16), make([]byte, 32)
	valid := derived(8, 1, 1, 16, 32)
	parts := strings.Split(valid, "$")
	replace := func(i int, field string) string {
		out := append([]string(nil), parts...)
		out[i] = field
		return strings.Join(out, "$")
	}

	for name, hash := range map[string]string{
		"smallest":               valid,
		"bigger than HashPIN":    derived(2*argon2Memory, 2, 8, 32, 64),
		"shortest salt and key":  derived(64, 1, 1, 8, 16),
		"most passes":            derived(64, 16, 1, 16, 32),
		"most threads":           derived(128, 1, 16, 16, 32),
		"one HashPIN has issued": mustHash(t, pin),
	} {
		if !VerifyPIN(hash, pin) {
			t.Errorf("%s: the right PIN does not match %s", name, hash)
		}
	}
	for name, hash := range map[string]string{
		"no pass":                  encode(argon2.Version, 64, 0, 1, salt, key),
		"too many passes":          derived(64, 17, 1, 16, 32),
		"endless passes":           encode(argon2.Version, 64, 1<<32-1, 1, salt, key),
		"no thread":                encode(argon2.Version, 64, 1, 0, salt, key),
		"too many threads":         derived(136, 1, 17, 16, 32),
		"threads past one byte":    encode(argon2.Version, 4096, 1, 257, salt, key),
		"no memory":                encode(argon2.Version, 0, 1, 1, salt, key),
		"less memory than threads": encode(argon2.Version, 31, 1, 4, salt, key),
		"all the memory":           encode(argon2.Version, 1<<32-1, 1, 1, salt, key),
		"memory past the bound":    encode(argon2.Version, 256*1024+1, 1, 1, salt, key),
		"empty salt":               derived(64, 1, 1, 0, 32),
		"short salt":               derived(64, 1, 1, 7, 32),
		"long salt":                derived(64, 1, 1, 65, 32),
		"empty key":                encode(argon2.Version, 64, 1, 1, salt, nil),
		"short key":                derived(64, 1, 1, 16, 15),
		"long key":                 derived(64, 1, 1, 16, 65),
		"another version":          replace(2, "v=16"),
		"no version":               replace(2, "v="),
		"another algorithm":        replace(1, "argon2i"),
		"parameter missing":        replace(3, "m=8,t=1"),
		"negative parameter":       replace(3, "m=8,t=-1,p=1"),
		"parameters swapped":       replace(3, "t=1,m=8,p=1"),
		"salt not base64":          replace(4, "***"),
		"key not base64":           replace(5, "***"),
		"trailing field":           valid + "$",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, attempt := range []string{pin, ""} {
				if VerifyPIN(hash, attempt) {
					t.Errorf("%q matches %s", attempt, hash)
				}
			}
			if _, err := decodePINHash(hash); err == nil {
				t.Errorf("no error for %s", hash)
			}
		})
	}
}

func mustHash(t *testing.T, pin string) string {
	t.Helper()
	hash, err := HashPIN(pin)
	if err != nil {
		t.Fatalf("HashPIN: %v", err)
	}
	return hash
}
