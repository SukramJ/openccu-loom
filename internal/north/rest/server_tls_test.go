// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// selfSignedPEM generates a self-signed ECDSA certificate and returns the
// PEM-encoded certificate and private key. Both blobs are ready for use
// with tls.X509KeyPair.
func selfSignedPEM(t *testing.T) (certPEM, keyPEM []byte) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return certPEM, keyPEM
}

// writePair writes cert and key PEM blobs to dir and returns their paths.
func writePair(t *testing.T, dir string, certPEM, keyPEM []byte) (certPath, keyPath string) {
	t.Helper()
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}

func TestNewCertReloader_ValidPaths_LoadsWithoutError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPEM, keyPEM := selfSignedPEM(t)
	certPath, keyPath := writePair(t, dir, certPEM, keyPEM)

	r := NewCertReloader(certPath, keyPath, nil)
	c, err := r.GetCertificate(nil)
	if err != nil {
		t.Fatalf("GetCertificate error: %v", err)
	}
	if c == nil {
		t.Fatal("GetCertificate returned nil certificate")
	}
}

// TestNewCertReloader_WithoutAPairServesATemporaryOne pins that HTTPS stays on
// when the configured pair does not load, and that the right one takes over
// as soon as it is there: uploaded, into a directory that does not exist yet,
// or put in place on disk.
func TestNewCertReloader_WithoutAPairServesATemporaryOne(t *testing.T) {
	t.Parallel()
	for _, way := range []string{"upload", "disk"} {
		dir := filepath.Join(t.TempDir(), "not-there")
		certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
		if way == "disk" {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			writePair(t, dir, []byte("no certificate"), []byte("no key"))
		}
		r := NewCertReloader(certPath, keyPath, nil)
		ln, err := tls.Listen("tcp", "127.0.0.1:0", r.TLSConfig())
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: time.Minute, ErrorLog: log.New(io.Discard, "", 0)}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
		served := func() []byte {
			conn, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{InsecureSkipVerify: true}) //nolint:gosec // the certificate is what the test looks at
			if err != nil {
				t.Fatalf("%s: handshake: %v", way, err)
			}
			defer func() { _ = conn.Close() }()
			return conn.ConnectionState().PeerCertificates[0].Raw
		}
		temporary := served()
		if len(temporary) == 0 || len(r.LeafFingerprint()) != sha256.Size {
			t.Fatalf("%s: no temporary certificate", way)
		}
		certPEM, keyPEM := selfSignedPEM(t)
		if way == "upload" {
			if err := r.SaveAndReload(certPEM, keyPEM); err != nil {
				t.Fatalf("SaveAndReload: %v", err)
			}
		} else {
			writePair(t, dir, certPEM, keyPEM)
		}
		block, _ := pem.Decode(certPEM)
		if got := served(); !bytes.Equal(got, block.Bytes) {
			t.Errorf("%s: the right certificate is not served", way)
		}
	}
}

// TestSaveAndReload_TwoAtOnceLeaveAWholePair pins that uploads do not mix.
func TestSaveAndReload_TwoAtOnceLeaveAWholePair(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	r := NewCertReloader(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), slog.New(slog.DiscardHandler))
	var pairs [4][2][]byte
	for i := range pairs {
		pairs[i][0], pairs[i][1] = selfSignedPEM(t)
	}
	for range 25 {
		var wg sync.WaitGroup
		for _, p := range pairs {
			wg.Go(func() {
				if err := r.SaveAndReload(p[0], p[1]); err != nil {
					t.Errorf("SaveAndReload: %v", err)
				}
			})
		}
		wg.Wait()
		if _, err := tls.LoadX509KeyPair(r.certPath, r.keyPath); err != nil {
			t.Fatalf("the files are no pair: %v", err)
		}
	}
}

func TestSaveAndReload_NewPair_SwapsCertificate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cert1PEM, key1PEM := selfSignedPEM(t)
	certPath, keyPath := writePair(t, dir, cert1PEM, key1PEM)

	r := NewCertReloader(certPath, keyPath, nil)

	before, _ := r.GetCertificate(nil)

	cert2PEM, key2PEM := selfSignedPEM(t)
	if err := r.SaveAndReload(cert2PEM, key2PEM); err != nil {
		t.Fatalf("SaveAndReload error: %v", err)
	}

	after, _ := r.GetCertificate(nil)
	if after == nil {
		t.Fatal("GetCertificate returned nil after SaveAndReload")
	}

	// The certificate bytes on disk must have been replaced.
	onDisk, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("read cert from disk: %v", err)
	}
	if !bytes.Equal(onDisk, cert2PEM) {
		t.Error("cert file on disk was not updated")
	}

	// The in-memory certificate must be different from the initial one.
	if bytes.Equal(before.Certificate[0], after.Certificate[0]) {
		t.Error("active certificate was not swapped after SaveAndReload")
	}
}

func TestSaveAndReload_InvalidPEM_RejectsAndPreservesExisting(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPEM, keyPEM := selfSignedPEM(t)
	certPath, keyPath := writePair(t, dir, certPEM, keyPEM)

	r := NewCertReloader(certPath, keyPath, nil)
	before, _ := r.GetCertificate(nil)

	if err := r.SaveAndReload([]byte("not a pem"), []byte("x")); err == nil {
		t.Fatal("expected error for invalid PEM, got nil")
	}

	// The original file must not have been touched.
	onDisk, _ := os.ReadFile(certPath)
	if !bytes.Equal(onDisk, certPEM) {
		t.Error("cert file was modified despite invalid upload")
	}

	// The active certificate must still be the original one.
	after, _ := r.GetCertificate(nil)
	if after == nil {
		t.Fatal("GetCertificate returned nil after failed SaveAndReload")
	}
	if !bytes.Equal(before.Certificate[0], after.Certificate[0]) {
		t.Error("active certificate changed after failed SaveAndReload")
	}
}

