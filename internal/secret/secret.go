// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package secret provides at-rest encryption for secret-classed config
// values stored in the database. See ADR 0027.
//
// The master key is resolved hybrid: the OPENCCU_LOOM_SECRET_KEY env var
// (base64-encoded 32 bytes) takes precedence; otherwise an auto-generated
// key file lives under the data directory. When no key can be resolved or
// created, [Load] returns an unavailable [Cipher] that passes values
// through unchanged, so encryption is a hardening layer rather than a
// boot dependency (the resilient fallback in ADR 0027).
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

const (
	// EnvKeyVar is the environment variable holding a base64-encoded
	// 32-byte master key. When set it wins over the key file.
	EnvKeyVar = "OPENCCU_LOOM_SECRET_KEY"
	// KeyFileName is the auto-generated key file under the data dir.
	KeyFileName = "secret.key"
	// PendingKeyFileName holds the next master key while a rotation runs
	// (ADR 0092): it exists from the rotation's first write until every
	// store opens under it, and then replaces KeyFileName.
	PendingKeyFileName = "secret.key.next"
	// encPrefix tags a sealed value. Versioned so the scheme can evolve.
	encPrefix = "enc:v1:"
	keySize   = 32 // AES-256
)

// Cipher seals and opens secret strings with AES-256-GCM. A nil or
// unavailable Cipher passes values through unchanged, so callers never
// need to special-case the no-key path.
type Cipher struct {
	aead cipher.AEAD // nil when unavailable
	// key is the master key the AEAD runs under, kept for DeriveKey.
	key []byte
}

// Available reports whether a usable master key was resolved.
func (c *Cipher) Available() bool { return c != nil && c.aead != nil }

// Load resolves the master key and returns a Cipher. It returns an error
// only for a present-but-malformed OPENCCU_LOOM_SECRET_KEY (an operator
// mistake worth surfacing loudly). The "no key / cannot persist a key
// file" case is not an error: it logs a warning and returns an
// unavailable Cipher that stores values in plaintext.
func Load(dataDir string, getenv func(string) string, logger *slog.Logger) (*Cipher, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if logger == nil {
		logger = slog.Default()
	}

	if raw := strings.TrimSpace(getenv(EnvKeyVar)); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != keySize {
			return nil, fmt.Errorf("secret: %s must be base64-encoded %d bytes", EnvKeyVar, keySize)
		}
		return newCipher(key)
	}

	key, err := loadOrCreateKeyFile(dataDir)
	if err != nil {
		logger.Warn("secret.key_unavailable",
			slog.String("err", err.Error()),
			slog.String("effect", "config secrets stored in plaintext"))
		return &Cipher{}, nil
	}
	return newCipher(key)
}

// LoadExisting resolves the master key the way [Load] does but never
// creates one: the environment variable, else an existing
// <dataDir>/secret.key, else [ErrNoKey]. Command-line paths that seal or
// open an archive use it — a `backup create` run from a shell without the
// daemon's OPENCCU_LOOM_SECRET_KEY used to mint a fresh secret.key and seal
// the archive under it, while the operator preserved the environment value
// they had provisioned; the only key that opened the archive was the file
// nobody knew had been created.
func LoadExisting(dataDir string, getenv func(string) string) (*Cipher, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	if raw := strings.TrimSpace(getenv(EnvKeyVar)); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != keySize {
			return nil, fmt.Errorf("secret: %s must be base64-encoded %d bytes", EnvKeyVar, keySize)
		}
		return newCipher(key)
	}
	path := filepath.Join(dataDir, KeyFileName)
	raw, err := os.ReadFile(path) //nolint:gosec // dataDir is operator-controlled
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: neither %s nor %s", ErrNoKey, EnvKeyVar, path)
		}
		return nil, fmt.Errorf("secret: read %s: %w", path, err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("secret: %s must hold a base64-encoded %d-byte key", path, keySize)
	}
	return newCipher(key)
}

// ErrNoKey is returned by [LoadExisting] when no master key is provisioned.
var ErrNoKey = errors.New("secret: no master key provisioned")

func newCipher(key []byte) (*Cipher, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secret: new cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secret: new gcm: %w", err)
	}
	return &Cipher{aead: aead, key: append([]byte(nil), key...)}, nil
}

// NewCipher returns a Cipher over key, a raw 32-byte master key: the
// rotation opens the stores under the old key and seals them under the new
// one (ADR 0092).
func NewCipher(key []byte) (*Cipher, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("secret: a master key is %d bytes, got %d", keySize, len(key))
	}
	return newCipher(key)
}

