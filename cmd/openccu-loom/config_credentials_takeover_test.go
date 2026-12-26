// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// credentialsDaemon is one boot of the real daemon over a data directory
// that outlives it.
type credentialsDaemon struct {
	t    *testing.T
	addr string
}

// bootWithConfigCredentials boots the daemon as a subtest, so it is stopped
// again before the next boot opens the same data directory.
func bootWithConfigCredentials(t *testing.T, name, dataDir string, users, tokens map[string]string, use func(credentialsDaemon)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		cfg := firstRunGateConfig(t)
		cfg.DataDir = dataDir
		cfg.North.REST.Auth.Users = users
		cfg.North.REST.Auth.Tokens = tokens
		use(credentialsDaemon{t: t, addr: startDaemonForTest(t, cfg)})
	})
}

// do sends one request with the credentials set by as and returns its status.
func (d credentialsDaemon) do(method, path, body string, as func(*http.Request)) int {
	d.t.Helper()
	req, err := http.NewRequestWithContext(d.t.Context(), method, "http://"+d.addr+path, strings.NewReader(body))
	if err != nil {
		d.t.Fatalf("request %s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if as != nil {
		as(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", method, path, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

func basicAs(user, pass string) func(*http.Request) {
	return func(r *http.Request) { r.SetBasicAuth(user, pass) }
}

func bearerAs(token string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }
}

// signsIn asserts what a password gets its holder. Success is asked for with
// the Basic header and refusal at the login the web interface uses: both read
// one chain, and the per-IP limiter answers 429 after a few logins or a few
// refused headers.
func (d credentialsDaemon) signsIn(user, pass string, want bool) {
	d.t.Helper()
	if want {
		if got := d.do(http.MethodGet, "/api/v1/auth/me", "", basicAs(user, pass)); got != http.StatusOK {
			d.t.Errorf("Basic %s/%s = %d, want 200", user, pass, got)
		}
		return
	}
	body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	if got := d.do(http.MethodPost, "/api/v1/auth/login", string(body), nil); got != http.StatusUnauthorized {
		d.t.Errorf("login %s/%s = %d, want 401", user, pass, got)
	}
}

func (d credentialsDaemon) tokenWorks(token string, want bool) {
	d.t.Helper()
	status := http.StatusUnauthorized
	if want {
		status = http.StatusOK
	}
	if got := d.do(http.MethodGet, "/api/v1/auth/me", "", bearerAs(token)); got != status {
		d.t.Errorf("bearer %s = %d, want %d", token, got, status)
	}
}

func (d credentialsDaemon) must(method, path, body string, as func(*http.Request)) {
	d.t.Helper()
	if got := d.do(method, path, body, as); got != http.StatusNoContent {
		d.t.Fatalf("%s %s = %d, want 204", method, path, got)
	}
}

// TestConfigFileUsersEndWithTheirAccount boots the daemon on a config file
// with three users, changes two of the accounts over REST, and boots it
// again on the same file.
//
// The file is loaded with the admin role on every boot. Whoever was deleted,
// demoted or given a new password must not get back in with what the file
// still says, neither in the running daemon nor after the restart.
func TestConfigFileUsersEndWithTheirAccount(t *testing.T) {
	dir := t.TempDir()
	users := map[string]string{"admin": "admin-pass", "gone": "gone-pass", "changed": "old-pass"}

	check := func(d credentialsDaemon) {
		d.signsIn("admin", "admin-pass", true)
		d.signsIn("changed", "new-pass", true)
		d.signsIn("gone", "gone-pass", false)
		d.signsIn("changed", "old-pass", false)
	}
	bootWithConfigCredentials(t, "first boot", dir, users, nil, func(d credentialsDaemon) {
		for name, pass := range users {
			d.signsIn(name, pass, true)
		}
		admin := basicAs("admin", "admin-pass")
		d.must(http.MethodDelete, "/api/v1/users/gone", "", admin)
		d.must(http.MethodPatch, "/api/v1/users/changed", `{"password":"new-pass"}`, admin)
		check(d)
	})
	bootWithConfigCredentials(t, "second boot", dir, users, nil, check)
}

// TestConfigFileTokensEndWithTheirDeletion is the same for the API tokens.
// The deleted one is the only token, so the table is empty at the second
// boot, which must not read as "never taken over".
func TestConfigFileTokensEndWithTheirDeletion(t *testing.T) {
	dir := t.TempDir()
	users := map[string]string{"admin": "admin-pass"}
	tokens := map[string]string{"file-token": "admin"}

	bootWithConfigCredentials(t, "first boot", dir, users, tokens, func(d credentialsDaemon) {
		d.tokenWorks("file-token", true)
		d.must(http.MethodDelete, "/api/v1/auth/tokens/v2/"+sqlitestore.TokenFingerprint("file-token"), "",
			basicAs("admin", "admin-pass"))
		d.tokenWorks("file-token", false)
	})
	bootWithConfigCredentials(t, "second boot", dir, users, tokens, func(d credentialsDaemon) {
		d.tokenWorks("file-token", false)
	})
}

// TestConfigFileUserGivenAsHashSignsIn covers the operator who wrote a bcrypt
// hash into the config file. The seed used to hash it once more, so such a
// user signed in through the in-memory copy alone. A database seeded that way
// is repaired; a password changed since is not touched.
func TestConfigFileUserGivenAsHashSignsIn(t *testing.T) {
	dir := t.TempDir()
	hash := func(password string) string {
		t.Helper()
		h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
		if err != nil {
			t.Fatalf("hash: %v", err)
		}
		return string(h)
	}
	users := map[string]string{"admin": hash("admin-pass"), "changed": hash("old-pass")}

	db, err := sqlitestore.Open(t.Context(), sqlitestore.FileDSN(filepath.Join(dir, "openccu-loom.db")))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// The old seed hashed what the file held, a hash or not.
	storeRawHash(t, db, "admin", hash(users["admin"]))
	storeRawHash(t, db, "changed", hash("new-pass"))
	_ = db.Close()

	bootWithConfigCredentials(t, "upgraded database", dir, users, nil, func(d credentialsDaemon) {
		d.signsIn("admin", "admin-pass", true)
		d.signsIn("admin", users["admin"], false)
		d.signsIn("changed", "new-pass", true)
		d.signsIn("changed", "old-pass", false)
	})
	bootWithConfigCredentials(t, "fresh database", t.TempDir(), users, nil, func(d credentialsDaemon) {
		d.signsIn("admin", "admin-pass", true)
	})
}

// TestConfigFileUsersReachADatabaseWithoutAdmin covers the way back in: a
// database that holds accounts but no admin takes the config file's users
// over, and an account that already has one of the names keeps its own
// password and role.
func TestConfigFileUsersReachADatabaseWithoutAdmin(t *testing.T) {
	db := openMigratedTestDB(t, "users.db")
	store := sqlitestore.NewUserStore(db)
	if err := store.Put(t.Context(), "viewer", "viewer-pass", auth.RoleViewer); err != nil {
		t.Fatalf("put viewer: %v", err)
	}
	cfg := config.Default()
	cfg.North.REST.Auth.Users = map[string]string{"admin": "admin-pass", "viewer": "file-pass"}
	seedLegacyAuthFromConfig(t.Context(), store, nil, nil, cfg, discardTestLogger())

	if id, err := store.AuthenticateBasic(t.Context(), "admin", "admin-pass"); err != nil || id.Role != auth.RoleAdmin {
		t.Errorf("admin = %+v, %v; want signed in as admin", id, err)
	}
	if id, err := store.AuthenticateBasic(t.Context(), "viewer", "viewer-pass"); err != nil || id.Role != auth.RoleViewer {
		t.Errorf("viewer = %+v, %v; want signed in as viewer", id, err)
	}
}

// TestConfigFileCredentialsWorkWithoutAUsableDatabase pins the case the
// in-memory copy exists for: the takeover could not write, so the config
// file stays the way in.
func TestConfigFileCredentialsWorkWithoutAUsableDatabase(t *testing.T) {
	ctx := context.Background()
	db := openMigratedTestDB(t, "users.db")
	// One connection, or query_only would bind an arbitrary one of the pool.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA query_only = 1`); err != nil {
		t.Fatalf("query_only: %v", err)
	}
	cfg := config.Default()
	cfg.North.REST.Auth.Users = map[string]string{"admin": "admin-pass"}
	cfg.North.REST.Auth.Tokens = map[string]string{"file-token": "admin"}
	fileUsers := auth.NewMemoryUserStore()
	fileUsers.Put("admin", "admin-pass", auth.RoleAdmin)
	w := wireREST(ctx, restWiringDeps{
		cfg:        cfg,
		logger:     discardTestLogger(),
		auditDB:    db,
		sqUsers:    sqlitestore.NewUserStore(db),
		sqTokens:   sqlitestore.NewTokenStore(db),
		sqCentrals: sqlitestore.NewCentralsStore(db),
		users:      fileUsers,
		tokens:     auth.NewMemoryTokenStore(buildTokenMap(cfg)),
	})
	if _, err := w.auth.LoginUsers.AuthenticateBasic(ctx, "admin", "admin-pass"); err != nil {
		t.Errorf("config-file user: %v", err)
	}
	if _, err := w.authMw.Tokens.AuthenticateToken(ctx, "file-token"); err != nil {
		t.Errorf("config-file token: %v", err)
	}
}

// storeRawHash writes an admin row with a hash of the caller's choice.
func storeRawHash(t *testing.T, db *sql.DB, subject, hash string) {
	t.Helper()
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO users (subject, password_hash, role, created_at, updated_at)
		 VALUES (?, ?, 'admin', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, subject, hash); err != nil {
		t.Fatalf("store %s: %v", subject, err)
	}
}

// bcryptOf returns a cheap bcrypt hash of password.
func bcryptOf(t *testing.T, password string) string {
	t.Helper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	return string(h)
}

// wireRESTOver runs the REST phase of the boot over db, the way the daemon
// does after it loaded the config file into the in-memory stores.
func wireRESTOver(t *testing.T, db *sql.DB, cfg *config.Config, logger *slog.Logger) restWiring {
	t.Helper()
	fileUsers := auth.NewMemoryUserStore()
	for name, password := range cfg.North.REST.Auth.Users {
		h, err := auth.HashPassword(password)
		if err != nil {
			continue
		}
		fileUsers.Put(name, h, auth.RoleAdmin)
	}
	return wireREST(t.Context(), restWiringDeps{
		cfg: cfg, logger: logger, auditDB: db,
		sqUsers: sqlitestore.NewUserStore(db), sqTokens: sqlitestore.NewTokenStore(db),
		sqCentrals: sqlitestore.NewCentralsStore(db),
		users:      fileUsers, tokens: auth.NewMemoryTokenStore(buildTokenMap(cfg)),
	})
}

// TestBootNamesConfigCredentialsNobodyUses pins the log lines that explain a
// refused login after the takeover, on every boot, with what each of them
// needs: which user or token, why, and the way out. No password, no hash and
// no token may appear in them.
func TestBootNamesConfigCredentialsNobodyUses(t *testing.T) {
	db := openMigratedTestDB(t, "users.db")
	users, tokens := sqlitestore.NewUserStore(db), sqlitestore.NewTokenStore(db)
	for name, password := range map[string]string{"admin": "admin-pass", "edited": "old-pass", "rehashed": "same-pass"} {
		if err := users.Put(t.Context(), name, password, auth.RoleAdmin); err != nil {
			t.Fatalf("put: %v", err)
		}
	}
	keptHash := bcryptOf(t, "kept-pass")
	storeRawHash(t, db, "kept", keptHash)
	if _, err := tokens.Create(t.Context(), sqlitestore.CreateInput{Subject: "ci", Role: auth.RoleViewer}); err != nil {
		t.Fatalf("create token: %v", err)
	}
	cfg := config.Default()
	otherHash := bcryptOf(t, "other-pass")
	cfg.North.REST.Auth.Users = map[string]string{
		"Admin": "admin-pass", "late": "late-pass", "edited": "file-pass", "rehashed": otherHash, "kept": keptHash,
	}
	cfg.North.REST.Auth.Tokens = map[string]string{"late-token": "admin"}

	for boot := range 2 {
		var out bytes.Buffer
		w := wireRESTOver(t, db, cfg, slog.New(slog.NewTextHandler(&out, nil)))
		log := out.String()
		for _, want := range []string{
			`msg=auth.config_users.ignored users=[late] reason="the database holds no such user`,
			`msg=auth.config_users.ignored users="[edited rehashed]" reason="the database holds another password`,
			"section Authentication lockout",
			"msg=auth.config_tokens.ignored fingerprints=[" + sqlitestore.TokenFingerprint("late-token") + "]",
			"create a token in the web interface",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("boot %d: log lacks %q:\n%s", boot, want, log)
			}
		}
		for _, secret := range []string{"admin-pass", "late-pass", "file-pass", "old-pass", "late-token", "$2a$"} {
			if strings.Contains(log, secret) {
				t.Errorf("boot %d: log carries the secret %q:\n%s", boot, secret, log)
			}
		}
		// What the lines claim: the database decides.
		if _, err := w.auth.LoginUsers.AuthenticateBasic(t.Context(), "edited", "file-pass"); err == nil {
			t.Errorf("boot %d: the edited password signs in", boot)
		}
		if _, err := w.auth.LoginUsers.AuthenticateBasic(t.Context(), "edited", "old-pass"); err != nil {
			t.Errorf("boot %d: the stored password is refused: %v", boot, err)
		}
	}
}

// TestConfigFileSeedIsAllOrNothing fails the takeover at one of two users.
// The first stored admin closes the config file as a way in, so the other
// one must not be stored without it.
func TestConfigFileSeedIsAllOrNothing(t *testing.T) {
	db := openMigratedTestDB(t, "users.db")
	exec := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`CREATE TRIGGER refuse BEFORE INSERT ON users WHEN (SELECT COUNT(*) FROM users) = 1
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	cfg := config.Default()
	cfg.North.REST.Auth.Users = map[string]string{
		"anna": "anna-pass", "bert": "bert-pass", "long": strings.Repeat("x", 73),
	}
	check := func(when string, wantRows int) {
		t.Helper()
		var out bytes.Buffer
		w := wireRESTOver(t, db, cfg, slog.New(slog.NewTextHandler(&out, nil)))
		if n, err := sqlitestore.NewUserStore(db).Count(t.Context()); err != nil || n != wantRows {
			t.Errorf("%s: %d rows, %v; want %d", when, n, err, wantRows)
		}
		for _, name := range []string{"anna", "bert"} {
			if _, err := w.auth.LoginUsers.AuthenticateBasic(t.Context(), name, name+"-pass"); err != nil {
				t.Errorf("%s: %s cannot sign in: %v", when, name, err)
			}
		}
		if !strings.Contains(out.String(), `skipped \"long\"`) {
			t.Errorf("%s: the entry that cannot be stored is not reported:\n%s", when, out.String())
		}
		if wantRows == 0 && strings.Contains(out.String(), "auth.config_users.ignored") {
			t.Errorf("%s: users that sign in are reported as ignored:\n%s", when, out.String())
		}
	}
	check("refused", 0)
	exec(`DROP TRIGGER refuse`)
	check("stored", 2)
}

