// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package auth

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Scheme identifies how a request authenticated.
type Scheme string

// Scheme values.
const (
	SchemeBasic   Scheme = "basic"
	SchemeBearer  Scheme = "bearer"
	SchemeSession Scheme = "session" // session-cookie auth, set by the local login flow
	SchemeOIDC    Scheme = "oidc"    // session-cookie auth for a principal an external provider vouched for
	SchemeIngress Scheme = "ingress" // HA Ingress auth passthrough (ADR 0044)
	// SchemeOcculite is a box-shell session accepted over the lite ingress,
	// after live verification of the session against the box (ADR 0079).
	SchemeOcculite Scheme = "occulite"
	// SchemeOcculiteToken is a box API token the lite gate accepted as
	// `Authorization: Bearer` for this add-on, after live verification of the
	// token and its scope against the box (ADR 0080).
	SchemeOcculiteToken Scheme = "occulite-token" //nolint:gosec // a scheme NAME, not a credential
)

// Token reports whether the scheme names an API token: a credential handed to
// a program, as opposed to somebody signing in.
func (s Scheme) Token() bool {
	return s == SchemeBearer || s == SchemeOcculiteToken
}

// Federated reports whether the scheme identifies a principal an external
// identity provider vouched for rather than one the daemon's own user store
// owns. Subject-keyed controls over local accounts must not reach a
// federated principal: an external login name that folds to the same string
// as a local account belongs to a different person, and the daemon holds no
// authority over their credentials. A box-shell session is federated in
// exactly this sense: the box vouches for its user, and for its tokens. So is
// an HA Ingress request: Home Assistant vouches for it, and its fixed subject
// ("ha-ingress") may equally be the name of a local account.
func (s Scheme) Federated() bool {
	return s == SchemeOIDC || s == SchemeIngress || s == SchemeOcculite || s == SchemeOcculiteToken
}

// BoxVouched reports whether the identity stands only as long as the local
// openccu-lite box keeps vouching for the credential behind it — a box-shell
// session or a box API token. Such an identity carries no expiry of its own,
// so a long-lived connection must ask the box again.
func (s Scheme) BoxVouched() bool { return s == SchemeOcculite || s == SchemeOcculiteToken }

// Personal reports whether a person logged in for this session or request,
// as opposed to a credential that is stored in a program or a device and
// works for whoever operates it. It lists what counts, so a scheme it does
// not name, an unknown one and a missing login do not.
func (s Scheme) Personal() bool {
	switch s {
	case SchemeBasic, SchemeSession, SchemeOIDC, SchemeIngress, SchemeOcculite:
		return true
	case SchemeBearer, SchemeOcculiteToken:
		return false
	default:
		return false
	}
}

// Role is the coarse-grained permission level.
type Role string

// Role values. Ordered weakly: Admin ⊇ Operator ⊇ Viewer.
const (
	RoleViewer   Role = "viewer"
	RoleOperator Role = "operator"
	RoleAdmin    Role = "admin"
)

// Identity is the principal the middleware attaches to the request
// context.
type Identity struct {
	Subject string
	Scheme  Scheme
	Role    Role
	TokenID string // set when Scheme == bearer
	// ExpiresAt is the instant the credential behind this identity stops
	// being accepted; the zero value means "no server-side expiry".
	//
	// A request-scoped consumer never needs it — every HTTP request
	// re-resolves its credential, and a resolver only returns an identity
	// for a credential that is still valid. It exists for the consumers
	// that resolve once and then keep the snapshot: a WebSocket captures
	// the identity at the upgrade and gates every later command on it, so
	// without a deadline travelling along an expired session or an expired
	// bearer token would keep full command authority for as long as the
	// connection lives.
	ExpiresAt time.Time
}

// Expired reports whether the credential behind i had already stopped
// being valid at now. An identity without a deadline never expires.
func (i Identity) Expired(now time.Time) bool {
	return !i.ExpiresAt.IsZero() && !now.Before(i.ExpiresAt)
}