// GenerateKey returns a fresh random master key.
func GenerateKey() ([]byte, error) {
	key := make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("secret: generate key: %w", err)
	}
	return key, nil
}

// EncodeKey is a master key in the form OPENCCU_LOOM_SECRET_KEY and the key
// file carry: standard base64.
func EncodeKey(key []byte) string { return base64.StdEncoding.EncodeToString(key) }

// DecodeKey parses a master key in EncodeKey's form.
func DecodeKey(s string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("secret: a master key is base64-encoded %d bytes", keySize)
	}
	return key, nil
}

// WriteKeyFile writes key to path, mode 0600, through a temporary file and
// a rename, so a crash leaves either the old file or the whole new one.
func WriteKeyFile(path string, key []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(EncodeKey(key)+"\n"), 0o600); err != nil {
		return fmt.Errorf("secret: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("secret: install %s: %w", path, err)
	}
	return nil
}

// ReadKeyFile reads a key file in WriteKeyFile's form.
func ReadKeyFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // a path under the operator's data_dir
	if err != nil {
		return nil, err
	}
	key, err := DecodeKey(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return key, nil
}

// DeriveKey derives a 32-byte key for one use of the master key with
// HKDF-SHA256, label naming the use: each use gets a key of its own, and
// none of them reveals the master key or another use's key. The Matter
// credential store is sealed under such a key (ADR 0092). An unavailable
// Cipher has no key to derive from and returns ErrNoKey.
func (c *Cipher) DeriveKey(label string) ([]byte, error) {
	if !c.Available() {
		return nil, ErrNoKey
	}
	key, err := hkdf.Key(sha256.New, c.key, nil, label, keySize)
	if err != nil {
		return nil, fmt.Errorf("secret: derive %q: %w", label, err)
	}
	return key, nil
}

// loadOrCreateKeyFile reads <dataDir>/secret.key, generating it (mode
// 0600) on first use. A malformed existing file is an error.
func loadOrCreateKeyFile(dataDir string) ([]byte, error) {
	if dataDir == "" {
		return nil, errors.New("no data_dir for key file")
	}
	path := filepath.Join(dataDir, KeyFileName)
	//nolint:gosec // path is data_dir (operator-controlled config) + a constant filename; see #20
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		key, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if derr != nil || len(key) != keySize {
			return nil, fmt.Errorf("key file %s is malformed", path)
		}
		return key, nil
	case errors.Is(err, os.ErrNotExist):
		// fall through to creation
	default:
		return nil, fmt.Errorf("read key file: %w", err)
	}

	key := make([]byte, keySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("generate key: %w", err)
	}
	enc := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(enc+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("write key file: %w", err)
	}
	return key, nil
}

// Seal encrypts plaintext into the enc:v1: envelope. An empty string
// returns empty (so env-only secrets stay absent from the DB); an
// already-sealed value is returned unchanged (idempotent); an unavailable
// Cipher returns the plaintext unchanged (resilient fallback).
func (c *Cipher) Seal(plaintext string) (string, error) {
	if plaintext == "" || !c.Available() || c.isEnvelope(plaintext) {
		return plaintext, nil
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("secret: nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return encPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// isEnvelope reports whether s has the form Seal produces: the prefix and a
// base64 body long enough for the nonce and the authentication tag. The
// prefix alone may begin a secret somebody chose. Whether this key opens the
// envelope is not asked: one sealed under another key must stay as it is.
func (c *Cipher) isEnvelope(s string) bool {
	body, ok := strings.CutPrefix(s, encPrefix)
	if !ok {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(body)
	return err == nil && len(raw) >= c.aead.NonceSize()+c.aead.Overhead()
}

// Open decrypts an enc:v1: envelope. A value without the prefix is
// returned unchanged (plaintext passthrough / pre-encryption rows). A
// prefixed value with no available key is an error — the data cannot be
// recovered without the master key.
func (c *Cipher) Open(stored string) (string, error) {
	if !strings.HasPrefix(stored, encPrefix) {
		return stored, nil
	}
	if !c.Available() {
		return "", errors.New("secret: encrypted value but no master key available")
	}
	raw, err := base64.StdEncoding.DecodeString(stored[len(encPrefix):])
	if err != nil {
		return "", fmt.Errorf("secret: decode: %w", err)
	}
	ns := c.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("secret: ciphertext too short")
	}
	pt, err := c.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("secret: open: %w", err)
	}
	return string(pt), nil
}
