// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/pairing"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
)

// pairingAudit keeps the recorded entries; nothing here reads them back
// through the interface.
type pairingAudit struct {
	audit.Recorder
	entries []audit.Entry
}

func (l *pairingAudit) Record(e audit.Entry) { l.entries = append(l.entries, e) }

// TestPairingServiceRevokesATokenItsProgramGaveUp drives the service as the
// daemon builds it, against the real token store: the waiting request is an
// operator warning, its approval creates a token row, and the program's
// withdrawal removes that row again, each step with its audit entry.
func TestPairingServiceRevokesATokenItsProgramGaveUp(t *testing.T) {
	ctx := t.Context()
	db, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tokens := sqlitestore.NewTokenStore(db)
	agg := warnings.New(nil, nil, nil, nil)
	var log pairingAudit
	nudges := 0
	svc := buildPairingService(&config.Config{}, tokens, &log, nil, nil, agg, func() { nudges++ }, slog.New(slog.DiscardHandler))

	nonce := bytes.Repeat([]byte{7}, 32)
	commit := sha256.Sum256(nonce)
	a, err := svc.Open(ctx, "192.168.1.20", pairing.Ask{App: "client", Role: "viewer", Commit: hex.EncodeToString(commit[:])})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Poll(ctx, a.ID, a.Poll, hex.EncodeToString(nonce), time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if w := agg.Active(ctx); len(w) != 1 || w[0].ID != "pairing:pending" || nudges != 1 {
		t.Fatalf("warnings %+v after %d nudges", w, nudges)
	}
	if _, err := svc.Approve(ctx, a.ID, svc.Pending()[0].Code); err != nil {
		t.Fatal(err)
	}
	if n, err := tokens.Count(ctx); err != nil || n != 1 {
		t.Fatalf("%d tokens after the approval, %v", n, err)
	}
	if err := svc.Withdraw(ctx, a.ID, a.Poll); err != nil {
		t.Fatal(err)
	}
	if n, err := tokens.Count(ctx); err != nil || n != 0 {
		t.Fatalf("%d tokens after the withdrawal, %v", n, err)
	}
	if len(log.entries) != 2 || log.entries[0].Action != audit.ActionTokenCreate || log.entries[1].Action != audit.ActionTokenRevoke ||
		!strings.Contains(log.entries[1].Note, "subject=paired:client ") {
		t.Fatalf("audit %+v", log.entries)
	}
}

func TestPairingServiceNeedsTheSwitchAndTheStore(t *testing.T) {
	off := &config.Config{}
	enabled := false
	off.North.REST.Auth.Pairing.Enabled = &enabled
	if svc := buildPairingService(off, &sqlitestore.TokenStore{}, nil, nil, nil, nil, nil, nil); svc != nil {
		t.Error("a service although pairing is switched off")
	}
	if svc := buildPairingService(&config.Config{}, nil, nil, nil, nil, nil, nil, nil); svc != nil {
		t.Error("a service without a token store")
	}
}

type panickingAudit struct{ audit.Recorder }

func (panickingAudit) Record(audit.Entry) { panic("audit") }

// TestAPairedTokenSurvivesItsAuditRecorder pins that a recorder that panics
// costs neither the token's handle nor its revocation, and is logged.
func TestAPairedTokenSurvivesItsAuditRecorder(t *testing.T) {
	db, err := sqlitestore.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var log bytes.Buffer
	tokens := sqlitestore.NewTokenStore(db)
	issuer := pairedTokenIssuer{tokens: tokens, rec: panickingAudit{}, log: slog.New(slog.NewTextHandler(&log, nil))}

	token, handle, err := issuer.MintPairedToken(t.Context(), "paired:client", auth.RoleViewer)
	if err != nil || token == "" || handle == "" {
		t.Fatalf("mint: %q, %v", handle, err)
	}
	if err := issuer.RevokePairedToken(t.Context(), "paired:client", handle); err != nil {
		t.Fatal(err)
	}
	if n, err := tokens.Count(t.Context()); err != nil || n != 0 {
		t.Errorf("%d tokens left, %v", n, err)
	}
	if out := log.String(); strings.Count(out, "pairing.audit_failed") != 2 || !strings.Contains(out, handle) || strings.Contains(out, token) {
		t.Errorf("log: %s", out)
	}
}