// CanonicalSubject folds a subject to the single spelling every store
// and every lookup agrees on: trimmed and lower-cased. Local user
// records are keyed on it, so an [Identity] must carry it rather than
// the casing a caller happened to type — otherwise a session, a bearer
// token or an audit note issued for "Markus" is invisible to the
// revocation that a credential change for "markus" triggers.
func CanonicalSubject(subject string) string {
	return strings.TrimSpace(strings.ToLower(subject))
}

// ErrUnauthenticated marks a request that could not be resolved to
// any identity. Require emits `401 Unauthorized`.
var ErrUnauthenticated = errors.New("auth: unauthenticated")

// ErrForbidden marks a resolved identity that is missing the role.
var ErrForbidden = errors.New("auth: forbidden")

// UserStore validates (user, password) pairs for Basic auth.
type UserStore interface {
	AuthenticateBasic(ctx context.Context, username, password string) (Identity, error)
}

// TokenStore resolves a Bearer token to an identity.
type TokenStore interface {
	AuthenticateToken(ctx context.Context, token string) (Identity, error)
}

// tokenEntry is the map value inside [MemoryTokenStore]. Only the
// short display fingerprint and the full digest (never the raw token)
// are retained after Put so a heap or memory dump cannot reveal active
// bearer secrets. AuthenticateToken looks up by the map key (tokenID
// hash) in O(1) and then verifies the full digest.
type tokenEntry struct {
	fingerprint string // first 16 hex chars of sha256 (same as the token id), for display only
	// digest is the FULL SHA-256 of the token. The map key is a 64-bit
	// prefix of it, which is a lookup index and not a credential: it is
	// published as the token `id` by the management API and written into
	// audit notes, so authorising on a bare map hit would let anyone who
	// reads an id brute-force a colliding string and present it as the
	// bearer token. The durable sibling store compares the full hash too.
	digest   [sha256.Size]byte
	identity Identity
}

// MemoryTokenStore is a pragmatic in-memory token store used by
// tests and the MVP bootstrap. The map is keyed on tokenID(token) so
// AuthenticateToken is O(1). Access is safe for concurrent use via
// the embedded RWMutex.
type MemoryTokenStore struct {
	mu sync.RWMutex
	// Entries are held by pointer: they are replaced wholesale by Put and
	// never mutated in place, so sharing them under the mutex is safe and the
	// read paths do not copy a fixed-size digest per lookup.
	tokens map[string]*tokenEntry // key: tokenID(rawToken)
}

// NewMemoryTokenStore constructs a store pre-populated with tokens.
// The raw token values are hashed immediately; only the display
// fingerprint is retained in memory.
func NewMemoryTokenStore(tokens map[string]Identity) *MemoryTokenStore {
	cp := make(map[string]*tokenEntry, len(tokens))
	for raw, id := range tokens {
		id.Subject = CanonicalSubject(id.Subject)
		cp[tokenID(raw)] = &tokenEntry{
			fingerprint: tokenFingerprint(raw),
			digest:      sha256.Sum256([]byte(raw)),
			identity:    id,
		}
	}
	return &MemoryTokenStore{tokens: cp}
}

// AuthenticateToken resolves token to an identity in O(1) by hashing
// the incoming value and performing a direct map lookup. Wrong tokens
// produce no match and return ErrUnauthenticated.
func (s *MemoryTokenStore) AuthenticateToken(_ context.Context, token string) (Identity, error) {
	if token == "" {
		return Identity{}, ErrUnauthenticated
	}
	// The map is keyed on tokenID(token) — a 64-bit prefix of the SHA-256,
	// which doubles as the publicly visible token id. The map hit therefore
	// only selects a candidate; the full digest is what authorises, compared
	// in constant time so a mismatch cannot be timed byte by byte.
	digest := sha256.Sum256([]byte(token))
	id := hex.EncodeToString(digest[:tokenIDBytes])
	s.mu.RLock()
	entry, ok := s.tokens[id]
	s.mu.RUnlock()
	if !ok {
		return Identity{}, ErrUnauthenticated
	}
	if subtle.ConstantTimeCompare(entry.digest[:], digest[:]) != 1 {
		return Identity{}, ErrUnauthenticated
	}
	out := entry.identity
	out.Scheme = SchemeBearer
	// Stamp the credential's own id, the same value the management API
	// publishes and `DELETE /auth/tokens/{id}` addresses. Without it every
	// identity this store issues carries an empty TokenID, and the
	// per-credential teardown that closes a revoked token's WebSocket
	// connections matches nothing — a revoked token keeps its command plane.
	out.TokenID = id
	return out, nil
}

