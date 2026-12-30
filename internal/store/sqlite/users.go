// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// UserStore is the SQLite-backed [auth.UserStore]. Replaces the
// in-memory + YAML bootstrap path on production daemons; tests can
// keep using [auth.MemoryUserStore].
//
// Passwords are persisted as bcrypt hashes (cost 12). The plaintext
// is only ever in transit during [UserStore.Put] / authentication.
type UserStore struct {
	db *sql.DB
	// verified short-circuits the repeat password verification of a
	// credential this store has already checked — see
	// [auth.VerifiedBasicCache] for why that is safe. A nil cache verifies
	// every time.
	verified *auth.VerifiedBasicCache
	// gate bounds how many passwords are checked at the same time.
	gate *auth.PasswordGate
}

// NewUserStore returns a store backed by db.
func NewUserStore(db *sql.DB) *UserStore {
	return &UserStore{db: db, verified: auth.NewVerifiedBasicCache(), gate: auth.NewPasswordGate()}
}

// Compile-time assertion.
var _ auth.UserStore = (*UserStore)(nil)

// ErrUserNotFound is returned when a lookup misses.
var ErrUserNotFound = errors.New("sqlite: user not found")

// ErrLastAdmin is returned when a Delete or role-change would leave
// the table with zero admins. Callers translate this into a 409.
var ErrLastAdmin = errors.New("sqlite: refusing to remove the last admin")

// ErrUserExists is returned by [UserStore.Create] when the name is taken.
var ErrUserExists = errors.New("sqlite: user already exists")

// ErrPasswordChanged is returned by [UserStore.ChangePassword] when the
// account was given another password, or deleted, after the current one was
// verified.
var ErrPasswordChanged = errors.New("sqlite: password changed meanwhile")

// ErrPasswordIsHash is returned when a new password is itself a password
// hash. [UserStore.AuthenticateBasic] never accepts one, so it would lock the
// account out.
var ErrPasswordIsHash = errors.New("sqlite: password must not be a password hash")

// minPasswordLength is the shortest password an account can be given, in
// bytes. Passwords stored before keep working.
const minPasswordLength = 8

// maxPasswordLength is the longest password bcrypt can hash, in bytes.
const maxPasswordLength = 72

// ErrPasswordLength is returned when a new password is too short or too long.
var ErrPasswordLength = fmt.Errorf("sqlite: password must have %d to %d bytes", minPasswordLength, maxPasswordLength)

// CheckNewPassword reports why password cannot be given to an account, nil
// when it can.
func CheckNewPassword(password string) error {
	switch {
	case password == "":
		return errors.New("sqlite: password required")
	case auth.IsPasswordHash(password):
		return ErrPasswordIsHash
	case len(password) < minPasswordLength, len(password) > maxPasswordLength:
		return ErrPasswordLength
	}
	return nil
}

// hashNewPassword turns a password somebody chose into the value to store.
func hashNewPassword(password string) (string, error) {
	if err := CheckNewPassword(password); err != nil {
		return "", err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return "", fmt.Errorf("sqlite: bcrypt: %w", err)
	}
	return hash, nil
}

// Password hashes are generated at [auth.BcryptCost] — the same work factor
// the in-memory store uses, so a credential keeps its strength when it moves
// between the two.

