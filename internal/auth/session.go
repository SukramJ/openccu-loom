// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"
)

// SessionCookieName is the HTTP cookie carrying the session id.
const SessionCookieName = "openccu_loom_session"

// SessionTTL is the default session lifetime.
const SessionTTL = 12 * time.Hour

// Session is one server-side session record.
type Session struct {
	// ID names the session in the store. It is the hash of the credential
	// the browser holds, so that neither the database nor a copy of it signs
	// anybody in.
	ID string
	// Cookie is the credential itself. Only the session [SessionStore.Issue]
	// returns carries it; the store keeps none.
	Cookie   string
	Identity Identity
	Created  time.Time
	Expires  time.Time

	// lastSeen tracks the most recent successful Lookup for the idle
	// timeout. It is in-memory only (not persisted) — hydration seeds it
	// with the boot time, so a restart resets the idle clock and the
	// absolute Expires window remains the bound, which is acceptable.
	lastSeen time.Time

	// ended is closed when the session leaves the store. It is made by the
	// first [SessionStore.WaitEnded] and guarded by the store's lock.
	ended chan struct{}
}

// SessionPersistence is the durable backing store for [SessionStore].
// The in-memory store is a save-through cache over an implementation of
// this port: it hydrates from [LoadActiveSessions] on boot and
// best-effort mirrors each Issue/Revoke and the periodic purge to disk.
// A nil persistence keeps the store purely in-memory (the historical
// behaviour). The SQLite implementation lives in
// internal/store/sqlite/auth_sessions.go.
type SessionPersistence interface {
	// SaveSession durably stores (or replaces) sess.
	SaveSession(ctx context.Context, sess *Session) error
	// DeleteSession removes the session with the given id.
	DeleteSession(ctx context.Context, id string) error
	// LoadActiveSessions returns every session not yet expired at now.
	LoadActiveSessions(ctx context.Context, now time.Time) ([]*Session, error)
	// DeleteExpiredSessions deletes every session expired at or before
	// now and returns the count removed.
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int, error)
}

// SessionStore keeps sessions in memory, optionally mirroring them to a
// [SessionPersistence] so they survive a daemon restart.
type SessionStore struct {
	TTL time.Duration
	// IdleTTL, when > 0, evicts a session that has not been looked up
	// within the window even if its absolute TTL has not elapsed — capping
	// how long a stolen-but-idle cookie stays usable. Zero disables the
	// idle check (absolute TTL only), preserving the historical behaviour.
	IdleTTL time.Duration
	mu      sync.RWMutex
	items   map[string]*Session
	persist SessionPersistence
	logger  *slog.Logger

	// revocations counts the revocations of local accounts, and revokedAt
	// holds the count at which each account was last revoked, under its
	// canonical subject. Together they tell [SessionStore.IssueSince] whether
	// an account was revoked while a login for it was being checked. The map
	// holds at most one entry per name that was ever changed or logged out.
	revocations uint64
	revokedAt   map[string]uint64

	// undeleted holds the ids of ended sessions whose row the durable backing
	// failed to delete. [SessionStore.RetryDeletes] tries them again, because
	// the next boot would otherwise load them as live sessions.
	undeleted map[string]struct{}
}

// ErrAccountRevoked is returned by [SessionStore.IssueSince] when the
// account's credentials changed while they were being checked.
var ErrAccountRevoked = errors.New("auth: account revoked during login")

// SessionStoreOptions carries the tunables a composition root passes to a
// session store. The zero value reproduces the historical behaviour, so a
// caller that has nothing to configure keeps using the plain constructors.
type SessionStoreOptions struct {
	// IdleTTL is the inactivity window after which a session is evicted on
	// its next lookup. Zero disables the idle check. Mirrors
	// north.rest.auth.session_idle_timeout.
	IdleTTL time.Duration
	// Keep decides at the start which stored sessions go on. It ends those
	// whose way of logging in is gone, a provider that was switched off for
	// example: nothing else would before they expire. Nil keeps all.
	Keep func(id Identity) bool
}

// NewSessionStore constructs an in-memory store with no durable backing.
func NewSessionStore() *SessionStore {
	return NewSessionStoreWithOptions(SessionStoreOptions{})
}

