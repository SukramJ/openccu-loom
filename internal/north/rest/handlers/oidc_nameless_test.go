// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/auth/oidc"
)

// TestOIDCCallbackIssuesNoSessionForANamelessPrincipal runs the whole
// callback against a provider whose signed ID token carries the given names.
// Only a token that names somebody may end in a session cookie.
func TestOIDCCallbackIssuesNoSessionForANamelessPrincipal(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("key: %v", err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	for name, tc := range map[string]struct {
		subject string
		signsIn bool
	}{
		"nameless": {"", false},
		"named":    {"alice", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				issuer := "http://" + r.Host
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/.well-known/openid-configuration":
					_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`,
						issuer, issuer+"/auth", issuer+"/token", issuer+"/jwks")
				case "/jwks":
					_, _ = fmt.Fprintf(w, `{"keys":[{"kty":"RSA","kid":"k","alg":"RS256","n":%q,"e":%q}]}`,
						b64(key.N.Bytes()), b64(big.NewInt(int64(key.E)).Bytes()))
				case "/token":
					payload, _ := json.Marshal(map[string]any{ // JWT claims are free-form JSON
						"iss": issuer, "aud": "test-client", "sub": tc.subject, "nonce": "nonce-1",
						"exp": time.Now().Add(time.Hour).Unix(),
					})
					signed := b64([]byte(`{"alg":"RS256","typ":"JWT","kid":"k"}`)) + "." + b64(payload)
					sum := sha256.Sum256([]byte(signed))
					sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
					if err != nil {
						t.Errorf("sign: %v", err)
					}
					_, _ = fmt.Fprintf(w, `{"access_token":"a","token_type":"Bearer","id_token":%q}`, signed+"."+b64(sig))
				}
			}))
			t.Cleanup(srv.Close)
			client, err := oidc.New(t.Context(), oidc.Config{
				Issuer: srv.URL, ClientID: "test-client", RedirectURL: "http://localhost/callback", AllowWithoutRole: true,
			}, srv.Client())
			if err != nil {
				t.Fatalf("oidc.New: %v", err)
			}
			buf := audit.NewBuffer(4)
			d := NewOIDCDeps(client, &AuthDeps{Sessions: auth.NewSessionStore(), Logins: audit.NewLoginLog(buf, nil)}, nil)
			state, err := d.putState("verifier-1", "nonce-1")
			if err != nil {
				t.Fatalf("putState: %v", err)
			}
			req := httptest.NewRequest(http.MethodGet, "/callback?code=abc&state="+state, http.NoBody)
			req.AddCookie(&http.Cookie{Name: oidcStateCookieName, Value: state})
			rr := httptest.NewRecorder()
			OIDCCallback(d).ServeHTTP(rr, req)

			signedIn := false
			for _, c := range rr.Result().Cookies() {
				signedIn = signedIn || (c.Name == auth.SessionCookieName && c.Value != "")
			}
			location := rr.Header().Get("Location")
			if signedIn != tc.signsIn || strings.Contains(location, "error=id_token_invalid") == tc.signsIn {
				t.Errorf("session cookie = %v, redirect %q; want signed in = %v", signedIn, location, tc.signsIn)
			}
			want := audit.Entry{User: "oidc:alice", Action: audit.ActionLogin, Note: "method=oidc"}
			if !tc.signsIn {
				want = audit.Entry{Action: audit.ActionLoginFailed, Note: "unknown account, method=oidc"}
			}
			if rows := buf.List(4); len(rows) != 1 || rows[0].User != want.User || rows[0].Action != want.Action || rows[0].Note != want.Note {
				t.Errorf("entries = %+v, want %+v", rows, want)
			}
		})
	}
}
