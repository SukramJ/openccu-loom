// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package editorsign

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"testing"
)

var updateVector = flag.Bool("update-vector", false, "rewrite testdata/vector.json")

// vector is one signature a client can check its own implementation with. It
// is made with a test key, never with the release key.
type vector struct {
	Module    string `json:"module"`
	Message   string `json:"message"`
	KeyID     string `json:"key_id"`
	PublicKey []byte `json:"public_key"`
	Signature []byte `json:"signature"`
}

func testKey(fill byte) (ed25519.PrivateKey, Key) {
	private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{fill}, ed25519.SeedSize))
	return private, Key{ID: "test", Public: private.Public().(ed25519.PublicKey)}
}

func TestSignatureVectorIsStable(t *testing.T) {
	private, key := testKey(1)
	module := []byte("export const editor = 1;\n")
	sig, err := Sign(private, key, module)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.MarshalIndent(vector{string(module), string(Message(module)), key.ID, key.Public, sig.Value}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	if *updateVector {
		if err := os.WriteFile("testdata/vector.json", got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile("testdata/vector.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the format changed; clients in the field check the old one:\n%s", got)
	}
}

func TestVerifyRefusesWhatWasNotSigned(t *testing.T) {
	private, key := testKey(1)
	_, other := testKey(2)
	module := []byte("export const editor = 1;")
	sig, err := Sign(private, key, module)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(key, sig, module); err != nil {
		t.Fatalf("own signature refused: %v", err)
	}
	renamed := key
	renamed.ID = "other"
	for name, err := range map[string]error{
		"changed module":    Verify(key, sig, []byte("export const editor = 2;")),
		"other key":         Verify(other, sig, module),
		"other key ID":      Verify(renamed, sig, module),
		"empty signature":   Verify(key, Signature{KeyID: key.ID}, module),
		"key without bytes": Verify(Key{ID: key.ID}, sig, module),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestSignRefusesAKeyOfAnotherPair(t *testing.T) {
	private, _ := testKey(1)
	_, other := testKey(2)
	if _, err := Sign(private, other, []byte("x")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestReleaseKeyIsUsable(t *testing.T) {
	if _, err := ReleaseKey(); err != nil {
		t.Fatal(err)
	}
}
