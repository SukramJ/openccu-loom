// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package hmlog

import "crypto/sha256"

// sha256Sum returns the first six bytes of the SHA-256 digest of b, the
// length [AnonymiseToken] renders as twelve hex digits.
func sha256Sum(b []byte) [6]byte {
	full := sha256.Sum256(b)
	var out [6]byte
	copy(out[:], full[:6])
	return out
}