// NewSessionStoreWithOptions is [NewSessionStore] with the tunables of opts
// applied.
func NewSessionStoreWithOptions(opts SessionStoreOptions) *SessionStore {
	return &SessionStore{TTL: SessionTTL, IdleTTL: opts.IdleTTL, items: make(map[string]*Session)}
}

// NewPersistentSessionStoreWithOptions constructs a save-through session
// store backed by persist, with the tunables of opts applied. It hydrates
// the in-memory map from the persisted active sessions so a daemon restart
// no longer logs active browsers out. A hydration failure is returned (and
// is fatal to the caller's construction step); subsequent persist failures
// during Issue/Revoke/purge are best-effort and logged, never propagated.
func NewPersistentSessionStoreWithOptions(persist SessionPersistence, logger *slog.Logger, opts SessionStoreOptions) (*SessionStore, error) {
	s := &SessionStore{
		TTL:     SessionTTL,
		IdleTTL: opts.IdleTTL,
		items:   make(map[string]*Session),
		persist: persist,
		logger:  logger,
	}
	if persist != nil {
		// Boot-time hydration runs once during composition-root wiring,
		// which has no request ctx to thread; a fresh background context
		// is correct here.
		active, err := persist.LoadActiveSessions(context.Background(), time.Now())
		if err != nil {
			return nil, err
		}
		// The idle clock measures inactivity, and a restart observes
		// none: seeding lastSeen with Created evicted every persisted
		// session older than the idle window on its first post-restart
		// lookup — including one used a second before the restart —
		// which defeats the persistence entirely. Hydration time is the
		// honest seed; the absolute Expires window still bounds the
		// session.
		hydratedAt := time.Now()
		for _, sess := range active {
			if opts.Keep != nil && !opts.Keep(sess.Identity) {
				s.deletePersisted(sess.ID)
				continue
			}
			if sess.lastSeen.IsZero() {
				sess.lastSeen = hydratedAt
			}
			s.items[sess.ID] = sess
		}
	}
	return s, nil
}

// persistBest runs a persistence op best-effort: it returns early when
// no durable backing is configured, and on error logs (when a logger is
// set) rather than failing the caller. The in-memory copy is always the
// source of truth for the running process.
func (s *SessionStore) persistBest(op string, fn func(ctx context.Context) error) {
	if s.persist == nil {
		return
	}
	// Issue/Lookup/Revoke carry no ctx (their signatures are part of the
	// stable handler-facing API and cannot change), so the best-effort
	// mirror uses a fresh background context. Persistence here is fire-and-
	// forget — a slow disk must never block a session read or write.
	if err := fn(context.Background()); err != nil && s.logger != nil {
		s.logger.Warn("auth.session.persist", slog.String("op", op), slog.String("err", err.Error()))
	}
}

// RevocationMark returns the point in the order of revocations that
// [SessionStore.IssueSince] compares against. Take it before reading the
// account's record.
func (s *SessionStore) RevocationMark() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.revocations
}

// Issue mints a new session for id.
func (s *SessionStore) Issue(id Identity) (*Session, error) {
	return s.IssueSince(s.RevocationMark(), id)
}

// IssueSince mints a new session for id, unless the local account behind it
// was revoked after mark, in which case it returns [ErrAccountRevoked] and
// the caller has to check the credentials again.
//
// Checking a password takes long enough for an admin to demote, delete or
// re-password the account in the meantime. The change is written first and
// the account's sessions are revoked second, so a login that read the old
// record took its mark before that revocation. Either the revocation runs
// before the session enters the map and is seen here, or it runs after and
// finds the session there. Both happen under one lock, so there is no third
// order.
func (s *SessionStore) IssueSince(mark uint64, id Identity) (*Session, error) {
	raw, err := randomID()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	sid := SessionID(raw)
	session := &Session{ID: sid, Identity: id, Created: now, Expires: now.Add(s.TTL), lastSeen: now}
	s.mu.Lock()
	if !id.Scheme.Federated() && s.revokedAt[CanonicalSubject(id.Subject)] > mark {
		s.mu.Unlock()
		return nil, ErrAccountRevoked
	}
	s.items[sid] = session
	issued := *session
	s.mu.Unlock()
	s.savePersisted(session)
	issued.Cookie = raw
	return &issued, nil
}

