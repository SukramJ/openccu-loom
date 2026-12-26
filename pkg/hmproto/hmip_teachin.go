// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from OpenCCU-Base (src/webui), Apache-2.0.

package hmproto

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// hmipKeyBase32Alphabet is the 32-character alphabet printed on HmIP
// device labels. It has no D, I, O and V. It is the alphabet of
// convertHmIPKeyBase32ToBase16 in the CCU WebUI (OpenCCU-Base,
// src/webui/www_source/config/js/ic_common.js:1181-1231).
const hmipKeyBase32Alphabet = "0123456789ABCEFGHJKLMNPQRSTUWXYZ"

// stripKeySeparators removes the dashes and spaces operators copy from a
// device label and uppercases the rest. The CCU WebUI removes every
// character that is no letter or digit (src/webui/www/config/cp_add_device.cgi);
// here any other separator stays in and the validation refuses it.
func stripKeySeparators(s string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(s))
}

// NormalizeSGTIN canonicalises an HmIP SGTIN as entered by an operator:
// dashes and spaces are stripped, the rest is uppercased and must be
// exactly 24 hex characters — the shape `Interface.setInstallModeHMIP`
// expects in its `address` parameter.
func NormalizeSGTIN(s string) (string, error) {
	v := stripKeySeparators(s)
	if len(v) != 24 {
		return "", fmt.Errorf("sgtin must be 24 hex characters, got %d", len(v))
	}
	if !isUpperHex(v) {
		return "", errors.New("sgtin contains non-hex characters")
	}
	return v, nil
}

// NormalizeHmIPKey canonicalises an HmIP device key: a 32-hex-character
// key passes through (uppercased, separators stripped); the shorter
// Base32 form printed on device labels is decoded with the CCU WebUI's
// algorithm — right-to-left 5-bit accumulation, flushed into a
// 16-byte buffer from the rightmost byte while more than 8 bits are
// pending, without a final flush — so the resulting key matches the CCU
// byte-for-byte, including the 0x00 lead-in bytes short labels produce.
// Unlike the WebUI's function, which skips an unknown character and stops
// writing when the buffer is full, this one refuses both with an error.
func NormalizeHmIPKey(s string) (string, error) {
	v := stripKeySeparators(s)
	if v == "" {
		return "", errors.New("key is empty")
	}
	if len(v) >= 32 {
		if len(v) == 32 && isUpperHex(v) {
			return v, nil
		}
		return "", fmt.Errorf("key must be 32 hex characters or the shorter label form, got %d characters", len(v))
	}
	var buf [16]byte
	pos := len(buf) - 1
	value := 0
	bits := 0
	for i := len(v) - 1; i >= 0; i-- {
		idx := strings.IndexByte(hmipKeyBase32Alphabet, v[i])
		if idx < 0 {
			return "", fmt.Errorf("key contains invalid character %q", string(v[i]))
		}
		value |= idx << bits
		bits += 5
		for bits > 8 {
			if pos < 0 {
				return "", errors.New("key label form too long")
			}
			buf[pos] = byte(value & 0xff)
			pos--
			value >>= 8
			bits -= 8
		}
	}
	return strings.ToUpper(hex.EncodeToString(buf[:])), nil
}

// isUpperHex reports whether v consists solely of 0-9 / A-F.
func isUpperHex(v string) bool {
	for i := range len(v) {
		c := v[i]
		if (c < '0' || c > '9') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}
