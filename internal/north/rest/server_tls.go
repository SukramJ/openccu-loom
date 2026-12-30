// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// CertReloader holds the active TLS certificate behind an atomic pointer
// so it can be swapped without restarting the listener. The TLS stack
// calls GetCertificate on every handshake, and that is also where the
// on-disk pair is polled: an ACME client overwriting the files is
// picked up by the next handshake. This is the hot-reload path: the SPA
// shares the REST port, so rotating the certificate re-secures both at
// once with zero downtime.
type CertReloader struct {
	certPath string
	keyPath  string
	logger   *slog.Logger
	current  atomic.Pointer[tls.Certificate]

	// mu guards loaded, the stat fingerprint of the pair currently in
	// current. It is taken only around the fingerprint compare, never
	// across the file reads.
	mu     sync.Mutex
	loaded string

	// saving makes an upload one step: two at once could leave the
	// certificate of one beside the key of the other.
	saving sync.Mutex
}

// NewCertReloader loads the initial key pair from disk. When the files are
// missing or malformed it serves a temporary self-signed certificate until a
// pair that loads is there, either uploaded or put in place on disk. Whoever
// configured HTTPS must not find passwords sent in the clear, and must still
// get in to upload the right pair. Without a temporary certificate either, every
// handshake fails until then.
func NewCertReloader(certPath, keyPath string, logger *slog.Logger) *CertReloader {
	if logger == nil {
		logger = slog.Default()
	}
	r := &CertReloader{certPath: certPath, keyPath: keyPath, logger: logger}
	fp := r.diskFingerprint()
	if err := r.Reload(); err != nil {
		r.setLoaded(fp)
		cert, tmpErr := temporaryCertificate()
		if tmpErr != nil {
			r.logger.Error("rest.tls.no_certificate", slog.String("err", errors.Join(err, tmpErr).Error()))
			return r
		}
		r.current.Store(cert)
		r.logger.Error("rest.tls.temporary_certificate",
			slog.String("cert", certPath), slog.String("err", err.Error()),
			slog.String("effect", "HTTPS runs with a self-signed certificate that browsers warn about"),
			slog.String("remedy", "upload the right certificate in the web interface or fix the files"))
	}
	return r
}

