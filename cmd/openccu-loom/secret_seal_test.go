// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	gosql "database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/secret"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/wiring"
)

const clearMQTT = `{"broker_url":"tcp://b:1883","password":"mqtt-clear"}`

// clearSecretsDB returns a database with a section and a central whose secrets
// were saved without a master key.
func clearSecretsDB(t *testing.T, dir string) *gosql.DB {
	t.Helper()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := sqlite.NewConfigSectionStore(db).Put(t.Context(), "north.mqtt", []byte(clearMQTT), "test"); err != nil {
		t.Fatal(err)
	}
	if err := sqlite.NewCentralsStore(db).Put(t.Context(), sqlite.CentralRow{Name: "ccu", Host: "h", PasswordPlain: "ccu-clear", APITokenPlain: "tok-clear"}); err != nil {
		t.Fatal(err)
	}
	return db
}

func storedText(t *testing.T, db *gosql.DB) string {
	t.Helper()
	var section, password, token string
	if err := db.QueryRowContext(t.Context(), `SELECT value_json, password_plain, api_token_plain FROM config_sections, centrals`).Scan(&section, &password, &token); err != nil {
		t.Fatal(err)
	}
	return section + "\n" + password + "\n" + token
}

// TestSealClearSecretsSealsWhatWasSavedWithoutAKey pins the start after an
// installation got its key: every stored secret is sealed once, and readable.
func TestSealClearSecretsSealsWhatWasSavedWithoutAKey(t *testing.T) {
	t.Parallel()
	db := clearSecretsDB(t, t.TempDir())
	if n, err := sealClearSecrets(t.Context(), db, &secret.Cipher{}); n != 0 || err != nil {
		t.Fatalf("without a key: %d, %v", n, err)
	}
	key, err := secret.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secret.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := sealClearSecrets(t.Context(), db, cipher); n != 3 || err != nil {
		t.Fatalf("sealed %d value(s), %v, want 3", n, err)
	}
	sealed := storedText(t, db)
	if strings.Contains(sealed, "-clear") {
		t.Errorf("a secret is still in the clear: %s", sealed)
	}
	if n, err := sealClearSecrets(t.Context(), db, cipher); n != 0 || err != nil || storedText(t, db) != sealed {
		t.Errorf("the next start changed %d value(s), %v", n, err)
	}
	centrals := sqlite.NewCentralsStore(db)
	centrals.SetCipher(cipher)
	row, err := centrals.Get(t.Context(), "ccu")
	if err != nil || row.PasswordPlain != "ccu-clear" || row.APITokenPlain != "tok-clear" {
		t.Errorf("central = %q, %q, %v", row.PasswordPlain, row.APITokenPlain, err)
	}
	section, err := configstore.TransformSectionJSON(cipher, "north.mqtt", []byte(strings.SplitN(sealed, "\n", 2)[0]), false)
	if err != nil || !strings.Contains(string(section), "mqtt-clear") {
		t.Errorf("section = %s, %v", section, err)
	}
}

// TestConfigCommandsNeverCreateAKey pins what the config commands do without a
// usable key: none creates one, a malformed one is an error, and stored values
// that are sealed under a key the shell does not have stop the command.
func TestConfigCommandsNeverCreateAKey(t *testing.T) {
	doc := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(doc, []byte(`{"sections":{"north.mqtt":`+clearMQTT+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(cfg string) (string, error) {
		var stderr bytes.Buffer
		err := runConfigCLI([]string{"import", "--config", cfg, doc}, io.Discard, &stderr)
		return stderr.String(), err
	}

	dir := t.TempDir()
	db := clearSecretsDB(t, dir)
	cfg := writeDataDirConfig(t, dir)
	said, err := run(cfg)
	if err != nil || !strings.Contains(said, "no at-rest master key") {
		t.Errorf("import without a key = %v, said %q", err, said)
	}
	if _, err := os.Stat(filepath.Join(dir, secret.KeyFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the import created a key (%v)", err)
	}

	key, err := secret.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := secret.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sealClearSecrets(t.Context(), db, cipher); err != nil {
		t.Fatal(err)
	}
	before := storedText(t, db)
	if _, err := run(cfg); !errors.Is(err, secret.ErrNoKey) {
		t.Errorf("import over sealed values without their key = %v, want ErrNoKey", err)
	}
	t.Setenv(secret.EnvKeyVar, "not a key")
	if _, err := run(cfg); err == nil {
		t.Error("import with a malformed key succeeded")
	}
	if storedText(t, db) != before {
		t.Error("a refused import changed the database")
	}
	t.Setenv(secret.EnvKeyVar, secret.EncodeKey(key))
	if _, err := run(cfg); err != nil {
		t.Errorf("import with the key: %v", err)
	}

	out := filepath.Join(t.TempDir(), "export.json")
	if err := os.WriteFile(out, nil, 0o644); err != nil { //nolint:gosec // the point of the test
		t.Fatal(err)
	}
	if err := runConfigCLI([]string{"export", "--config", cfg, "--out", out}, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	assertPrivate(t, out)
}

// TestStartSealsStoredSecrets pins the call at the daemon's start.
func TestStartSealsStoredSecrets(t *testing.T) {
	useBackupTestKey(t)
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	db := clearSecretsDB(t, cfg.DataDir)
	_, teardown := wireAuditOverlay(t.Context(), wiring.NewManifest(), cfg, slog.New(slog.DiscardHandler))
	defer teardown()
	if stored := storedText(t, db); strings.Contains(stored, "-clear") {
		t.Errorf("after the start a secret is still in the clear: %s", stored)
	}
}
