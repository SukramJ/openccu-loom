// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// CredentialWatch ends long-lived responses with the credential they were
// opened with. [*ws.Hub] satisfies it.
type CredentialWatch interface {
	BindResponse(ctx context.Context, id auth.Identity) (bound context.Context, release func())
}

// boxRecheckInterval is how often a response opened with a box session or a
// box token asks the box again. The box ends those, and tells nobody; the
// WebSocket connections use the same cadence.
const boxRecheckInterval = 60 * time.Second

// endWithCredential mounts a long-lived response so that the context its
// handler reads ends with the caller's credential: at once when it is
// revoked, and at its own expiry. One opened with a session of sessions also
// ends with that very session, which covers its idle timeout and a logout
// that ends no other. Traffic on the response is no use of the session.
//
// The credential was resolved before the watch knows the response, and a
// revocation in between reaches neither. It is therefore resolved a second
// time once the watch is on, and a request whose answer has changed is
// refused.
//
// A nil watch or a request without an identity (a router without an auth
// chain) passes through unchanged.
func endWithCredential(watch CredentialWatch, sessions *auth.SessionStore, resolve func(http.Handler) http.Handler, boxRecheck time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if watch == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := auth.IdentityFrom(r.Context())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			ctx, release := watch.BindResponse(r.Context(), id)
			defer release()
			ctx, stop := context.WithCancel(ctx)
			var watches sync.WaitGroup
			// No watch may outlive the handler: the box check hands the
			// resolvers this request's response writer.
			defer func() { stop(); watches.Wait() }()
			if sid, ok := auth.SessionIDFrom(ctx); ok && sessions != nil {
				watches.Go(func() {
					defer stop()
					sessions.WaitEnded(ctx, sid)
				})
			}
			if !stillHolds(resolve, w, r, id) {
				problem.Write(w, http.StatusUnauthorized,
					problem.New(problem.TypeUnauthorized, r, "Authentication required", "the credential was revoked"))
				return
			}
			if id.Scheme.BoxVouched() && boxRecheck > 0 {
				watches.Go(func() {
					defer stop()
					recheckUntilGone(ctx, boxRecheck, func() bool { return stillHolds(resolve, w, r.WithContext(auth.ContextForRecheck(ctx)), id) })
				})
			}
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// sessions returns the store the session cookies resolve against, or nil.
func (d Deps) sessions() *auth.SessionStore {
	if d.Auth == nil {
		return nil
	}
	return d.Auth.Sessions
}

// logins returns the record of logins, or nil.
func (d Deps) logins() *audit.LoginLog {
	if d.Auth == nil {
		return nil
	}
	return d.Auth.Logins
}

// recheckUntilGone returns when holds first answers false or ctx ends.
func recheckUntilGone(ctx context.Context, every time.Duration, holds func() bool) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !holds() {
				return
			}
		}
	}
}

// stillHolds asks the resolver chain about r once more and reports whether it
// still answers want. The resolvers only read the request; they never write
// to w.
func stillHolds(resolve func(http.Handler) http.Handler, w http.ResponseWriter, r *http.Request, want auth.Identity) bool {
	if resolve == nil {
		return true
	}
	var (
		got auth.Identity
		ok  bool
	)
	resolve(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got, ok = auth.IdentityFrom(r.Context())
	})).ServeHTTP(w, r.WithContext(auth.ContextWithoutIdentity(r.Context())))
	return ok && got.Subject == want.Subject && got.Scheme == want.Scheme &&
		got.Role == want.Role && got.TokenID == want.TokenID
}
