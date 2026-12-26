// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package pairingcode holds the six-digit code derivation of the pairing
// protocol (docs/adr/0076-client-pairing.md). It is a stdlib-only leaf that
// the daemon's own pairing server (internal/pairing) and the remote add-on's
// proxy (internal/remoteproxy) share; the proxy must stay free of the
// daemon's auth stack.
package pairingcode

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
)

// Code derives the six digits a person compares. It hashes both nonces and
// the certificate fingerprint with SHA-256, in the order of the parameters,
// and keeps the last six decimal digits of the leading 32 bits (big-endian),
// with leading zeros.
//
// fingerprint is the SHA-256 of the DER certificate in use, empty over plain
// HTTP; a man in the middle serves another certificate and so gets another
// code. Trying certificates until the code fits does not work either: the
// client has fixed clientNonce by sending its hash before nonce is known, and
// discloses it only with the first poll.
func Code(nonce, clientNonce, fingerprint []byte) string {
	h := sha256.New()
	h.Write(nonce)
	h.Write(clientNonce)
	h.Write(fingerprint)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(h.Sum(nil)[:4])%1_000_000)
}