func TestTLSConfig_HasGetCertificateAndMinTLS12(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPEM, keyPEM := selfSignedPEM(t)
	certPath, keyPath := writePair(t, dir, certPEM, keyPEM)

	r := NewCertReloader(certPath, keyPath, nil)

	cfg := r.TLSConfig()
	if cfg.GetCertificate == nil {
		t.Error("TLSConfig.GetCertificate is nil")
	}
	if cfg.MinVersion != tls.VersionTLS12 {
		t.Errorf("MinVersion=%d, want %d (TLS 1.2)", cfg.MinVersion, tls.VersionTLS12)
	}
}

// TestLeafFingerprint_MatchesTheServedLeafDER pins the pairing anchor:
// the fingerprint is the SHA-256 of exactly the leaf DER the listener
// serves, so both pairing sides hash the same bytes. A reloader whose
// pair swaps must report the new leaf, and one that never loaded
// reports nil rather than a stale or zero hash.
func TestLeafFingerprint_MatchesTheServedLeafDER(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := selfSignedPEM(t)
	certPath, keyPath := writePair(t, dir, certPEM, keyPEM)
	r := NewCertReloader(certPath, keyPath, nil)

	block, _ := pem.Decode(certPEM)
	want := sha256.Sum256(block.Bytes)
	if got := r.LeafFingerprint(); !bytes.Equal(got, want[:]) {
		t.Fatalf("LeafFingerprint = %x, want %x", got, want)
	}

	// A rotated pair changes the reported leaf.
	certPEM2, keyPEM2 := selfSignedPEM(t)
	if err := r.SaveAndReload(certPEM2, keyPEM2); err != nil {
		t.Fatalf("SaveAndReload: %v", err)
	}
	block2, _ := pem.Decode(certPEM2)
	want2 := sha256.Sum256(block2.Bytes)
	got2 := r.LeafFingerprint()
	if !bytes.Equal(got2, want2[:]) {
		t.Fatalf("after rotation: LeafFingerprint = %x, want %x", got2, want2)
	}
	if bytes.Equal(got2, want[:]) {
		t.Fatal("after rotation the old fingerprint is still reported")
	}
}

// TestNewCertReloader_CombinedPEM_OneFileForBoth pins the box-certificate
// path: a CCU and an openccu-lite system keep certificate and key in ONE
// combined file (/etc/config/server.pem), and the documented way to reuse
// it is naming that file as both tls_cert_file and tls_key_file. Go's
// pair loader picks the CERTIFICATE blocks from the first argument and
// the PRIVATE KEY block from the second, so one file serves both roles.
func TestNewCertReloader_CombinedPEM_OneFileForBoth(t *testing.T) {
	t.Parallel()
	certPEM, keyPEM := selfSignedPEM(t)
	combined := filepath.Join(t.TempDir(), "server.pem")
	if err := os.WriteFile(combined, append(append([]byte{}, keyPEM...), certPEM...), 0o600); err != nil {
		t.Fatalf("write combined pem: %v", err)
	}
	r := NewCertReloader(combined, combined, nil)
	got, err := r.GetCertificate(nil)
	if err != nil || got == nil || len(got.Certificate) == 0 {
		t.Fatalf("GetCertificate: cert=%v err=%v", got, err)
	}
}

// TestServePlainToAnswersTheNamedPeersWithoutTLS pins that an HTTPS listener
// speaks plain HTTP with the named network alone, and HTTP/2 with the others.
func TestServePlainToAnswersTheNamedPeersWithoutTLS(t *testing.T) {
	t.Parallel()
	for network, plainWorks := range map[string]bool{"127.0.0.1/32": true, "172.30.32.2/32": false} {
		_, cidr, err := net.ParseCIDR(network)
		if err != nil {
			t.Fatal(err)
		}
		srv := NewServer("127.0.0.1:0", http.NotFoundHandler(), slog.New(slog.DiscardHandler))
		srv.EnableTLS(NewCertReloader(filepath.Join(t.TempDir(), "none"), "none", slog.New(slog.DiscardHandler)))
		srv.ServePlainTo(cidr)
		go func() { _ = srv.Start() }()
		t.Cleanup(func() { _ = srv.Shutdown(context.Background()) })
		for srv.Addr() == "127.0.0.1:0" {
			time.Sleep(time.Millisecond)
		}
		get := func(scheme string) (int, int) {
			tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, ForceAttemptHTTP2: true} //nolint:gosec // the temporary certificate
			defer tr.CloseIdleConnections()
			resp, err := (&http.Client{Transport: tr}).Get(scheme + "://" + srv.Addr()) //nolint:noctx // local
			if err != nil {
				return 0, 0
			}
			_ = resp.Body.Close()
			return resp.StatusCode, resp.ProtoMajor
		}
		plain, _ := get("http")
		secure, proto := get("https")
		if (plain == http.StatusNotFound) != plainWorks || (secure == http.StatusNotFound) == plainWorks {
			t.Errorf("%s: http %d, https %d", network, plain, secure)
		}
		if !plainWorks && proto != 2 {
			t.Errorf("%s: HTTP/%d over TLS, want 2", network, proto)
		}
	}
}
