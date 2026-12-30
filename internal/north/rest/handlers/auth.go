// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// AuthDeps bundles the stores needed by the /api/v1/auth endpoints.
// Nil means "auth is not configured" — the handlers return 503 so
// SPA flows can fail clearly rather than appearing broken.
type AuthDeps struct {
	Users    *auth.MemoryUserStore
	Sessions *auth.SessionStore
	Tokens   *auth.MemoryTokenStore
	Secure   bool
	// AuditRecorder receives an audit entry whenever a token is
	// created or revoked. Nil disables auditing for those flows;
	// the daemon's composition root wires the same Recorder as
	// every other admin-grade mutation surface.
	AuditRecorder audit.Recorder
	// Logins records the logins and logouts. Nil records none.
	Logins *audit.LoginLog
	// LoginUsers, when non-nil, overrides the concrete Users
	// store for the [Login] handler. Wired by the daemon to the
	// chained SQLite+Memory store so wizard-created
	// admins can sign in. When nil, [Login] falls back to the
	// concrete [auth.MemoryUserStore] field above.
	LoginUsers auth.UserStore
}

// loginRequest is the JSON payload the SPA POSTs to /api/v1/auth/login.
type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// UserListEntry is one entry of `GET /api/v1/auth/users`.
type UserListEntry struct {
	Username string `json:"username"`
	Role     string `json:"role"`
}

// ListUsers renders the registered Basic-auth users as a read-only
// fallback. Admin-only — the SPA gates the route accordingly.
// The live-edit path (add / update / delete) is the UserAdmin-backed
// /users CRUD mounted when a UserAdmin store is wired; this handler
// serves the legacy in-memory store when no UserAdmin is present.
func ListUsers(d *AuthDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.Users == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no user store"))
			return
		}
		entries := d.Users.List()
		out := make([]UserListEntry, 0, len(entries))
		for _, u := range entries {
			out = append(out, UserListEntry{Username: u.Username, Role: string(u.Role)})
		}
		JSON(w, http.StatusOK, out)
	}
}

// TokenListEntry is one entry of `GET /api/v1/auth/tokens`.
type TokenListEntry struct {
	ID          string `json:"id"`
	Fingerprint string `json:"fingerprint"`
	Subject     string `json:"subject"`
	Role        string `json:"role"`
}

// ListTokens renders every registered API-token. Admin-only;
// fingerprints elide the actual secret so the list is safe to
// surface in the SPA.
func ListTokens(d *AuthDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.Tokens == nil {
			JSON(w, http.StatusOK, []TokenListEntry{})
			return
		}
		entries := d.Tokens.List()
		out := make([]TokenListEntry, 0, len(entries))
		for _, t := range entries {
			out = append(out, TokenListEntry{
				ID:          t.ID,
				Fingerprint: t.Fingerprint,
				Subject:     t.Subject,
				Role:        string(t.Role),
			})
		}
		JSON(w, http.StatusOK, out)
	}
}

// CreateTokenRequest is the body of `POST /api/v1/auth/tokens`.
type CreateTokenRequest struct {
	Subject string `json:"subject"`
	Role    string `json:"role"`
}

// CreateTokenResponse carries the freshly-minted token. The raw
// `token` value is returned **only on creation** — subsequent List /
// audit operations elide it. Clients must store the token immediately;
// the daemon cannot reissue it.
type CreateTokenResponse struct {
	ID          string `json:"id"`
	Token       string `json:"token"`
	Fingerprint string `json:"fingerprint"`
	Subject     string `json:"subject"`
	Role        string `json:"role"`
}