// SessionID returns the id under which the store keeps the session of a
// cookie value.
func SessionID(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

// Lookup returns the session of a cookie value or nil when it is absent, past
// its absolute expiry, or idle beyond IdleTTL. Evicted sessions are removed
// on read; a live one has its idle clock refreshed.
func (s *SessionStore) Lookup(cookie string) *Session {
	sid := SessionID(cookie)
	now := time.Now()
	s.mu.Lock()
	sess, ok := s.items[sid]
	if !ok {
		s.mu.Unlock()
		return nil
	}
	idle := s.IdleTTL > 0 && !sess.lastSeen.IsZero() && now.Sub(sess.lastSeen) > s.IdleTTL
	if now.After(sess.Expires) || idle {
		s.removeLocked(sid)
		s.mu.Unlock()
		s.deletePersisted(sid)
		return nil
	}
	sess.lastSeen = now
	s.mu.Unlock()
	return sess
}

// Revoke removes the session with the id sid, see [SessionID]. No-op when
// absent.
func (s *SessionStore) Revoke(sid string) {
	s.mu.Lock()
	s.removeLocked(sid)
	s.mu.Unlock()
	s.deletePersisted(sid)
}

// removeLocked takes the session sid out of the map and tells whoever waits
// for its end. The caller holds the write lock.
func (s *SessionStore) removeLocked(sid string) {
	if sess := s.items[sid]; sess != nil && sess.ended != nil {
		close(sess.ended)
	}
	delete(s.items, sid)
}

// WaitEnded blocks until the session sid is over — revoked, expired or idle
// beyond IdleTTL — or ctx ends. A response or connection that was opened with
// a session and stays open ends with it that way.
//
// An idle session is otherwise found out by the next lookup alone. Here the
// wait itself ends it when the time is up, so a stream nobody reads REST
// beside does not go on. Waiting is no use of the session: it does not
// refresh the idle clock.
func (s *SessionStore) WaitEnded(ctx context.Context, sid string) {
	for {
		s.mu.Lock()
		sess, ok := s.items[sid]
		if !ok {
			s.mu.Unlock()
			return
		}
		left := time.Until(sess.Expires)
		if s.IdleTTL > 0 && !sess.lastSeen.IsZero() {
			left = min(left, time.Until(sess.lastSeen.Add(s.IdleTTL)))
		}
		if left < 0 {
			s.removeLocked(sid)
			s.mu.Unlock()
			s.deletePersisted(sid) //nolint:contextcheck // the end of a session is persisted whether or not the waiter is still there
			return
		}
		if sess.ended == nil {
			sess.ended = make(chan struct{})
		}
		ended := sess.ended
		s.mu.Unlock()

		timer := time.NewTimer(left)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-ended:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// savePersisted stores the row of the live session sess. Best-effort: a DB
// hiccup here costs only the session's survival across a restart.
func (s *SessionStore) savePersisted(sess *Session) {
	s.persistBest("save", func(ctx context.Context) error { return s.persist.SaveSession(ctx, sess) })
	// A revocation that ran since the caller saw the session live deleted a
	// row that was not there yet, and this write put it back.
	s.mu.RLock()
	_, live := s.items[sess.ID]
	s.mu.RUnlock()
	if !live {
		s.deletePersisted(sess.ID)
	}
}

// deletePersisted removes the row of the ended session sid. A row that
// cannot be deleted now is remembered for [SessionStore.RetryDeletes].
func (s *SessionStore) deletePersisted(sid string) {
	s.persistBest("delete", func(ctx context.Context) error {
		err := s.persist.DeleteSession(ctx, sid)
		s.mu.Lock()
		defer s.mu.Unlock()
		if err == nil {
			delete(s.undeleted, sid)
			return nil
		}
		if s.undeleted == nil {
			s.undeleted = make(map[string]struct{})
		}
		s.undeleted[sid] = struct{}{}
		return err
	})
}

// RetryDeletes tries again to delete the rows of ended sessions that an
// earlier attempt left behind. It runs with every sweep and once more when
// the daemon stops.
func (s *SessionStore) RetryDeletes() {
	s.mu.RLock()
	ids := make([]string, 0, len(s.undeleted))
	for sid := range s.undeleted {
		ids = append(ids, sid)
	}
	s.mu.RUnlock()
	for _, sid := range ids {
		s.deletePersisted(sid)
	}
}

// RevokeBySubject removes every session of the local account subject and
// returns the number evicted. It is the invalidation hook for credential
// changes: a password change, role change, or account deletion must not
// leave a stolen or stale session usable for the remainder of its TTL.
// Sessions of federated principals are left alone — see [Scheme.Federated].
// No-op for an empty subject.
func (s *SessionStore) RevokeBySubject(subject string) int {
	return s.RevokeBySubjectExcept(subject, "")
}

// RevokeFederated removes every session of the principal that scheme's
// provider knows as subject and returns the number evicted. A logout needs
// it: the principal ends their own sessions, and those of a local account
// that happens to carry the same name stay.
//
// The subject is compared exactly. The provider owns it, and two of its
// principals may differ in case only; a second provider may use the same
// name for somebody else, hence the scheme. No-op for an empty subject and
// for a local scheme.
func (s *SessionStore) RevokeFederated(scheme Scheme, subject string) int {
	if subject == "" || !scheme.Federated() {
		return 0
	}
	return s.revokeMatching(func(_ string, id Identity) bool {
		return id.Scheme == scheme && id.Subject == subject
	})
}

// SessionPrincipal is somebody who is signed in, with all their sessions.
type SessionPrincipal struct {
	// Scheme is the provider that knows Subject, or [SchemeSession] for a
	// name and password checked by this daemon or by the CCU.
	Scheme  Scheme
	Subject string
	// Role is the one of the newest session.
	Role     Role
	Sessions int
	// Since is when the newest session began, Until when the last one ends.
	Since, Until time.Time
}

// Principals returns everybody who has a live session, by name. It never
// returns a session id: nobody needs it.
func (s *SessionStore) Principals() []SessionPrincipal {
	type key struct {
		scheme  Scheme
		subject string
	}
	now := time.Now()
	found := make(map[key]*SessionPrincipal)
	s.mu.RLock()
	for _, sess := range s.items {
		idle := s.IdleTTL > 0 && !sess.lastSeen.IsZero() && now.Sub(sess.lastSeen) > s.IdleTTL
		if now.After(sess.Expires) || idle {
			continue
		}
		k := key{sess.Identity.Scheme, sess.Identity.Subject}
		if !k.scheme.Federated() {
			k = key{SchemeSession, CanonicalSubject(k.subject)}
		}
		p := found[k]
		if p == nil {
			p = &SessionPrincipal{Scheme: k.scheme, Subject: k.subject}
			found[k] = p
		}
		p.Sessions++
		if p.Since.IsZero() || sess.Created.After(p.Since) {
			p.Since, p.Role = sess.Created, sess.Identity.Role
		}
		if sess.Expires.After(p.Until) {
			p.Until = sess.Expires
		}
	}
	s.mu.RUnlock()
	out := make([]SessionPrincipal, 0, len(found))
	for _, p := range found {
		out = append(out, *p)
	}
	slices.SortFunc(out, func(a, b SessionPrincipal) int {
		return cmp.Or(cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Scheme, b.Scheme))
	})
	return out
}

// RevokeBySubjectExcept is RevokeBySubject but preserves the session with
// id keepSID — used by a self-service password change so the caller's own
// session survives while every *other* session for that subject is killed.
func (s *SessionStore) RevokeBySubjectExcept(subject, keepSID string) int {
	subject = CanonicalSubject(subject)
	if subject == "" {
		return 0
	}
	s.mu.Lock()
	s.revocations++
	if s.revokedAt == nil {
		s.revokedAt = make(map[string]uint64)
	}
	s.revokedAt[subject] = s.revocations
	s.mu.Unlock()
	n := s.revokeMatching(func(sid string, id Identity) bool {
		// A federated principal is not the local account of the same name:
		// the external provider owns their credentials, so a local password
		// reset or account deletion has no say over their session.
		//
		// Compare canonically: a session issued before the identity
		// boundary folded the subject must still be reachable by the
		// canonical name the admin surface uses, or a credential change
		// silently evicts nothing.
		return !id.Scheme.Federated() && CanonicalSubject(id.Subject) == subject && sid != keepSID
	})
	// The write behind a credential change deletes every stored session of the
	// account; the one that is kept has to be stored again.
	s.mu.RLock()
	kept := s.items[keepSID]
	s.mu.RUnlock()
	if kept != nil {
		s.savePersisted(kept)
	}
	return n
}

// revokeMatching removes every session match selects, from memory and from
// the durable backing, and returns the number evicted.
func (s *SessionStore) revokeMatching(match func(sid string, id Identity) bool) int {
	s.mu.Lock()
	ids := make([]string, 0)
	for id, sess := range s.items {
		if match(id, sess.Identity) {
			ids = append(ids, id)
		}
	}
	for _, id := range ids {
		s.removeLocked(id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.deletePersisted(id)
	}
	return len(ids)
}

// PurgeExpired evicts expired sessions from the in-memory map and, when
// a durable backing is configured, deletes the expired rows from it,
// returning the number of rows the persistence reported deleted. It is
// safe with no persistence (memory is still swept; the count is 0).
func (s *SessionStore) PurgeExpired(ctx context.Context) (int, error) {
	now := time.Now()
	s.mu.Lock()
	for id, sess := range s.items {
		if now.After(sess.Expires) {
			s.removeLocked(id)
		}
	}
	s.mu.Unlock()
	if s.persist == nil {
		return 0, nil
	}
	s.RetryDeletes() //nolint:contextcheck // the deletes of a revocation carry no ctx by design, see persistBest
	return s.persist.DeleteExpiredSessions(ctx, now)
}

// SessionMiddleware resolves the session cookie and attaches the
// identity if a valid session is found. Like [Middleware.Resolve]
// it never emits a 401 — the downstream `Require` handles gating.
func SessionMiddleware(store *SessionStore) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A Bearer/Basic identity resolved by an earlier resolver wins: the
			// session only fills an otherwise-unauthenticated request. Mirrors
			// IngressPassthrough's precedence guard and the "a genuine Bearer
			// token always wins" contract. Without this guard a lower-role
			// session cookie riding alongside an injected admin Bearer (the
			// remote-proxy path) would silently overwrite the admin identity and
			// 403 admin/operator actions with "insufficient role".
			if _, ok := IdentityFrom(r.Context()); ok {
				next.ServeHTTP(w, r)
				return
			}
			if store != nil {
				if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
					if sess := store.Lookup(c.Value); sess != nil { //nolint:contextcheck // Lookup is ctx-free by API contract; its best-effort persist uses a background ctx
						id := sess.Identity
						// Carry the session's absolute expiry with the identity.
						// Lookup enforces it on every HTTP request, but a
						// consumer that resolves once and keeps the snapshot —
						// the WebSocket upgrade — has no second resolve to
						// enforce it at, and would otherwise hold the session's
						// role indefinitely past its TTL.
						id.ExpiresAt = sess.Expires
						if !id.Scheme.Federated() {
							// The stored scheme records the credential the
							// session was minted from; the request presented a
							// cookie. A federated session keeps its own scheme
							// so subject-keyed controls downstream can tell an
							// external principal from the local account of the
							// same name.
							id.Scheme = SchemeSession
						}
						ctx := context.WithValue(r.Context(), keyIdentity, id)
						ctx = context.WithValue(ctx, keySessionID, sess.ID)
						r = r.WithContext(ctx)
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// WriteSessionCookie sets the cookie on w. `secure` is the runtime
// flag that the daemon sets based on TLS termination — gosec's static
// analyser cannot prove the value, so the linter is suppressed.
func WriteSessionCookie(w http.ResponseWriter, sess *Session, secure bool) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure is runtime-bound; HttpOnly + SameSite=Lax already set
		Name:     SessionCookieName,
		Value:    sess.Cookie,
		Path:     "/",
		Expires:  sess.Expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie invalidates the cookie on w. The empty MaxAge<0
// cookie is written WITHOUT Secure: a browser ignores a Set-Cookie
// carrying Secure when it arrives from an insecure origin (RFC 6265bis,
// "Leave Secure Cookies Alone"), so a hard-coded Secure left the
// revoked cookie in place on every plain-HTTP deployment. From a secure
// origin a non-Secure deletion still overwrites the Secure cookie —
// name, domain and path are the cookie's identity — so one form works
// for both, and the value it carries is empty either way.
func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // deletion cookie: Secure is deliberately absent so a plain-HTTP origin can clear it (see the doc comment); the value is empty
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func randomID() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}