// Put creates or replaces a user. Empty username / password are
// rejected so the table cannot accumulate sentinel rows. Returns
// [ErrLastAdmin] when the write would demote the only remaining admin —
// the same lockout the [UserStore.Delete] guard prevents, reached by
// changing a role instead of removing a row.
func (s *UserStore) Put(ctx context.Context, subject, password string, role auth.Role) error {
	subject = auth.CanonicalSubject(subject)
	if subject == "" {
		return errors.New("sqlite: user subject required")
	}
	hash, err := hashNewPassword(password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: users upsert: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The count and the write share one transaction so two concurrent
	// demotions cannot each observe a second admin that the other removes.
	// The role is read by a write, for the reason given in [UserStore.Update].
	if role != auth.RoleAdmin {
		var current string
		err = tx.QueryRowContext(ctx,
			`UPDATE users SET updated_at = updated_at WHERE subject = ? RETURNING role`, subject).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("sqlite: users upsert: select: %w", err)
		}
		if current == string(auth.RoleAdmin) {
			var adminCount int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM users WHERE role = ?`, string(auth.RoleAdmin)).Scan(&adminCount); err != nil {
				return fmt.Errorf("sqlite: users upsert: admin count: %w", err)
			}
			if adminCount <= 1 {
				return ErrLastAdmin
			}
		}
	}

	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO users (subject, password_hash, role, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(subject) DO UPDATE SET password_hash=excluded.password_hash,
		     role=excluded.role, updated_at=excluded.updated_at`,
		subject, hash, string(role), now, now)
	if err != nil {
		return fmt.Errorf("sqlite: users upsert: %w", err)
	}
	if err := deleteAccountSessions(ctx, tx, subject); err != nil {
		return err
	}
	return tx.Commit()
}

// Create stores a new user and leaves an existing one alone: it returns
// [ErrUserExists] when the name has a row, also one that was written since
// the caller last looked.
func (s *UserStore) Create(ctx context.Context, subject, password string, role auth.Role) error {
	subject = auth.CanonicalSubject(subject)
	if subject == "" {
		return errors.New("sqlite: user subject required")
	}
	hash, err := hashNewPassword(password)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (subject, password_hash, role, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?) ON CONFLICT(subject) DO NOTHING`,
		subject, hash, string(role), now, now)
	if err != nil {
		return fmt.Errorf("sqlite: users create: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("sqlite: users create: rows affected: %w", err)
	} else if n == 0 {
		return ErrUserExists
	}
	return nil
}

// UserChange names what [UserStore.Update] changes. An empty field leaves
// that half of the account as it is.
type UserChange struct {
	Password string
	Role     auth.Role
}

// Update changes the password, the role or both of an existing user and
// returns the role the account had before. It never creates one: an account
// deleted since the caller looked stays deleted, and a half the change does
// not name keeps what is stored now rather than what the caller read then.
//
// Returns [ErrUserNotFound] when the subject has no row and [ErrLastAdmin]
// when the change would leave the table with zero admins — the same lockout
// guard [UserStore.Put] and [UserStore.Delete] apply, and for the same
// reason it lives inside the transaction: two concurrent demotions must not
// each observe the admin the other is removing.
func (s *UserStore) Update(ctx context.Context, subject string, change UserChange) (before auth.Role, err error) {
	subject = auth.CanonicalSubject(subject)
	if subject == "" {
		return "", errors.New("sqlite: user subject required")
	}
	if change.Password == "" && change.Role == "" {
		return "", errors.New("sqlite: user update names neither password nor role")
	}
	var hash string
	if change.Password != "" {
		if hash, err = hashNewPassword(change.Password); err != nil {
			return "", err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("sqlite: users update: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The write comes first. It takes the write lock, so what is read after
	// it is current; a transaction that starts by reading fails instead when
	// somebody else commits before it writes.
	res, err := tx.ExecContext(ctx, `UPDATE users SET updated_at = ? WHERE subject = ?`, time.Now().UTC(), subject)
	if err != nil {
		return "", fmt.Errorf("sqlite: users update: exec: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return "", fmt.Errorf("sqlite: users update: rows affected: %w", err)
	} else if n == 0 {
		return "", ErrUserNotFound
	}
	var role, stored string
	if err := tx.QueryRowContext(ctx, `SELECT role, password_hash FROM users WHERE subject = ?`, subject).Scan(&role, &stored); err != nil {
		return "", fmt.Errorf("sqlite: users update: select: %w", err)
	}
	before = auth.Role(role)
	if change.Role == "" {
		change.Role = before
	}
	if hash == "" {
		hash = stored
	}
	if before == auth.RoleAdmin && change.Role != auth.RoleAdmin {
		var adminCount int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM users WHERE role = ?`, string(auth.RoleAdmin)).Scan(&adminCount); err != nil {
			return "", fmt.Errorf("sqlite: users update: admin count: %w", err)
		}
		if adminCount <= 1 {
			return "", ErrLastAdmin
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, role = ? WHERE subject = ?`,
		hash, string(change.Role), subject); err != nil {
		return "", fmt.Errorf("sqlite: users update: exec: %w", err)
	}
	if err := deleteAccountSessions(ctx, tx, subject); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("sqlite: users update: commit: %w", err)
	}
	return before, nil
}

// ChangePassword replaces the password of an account by somebody who knows
// the current one. The role is not touched.
//
// It writes only while the hash the current password was verified against is
// still the stored one, and returns [ErrPasswordChanged] otherwise. Without
// that, a change overtaken by an admin would bring a deleted account back or
// overwrite the password the admin has just set. A wrong current password
// and an unknown account both answer [auth.ErrUnauthenticated].
func (s *UserStore) ChangePassword(ctx context.Context, subject, current, next string) error {
	id, verified, err := s.verify(ctx, subject, current)
	if err != nil {
		return err
	}
	hash, err := hashNewPassword(next)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: users change password: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = ?, updated_at = ? WHERE subject = ? AND password_hash = ?`,
		hash, time.Now().UTC(), id.Subject, verified)
	if err != nil {
		return fmt.Errorf("sqlite: users change password: exec: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("sqlite: users change password: rows affected: %w", err)
	} else if n == 0 {
		return ErrPasswordChanged
	}
	if err := deleteAccountSessions(ctx, tx, id.Subject); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: users change password: commit: %w", err)
	}
	return nil
}