// CreateToken issues a new bearer token bound to the requested
// subject + role. Admin-only. The generated token is 32 random
// bytes encoded as URL-safe base64 (~43 characters) — high entropy,
// shell-friendly.
func CreateToken(d *AuthDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.Tokens == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no token store"))
			return
		}
		var req CreateTokenRequest
		if err := DecodeJSON(r, &req); err != nil {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeBadRequest, r, "Invalid body", err.Error()))
			return
		}
		// Bind the token to the spelling every other credential surface is
		// keyed on. Stored raw, a token issued for "Bob" survives the purge
		// that the deletion of the "bob" account runs, and the identity it
		// resolves to matches neither that account's sessions nor its audit
		// notes.
		req.Subject = auth.CanonicalSubject(req.Subject)
		req.Role = strings.TrimSpace(req.Role)
		if req.Subject == "" {
			problem.Write(w, http.StatusUnprocessableEntity,
				problem.New(problem.TypeValidation, r, "subject required", "subject must not be empty"))
			return
		}
		role := auth.Role(req.Role)
		if role != auth.RoleViewer && role != auth.RoleOperator && role != auth.RoleAdmin {
			problem.Write(w, http.StatusUnprocessableEntity,
				problem.New(problem.TypeValidation, r, "invalid role", "role must be one of: viewer, operator, admin"))
			return
		}
		token, err := generateBearerToken()
		if err != nil {
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Token generation failed", err)
			return
		}
		id := d.Tokens.Put(token, auth.Identity{Subject: req.Subject, Role: role, Scheme: auth.SchemeBearer})
		fp := "…" + token[len(token)-6:]
		recordTokenAudit(d.AuditRecorder, r, audit.ActionTokenCreate, req.Subject, string(role), id)
		JSON(w, http.StatusCreated, CreateTokenResponse{
			ID:          id,
			Token:       token,
			Fingerprint: fp,
			Subject:     req.Subject,
			Role:        string(role),
		})
	}
}

// DeleteToken revokes the token identified by the URL path segment.
// Admin-only. Returns 204 on success, 404 problem+json when no token
// matches the supplied ID.
//
// The sockets the token opened are closed too, for the reason spelled out
// on [TokenSocketRevoker]: REST refuses the revoked credential on the next
// request because it re-resolves it every time, while a WebSocket resolved
// it once at the upgrade and gates every later command on that snapshot.
// The path segment is the token id, which is also the fingerprint the
// in-memory store stamps onto the identities it issues, so it addresses
// the same credential on both planes.
func DeleteToken(d *AuthDeps, sockets TokenSocketRevoker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.Tokens == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no token store"))
			return
		}
		id := strings.TrimSpace(chi.URLParam(r, "id"))
		if id == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeBadRequest, r, "Missing id", "path parameter id is required"))
			return
		}
		if !d.Tokens.DeleteByID(id) {
			problem.Write(w, http.StatusNotFound,
				problem.New(problem.TypeNotFound, r, "Token not found", "no token registered with that id"))
			return
		}
		if sockets != nil {
			sockets.CloseByToken(id)
		}
		recordTokenAudit(d.AuditRecorder, r, audit.ActionTokenRevoke, "", "", id)
		w.WriteHeader(http.StatusNoContent)
	}
}

// recordTokenAudit emits an audit entry for token CRUD events. The
// actor comes from the request's [auth.Identity]; the target token
// is identified by its stable id (never the raw secret). Subject and
// role land in Note for the create path; revoke carries only the id.
// Nil rec is a no-op so tests and bootstrap paths can pass nil
// without ceremony.
func recordTokenAudit(rec audit.Recorder, r *http.Request, action audit.Action, subject, role, id string) {
	if rec == nil {
		return
	}
	user := ""
	if r != nil {
		if ident, ok := auth.IdentityFrom(r.Context()); ok {
			user = ident.Subject
		}
	}
	var note string
	switch {
	case subject != "" && role != "":
		note = "subject=" + subject + " role=" + role + " id=" + id
	default:
		note = "id=" + id
	}
	audit.RecordFrom(r.Context(), rec, audit.Entry{
		Timestamp: time.Now().UTC(),
		User:      user,
		Action:    action,
		Note:      note,
	})
}

// generateBearerToken returns a freshly-generated, URL-safe bearer
// token: 32 random bytes (256 bits of entropy) encoded as base64-URL
// without padding (~43 chars).
func generateBearerToken() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

