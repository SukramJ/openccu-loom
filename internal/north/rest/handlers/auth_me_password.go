// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// SelfPasswordService is the narrow surface the self-service password
// endpoint needs. *sqlite.UserStore satisfies it directly.
type SelfPasswordService interface {
	// ChangePassword replaces the password current by next and leaves the
	// role alone. Returns [auth.ErrUnauthenticated] when current is not the
	// account's password and [sqlite.ErrPasswordChanged] when the account
	// was changed or deleted after current had been verified.
	ChangePassword(ctx context.Context, subject, current, next string) error
}

// changeOwnPasswordRequest is the body of PATCH /auth/me/password.
type changeOwnPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

// ChangeOwnPassword lets a logged-in local user rotate their own
// password. Unlike PATCH /users/{subject} (admin-only, role-changing)
// this requires no admin role but does require the caller to prove
// knowledge of the current password, and it never changes the role.
//
// A federated identity is refused up front with 409, because the provider
// owns its credentials, and so is an API token: it is a credential of its own
// that carries the name of an account, not the login of its owner. The
// current password is a password check like a login, so a wrong one draws on
// the same budgets and is recorded in logins. A request that checks no
// password, or a right one, costs nothing. A change that an
// admin's change of the same account has overtaken gets a 409 and writes
// nothing.
//
// On a successful change every *other* session for the caller is revoked
// (the caller's own session is preserved) so a change made in response to
// a suspected compromise immediately invalidates any parallel stolen
// session instead of letting it live out the session TTL.
func ChangeOwnPassword(svc SelfPasswordService, rec audit.Recorder, revoker SessionRevoker, throttle auth.BasicAuthThrottle, logins *audit.LoginLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if svc == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "user store unwired", ""))
			return
		}
		ident, ok := auth.IdentityFrom(r.Context())
		if !ok || ident.Subject == "" {
			problem.Write(w, http.StatusUnauthorized,
				problem.New(problem.TypeUnauthorized, r, "Not authenticated", ""))
			return
		}
		if ident.Scheme.Federated() {
			// The external provider owns this principal's credentials. Were
			// the request to proceed, a login name that folds to the same
			// string as a local account would let its holder rewrite that
			// account's password and evict its sessions.
			problem.Write(w, http.StatusConflict,
				problem.New(problem.TypeConflict, r, "No local password",
					"this account is managed by the identity provider"))
			return
		}

		if ident.Scheme.Token() {
			problem.Write(w, http.StatusConflict,
				problem.New(problem.TypeConflict, r, "No local password",
					"an API token cannot change a password; sign in with the account"))
			return
		}

		var body changeOwnPasswordRequest
		if err := DecodeJSON(r, &body); err != nil {
			problem.Write(w, DecodeJSONStatus(err),
				problem.New(problem.TypeValidation, r, "Invalid request body", err.Error()))
			return
		}
		if body.CurrentPassword == "" || body.NewPassword == "" {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing password",
					"current_password and new_password are required"))
			return
		}

		attempt, ok := reservePasswordCheck(w, r, throttle, ident.Subject)
		if !ok {
			return
		}
		err := svc.ChangePassword(r.Context(), ident.Subject, body.CurrentPassword, body.NewPassword)
		switch {
		case err == nil:
			attempt.succeeded()
		case errors.Is(err, auth.ErrUnauthenticated):
			logins.Failed(r.Context(), ident.Subject, audit.LoginPasswordChange)
			problem.Write(w, http.StatusForbidden,
				problem.New(problem.TypeForbidden, r, "Current password incorrect", ""))
			return
		case errors.Is(err, sqlite.ErrPasswordChanged):
			attempt.cancel()
			problem.Write(w, http.StatusConflict,
				problem.New(problem.TypeConflict, r, "Account changed meanwhile",
					"the account was changed or deleted while the password was being checked"))
			return
		case writePasswordRefusal(w, r, err):
			attempt.cancel()
			return
		default:
			attempt.cancel()
			writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Password change failed", err)
			return
		}
		if revoker != nil {
			keepSID := ""
			if c, err := r.Cookie(auth.SessionCookieName); err == nil {
				keepSID = auth.SessionID(c.Value)
			}
			revoker.RevokeBySubjectExcept(ident.Subject, keepSID)
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   ident.Subject,
				Action: audit.ActionUserUpdate,
				Note:   "self password change",
			})
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// passwordCheck is one password check that the budget of the address and that
// of the account allowed. A check that is not settled counts as wrong.
type passwordCheck struct {
	account       auth.AccountAttempt
	refundAddress func()
}

func (c passwordCheck) succeeded() {
	c.refundAddress()
	c.account.Succeeded()
}

// cancel settles a check that said nothing about the password.
func (c passwordCheck) cancel() {
	c.refundAddress()
	c.account.Cancel()
}

// reservePasswordCheck asks throttle whether a password for account may be
// checked for the address of r, and answers the request with 429 when not. A
// nil throttle allows it.
func reservePasswordCheck(w http.ResponseWriter, r *http.Request, throttle auth.BasicAuthThrottle, account string) (check passwordCheck, ok bool) {
	if throttle == nil {
		return passwordCheck{refundAddress: func() {}}, true
	}
	refund, ok := throttle.ReserveBasicAttempt(r)
	if !ok {
		_, wait := throttle.Budget(r)
		wait = max(wait, 1)
		w.Header().Set("Retry-After", strconv.Itoa(wait))
		problem.Write(w, http.StatusTooManyRequests,
			problem.New(problem.TypeRateLimited, r, "Too many login attempts",
				"too many wrong passwords from this address — wait "+strconv.Itoa(wait)+"s and retry"))
		return passwordCheck{}, false
	}
	attempt, ok := reserveAccount(w, r, throttle, account)
	if !ok {
		refund()
		return passwordCheck{}, false
	}
	return passwordCheck{account: attempt, refundAddress: refund}, true
}
