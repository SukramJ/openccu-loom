// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"
	"errors"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/north/rest/problem"
	"github.com/SukramJ/openccu-loom/internal/pairing"
)

const (
	// pairingScheme is the Authorization scheme that carries a request's
	// poll secret.
	pairingScheme = "Pairing"
	// maxPairingBody bounds the anonymous ask far below the ceiling of the
	// authenticated routes: every field of it is a short text.
	maxPairingBody = 16 << 10
)

// PairingService is the client token pairing (ADR 0076) as the routes need
// it. The refusals are the sentinel errors of the pairing package.
type PairingService interface {
	// Open, Poll, Confirm and Withdraw serve the asking program.
	Open(ctx context.Context, host string, ask pairing.Ask) (pairing.Answer, error)
	Poll(ctx context.Context, id, secret, clientNonce string, wait time.Duration) (pairing.Result, error)
	Confirm(ctx context.Context, id, secret string) error
	Withdraw(ctx context.Context, id, secret string) error
	// Pending, Approve and Reject serve the administrator. A decision
	// returns the request it was about, a wrong code included.
	Pending() []pairing.View
	Approve(ctx context.Context, id, code string) (pairing.View, error)
	Reject(ctx context.Context, id string) (pairing.View, error)
}

type pairingRequestList struct {
	Items []pairing.View `json:"items"`
}

type pairingApproveRequest struct {
	Code string `json:"code"`
}

