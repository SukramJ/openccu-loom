// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/internal/pairing"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/warnings"
)

// pairedTokenIssuer turns an approved pairing into a durable API token,
// takes back one its program never fetched, and leaves the same audit
// trail the tokens panel leaves — the operator's ledger must not care
// which door a credential came through.
type pairedTokenIssuer struct {
	tokens *sqlitestore.TokenStore
	rec    audit.Recorder
	log    *slog.Logger
}

// record writes one audit entry. By then the token exists, or is gone: a
// recorder that panics must not cost the caller the handle of it.
func (m pairedTokenIssuer) record(ctx context.Context, action audit.Action, note string) {
	if m.rec == nil {
		return
	}
	defer func() {
		if p := recover(); p != nil {
			m.log.ErrorContext(ctx, "pairing.audit_failed",
				slog.String("action", string(action)), slog.String("note", note), slog.Any("panic", p))
		}
	}()
	audit.RecordFrom(ctx, m.rec, audit.Entry{User: "pairing", Action: action, Note: note})
}

func (m pairedTokenIssuer) MintPairedToken(ctx context.Context, subject string, role auth.Role) (token, fingerprint string, err error) {
	res, err := m.tokens.Create(ctx, sqlitestore.CreateInput{Subject: subject, Role: role})
	if err != nil {
		return "", "", err
	}
	m.record(ctx, audit.ActionTokenCreate, "paired subject="+subject+" role="+string(role)+" fingerprint="+res.Fingerprint)
	return res.Token, res.Fingerprint, nil
}

func (m pairedTokenIssuer) RevokePairedToken(ctx context.Context, subject, fingerprint string) error {
	err := m.tokens.Delete(ctx, fingerprint)
	if errors.Is(err, sqlitestore.ErrTokenNotFound) {
		// The administrator was faster; that revocation has its own entry.
		return nil
	}
	if err != nil {
		return err
	}
	m.record(ctx, audit.ActionTokenRevoke, "paired subject="+subject+" fingerprint="+fingerprint+" reason=not_fetched")
	return nil
}

// buildPairingService wires the client token pairing (ADR 0076). Without
// the durable token store, or with north.rest.auth.pairing.enabled off,
// there is no service at all and the surface answers pairing_off; the
// switch is read once, at boot. The manager binds its code to the
// certificate the daemon serves (nil behind a TLS-terminating proxy or
// over plain HTTP), announces list changes on the WS hub, and feeds the
// operator warnings so a waiting request surfaces on Diagnostics. onChange,
// when set, is told of every list change as well.
func buildPairingService(
	cfg *config.Config,
	tokens *sqlitestore.TokenStore,
	rec audit.Recorder,
	tlsReloader *rest.CertReloader,
	hub *ws.Hub,
	warningsSvc *warnings.Aggregator,
	onChange func(),
	logger *slog.Logger,
) handlers.PairingService {
	if tokens == nil || !cfg.North.REST.Auth.Pairing.IsEnabled() {
		return nil
	}
	if logger == nil {
		logger = slog.Default()
	}
	var fingerprint func() []byte
	if tlsReloader != nil {
		fingerprint = tlsReloader.LeafFingerprint
	}
	mgr := pairing.NewManager(pairing.Config{
		Tokens:      pairedTokenIssuer{tokens: tokens, rec: rec, log: logger},
		Fingerprint: fingerprint,
		Log:         logger,
		OnChange: func(pending int) {
			if hub != nil {
				hub.PublishPairingRequestsChanged(pending, time.Now())
			}
			if onChange != nil {
				onChange()
			}
		},
	})
	if warningsSvc != nil {
		warningsSvc.WithPairing(mgr)
	}
	return mgr
}
