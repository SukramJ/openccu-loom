// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

type ctxKey string

const (
	keyIdentity  ctxKey = "identity"
	keySessionID ctxKey = "session-id"
)

// Middleware bundles Resolve and Require; construct via [NewMiddleware]
// and wire both functions on the chi router.
type Middleware struct {
	Users  UserStore
	Tokens TokenStore
	Realm  string
	// BasicThrottle, when set, bounds how often a single source may pay for
	// an HTTP Basic password verification. It is consulted immediately
	// before the verification because the verification is the cost: the
	// password KDF is deliberately slow, so an unauthenticated caller that
	// reaches it can spend a CPU core per request on any route this
	// middleware resolves credentials for — including routes that need no
	// credential at all. Nil leaves the verification unthrottled.
	BasicThrottle BasicAuthThrottle
	// BasicFailed, when set, is told the name of every HTTP Basic credential
	// that was checked and refused. The name is what the caller sent, so it
	// can be anything, a password included.
	BasicFailed func(ctx context.Context, username string)
}

// NewMiddleware constructs a Middleware for the given stores. Either
// store may be nil — the corresponding scheme is then disabled.
func NewMiddleware(users UserStore, tokens TokenStore) *Middleware {
	return &Middleware{Users: users, Tokens: tokens, Realm: "openccu-loom"}
}

// Resolve inspects the incoming headers and attaches an [Identity]
// when authentication succeeds. It never blocks unauthenticated
// traffic — that is Require's job.
func (m *Middleware) Resolve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res := m.resolve(r)
		ctx := r.Context()
		if res.throttled {
			// Tell the downstream guard this attempt is already accounted for,
			// so the two never charge the same source twice.
			ctx = markBasicAttemptAccounted(ctx)
		}
		if res.accountWait > 0 {
			ctx = context.WithValue(ctx, keyAccountRetryAfter, res.accountWait)
		}
		if res.basicDisabled {
			// Tell the downstream guard this Basic header was never
			// attempted at all, so it has nothing to charge either.
			ctx = markBasicSchemeDisabled(ctx)
		}
		if res.ok {
			ctx = context.WithValue(ctx, keyIdentity, res.id)
		}
		if res.throttled || res.ok || res.basicDisabled {
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// Require gates downstream handlers: requests without an attached
// [Identity] receive problem+json `unauthorized`.
func (m *Middleware) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := IdentityFrom(r.Context()); !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+m.Realm+`", Bearer`)
			problem.Write(w, http.StatusUnauthorized,
				problem.New(problem.TypeUnauthorized, r, "Authentication required", "no valid credentials"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireRole is a shorthand for Require + role check.
func (m *Middleware) RequireRole(want Role, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := IdentityFrom(r.Context())
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="`+m.Realm+`", Bearer`)
			problem.Write(w, http.StatusUnauthorized,
				problem.New(problem.TypeUnauthorized, r, "Authentication required", "no valid credentials"))
			return
		}
		if !id.HasRole(want) {
			problem.Write(w, http.StatusForbidden,
				problem.New(problem.TypeForbidden, r, "Forbidden", "insufficient role"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// resolution is what [Middleware.resolve] found out about a request.
type resolution struct {
	id Identity
	ok bool // an identity was found
	// throttled says that a Basic verification went through the throttle, so
	// the downstream guard knows the attempt is already accounted for.
	throttled bool
	// accountWait > 0 says that the Basic verification did not run because
	// its account had too many wrong passwords, and for how many seconds.
	accountWait int
	// basicDisabled says that the request carried a Basic header that was
	// never attempted because the scheme is administratively off (no
	// UserStore wired). The downstream guard must not charge that against the
	// shared per-IP bucket either.
	basicDisabled bool
}

// resolve reports the identity the request's credentials carry.
func (m *Middleware) resolve(r *http.Request) resolution {
	// Bearer first — lets operators use tokens for CI/automation.
	if m.Tokens != nil {
		if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
			token := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			if id, err := m.Tokens.AuthenticateToken(r.Context(), token); err == nil {
				return resolution{id: id, ok: true}
			}
		}
	}
	if m.Users == nil {
		if _, _, hasBasic := r.BasicAuth(); hasBasic {
			return resolution{basicDisabled: true}
		}
		return resolution{}
	}
	var res resolution
	if user, pass, hasBasic := r.BasicAuth(); hasBasic {
		// Charge the attempt before the password KDF runs, not after: the
		// KDF is what the throttle has to bound. A source out of budget
		// is refused here, so it never reaches the verification.
		refund := func() {}
		var attempt AccountAttempt
		if m.BasicThrottle != nil {
			cancel, allowed := m.BasicThrottle.ReserveBasicAttempt(r)
			if !allowed {
				return resolution{throttled: true}
			}
			res.throttled = true
			if attempt, res.accountWait = m.BasicThrottle.ReserveAccount(r, user); res.accountWait > 0 {
				// Nothing was checked, so the address pays nothing.
				cancel()
				return res
			}
			refund = cancel
		}
		if id, err := m.Users.AuthenticateBasic(r.Context(), user, pass); err == nil {
			// A credential that verified costs nothing.
			refund()
			attempt.Succeeded()
			res.id, res.ok = id, true
			return res
		} else if !errors.Is(err, ErrUnauthenticated) {
			// Other errors propagate as unresolved — they'll be
			// re-surfaced as 401 in Require below. A store failure is not
			// the caller's doing, so the token goes back.
			refund()
			attempt.Cancel()
			return res
		} else if m.BasicFailed != nil {
			m.BasicFailed(r.Context(), user)
		}
	}
	return res
}

// IdentityFrom returns the Identity attached to ctx by [Resolve].
func IdentityFrom(ctx context.Context) (Identity, bool) {
	id, ok := ctx.Value(keyIdentity).(Identity)
	return id, ok
}

// SessionIDFrom returns the id of the session the request's identity was
// resolved from. ok is false when it came from another credential, also when
// the request carries a session cookie next to that.
func SessionIDFrom(ctx context.Context) (sid string, ok bool) {
	sid, ok = ctx.Value(keySessionID).(string)
	return sid, ok
}

// ContextWithoutIdentity returns a copy of ctx that carries no identity, so
// the resolvers can be asked about a request again. They leave a request
// alone that already carries one.
func ContextWithoutIdentity(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyIdentity, nil)
}

// ContextWithIdentity returns a copy of ctx with id attached under the
// well-known identity key. The ingress and occulited resolvers attach
// the caller with it, and the WebSocket client does so for each command.
//
// loom:reachable:reason="called by the ingress and occulited resolvers and by the WebSocket client's command dispatch"
func ContextWithIdentity(ctx context.Context, id Identity) context.Context {
	return context.WithValue(ctx, keyIdentity, id)
}
