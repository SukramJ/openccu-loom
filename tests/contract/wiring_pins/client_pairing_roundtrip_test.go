// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package wiring_pins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/pairing"
	"github.com/SukramJ/openccu-loom/internal/pairingcode"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

type pinMinter struct{ tokens *sqlite.TokenStore }

func (m pinMinter) MintPairedToken(ctx context.Context, subject string, role auth.Role) (token, fingerprint string, err error) {
	res, err := m.tokens.Create(ctx, sqlite.CreateInput{Subject: subject, Role: role})
	if err != nil {
		return "", "", err
	}
	return res.Token, res.Fingerprint, nil
}

func (m pinMinter) RevokePairedToken(ctx context.Context, _, fingerprint string) error {
	return m.tokens.Delete(ctx, fingerprint)
}

// TestClientPairingRoundTripMintsAUsableToken drives the whole ADR 0076
// collaboration the way production wires it: the anonymous ask through
// the router, the reveal, the admin card's code, the typed approval, the
// one-time token hand-out — and then the effect that matters: the minted
// token, read back from the REAL sqlite store by the REAL auth
// middleware, authenticates an ordinary API request with the paired
// role's reach and not more.
func TestClientPairingRoundTripMintsAUsableToken(t *testing.T) {
	db, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	tokens := sqlite.NewTokenStore(db)

	fingerprint := bytes.Repeat([]byte{0xA5}, 32)
	changes := 0
	mgr := pairing.NewManager(pairing.Config{
		Tokens:      pinMinter{tokens: tokens},
		Fingerprint: func() []byte { return fingerprint },
		OnChange:    func(int) { changes++ },
	})

	adminTokens := auth.NewMemoryTokenStore(map[string]auth.Identity{
		"tok-admin": {Subject: "markus", Scheme: auth.SchemeBearer, Role: auth.RoleAdmin},
	})
	mw := auth.NewMiddleware(nil, auth.ChainedTokenStore{Primary: tokens, Secondary: adminTokens})
	router := rest.NewRouter(rest.Deps{
		Pairing:     mgr,
		AuthResolve: mw.Resolve,
		AuthRequire: mw.Require,
		// Production mounts the double-submit CSRF guard by default
		// (north.rest.csrf_enabled). A client that pairs is not a browser and
		// holds no CSRF cookie, so the pin must run with the guard in place.
		CSRFEnabled: true,
		RequireAdmin: func(next http.Handler) http.Handler {
			return mw.RequireRole(auth.RoleAdmin, next)
		},
		RequireOperator: func(next http.Handler) http.Handler {
			return mw.RequireRole(auth.RoleOperator, next)
		},
	})

	do := func(method, path, bearer, pollSecret string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.RemoteAddr = "192.168.7.7:41234"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if pollSecret != "" {
			req.Header.Set("Authorization", "Pairing "+pollSecret)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. The anonymous ask.
	clientNonce := bytes.Repeat([]byte{0x42}, 32)
	commit := sha256.Sum256(clientNonce)
	askBody, _ := json.Marshal(pairing.Ask{
		App: "openccu-loom-client", AppVersion: "2026.9.1", Instance: "ha",
		Role: "operator", Purpose: "device control", Commit: hex.EncodeToString(commit[:]),
	})
	rec := do(http.MethodPost, "/api/v1/pairing", "", "", askBody)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("ask: %d %s", rec.Code, rec.Body.String())
	}
	var ans pairing.Answer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans); err != nil {
		t.Fatal(err)
	}
	if ans.Fingerprint != hex.EncodeToString(fingerprint) {
		t.Fatalf("answer fingerprint %q", ans.Fingerprint)
	}

	// 2. First poll reveals the client nonce.
	rec = do(http.MethodGet, "/api/v1/pairing/"+ans.ID+"?client_nonce="+hex.EncodeToString(clientNonce), "", ans.Poll, nil)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("pending")) {
		t.Fatalf("reveal poll: %d %s", rec.Code, rec.Body.String())
	}

	// 3. The admin card shows the request with the code the client also
	// derives from its own halves.
	rec = do(http.MethodGet, "/api/v1/pairing-requests", "tok-admin", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin list: %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Items []pairing.View `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("admin list: %v %s", err, rec.Body.String())
	}
	nonce, _ := hex.DecodeString(ans.Nonce)
	if clientSide := pairingcode.Code(nonce, clientNonce, fingerprint); clientSide != list.Items[0].Code {
		t.Fatalf("client derives %q, card shows %q", clientSide, list.Items[0].Code)
	}
	// The card is admin-gated: an anonymous read is refused.
	if rec := do(http.MethodGet, "/api/v1/pairing-requests", "", "", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous admin list: %d", rec.Code)
	}

	// 4. The typed code approves.
	approveBody, _ := json.Marshal(map[string]string{"code": list.Items[0].Code})
	rec = do(http.MethodPost, "/api/v1/pairing-requests/"+list.Items[0].ID+"/approve", "tok-admin", "", approveBody)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body.String())
	}

	// 5. The next poll hands out the token exactly once.
	rec = do(http.MethodGet, "/api/v1/pairing/"+ans.ID+"?wait=5", "", ans.Poll, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("approved poll: %d %s", rec.Code, rec.Body.String())
	}
	var res pairing.Result
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.State != pairing.StateApproved || res.Token == "" || res.Role != "operator" {
		t.Fatalf("result: %+v", res)
	}
	if rec := do(http.MethodGet, "/api/v1/pairing/"+ans.ID, "", ans.Poll, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("second poll: %d", rec.Code)
	}

	// 6. The minted token authenticates a real request through the real
	// store — and carries operator reach, not admin.
	if rec := do(http.MethodGet, "/api/v1/warnings", res.Token, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("paired token on /warnings: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodGet, "/api/v1/pairing-requests", res.Token, "", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("paired operator token on an admin route: %d", rec.Code)
	}

	if changes == 0 {
		t.Fatal("OnChange never fired — the live card signal is unwired")
	}

	// 7. A program that announces its confirmation can fetch the token again
	// until it confirms, through the router and its CSRF guard.
	commit3 := sha256.Sum256(clientNonce)
	askBody3, _ := json.Marshal(pairing.Ask{
		App: "openccu-loom-client", Instance: "ha-3", Role: "viewer", Commit: hex.EncodeToString(commit3[:]), Confirm: true,
	})
	rec = do(http.MethodPost, "/api/v1/pairing", "", "", askBody3)
	var ans3 pairing.Answer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans3); err != nil || rec.Code != http.StatusAccepted {
		t.Fatalf("confirming ask: %d %s", rec.Code, rec.Body.String())
	}
	path3 := "/api/v1/pairing/" + ans3.ID
	do(http.MethodGet, path3+"?client_nonce="+hex.EncodeToString(clientNonce), "", ans3.Poll, nil)
	nonce3, _ := hex.DecodeString(ans3.Nonce)
	approveBody, _ = json.Marshal(map[string]string{"code": pairingcode.Code(nonce3, clientNonce, fingerprint)})
	if rec := do(http.MethodPost, "/api/v1/pairing-requests/"+ans3.ID+"/approve", "tok-admin", "", approveBody); rec.Code != http.StatusNoContent {
		t.Fatalf("approve of the confirming program: %d %s", rec.Code, rec.Body.String())
	}
	var res3 pairing.Result
	for range 2 {
		rec = do(http.MethodGet, path3+"?wait=5", "", ans3.Poll, nil)
		if err := json.Unmarshal(rec.Body.Bytes(), &res3); err != nil || res3.Token == "" {
			t.Fatalf("poll of the confirming program: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := do(http.MethodPost, path3+"/confirm", "", ans3.Poll, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodDelete, path3, "", ans3.Poll, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("withdraw after the confirmation: %d", rec.Code)
	}
	if rec := do(http.MethodGet, "/api/v1/warnings", res3.Token, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("confirmed token: %d %s", rec.Code, rec.Body.String())
	}

	// 8. A second ask is withdrawn by its program — the DELETE carries only
	// the poll secret, no CSRF token, like the ask itself.
	commit2 := sha256.Sum256(bytes.Repeat([]byte{0x43}, 32))
	askBody2, _ := json.Marshal(pairing.Ask{
		App: "openccu-loom-client", Instance: "ha-2", Role: "operator", Commit: hex.EncodeToString(commit2[:]),
	})
	rec = do(http.MethodPost, "/api/v1/pairing", "", "", askBody2)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("second ask: %d %s", rec.Code, rec.Body.String())
	}
	var ans2 pairing.Answer
	if err := json.Unmarshal(rec.Body.Bytes(), &ans2); err != nil {
		t.Fatal(err)
	}
	if rec := do(http.MethodDelete, "/api/v1/pairing/"+ans2.ID, "", ans2.Poll, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("withdraw: %d %s", rec.Code, rec.Body.String())
	}

	// 9. The exemption is the pairing routes' alone: any other anonymous
	// mutation without a CSRF token is still refused.
	if rec := do(http.MethodPost, "/api/v1/pairing-requests/"+ans2.ID+"/reject", "", "", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("anonymous tokenless POST elsewhere: %d, want 403 from the CSRF guard", rec.Code)
	}
}
