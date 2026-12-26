// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/north/rest"
	"github.com/SukramJ/openccu-loom/internal/north/rest/ws"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// TestOnlyAPersonalLoginEndsAHiddenPanic raises a hidden panic and disarms
// the zone over the real REST and WebSocket surfaces, with the credential
// resolved from the request as in the daemon. Somebody who types a password
// is a person; a token sits in a program or a wall panel and says nothing
// about who stands in front of it. Every login gets the same answer and
// leaves the same visible journal, with and without a panic.
func TestOnlyAPersonalLoginEndsAHiddenPanic(t *testing.T) {
	t.Parallel()
	const secret = "a-long-lived-token"
	bearer := http.Header{"Authorization": {"Bearer " + secret}}
	request := &http.Request{Header: http.Header{}}
	request.SetBasicAuth("anna", "correct horse")

	for _, login := range []struct {
		name   string
		header http.Header
		ends   bool
	}{
		{"password", request.Header, true},
		{"token", bearer, false},
	} {
		for _, surface := range []string{"REST", "WebSocket"} {
			for _, code := range []string{"", "1234"} {
				t.Run(fmt.Sprintf("%s over %s with code %q", login.name, surface, code), func(t *testing.T) {
					t.Parallel()
					run := func(panicking bool) []string {
						s := newPanicStack(t, panicStackOptions{
							visibility: hmenum.DuressVisibilityNotifyOnly, button: true, silent: true,
						})
						base := s.serveWithLogins("anna", "correct horse", secret)
						s.armFull()
						if panicking {
							s.press()
							s.await("the panic", func() bool { return s.triggers.Load() == 1 })
						}
						var seen []string
						if surface == "REST" {
							seen = append(seen, disarmOverREST(t, base, login.header, code))
						} else {
							seen = append(seen, disarmOverWS(t, base, login.header, code))
						}
						if s.zoneState() != hmenum.AlarmZoneStateDisarmed {
							t.Errorf("zone = %s, want it disarmed", s.zoneState())
						}
						if panicking && s.hiddenPanicOpen() == login.ends {
							t.Errorf("hidden panic open = %v, want %v", login.ends, !login.ends)
						}
						var journal []hmapi.AlarmJournalEntry
						s.get("/alarm/journal", &journal)
						for _, e := range journal {
							seen = append(seen, fmt.Sprint(e.ID, e.Class, e.Event, e.Actor, e.Source, e.IncidentID))
						}
						return seen
					}
					if quiet, panicking := run(false), run(true); !slices.Equal(quiet, panicking) {
						t.Errorf("the panic shows:\nwithout %q\nwith    %q", quiet, panicking)
					}
				})
			}
		}
	}
}

// TestNoLoginEndsNoHiddenPanic switches the login off, so that the daemon
// cannot know who disarms.
func TestNoLoginEndsNoHiddenPanic(t *testing.T) {
	t.Parallel()
	s := newPanicStack(t, panicStackOptions{visibility: hmenum.DuressVisibilityNotifyOnly, button: true, silent: true})
	server := httptest.NewServer(rest.NewRouter(rest.Deps{StartedAt: time.Now(), Alarm: alarmPanelFrom(s.alarmSvc)}))
	t.Cleanup(server.Close)
	s.armFull()
	s.press()
	s.await("the panic", func() bool { return s.triggers.Load() == 1 })
	disarmOverREST(t, server.URL, nil, "")
	if s.zoneState() != hmenum.AlarmZoneStateDisarmed || !s.hiddenPanicOpen() {
		t.Errorf("zone = %s, hidden panic open = %v, want a disarmed zone and a running panic", s.zoneState(), s.hiddenPanicOpen())
	}
}

// serveWithLogins serves the REST and WebSocket surfaces of the stack behind
// the daemon's own credential resolver, with one user and one API token of
// the same rights, and returns the address.
func (s *panicStack) serveWithLogins(user, password, token string) string {
	s.t.Helper()
	users := auth.NewMemoryUserStore()
	users.Put(user, password, auth.RoleAdmin)
	tokens := auth.NewMemoryTokenStore(map[string]auth.Identity{token: {Subject: user, Role: auth.RoleAdmin}})
	mw := auth.NewMiddleware(users, tokens)
	wireWSCommands(s.hub, wsCommandWiring{alarm: s.alarmSvc, logger: slog.New(slog.DiscardHandler)})
	server := httptest.NewServer(rest.NewRouter(rest.Deps{
		StartedAt: time.Now(), Alarm: alarmPanelFrom(s.alarmSvc),
		WSHandler:       ws.Handler(s.hub, nil, nil),
		AuthResolve:     mw.Resolve,
		AuthRequire:     mw.Require,
		RequireOperator: func(next http.Handler) http.Handler { return mw.RequireRole(auth.RoleOperator, next) },
	}))
	s.t.Cleanup(server.Close)
	return server.URL
}

// hiddenPanicOpen tells whether an incident no surface shows is running.
func (s *panicStack) hiddenPanicOpen() bool {
	s.t.Helper()
	var open int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM alarm_incidents WHERE id < 0 AND closed_at_ms = 0`).Scan(&open); err != nil {
		s.t.Fatalf("count hidden incidents: %v", err)
	}
	return open > 0
}

// disarmOverREST disarms the panic zone and returns the answer.
func disarmOverREST(t *testing.T, base string, login http.Header, code string) string {
	t.Helper()
	body := "{}"
	if code != "" {
		body = fmt.Sprintf(`{"code":%q}`, code)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/v1/alarm/zones/"+panicZone+"/disarm", strings.NewReader(body))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	for k, v := range login {
		req.Header[k] = v
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("disarm: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disarm = %d %s (%v), want 204", resp.StatusCode, answer, err)
	}
	return fmt.Sprintf("%d %s", resp.StatusCode, answer)
}

// disarmOverWS disarms the panic zone and returns the answer.
func disarmOverWS(t *testing.T, base string, login http.Header, code string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.DefaultDialer.DialContext(ctx, "ws"+strings.TrimPrefix(base, "http")+"/api/v1/events", login)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	_ = resp.Body.Close()
	defer func() { _ = conn.Close() }()
	args := map[string]string{"zone_id": panicZone}
	if code != "" {
		args["code"] = code
	}
	if err := conn.WriteJSON(map[string]any{"op": "call", "id": "1", "command": "alarm_panel.disarm", "args": args}); err != nil {
		t.Fatalf("send: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		var frame struct {
			Op    string         `json:"op"`
			Data  map[string]any `json:"data"`
			Error any            `json:"error"`
		}
		if err := conn.ReadJSON(&frame); err != nil {
			t.Fatalf("read: %v", err)
		}
		if frame.Op != "result" {
			continue
		}
		if frame.Error != nil || frame.Data["disarmed"] != true {
			t.Fatalf("disarm = %+v", frame)
		}
		return fmt.Sprint(frame.Data)
	}
}