// meResponse describes the currently-authenticated identity.
type meResponse struct {
	Subject string `json:"subject"`
	Role    string `json:"role"`
	Scheme  string `json:"scheme,omitempty"`
	// ExpiresAt is the instant the credential behind this identity stops
	// being accepted. A pointer rather than a bare time so "no
	// server-side expiry" omits the field entirely: a zero time.Time
	// marshals to 0001-01-01, which every client reads as long expired.
	//
	// A request-scoped caller never needs it, but a long-lived one does.
	// A WebSocket captures its identity at the upgrade and is closed by
	// [ws.client.watchCredentialExpiry] the moment the deadline passes;
	// without this field the client cannot know when that happens and
	// every rotation has to be discovered through the resulting 401,
	// even though the in-band {op:"reauth"} frame could have refilled
	// the credential before it died.
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// Login authenticates the supplied credentials against the user store
// and, on success, issues a session cookie the browser uses for every
// subsequent REST + SPA request. throttle bounds the wrong passwords per
// account; the budget of the caller's address is the route's.
func Login(d *AuthDeps, throttle auth.AccountThrottle) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d == nil || d.Sessions == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no session store"))
			return
		}
		resolver := d.LoginUsers
		if resolver == nil {
			if d.Users == nil {
				problem.Write(w, http.StatusServiceUnavailable,
					problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no user store"))
				return
			}
			resolver = d.Users
		}
		var req loginRequest
		if err := DecodeJSON(r, &req); err != nil {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeBadRequest, r, "Invalid JSON", err.Error()))
			return
		}
		attempt, ok := reserveAccount(w, r, throttle, req.Username)
		if !ok {
			return
		}
		sess, err := signIn(r.Context(), d.Sessions, resolver, req.Username, req.Password)
		if errors.Is(err, errLoginRefused) {
			d.Logins.Failed(r.Context(), req.Username, audit.LoginForm)
			problem.Write(w, http.StatusUnauthorized,
				problem.New(problem.TypeUnauthorized, r, "Invalid credentials", "login refused"))
			return
		}
		if err != nil {
			attempt.Cancel()
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Session issue failed", err)
			return
		}
		attempt.Succeeded()
		d.Logins.Succeeded(r.Context(), sess.Identity.Subject, audit.LoginForm)
		auth.WriteSessionCookie(w, sess, d.Secure)
		// Report the deadline of the session just issued, not the one on
		// the identity the user store returned: AuthenticateBasic resolves
		// a credential, it does not mint one, so its identity carries no
		// deadline. Omitting the field here would tell a client that the
		// session it just received never expires.
		exp := sess.Expires.UTC()
		JSON(w, http.StatusOK, meResponse{
			Subject:   sess.Identity.Subject,
			Role:      string(sess.Identity.Role),
			Scheme:    string(sess.Identity.Scheme),
			ExpiresAt: &exp,
		})
	}
}

// reserveAccount asks throttle whether a password for account may be checked,
// and answers the request with 429 when not. A nil throttle allows it.
func reserveAccount(w http.ResponseWriter, r *http.Request, throttle auth.AccountThrottle, account string) (attempt auth.AccountAttempt, ok bool) {
	if throttle == nil {
		return auth.AccountAttempt{}, true
	}
	attempt, wait := throttle.ReserveAccount(r, account)
	if wait <= 0 {
		return attempt, true
	}
	w.Header().Set("Retry-After", strconv.Itoa(wait))
	problem.Write(w, http.StatusTooManyRequests,
		problem.New(problem.TypeRateLimited, r, "Too many login attempts",
			"too many wrong passwords for this account — wait "+strconv.Itoa(wait)+"s and retry"))
	return auth.AccountAttempt{}, false
}

// errLoginRefused marks a login whose credentials do not hold.
var errLoginRefused = errors.New("login refused")

// loginAttempts bounds how often [signIn] checks the credentials again after
// the account was revoked during the check.
const loginAttempts = 3