// Delete removes a user. Refuses to remove the last admin so the
// daemon never locks itself out.
func (s *UserStore) Delete(ctx context.Context, subject string) error {
	subject = auth.CanonicalSubject(subject)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: users delete: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// The write comes first, as in [UserStore.Update].
	var role string
	err = tx.QueryRowContext(ctx, `DELETE FROM users WHERE subject = ? RETURNING role`, subject).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("sqlite: users delete: exec: %w", err)
	}
	if role == string(auth.RoleAdmin) {
		var left int
		err = tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM users WHERE role = ?`, string(auth.RoleAdmin)).Scan(&left)
		if err != nil {
			return fmt.Errorf("sqlite: users delete: admin count: %w", err)
		}
		if left == 0 {
			return ErrLastAdmin
		}
	}
	if err := deleteAccountSessions(ctx, tx, subject); err != nil {
		return err
	}
	return tx.Commit()
}

// deleteAccountSessions drops the stored sessions of the local account
// subject inside the transaction that changes the account, so the two commit
// together. The session store ends the live ones and deletes their rows as
// well, but best-effort: a delete that failed there would bring the old
// identity back with the next boot.
//
// The sessions of a federated principal of the same name stay, as in
// [auth.SessionStore.RevokeBySubject].
func deleteAccountSessions(ctx context.Context, tx *sql.Tx, subject string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, subject, scheme FROM auth_sessions`)
	if err != nil {
		return fmt.Errorf("sqlite: users sessions: select: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id, owner, scheme string
		if err := rows.Scan(&id, &owner, &scheme); err != nil {
			_ = rows.Close()
			return fmt.Errorf("sqlite: users sessions: scan: %w", err)
		}
		if !auth.Scheme(scheme).Federated() && auth.CanonicalSubject(owner) == subject {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("sqlite: users sessions: rows: %w", err)
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM auth_sessions WHERE id = ?`, id); err != nil {
			return fmt.Errorf("sqlite: users sessions: delete: %w", err)
		}
	}
	return nil
}

// AuthenticateBasic resolves credentials. Uses bcrypt.CompareHashAndPassword
// for constant-time comparison.
func (s *UserStore) AuthenticateBasic(ctx context.Context, username, password string) (auth.Identity, error) {
	id, _, err := s.verify(ctx, username, password)
	if err != nil {
		return auth.Identity{}, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE users SET last_seen_at = ? WHERE subject = ?`, time.Now().UTC(), id.Subject)
	return id, nil
}

// verify checks the credentials and returns the account they belong to,
// together with the stored hash they were checked against.
//
// A password that is itself a password hash is refused whatever the row
// says. The config-file seed once hashed such a value a second time, and the
// row then accepted the hash text, which stands in the config file and is
// not a secret of the same rank as the password behind it. The repair of
// those rows ([UserStore.RepairHashedSeeds]) needs a writable database; this
// does not.
func (s *UserStore) verify(ctx context.Context, username, password string) (id auth.Identity, hash string, err error) {
	subject := auth.CanonicalSubject(username)
	if subject == "" || password == "" || auth.IsPasswordHash(password) {
		return auth.Identity{}, "", auth.ErrUnauthenticated
	}
	var role string
	err = s.db.QueryRowContext(ctx,
		`SELECT password_hash, role FROM users WHERE subject = ?`, subject).Scan(&hash, &role)
	if errors.Is(err, sql.ErrNoRows) {
		// Consume roughly the same wall-clock as a real bcrypt verify so an
		// attacker cannot distinguish "no such user" from "wrong password"
		// by measuring response latency (user enumeration via timing).
		// The dummy hash tracks the active cost, so this compare costs what a
		// real verify costs — see [auth.DummyBcryptHash].
		_, _ = s.gate.Compare(ctx, string(auth.DummyBcryptHash()), password)
		return auth.Identity{}, "", auth.ErrUnauthenticated
	}
	if err != nil {
		return auth.Identity{}, "", fmt.Errorf("sqlite: users authn: %w", err)
	}
	var gateErr error
	ok := s.verified.Verify(subject, hash, password, func() bool {
		var match bool
		match, gateErr = s.gate.Compare(ctx, hash, password)
		return match
	})
	if gateErr != nil {
		return auth.Identity{}, "", fmt.Errorf("sqlite: users authn: %w", gateErr)
	}
	if !ok {
		return auth.Identity{}, "", auth.ErrUnauthenticated
	}
	// Report the subject the row is keyed on, not the casing the caller
	// typed: the session, the audit trail and every revocation hook behind
	// a credential change compare against the stored spelling.
	return auth.Identity{Subject: subject, Scheme: auth.SchemeBasic, Role: auth.Role(role)}, hash, nil
}

// Has reports whether username has an account, and how its row spells it.
func (s *UserStore) Has(ctx context.Context, username string) (subject string, ok bool, err error) {
	subject = auth.CanonicalSubject(username)
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE subject = ?`, subject).Scan(&n); err != nil {
		return "", false, fmt.Errorf("sqlite: users has: %w", err)
	}
	return subject, n > 0, nil
}

// HasAdmin reports whether the table holds at least one admin.
//
// Once it does, it always will: [UserStore.Delete], [UserStore.Put] and
// [UserStore.Update] all refuse to take the last admin away. An empty
// answer therefore means that no admin was ever stored here, never that one
// was removed — the property the config-file seed rests on.
func (s *UserStore) HasAdmin(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE role = ?`, string(auth.RoleAdmin)).Scan(&n); err != nil {
		return false, fmt.Errorf("sqlite: users admin count: %w", err)
	}
	return n > 0, nil
}