// TokenSummary describes one entry returned by [MemoryTokenStore.List].
// The token value itself is never exposed — callers see an [ID] for
// programmatic operations (delete) and a display [Fingerprint]
// (the first 16 hex chars of the token's SHA-256, equal to [ID]) plus the bound subject and role so they can
// audit the configured token set without leaking secrets.
type TokenSummary struct {
	// ID is a stable hex identifier derived from the SHA-256 of the
	// token. Used as the path segment in `DELETE /auth/tokens/{id}`.
	ID          string
	Fingerprint string
	Subject     string
	Role        Role
}

// tokenIDBytes is how much of the SHA-256 the public token id carries.
const tokenIDBytes = 8

// tokenID returns the stable identifier for a token — first 16 hex
// chars of the SHA-256. Long enough to avoid collisions in any
// realistic token set, short enough to fit cleanly in URLs and audit
// logs. Never returned to clients alongside the raw token in the
// same response (clients keep the token; the ID is for management).
//
// It is an index, not a credential: [MemoryTokenStore.AuthenticateToken]
// verifies the full digest after the lookup.
func tokenID(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:tokenIDBytes])
}

// tokenFingerprint derives a short human-readable display value from
// a raw token. It returns [tokenID] (the first 16 hex chars of the
// SHA-256) so the fingerprint never leaks token content and is
// stable across daemon restarts.
func tokenFingerprint(token string) string {
	return tokenID(token)
}

// List returns every registered token with the actual secret elided.
// Sorted by subject for stable rendering.
func (s *MemoryTokenStore) List() []TokenSummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TokenSummary, 0, len(s.tokens))
	for id, entry := range s.tokens {
		out = append(out, TokenSummary{ID: id, Fingerprint: entry.fingerprint, Subject: entry.identity.Subject, Role: entry.identity.Role})
	}
	slices.SortFunc(out, func(a, b TokenSummary) int { return cmp.Compare(a.Subject, b.Subject) })
	return out
}

// Put registers token under the supplied identity. Replaces any
// existing binding for the same token. Returns the stable
// [TokenSummary.ID] so the caller can issue subsequent
// management requests (e.g. delete) without learning the secret
// back from the daemon.
//
// The raw token is hashed immediately; only the short display
// fingerprint is retained so a heap dump cannot reveal active secrets.
//
// The subject is folded to its canonical spelling before it is stored:
// a token bound to "Bob" would be invisible to every subject-keyed
// operation — the purge behind an account deletion above all — that
// addresses the account as "bob".
func (s *MemoryTokenStore) Put(token string, id Identity) string {
	id.Subject = CanonicalSubject(id.Subject)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tokens == nil {
		s.tokens = make(map[string]*tokenEntry)
	}
	tid := tokenID(token)
	s.tokens[tid] = &tokenEntry{
		fingerprint: tokenFingerprint(token),
		digest:      sha256.Sum256([]byte(token)),
		identity:    id,
	}
	return tid
}

// DeleteBySubject removes every token bound to subject and returns the
// number removed. It is the in-memory half of the purge an account
// deletion triggers: a token this store still resolves keeps
// authenticating requests for a user who no longer exists, because the
// bearer chain falls back to it when the durable store misses.
func (s *MemoryTokenStore) DeleteBySubject(_ context.Context, subject string) (int, error) {
	subject = CanonicalSubject(subject)
	if s == nil || subject == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for id, entry := range s.tokens {
		if CanonicalSubject(entry.identity.Subject) == subject {
			delete(s.tokens, id)
			n++
		}
	}
	return n, nil
}

// DeleteByID removes the token whose [TokenSummary.ID] matches id.
// Returns true when a token was removed, false when no token with
// that ID was registered. O(1) because the map is keyed on tokenID.
func (s *MemoryTokenStore) DeleteByID(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tokens[id]; !ok {
		return false
	}
	delete(s.tokens, id)
	return true
}