// TestHashTextIsNoPassword covers the row an old seed hashed twice, on a
// database that cannot be written, so the repair cannot run. The row accepts
// the hash text from the config file, which must not sign anybody in.
func TestHashTextIsNoPassword(t *testing.T) {
	db := openMigratedTestDB(t, "users.db")
	db.SetMaxOpenConns(1)
	fileHash := bcryptOf(t, "admin-pass")
	storeRawHash(t, db, "admin", bcryptOf(t, fileHash))
	if _, err := db.ExecContext(t.Context(), `PRAGMA query_only = 1`); err != nil {
		t.Fatalf("query_only: %v", err)
	}
	cfg := config.Default()
	cfg.North.REST.Auth.Users = map[string]string{"admin": fileHash}
	var out bytes.Buffer
	w := wireRESTOver(t, db, cfg, slog.New(slog.NewTextHandler(&out, nil)))
	if id, err := w.auth.LoginUsers.AuthenticateBasic(t.Context(), "admin", fileHash); err == nil {
		t.Errorf("the hash text signs in as %+v", id)
	}
	if !strings.Contains(out.String(), "auth.seed.user.repair") {
		t.Errorf("the failed repair is not logged:\n%s", out.String())
	}
	if strings.Contains(out.String(), fileHash) {
		t.Errorf("log carries the hash:\n%s", out.String())
	}
}