// RefuseWebPages answers 403 to a request a web page sent.
//
// The asking side of a pairing is a program, never a page, yet any page a
// local browser visits can make it send requests here. The Origin rule stops
// pages, the one whose name was rebound to this daemon's address included,
// which is same-origin to the browser and needs no CORS answer.
func RefuseWebPages(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Origin")) > 0 {
			problem.Write(w, http.StatusForbidden,
				problem.New(problem.TypeForbidden, r, "Not for web pages", "a request with an Origin header cannot ask for a token"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// StartPairing serves POST /pairing behind [RefuseWebPages]. A nil s means pairing is off.
func StartPairing(s PairingService) http.HandlerFunc {
	return pairingRoute(s, func(w http.ResponseWriter, r *http.Request) {
		// The content type stops forms and plain-text bodies on its own, a
		// missing type included; see also [RefuseWebPages].
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			problem.Write(w, http.StatusUnsupportedMediaType,
				problem.New(problem.TypeUnsupported, r, "Unsupported content type", "send application/json"))
			return
		}
		var ask pairing.Ask
		r.Body = http.MaxBytesReader(w, r.Body, maxPairingBody)
		if err := DecodeJSON(r, &ask); err != nil {
			problem.Write(w, DecodeJSONStatus(err), problem.New(problem.TypeBadRequest, r, "Invalid JSON", err.Error()))
			return
		}
		// The peer of the connection, not X-Forwarded-For: anyone can write
		// that header, and the limits and the local-network rule count on
		// the address.
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		answer, err := s.Open(r.Context(), host, ask)
		if err != nil {
			writePairingError(w, r, err)
			return
		}
		JSON(w, http.StatusAccepted, answer)
	})
}

// PollPairing serves GET /pairing/{id}.
func PollPairing(s PairingService) http.HandlerFunc {
	return pairingRoute(s, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		wait, ok := pairingWait(q.Get("wait"))
		if !ok {
			problem.Write(w, http.StatusBadRequest,
				problem.New(problem.TypeBadRequest, r, "Invalid wait", "wait is a number of seconds"))
			return
		}
		res, err := s.Poll(r.Context(), chi.URLParam(r, "id"), pairingSecret(r), q.Get("client_nonce"), wait)
		if err != nil {
			writePairingError(w, r, err)
			return
		}
		JSON(w, http.StatusOK, res)
	})
}

// ConfirmPairing serves POST /pairing/{id}/confirm.
func ConfirmPairing(s PairingService) http.HandlerFunc {
	return pairingRoute(s, func(w http.ResponseWriter, r *http.Request) {
		if err := s.Confirm(r.Context(), chi.URLParam(r, "id"), pairingSecret(r)); err != nil {
			writePairingError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// WithdrawPairing serves DELETE /pairing/{id}.
func WithdrawPairing(s PairingService) http.HandlerFunc {
	return pairingRoute(s, func(w http.ResponseWriter, r *http.Request) {
		if err := s.Withdraw(r.Context(), chi.URLParam(r, "id"), pairingSecret(r)); err != nil {
			writePairingError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// ListPairingRequests serves GET /pairing-requests. With pairing off the
// list is empty: the card that shows it stays mounted.
func ListPairingRequests(s PairingService) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		list := pairingRequestList{Items: []pairing.View{}}
		if s != nil {
			list.Items = append(list.Items, s.Pending()...)
		}
		w.Header().Set("Cache-Control", "no-store")
		JSON(w, http.StatusOK, list)
	}
}

// ApprovePairing serves POST /pairing-requests/{id}/approve.
func ApprovePairing(s PairingService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body pairingApproveRequest
		if err := DecodeJSON(r, &body); err != nil {
			problem.Write(w, DecodeJSONStatus(err), problem.New(problem.TypeBadRequest, r, "Invalid JSON", err.Error()))
			return
		}
		code := strings.TrimSpace(body.Code)
		if code == "" {
			// Nothing was typed, so nothing was compared: no wrong code.
			problem.Write(w, http.StatusBadRequest, problem.New(problem.TypeValidation, r, "Missing code", "code is required"))
			return
		}
		if s == nil {
			writePairingError(w, r, pairing.ErrNotFound)
			return
		}
		v, err := s.Approve(r.Context(), chi.URLParam(r, "id"), code)
		if err != nil {
			if errors.Is(err, pairing.ErrWrongCode) {
				recordPairingDecision(r, rec, audit.ActionPairingReject, pairingNote(&v)+" reason=wrong_code")
			}
			writePairingError(w, r, err)
			return
		}
		recordPairingDecision(r, rec, audit.ActionPairingApprove, pairingNote(&v)+" role="+v.Role)
		w.WriteHeader(http.StatusNoContent)
	}
}

// RejectPairing serves POST /pairing-requests/{id}/reject.
func RejectPairing(s PairingService, rec audit.Recorder) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s == nil {
			writePairingError(w, r, pairing.ErrNotFound)
			return
		}
		v, err := s.Reject(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writePairingError(w, r, err)
			return
		}
		recordPairingDecision(r, rec, audit.ActionPairingReject, pairingNote(&v))
		w.WriteHeader(http.StatusNoContent)
	}
}

// pairingRoute guards the routes of the asking program: they answer
// pairing_off without a service, and no cache keeps their secrets.
func pairingRoute(s PairingService, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s == nil {
			problem.Write(w, http.StatusServiceUnavailable,
				problem.New(problem.TypePairingOff, r, "Pairing is switched off", ""))
			return
		}
		next(w, r)
	}
}

// pairingSecret returns the poll secret of the request, "" without one.
func pairingSecret(r *http.Request) string {
	scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, pairingScheme) {
		return ""
	}
	return strings.TrimSpace(secret)
}

// pairingWait reads the wait parameter. A longer wait than the protocol
// allows is cut here, before the conversion to a duration could overflow.
func pairingWait(v string) (time.Duration, bool) {
	if v == "" {
		return 0, true
	}
	secs, err := strconv.Atoi(v)
	if err != nil || secs < 0 {
		return 0, false
	}
	return time.Duration(min(secs, int(pairing.MaxWait/time.Second))) * time.Second, true
}

// pairingNote names the app, instance and address of a decided request. The
// instance is free text of the program, so it is quoted: unquoted it could
// add fields of its own to the note.
func pairingNote(v *pairing.View) string {
	note := "app=" + v.App
	if v.Instance != "" {
		note += " instance=" + strconv.Quote(v.Instance)
	}
	return note + " address=" + v.Address
}

func recordPairingDecision(r *http.Request, rec audit.Recorder, action audit.Action, note string) {
	audit.RecordFrom(r.Context(), rec, audit.Entry{User: identityFromCtx(r.Context()), Action: action, Note: note})
}

// writePairingError maps a refusal of the service to its problem.
func writePairingError(w http.ResponseWriter, r *http.Request, err error) {
	write := func(status int, t problem.Type, title, detail string) {
		problem.Write(w, status, problem.New(t, r, title, detail))
	}
	switch {
	case errors.Is(err, context.Canceled):
		// The program hung up; there is nobody to answer.
	case errors.Is(err, pairing.ErrInvalid):
		write(http.StatusBadRequest, problem.TypeValidation, "Invalid pairing request", err.Error())
	case errors.Is(err, pairing.ErrNotLocal):
		write(http.StatusForbidden, problem.TypePairingNotLocal, "Not on a local network", "")
	case errors.Is(err, pairing.ErrLimited):
		write(http.StatusTooManyRequests, problem.TypeRateLimited, "Too many pairing requests", err.Error())
	case errors.Is(err, pairing.ErrSlowDown):
		write(http.StatusTooManyRequests, problem.TypePairingSlowDown, "Polled too fast", "poll at the announced interval, or use wait")
	case errors.Is(err, pairing.ErrSecret):
		w.Header().Set("WWW-Authenticate", pairingScheme)
		write(http.StatusUnauthorized, problem.TypeUnauthorized, "Not this request's poll secret", "")
	case errors.Is(err, pairing.ErrNotFound):
		write(http.StatusNotFound, problem.TypeNotFound, "No such pairing request", "")
	case errors.Is(err, pairing.ErrNotRevealed):
		write(http.StatusConflict, problem.TypeConflict, "The program has not confirmed its half of the code yet", "")
	case errors.Is(err, pairing.ErrNotDelivered):
		write(http.StatusConflict, problem.TypeConflict, "No token was handed out yet", "")
	case errors.Is(err, pairing.ErrWrongCode):
		write(http.StatusConflict, problem.TypeConflict, "Wrong code, the request is rejected", "")
	case errors.Is(err, pairing.ErrStrayToken):
		writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal,
			"The program withdrew, but its new token could not be revoked; revoke it in the tokens panel", err)
	default:
		writeServerError(w, r, http.StatusInternalServerError, problem.TypeInternal, "Pairing failed", err)
	}
}