// temporaryCertificate makes a self-signed certificate that exists in memory
// only.
func temporaryCertificate() (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("tls: temporary key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, fmt.Errorf("tls: temporary certificate: %w", err)
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "OpenCCU-Loom temporary certificate"},
		// A box without a battery-backed clock may be behind at boot.
		NotBefore:   now.AddDate(-1, 0, 0),
		NotAfter:    now.AddDate(1, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:    []string{"localhost"},
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if host, err := os.Hostname(); err == nil && host != "" {
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("tls: temporary certificate: %w", err)
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

// Reload re-reads the key pair from disk and atomically swaps it in.
// Existing connections keep their certificate; new handshakes use the
// reloaded one. On error the previous certificate stays active.
func (r *CertReloader) Reload() error {
	// Fingerprint before reading: a change landing between the two is
	// then seen as still-pending and reloaded again, never missed.
	fp := r.diskFingerprint()
	cert, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		return fmt.Errorf("tls: load key pair: %w", err)
	}
	r.current.Store(&cert)
	r.setLoaded(fp)
	r.logger.Info("rest.tls.cert_loaded", slog.String("cert", r.certPath))
	return nil
}

// diskFingerprint identifies the on-disk pair by size and modification
// time. An unreadable file contributes an empty part, which differs
// from every readable state and so never masks a later change.
func (r *CertReloader) diskFingerprint() string {
	stamp := func(path string) string {
		fi, err := os.Stat(path)
		if err != nil {
			return "-"
		}
		return fmt.Sprintf("%d@%d", fi.Size(), fi.ModTime().UnixNano())
	}
	return stamp(r.certPath) + "|" + stamp(r.keyPath)
}

// setLoaded records the fingerprint the current certificate was loaded
// from.
func (r *CertReloader) setLoaded(fp string) {
	r.mu.Lock()
	r.loaded = fp
	r.mu.Unlock()
}

// reloadIfChanged re-reads the pair when the files changed since the
// last load. The daemon runs no file watcher, and the certificate is
// documented to operators as hot-reloaded on change, so the handshake
// is the poll point: two stat calls per handshake, and a rotation is
// live on the next connection without a restart. A failed reload keeps
// the previous certificate and records the fingerprint anyway, so a
// broken pair is reported once per change rather than per handshake.
func (r *CertReloader) reloadIfChanged() {
	fp := r.diskFingerprint()
	r.mu.Lock()
	unchanged := fp == r.loaded
	r.mu.Unlock()
	if unchanged {
		return
	}
	if err := r.Reload(); err != nil {
		r.setLoaded(fp)
		r.logger.Warn("rest.tls.reload_failed",
			slog.String("cert", r.certPath), slog.String("err", err.Error()))
	}
}

// GetCertificate implements the tls.Config.GetCertificate hook and
// polls the on-disk pair for an external rotation first.
func (r *CertReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.reloadIfChanged()
	if c := r.current.Load(); c != nil {
		return c, nil
	}
	return nil, errors.New("tls: no certificate loaded")
}

// LeafFingerprint is the SHA-256 of the currently served leaf
// certificate's DER, or nil when none is loaded. The pairing protocol
// binds its six-digit code to it, so a client that saw a different
// certificate (an interceptor's) derives a different code.
func (r *CertReloader) LeafFingerprint() []byte {
	r.reloadIfChanged()
	c := r.current.Load()
	if c == nil || len(c.Certificate) == 0 {
		return nil
	}
	sum := sha256.Sum256(c.Certificate[0])
	return sum[:]
}

// SaveAndReload validates the PEM key pair, installs it at the
// configured cert/key paths (0600), then hot-reloads it. Invalid input
// is rejected before any file is touched, so a bad upload never
// replaces a working certificate. Both halves are staged as temporary
// files next to their targets and only then renamed into place: two
// plain writes left a new certificate beside the old key whenever the
// second write failed, and the next boot could not load that pair.
// Satisfies the handlers' TLS-upload port.
func (r *CertReloader) SaveAndReload(certPEM, keyPEM []byte) error {
	if _, err := tls.X509KeyPair(certPEM, keyPEM); err != nil {
		return fmt.Errorf("tls: invalid key pair: %w", err)
	}
	r.saving.Lock()
	defer r.saving.Unlock()
	certTmp, err := stageFile(r.certPath, certPEM)
	if err != nil {
		return fmt.Errorf("tls: stage cert: %w", err)
	}
	keyTmp, err := stageFile(r.keyPath, keyPEM)
	if err != nil {
		_ = os.Remove(certTmp)
		return fmt.Errorf("tls: stage key: %w", err)
	}
	// The key goes first and its previous content is kept: if the
	// certificate rename then fails, the old pair is restored whole
	// rather than left half-rotated.
	prevKey, prevKeyErr := os.ReadFile(r.keyPath)
	if err := os.Rename(keyTmp, r.keyPath); err != nil {
		_ = os.Remove(certTmp)
		_ = os.Remove(keyTmp)
		return fmt.Errorf("tls: install key: %w", err)
	}
	if err := os.Rename(certTmp, r.certPath); err != nil {
		if prevKeyErr == nil {
			// keyPath is the operator's configured path, never request
			// input, and this only restores the bytes just read from it.
			_ = os.WriteFile(r.keyPath, prevKey, 0o600) //nolint:gosec // configured path, restoring its own previous content
		}
		_ = os.Remove(certTmp)
		return fmt.Errorf("tls: install cert: %w", err)
	}
	return r.Reload()
}

// stageFile writes data to a 0600 temporary file next to path and
// returns its name, ready to be renamed over path. The caller owns the
// temporary file from here on.
func stageFile(path string, data []byte) (string, error) {
	// After a wrong or not yet mounted path the directory may be missing.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// TLSConfig returns a config that resolves certificates through the
// reloader. A minimum of TLS 1.2 mirrors the platform defaults the
// Matter / web stacks assume.
func (r *CertReloader) TLSConfig() *tls.Config {
	return &tls.Config{
		GetCertificate: r.GetCertificate,
		MinVersion:     tls.VersionTLS12,
	}
}