// MemoryUserStore is the matching MVP UserStore.
type MemoryUserStore struct {
	users map[string]userRecord
	// verified short-circuits the repeat password verification of a
	// credential this store has already checked. See [VerifiedBasicCache]
	// for why that is safe; a nil cache simply verifies every time.
	verified *VerifiedBasicCache
	gate     *PasswordGate
}

type userRecord struct {
	password string
	role     Role
}

// NewMemoryUserStore constructs a user store.
func NewMemoryUserStore() *MemoryUserStore {
	return &MemoryUserStore{users: make(map[string]userRecord), verified: NewVerifiedBasicCache(), gate: NewPasswordGate()}
}

// Put stores or replaces a user under its canonical subject.
func (s *MemoryUserStore) Put(username, password string, role Role) {
	s.users[CanonicalSubject(username)] = userRecord{password: password, role: role}
}

// Has reports whether username is registered, and its canonical spelling.
func (s *MemoryUserStore) Has(username string) (subject string, ok bool) {
	subject = CanonicalSubject(username)
	_, ok = s.users[subject]
	return subject, ok
}

// ProductionBcryptCost is the work factor every password hash the shipped
// daemon writes is generated at, here and in the persistent SQLite user store
// (internal/store/sqlite/users.go), so hash strength is uniform across the
// in-memory and persistent stores.
const ProductionBcryptCost = 12

// testBcryptCost is the work factor used when the process is a `go test`
// binary. See [BcryptCost] for why that distinction exists and what it is
// safe to weaken.
const testBcryptCost = bcrypt.MinCost

// BcryptCost returns the work factor for a newly generated password hash:
// [ProductionBcryptCost] in the shipped daemon, [testBcryptCost] under
// `go test`.
//
// Cost 12 is a deliberate ~0.25 s per hash on server hardware — that is the
// entire point of the parameter, and production must keep paying it. Under
// the race detector it is far worse: a single cost-12 GenerateFromPassword
// measured 17 s on a loaded 4-core box, against 53 ms at cost 4. Roughly 120
// tests in cmd/openccu-loom boot the real composition root and seed a user,
// so the suite was spending the bulk of its wall-clock proving, over and over,
// that bcrypt is slow.
//
// What the lower cost does NOT weaken: bcrypt's cost is encoded in the hash
// string, so CompareHashAndPassword re-derives it per hash and every
// authentication test still exercises the identical verify path, the identical
// hash format, and the identical success/failure semantics. What it changes is
// only how much CPU an attacker would need to brute-force a hash that exists
// for a few milliseconds inside a test binary.
//
// The gate is [testing.Testing], not a settable variable or an environment
// variable, precisely so no deployment can reach the weaker value: it is false
// in any binary that is not a test binary, and there is no code path that
// lowers the cost in the daemon. TestProductionBcryptCostIsUnchanged pins the
// production number so this indirection cannot be used to quietly weaken it.
func BcryptCost() int {
	if testing.Testing() {
		return testBcryptCost
	}
	return ProductionBcryptCost
}

// dummyBcryptHashes holds a pre-generated bcrypt hash per work factor, used on
// the unknown-username path in [MemoryUserStore.AuthenticateBasic] to equalise
// response time between "no such user" and "wrong password". Without a dummy
// compare, response time leaks user existence.
//
// There is one entry per cost because the equalisation is only meaningful when
// the dummy compare costs the same as the real one, and a compare's cost comes
// from the hash it is handed — a cost-12 dummy next to cost-4 records would
// both invert the timing signal and reintroduce the cost this indirection
// exists to avoid. Neither hash is ever a valid credential: the call always
// returns ErrUnauthenticated.
var dummyBcryptHashes = map[int][]byte{
	ProductionBcryptCost: []byte("$2a$12$w3j05DkTLbO8bN3FgkOfxuNFDLEzElC42sZuPYO0eACSU6dKRLyFG"),
	testBcryptCost:       []byte("$2a$04$l56Hi8sG8C4SbAPTZORHYeaVz897SRxcoenZ32.x.bMUwOByyho5G"),
}

// DummyBcryptHash returns the timing-equalisation hash matching the active
// [BcryptCost]. Exported because the persistent user store needs the same
// hash for the same reason, and two copies would be two things to keep in step.
func DummyBcryptHash() []byte {
	return dummyBcryptHashes[BcryptCost()]
}

