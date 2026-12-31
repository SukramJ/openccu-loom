// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package editorsign signs the device editor's web component and checks the
// signature (ADR 0089). A release signs the module; a client that embeds the
// editor checks the signature against the public key it ships with.
//
// The package uses the standard library only: the release job that holds the
// private key runs it, and nothing else may run there.
package editorsign

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

// messagePrefix separates these signatures from any other use of the key and
// names the version of the format.
const messagePrefix = "openccu-loom-editor-v1\n"

// SignatureFile is the name of the signature next to the module.
const SignatureFile = "signature.json"

// errInvalid reports a signature that does not belong to the module.
var errInvalid = errors.New("editor signature does not match the module")

//go:embed key.json
var releaseKeyFile []byte

// Key is a public key and the short name a signature refers to it by.
//
// loom:reachable:reason="used by script/editor_signature.go, which the release workflow and the maintainer run; it carries //go:build ignore and the analyzer builds with -tags=!ignore, so no production edge to it can exist"
type Key struct {
	ID     string `json:"key_id"`
	Public []byte `json:"public_key"`
}

// Signature is the content of [SignatureFile].
type Signature struct {
	KeyID string `json:"key_id"`
	Value []byte `json:"signature"`
}

// Base64 is the signature in the encoding of the editor manifest.
func (s Signature) Base64() string { return base64.StdEncoding.EncodeToString(s.Value) }

// ReleaseKey returns the public key the releases are signed for.
//
// loom:reachable:reason="sole caller is script/editor_signature.go, which the release workflow and the maintainer run; it carries //go:build ignore and the analyzer builds with -tags=!ignore, so no production edge to it can exist"
func ReleaseKey() (Key, error) {
	var k Key
	if err := json.Unmarshal(releaseKeyFile, &k); err != nil {
		return Key{}, fmt.Errorf("editor release key: %w", err)
	}
	if k.ID == "" || len(k.Public) != ed25519.PublicKeySize {
		return Key{}, errors.New("editor release key: no key ID or no 32-byte public key")
	}
	return k, nil
}

// message returns the bytes that are signed for module: the prefix and the
// lower-case hex SHA-256 of the module, without a line break at the end.
func message(module []byte) []byte {
	sum := sha256.Sum256(module)
	return []byte(messagePrefix + hex.EncodeToString(sum[:]))
}

// Sign signs module with the private key that belongs to key. A private key of
// another pair is refused, because no client could check what it signs.
//
// loom:reachable:reason="sole caller is script/editor_signature.go, which the release workflow and the maintainer run; it carries //go:build ignore and the analyzer builds with -tags=!ignore, so no production edge to it can exist"
func Sign(private ed25519.PrivateKey, key Key, module []byte) (Signature, error) {
	if len(private) != ed25519.PrivateKeySize {
		return Signature{}, errors.New("editor signature: no Ed25519 private key")
	}
	if len(module) == 0 {
		return Signature{}, errors.New("editor signature: empty module")
	}
	sig := Signature{KeyID: key.ID, Value: ed25519.Sign(private, message(module))}
	if err := Verify(key, sig, module); err != nil {
		return Signature{}, fmt.Errorf("private key does not belong to %q: %w", key.ID, err)
	}
	return sig, nil
}

// Verify checks that sig is the signature of module under key.
//
// loom:reachable:reason="called by Sign and by script/editor_signature.go, which the release workflow and the maintainer run; it carries //go:build ignore and the analyzer builds with -tags=!ignore, so no production edge to it can exist"
func Verify(key Key, sig Signature, module []byte) error {
	if sig.KeyID != key.ID {
		return fmt.Errorf("%w: signed with key %q, want %q", errInvalid, sig.KeyID, key.ID)
	}
	if len(key.Public) != ed25519.PublicKeySize || !ed25519.Verify(key.Public, message(module), sig.Value) {
		return errInvalid
	}
	return nil
}