// signIn checks the credentials and issues a session for what they are worth
// at that moment. When the account was changed or deleted while they were
// being checked, it checks them again: a deleted account or a replaced
// password is refused then, and a changed role comes out as the new one.
func signIn(ctx context.Context, sessions *auth.SessionStore, users auth.UserStore, username, password string) (*auth.Session, error) {
	for range loginAttempts {
		mark := sessions.RevocationMark()
		id, err := users.AuthenticateBasic(ctx, username, password)
		if err != nil {
			return nil, errLoginRefused
		}
		sess, err := sessions.IssueSince(mark, id) //nolint:contextcheck // session persist detaches from the request ctx by design (best-effort durability); see ADR 0041
		if !errors.Is(err, auth.ErrAccountRevoked) {
			return sess, err
		}
	}
	return nil, errLoginRefused
}

// Logout ends the session it is presented with and, for a login, the
// principal's other sessions and open WebSocket connections, and clears the
// cookie.
//
// The presented session is always revoked by its own id. A by-subject sweep
// cannot stand in for that: it follows the identity the request resolved to,
// and a bearer token wins over the cookie. A cookie of another principal
// would stay a valid credential for the remainder of its TTL — while the
// browser is already on the login screen and the operator has no other way
// to end the session.
//
// The by-subject sweep runs in addition: it drops the principal's other
// server-side sessions and — via the composed socket-aware revoker — closes
// its open WebSocket connections. The principal is the subject together with
// the provider that knows it, or the local account. That teardown is what
// stops an already-open /api/v1/events socket from dispatching commands under
// the identity it captured at upgrade. Dropping the principal's other tabs is
// the intended, acceptable consequence of an explicit logout.
//
// An API token does not get the sweep. It is a credential of its own, with a
// role that may be lower than the account's, and it is ended by revoking it.
// With the sweep, whoever holds a viewer token could sign the admin it is
// named after out, as often as they like. A cookie sent along with the token
// still ends its own session, whoever that belongs to. The other way round,
// the sweep of a login also closes the connections that tokens of the same
// name hold open; the tokens stay valid and their clients connect again.
//
// A nil revoker (test fixtures, a daemon without a live WebSocket surface)
// leaves the cookie-id revocation as the whole operation.
func Logout(d *AuthDeps, revoker SessionRevoker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Whose session ends: the one of the cookie, or else the one the
		// request was resolved from. A credential sent with every request
		// (HTTP Basic, ingress, the box, a token) has none.
		var ended auth.Identity
		if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" &&
			d != nil && d.Sessions != nil {
			if sess := d.Sessions.Lookup(c.Value); sess != nil { //nolint:contextcheck // as the revoke below
				ended = sess.Identity
			}
			d.Sessions.Revoke(auth.SessionID(c.Value)) //nolint:contextcheck // session persist detaches from the request ctx by design (best-effort durability); see ADR 0041
		}
		id, ok := auth.IdentityFrom(r.Context())
		if _, session := auth.SessionIDFrom(r.Context()); ok && session && ended.Subject == "" {
			ended = id
		}
		if ok && revoker != nil && id.Subject != "" && !id.Scheme.Token() {
			// A federated principal and a local account can share a name
			// without being the same person, so each logout reaches its own
			// kind only.
			if id.Scheme.Federated() {
				revoker.RevokeFederated(id.Scheme, id.Subject)
			} else {
				revoker.RevokeBySubject(id.Subject)
			}
		}
		if d != nil && ended.Subject != "" {
			d.Logins.LoggedOut(r.Context(), ended.Subject)
		}
		auth.ClearSessionCookie(w)
		w.WriteHeader(http.StatusNoContent)
	}
}

// Me reports the authenticated identity. 401 when the request carries
// no resolved identity — useful for the SPA to probe "am I logged in?"
// without tripping a redirect loop.
func Me() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := auth.IdentityFrom(r.Context())
		if !ok {
			problem.Write(w, http.StatusUnauthorized,
				problem.New(problem.TypeUnauthorized, r, "Not authenticated", "no active session"))
			return
		}
		resp := meResponse{
			Subject: id.Subject,
			Role:    string(id.Role),
			Scheme:  string(id.Scheme),
		}
		if !id.ExpiresAt.IsZero() {
			exp := id.ExpiresAt.UTC()
			resp.ExpiresAt = &exp
		}
		JSON(w, http.StatusOK, resp)
	}
}