// looksLikeBcryptHash reports whether s is a bcrypt hash string — a 60-byte
// value with a $2a$/$2b$/$2y$ prefix. Used to decide whether a stored record
// is already hashed (verify with bcrypt) or a legacy plaintext value (verify
// with a constant-time equality check), and to keep HashPassword idempotent.
func looksLikeBcryptHash(s string) bool {
	return len(s) == 60 &&
		(strings.HasPrefix(s, "$2a$") || strings.HasPrefix(s, "$2b$") || strings.HasPrefix(s, "$2y$"))
}

// IsPasswordHash reports whether s already is a password hash rather than a
// password, which is what [HashPassword] passes through unchanged.
func IsPasswordHash(s string) bool { return looksLikeBcryptHash(s) }

// HashPassword returns a bcrypt hash of password. A value that is already a
// bcrypt hash is returned unchanged, so operators may seed pre-hashed
// credentials. Call this when seeding the in-memory [MemoryUserStore] (the
// YAML `auth.users` map) so a plaintext password is never held at rest.
func HashPassword(password string) (string, error) {
	if looksLikeBcryptHash(password) {
		return password, nil
	}
	h, err := bcrypt.GenerateFromPassword([]byte(password), BcryptCost())
	if err != nil {
		return "", err
	}
	return string(h), nil
}

// AuthenticateBasic checks credentials in constant time. Records stored as a
// bcrypt hash are verified with bcrypt.CompareHashAndPassword; legacy plaintext
// records (test fixtures, or a value seeded before [HashPassword] wiring) fall
// back to a constant-time equality check. Both comparison paths are timing-safe.
//
// When the username is not registered a dummy bcrypt compare is performed
// against [DummyBcryptHash] so the response time is indistinguishable from
// the wrong-password path, preventing user-enumeration via timing analysis.
func (s *MemoryUserStore) AuthenticateBasic(ctx context.Context, username, password string) (Identity, error) {
	subject := CanonicalSubject(username)
	rec, ok := s.users[subject]
	if !ok {
		// Consume roughly the same wall-clock as a real bcrypt verify so
		// an attacker cannot distinguish "no such user" from "wrong password"
		// by measuring response latency.
		_, _ = s.gate.Compare(ctx, string(DummyBcryptHash()), password)
		return Identity{}, ErrUnauthenticated
	}
	if looksLikeBcryptHash(rec.password) {
		var gateErr error
		ok := s.verified.Verify(subject, rec.password, password, func() bool {
			var match bool
			match, gateErr = s.gate.Compare(ctx, rec.password, password)
			return match
		})
		if gateErr != nil {
			return Identity{}, gateErr
		}
		if !ok {
			return Identity{}, ErrUnauthenticated
		}
	} else if subtle.ConstantTimeCompare([]byte(rec.password), []byte(password)) != 1 {
		return Identity{}, ErrUnauthenticated
	}
	// Report the canonical subject, not the caller's spelling: it is what
	// the record is keyed on and what every later lookup compares against.
	return Identity{Subject: subject, Scheme: SchemeBasic, Role: rec.role}, nil
}

// UserSummary is one entry of [MemoryUserStore.List]. Passwords are
// never exposed; the caller renders the username + role.
type UserSummary struct {
	Username string
	Role     Role
}

// List returns every registered user sorted by username.
func (s *MemoryUserStore) List() []UserSummary {
	out := make([]UserSummary, 0, len(s.users))
	for u, r := range s.users {
		out = append(out, UserSummary{Username: u, Role: r.role})
	}
	slices.SortFunc(out, func(a, b UserSummary) int { return cmp.Compare(a.Username, b.Username) })
	return out
}

// HasRole reports whether i is allowed to act as want. Admin covers
// everything; Operator covers Viewer; Viewer is its own level.
func (i Identity) HasRole(want Role) bool {
	switch i.Role {
	case RoleAdmin:
		return true
	case RoleOperator:
		return want == RoleOperator || want == RoleViewer
	case RoleViewer:
		return want == RoleViewer
	}
	return false
}
