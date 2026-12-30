// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"net/http"
	"time"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
)

// SessionPrincipalEntry is one entry of GET /auth/sessions: somebody who is
// signed in, with all their sessions.
type SessionPrincipalEntry struct {
	// Scheme is "session" for a name and password, of this daemon or of the
	// CCU, and "oidc" for the identity provider.
	Scheme   string    `json:"scheme"`
	Subject  string    `json:"subject"`
	Role     auth.Role `json:"role"`
	Sessions int       `json:"sessions"`
	// Since is when the newest session began, Until when the last one ends.
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// EndSessionsResponse is the answer of DELETE /auth/sessions.
type EndSessionsResponse struct {
	Ended int `json:"ended"`
}

// ListSessions handles GET /auth/sessions. It names principals, never a
// session id: the id is the credential.
func ListSessions(sessions *auth.SessionStore) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		out := []SessionPrincipalEntry{}
		if sessions != nil {
			for _, p := range sessions.Principals() {
				out = append(out, SessionPrincipalEntry{
					Scheme: string(p.Scheme), Subject: p.Subject, Role: p.Role,
					Sessions: p.Sessions, Since: p.Since.UTC(), Until: p.Until.UTC(),
				})
			}
		}
		JSON(w, http.StatusOK, out)
	}
}

// EndSessions handles DELETE /auth/sessions?scheme=…&subject=…. It ends every
// session and open connection of one principal.
//
// It is the only way to do that for somebody the CCU or the identity provider
// signed in. They have no account here to delete or change, and what is
// changed about them there does not reach a session that already exists.
func EndSessions(revoker SessionRevoker, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if revoker == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypeServiceUnready, r, "Auth not configured", "no session store"))
			return
		}
		scheme, subject := auth.Scheme(r.URL.Query().Get("scheme")), r.URL.Query().Get("subject")
		var ended int
		switch {
		case subject == "":
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Missing subject", "subject is required"))
			return
		case scheme == auth.SchemeSession:
			ended = revoker.RevokeBySubject(subject)
		case scheme == auth.SchemeOIDC:
			ended = revoker.RevokeFederated(scheme, subject)
		default:
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeValidation, r, "Invalid scheme", "scheme must be one of: session, oidc"))
			return
		}
		if rec != nil {
			audit.RecordFrom(r.Context(), rec, audit.Entry{
				User:   identityFromCtx(r.Context()),
				Action: audit.ActionSessionsEnd,
				Note:   "scheme=" + string(scheme) + " subject=" + subject,
			})
		}
		JSON(w, http.StatusOK, EndSessionsResponse{Ended: ended})
	}
}