// SeedAdmins stores every entry of the config file's user map (name →
// password or bcrypt hash) as an admin, provided the table holds no admin
// yet (see [UserStore.HasAdmin]). A name that already has a row is left as
// it is.
//
// The rows are written together or not at all. The first admin closes the
// config file for good, so a seed that stored one of two users and failed on
// the second would lock the second out. An entry that has no name, no
// password or cannot be hashed is skipped; the others are stored and the
// skipped ones are joined into the returned error.
func (s *UserStore) SeedAdmins(ctx context.Context, users map[string]string) error {
	if has, err := s.HasAdmin(ctx); err != nil || has {
		return err
	}
	var skipped []error
	// Hashed outside the transaction: a key derivation must not hold the
	// database.
	hashes := make(map[string]string, len(users))
	for name, password := range users {
		subject := auth.CanonicalSubject(name)
		if subject == "" || password == "" {
			skipped = append(skipped, fmt.Errorf("sqlite: users seed: skipped %q: name and password required", name))
			continue
		}
		hash, err := auth.HashPassword(password)
		if err != nil {
			skipped = append(skipped, fmt.Errorf("sqlite: users seed: skipped %q: %w", name, err))
			continue
		}
		hashes[subject] = hash
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return errors.Join(append(skipped, fmt.Errorf("sqlite: users seed: begin: %w", err))...)
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	for subject, hash := range hashes {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO users (subject, password_hash, role, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?) ON CONFLICT(subject) DO NOTHING`,
			subject, hash, string(auth.RoleAdmin), now, now); err != nil {
			return errors.Join(append(skipped, fmt.Errorf("sqlite: users seed %q: %w", subject, err))...)
		}
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(append(skipped, fmt.Errorf("sqlite: users seed: commit: %w", err))...)
	}
	return errors.Join(skipped...)
}

// ConfigUserState says what became of a user of the config file.
type ConfigUserState int

// The states [UserStore.ConfigUserState] distinguishes.
const (
	// ConfigUserMissing: no account of that name is stored.
	ConfigUserMissing ConfigUserState = iota
	// ConfigUserDiffers: the account has another password than the file says,
	// or another hash. Two hashes of one password differ as well, so for an
	// entry given as a hash this does not say that the password is wrong.
	ConfigUserDiffers
	// ConfigUserMatches: the file's password is the account's.
	ConfigUserMatches
)

// ConfigUserState compares a user of the config file (name, password or
// bcrypt hash) with the stored account. It costs one key derivation for a
// plaintext password and none for a hash, which is stored as it stands and
// can only be compared as text. It is meant for the boot, not for requests.
func (s *UserStore) ConfigUserState(ctx context.Context, name, password string) (ConfigUserState, error) {
	var stored string
	err := s.db.QueryRowContext(ctx,
		`SELECT password_hash FROM users WHERE subject = ?`, auth.CanonicalSubject(name)).Scan(&stored)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ConfigUserMissing, nil
	case err != nil:
		return ConfigUserMissing, fmt.Errorf("sqlite: users compare: %w", err)
	case auth.IsPasswordHash(password):
		if stored == password {
			return ConfigUserMatches, nil
		}
		return ConfigUserDiffers, nil
	case bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)) == nil:
		return ConfigUserMatches, nil
	}
	return ConfigUserDiffers, nil
}

// upgradeStepHashedUserSeeds names the one-time repair
// [UserStore.RepairHashedSeeds] does.
const upgradeStepHashedUserSeeds = "config_auth_hashed_users"

// RepairHashedSeeds corrects accounts the seed once stored wrongly: a
// config-file password given as a bcrypt hash was hashed a second time, so
// the row accepted the hash text and not the password. Such an account
// signed in through the in-memory copy of the config file alone.
//
// A row that verifies against the hash text is that untouched seed and gets
// the operator's hash. A password set since does not verify and is kept. It
// runs once per database, because each comparison costs a full key
// derivation.
func (s *UserStore) RepairHashedSeeds(ctx context.Context, users map[string]string) error {
	hashed := make(map[string]string, len(users))
	for name, password := range users {
		if auth.IsPasswordHash(password) {
			hashed[auth.CanonicalSubject(name)] = password
		}
	}
	if len(hashed) == 0 {
		return nil
	}
	if done, err := UpgradeStepDone(ctx, s.db, upgradeStepHashedUserSeeds); err != nil || done {
		return err
	}
	// Compared outside the transaction: a key derivation must not hold the
	// database.
	wrong := make(map[string]string, len(hashed))
	for subject := range hashed {
		var stored string
		err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE subject = ?`, subject).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return fmt.Errorf("sqlite: users repair: select: %w", err)
		}
		if bcrypt.CompareHashAndPassword([]byte(stored), []byte(hashed[subject])) == nil {
			wrong[subject] = stored
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: users repair: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := markUpgradeStep(ctx, tx, upgradeStepHashedUserSeeds); err != nil {
		return err
	}
	for subject, stored := range wrong {
		if _, err := tx.ExecContext(ctx,
			`UPDATE users SET password_hash = ? WHERE subject = ? AND password_hash = ?`,
			hashed[subject], subject, stored); err != nil {
			return fmt.Errorf("sqlite: users repair: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: users repair: commit: %w", err)
	}
	return nil
}

// UserRow is one entry from [UserStore.List].
type UserRow struct {
	Subject    string
	Role       auth.Role
	CreatedAt  time.Time
	UpdatedAt  time.Time
	LastSeenAt *time.Time
}

// List returns every user sorted by subject.
func (s *UserStore) List(ctx context.Context) ([]UserRow, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT subject, role, created_at, updated_at, last_seen_at
		 FROM users ORDER BY subject`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: users list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []UserRow
	for rows.Next() {
		var r UserRow
		var lastSeen sql.NullTime
		if err := rows.Scan(&r.Subject, &r.Role, &r.CreatedAt, &r.UpdatedAt, &lastSeen); err != nil {
			return nil, fmt.Errorf("sqlite: users list scan: %w", err)
		}
		if lastSeen.Valid {
			r.LastSeenAt = &lastSeen.Time
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Count returns the number of users in the table.
func (s *UserStore) Count(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("sqlite: users count: %w", err)
	}
	return n, nil
}
