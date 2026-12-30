// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// makeConfigDB creates a migrated SQLite DB at <dir>/openccu-loom.db
// and returns a minimal config.yaml pointing at that dir.
func makeConfigDB(t *testing.T, dir string) string {
	t.Helper()
	dbPath := filepath.Join(dir, "openccu-loom.db")
	ctx := context.Background()
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("makeConfigDB open: %v", err)
	}
	_ = db.Close()

	cfgFile := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfgFile, []byte("data_dir: "+dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgFile
}

// seedConfigDB populates a section and a central in the database at dir.
func seedConfigDB(t *testing.T, dir string) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatalf("seedConfigDB open: %v", err)
	}
	defer func() { _ = db.Close() }()

	ss := sqlite.NewConfigSectionStore(db)
	// The MQTT section carries a cfg:"secret" password alongside plain
	// settings, which is what makes it the right fixture for the redaction
	// tests: a section row is not secret or non-secret as a whole.
	if _, err := ss.Put(ctx, "north.mqtt",
		[]byte(`{"broker":"mqtt://localhost","password":"mqtt-s3cret"}`), "test"); err != nil {
		t.Fatalf("put section: %v", err)
	}

	cs := sqlite.NewCentralsStore(db)
	if err := cs.Put(ctx, sqlite.CentralRow{
		Name:          "ccu1",
		Host:          "192.168.0.1",
		Enabled:       true,
		PasswordPlain: "secret123",
		Interfaces:    nil,
	}); err != nil {
		t.Fatalf("put central: %v", err)
	}

	us := sqlite.NewUserStore(db)
	if err := us.Put(ctx, "admin", "password", auth.RoleAdmin); err != nil {
		t.Fatalf("put user: %v", err)
	}

	ts := sqlite.NewTokenStore(db)
	if _, err := ts.Create(ctx, sqlite.CreateInput{Subject: "admin", Role: auth.RoleAdmin}); err != nil {
		t.Fatalf("create token: %v", err)
	}
}

// TestConfigExportContainsSectionAndCentral exports a seeded DB and verifies
// that the section and central appear in the JSON output.
func TestConfigExportContainsSectionAndCentral(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v\nstderr: %s", err, stderr.String())
	}

	var doc configExportDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("parse export: %v\nraw: %s", err, stdout.String())
	}

	if _, ok := doc.Sections["north.mqtt"]; !ok {
		t.Error("section north.mqtt missing from export")
	}

	found := false
	for _, c := range doc.Centrals {
		if c.Name == "ccu1" {
			found = true
		}
	}
	if !found {
		t.Error("central ccu1 missing from export")
	}
}

// TestConfigExportRedactsSecretsByDefault verifies that without
// --include-secrets, password_plain is empty in the export.
func TestConfigExportRedactsSecretsByDefault(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v", err)
	}

	var doc configExportDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("parse: %v", err)
	}
	for _, c := range doc.Centrals {
		if c.PasswordPlain != "" {
			t.Errorf("central %s: expected redacted password_plain, got %q", c.Name, c.PasswordPlain)
		}
	}

	// Section-tier secrets must be redacted too. The section store decrypts
	// on read (wireConfigStoreCrypto), so exporting a row verbatim writes the
	// operator's MQTT / OIDC / Matter credentials into a file whose whole
	// purpose is to be copied elsewhere — while --include-secrets, the flag
	// that is supposed to govern exactly this, is off.
	raw := stdout.String()
	if strings.Contains(raw, "mqtt-s3cret") {
		t.Errorf("section secret leaked into the export without --include-secrets:\n%s", raw)
	}
	// The non-secret half of the same section must survive, or the redaction
	// has simply dropped the section.
	if !strings.Contains(raw, "mqtt://localhost") {
		t.Errorf("redaction removed non-secret section fields:\n%s", raw)
	}
}

// TestConfigExportIncludesSecretsWhenFlagged verifies that
// --include-secrets carries the plaintext password.
func TestConfigExportIncludesSecretsWhenFlagged(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile, "--include-secrets"}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v", err)
	}

	var doc configExportDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("parse: %v", err)
	}
	found := false
	for _, c := range doc.Centrals {
		if c.Name == "ccu1" && c.PasswordPlain == "secret123" {
			found = true
		}
	}
	if !found {
		t.Error("expected password_plain=secret123 with --include-secrets")
	}
}

// TestConfigExportUsersAndTokensMetadata verifies that user and token
// metadata is exported (subject/role/fingerprint) but no sensitive material.
func TestConfigExportUsersAndTokensMetadata(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v", err)
	}

	var doc configExportDoc
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
		t.Fatalf("parse: %v", err)
	}

	if len(doc.Users) == 0 {
		t.Error("expected at least one user in export")
	}
	for _, u := range doc.Users {
		if u.Subject == "" {
			t.Error("user subject is empty")
		}
		if u.Role == "" {
			t.Error("user role is empty")
		}
	}

	if len(doc.Tokens) == 0 {
		t.Error("expected at least one token in export")
	}
	for _, tk := range doc.Tokens {
		if tk.Fingerprint == "" {
			t.Error("token fingerprint is empty")
		}
	}
}

// TestConfigImportDryRunDoesNotMutate verifies that --dry-run does not
// write anything to the database.
func TestConfigImportDryRunDoesNotMutate(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)

	// Write a JSON import file with one section.
	importDoc := configExportDoc{
		Sections: map[string]json.RawMessage{
			"north.mqtt": json.RawMessage(`{"broker":"mqtt://dryrun"}`),
		},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--dry-run", importFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import --dry-run: %v", err)
	}
	if !strings.Contains(stdout.String(), "dry-run") {
		t.Errorf("expected dry-run indicator in output, got: %s", stdout.String())
	}

	// Verify nothing was written.
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ss := sqlite.NewConfigSectionStore(db)
	if _, err := ss.Get(ctx, "north.mqtt"); err == nil {
		t.Error("expected section to be absent after dry-run, but it was found")
	}
}

// TestConfigImportRefusesCredentialsInTheBrokerURL: an import writes the
// north.mqtt section as a save on the settings page does, so a broker_url
// with user:password@ is refused before anything is written, with the
// fields to use and without the password.
func TestConfigImportRefusesCredentialsInTheBrokerURL(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	importDoc := configExportDoc{
		Sections: map[string]json.RawMessage{
			"north.mqtt": json.RawMessage(`{"enabled":true,"broker_url":"tcp://loom:hunter2@broker.example:1883"}`),
		},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	err := runConfigCLI([]string{"import", "--config", cfgFile, importFile}, &stdout, &stderr)
	if err == nil {
		t.Fatal("an import with credentials in broker_url succeeded")
	}
	if !strings.Contains(err.Error(), "mqtt.username") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("the refusal must name the credential fields and not echo the password: %v", err)
	}
	ctx := context.Background()
	db, oerr := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if oerr != nil {
		t.Fatal(oerr)
	}
	defer func() { _ = db.Close() }()
	if _, gerr := sqlite.NewConfigSectionStore(db).Get(ctx, "north.mqtt"); gerr == nil {
		t.Error("the refused section was written")
	}
}

// TestConfigURLLoginRoundTrip exports URLs with a login and imports the file
// again. The export withholds the login, the import of the unchanged file
// keeps the stored one, and a file that points the mask at another host is
// refused before --replace deletes anything.
func TestConfigURLLoginRoundTrip(t *testing.T) {
	const url = "https://anna:h00k-pass@hook.example/in"
	for section, format := range map[string]string{
		"north.webhook":      `{"enabled":true,"url":"%s"}`,
		"north.measurements": `{"endpoint":"%s"}`,
		"north.rest":         `{"tracing":{"otlp_endpoint":"%s"}}`,
	} {
		t.Run(section, func(t *testing.T) { checkURLLoginRoundTrip(t, section, format, url) })
	}
}

func checkURLLoginRoundTrip(t *testing.T, section, format, url string) {
	t.Helper()
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	store := sqlite.NewConfigSectionStore(db)
	if err := wireConfigStoreCrypto(t.Context(), db, store, sqlite.NewCentralsStore(db), dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(t.Context(), section, fmt.Appendf(nil, format, url), "test"); err != nil {
		t.Fatal(err)
	}
	assertStored := func(when string) {
		t.Helper()
		row, err := store.Get(t.Context(), section)
		if err != nil {
			t.Fatalf("%s: read the stored section: %v", when, err)
		}
		if !strings.Contains(string(row.ValueJSON), `"`+url+`"`) {
			t.Errorf("%s: stored section = %s, want %s in it", when, row.ValueJSON, url)
		}
	}
	importDoc := func(doc string) error {
		t.Helper()
		file := filepath.Join(t.TempDir(), "import.json")
		if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return runConfigCLI([]string{"import", "--config", cfgFile, "--replace", file}, io.Discard, io.Discard)
	}

	var exported bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile}, &exported, io.Discard); err != nil {
		t.Fatal(err)
	}
	doc := exported.String()
	if strings.Contains(doc, "h00k-pass") || !strings.Contains(doc, config.RedactURL(section+".url", url)) {
		t.Fatalf("the export does not mask the login: %s", doc)
	}
	if err := importDoc(doc); err != nil {
		t.Fatalf("import of the unchanged export: %v", err)
	}
	assertStored("after the import")
	for name, edited := range map[string]string{
		"redacted document":     strings.ReplaceAll(doc, "***@hook.example", "***@other.example"),
		"document with secrets": `{"sections":{"` + section + `":` + fmt.Sprintf(format, "https://***@hook.example/in") + `}}`,
	} {
		if err := importDoc(edited); err == nil {
			t.Errorf("%s: a URL that carries the mask was imported", name)
		}
		assertStored(name)
	}
}

// TestConfigImportMergeWritesSections verifies that --merge upserts sections.
func TestConfigImportMergeWritesSections(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)

	importDoc := configExportDoc{
		Sections: map[string]json.RawMessage{
			"north.mqtt": json.RawMessage(`{"broker":"mqtt://imported"}`),
		},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--merge", importFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import --merge: %v\nstderr: %s", err, stderr.String())
	}

	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ss := sqlite.NewConfigSectionStore(db)
	row, err := ss.Get(ctx, "north.mqtt")
	if err != nil {
		t.Fatalf("get section after import: %v", err)
	}
	if !strings.Contains(string(row.ValueJSON), "mqtt://imported") {
		t.Errorf("unexpected section value: %s", row.ValueJSON)
	}
}

// TestConfigImportReplaceDeletesExistingRows verifies that --replace clears
// existing sections before upserting.
func TestConfigImportReplaceDeletesExistingRows(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir) // seeds north.mqtt + ccu1

	// Import a doc that only has a different section; north.mqtt should disappear.
	importDoc := configExportDoc{
		Sections: map[string]json.RawMessage{
			"locale": json.RawMessage(`{"locale":"de"}`),
		},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--replace", importFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import --replace: %v\nstderr: %s", err, stderr.String())
	}

	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	ss := sqlite.NewConfigSectionStore(db)
	// north.mqtt must be gone after --replace.
	if _, err := ss.Get(ctx, "north.mqtt"); err == nil {
		t.Error("north.mqtt should have been deleted by --replace but was found")
	}
	// locale should be present.
	if _, err := ss.Get(ctx, "locale"); err != nil {
		t.Errorf("locale section missing after --replace: %v", err)
	}

	// ccu1 central must be gone.
	cs := sqlite.NewCentralsStore(db)
	if _, err := cs.Get(ctx, "ccu1"); err == nil {
		t.Error("ccu1 central should have been deleted by --replace but was found")
	}
}

// TestConfigImportSkipsUsersAndTokensWithWarning verifies that user/token
// entries in the import file are skipped and a warning is emitted.
func TestConfigImportSkipsUsersAndTokensWithWarning(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)

	importDoc := configExportDoc{
		Users:  []exportedUser{{Subject: "hacker", Role: "admin"}},
		Tokens: []exportedToken{{Fingerprint: "abc123", Subject: "hacker", Role: "admin"}},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--merge", importFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import: %v", err)
	}

	if !strings.Contains(stderr.String(), "skipped") {
		t.Errorf("expected skip warning on stderr, got: %s", stderr.String())
	}

	// Confirm no users were created.
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	us := sqlite.NewUserStore(db)
	count, err := us.Count(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("expected 0 users after import (users skipped), got %d", count)
	}
}

// TestConfigExportImportRoundTripKeepsStoredSecrets pins the export → import
// round-trip of the default (redacted) export: the section secret and the
// central's plaintext password must still be in the database afterwards, while
// the non-secret fields the document carries are applied.
//
// A redacted export nulls every secret leaf and empties password_plain; writing
// that document back verbatim replaced the operator's MQTT / OIDC / Matter
// credentials and CCU logins with nothing, and the import still exited 0.
func TestConfigExportImportRoundTripKeepsStoredSecrets(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	exportFile := filepath.Join(t.TempDir(), "export.json")
	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile, "--out", exportFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v\nstderr: %s", err, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--merge", exportFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import: %v\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--include-secrets") {
		t.Errorf("expected a redacted-import warning on stderr, got: %s", stderr.String())
	}

	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	ss := sqlite.NewConfigSectionStore(db)
	cs := sqlite.NewCentralsStore(db)
	if err := wireConfigStoreCrypto(t.Context(), db, ss, cs, dir, io.Discard); err != nil {
		t.Fatal(err)
	}

	row, err := ss.Get(ctx, "north.mqtt")
	if err != nil {
		t.Fatalf("get section after import: %v", err)
	}
	if !strings.Contains(string(row.ValueJSON), "mqtt-s3cret") {
		t.Errorf("section secret was destroyed by the round-trip: %s", row.ValueJSON)
	}
	if !strings.Contains(string(row.ValueJSON), "mqtt://localhost") {
		t.Errorf("non-secret section field lost by the round-trip: %s", row.ValueJSON)
	}

	central, err := cs.Get(ctx, "ccu1")
	if err != nil {
		t.Fatalf("get central after import: %v", err)
	}
	if central.PasswordPlain != "secret123" {
		t.Errorf("central password_plain = %q, want the stored password to survive", central.PasswordPlain)
	}
}

// TestConfigImportNonRedactedDocumentClearsSecrets pins the other half of the
// contract: a document that is not marked redacted is authoritative, so an
// operator can still clear a secret by importing it empty.
func TestConfigImportNonRedactedDocumentClearsSecrets(t *testing.T) {
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	seedConfigDB(t, dir)

	importDoc := configExportDoc{
		Sections: map[string]json.RawMessage{
			"north.mqtt": json.RawMessage(`{"broker":"mqtt://localhost","password":""}`),
		},
		Centrals: []sqlite.CentralRow{{Name: "ccu1", Host: "192.168.0.1", Enabled: true}},
	}
	importFile := filepath.Join(t.TempDir(), "import.json")
	data, _ := json.MarshalIndent(importDoc, "", "  ")
	if err := os.WriteFile(importFile, data, 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"import", "--config", cfgFile, "--merge", importFile}, &stdout, &stderr); err != nil {
		t.Fatalf("config import: %v\nstderr: %s", err, stderr.String())
	}

	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	ss := sqlite.NewConfigSectionStore(db)
	cs := sqlite.NewCentralsStore(db)
	if err := wireConfigStoreCrypto(t.Context(), db, ss, cs, dir, io.Discard); err != nil {
		t.Fatal(err)
	}

	row, err := ss.Get(ctx, "north.mqtt")
	if err != nil {
		t.Fatalf("get section after import: %v", err)
	}
	if strings.Contains(string(row.ValueJSON), "mqtt-s3cret") {
		t.Errorf("explicit empty secret did not clear the stored value: %s", row.ValueJSON)
	}

	central, err := cs.Get(ctx, "ccu1")
	if err != nil {
		t.Fatalf("get central after import: %v", err)
	}
	if central.PasswordPlain != "" {
		t.Errorf("central password_plain = %q, want cleared by a non-redacted import", central.PasswordPlain)
	}
}

// importEditedExport exports the seeded database redacted, applies edit to
// the document and imports it, then returns the central, the MQTT section
// and what the import wrote to stderr.
func importEditedExport(t *testing.T, edit func(doc *configExportDoc)) (central sqlite.CentralRow, mqtt, stderrText string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	cfgFile := makeConfigDB(t, dir)
	db, err := sqlite.Open(ctx, filepath.Join(dir, "openccu-loom.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ss, cs := sqlite.NewConfigSectionStore(db), sqlite.NewCentralsStore(db)
	if err := wireConfigStoreCrypto(t.Context(), db, ss, cs, dir, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := ss.Put(ctx, "north.mqtt", []byte(`{"broker_url":"tcp://broker.example:1883","password":"mqtt-s3cret","topic_base":"a"}`), "test"); err != nil {
		t.Fatal(err)
	}
	if err := cs.Put(ctx, sqlite.CentralRow{
		Name: "box", Host: "192.0.2.10", TLS: true, Enabled: true,
		PasswordPlain: "ccu-s3cret", APITokenPlain: "box-t0ken",
	}); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "export.json")
	var stdout, stderr bytes.Buffer
	if err := runConfigCLI([]string{"export", "--config", cfgFile, "--out", file}, &stdout, &stderr); err != nil {
		t.Fatalf("config export: %v", err)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"mqtt-s3cret", "ccu-s3cret", "box-t0ken"} {
		if strings.Contains(string(raw), s) {
			t.Fatalf("the redacted export carries %q", s)
		}
	}
	var doc configExportDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	edit(&doc)
	if raw, err = json.Marshal(doc); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	if err := runConfigCLI([]string{"import", "--config", cfgFile, file}, &stdout, &stderr); err != nil {
		t.Fatalf("config import: %v", err)
	}
	if central, err = cs.Get(ctx, "box"); err != nil {
		t.Fatal(err)
	}
	row, err := ss.Get(ctx, "north.mqtt")
	if err != nil {
		t.Fatal(err)
	}
	return central, string(row.ValueJSON), stderr.String()
}

// TestConfigRoundTripKeepsEveryStoredCredential: an export without
// --include-secrets holds no credential of a central, and its import keeps
// the stored ones, the API token included, whatever else it changes.
func TestConfigRoundTripKeepsEveryStoredCredential(t *testing.T) {
	central, mqtt, _ := importEditedExport(t, func(doc *configExportDoc) {
		doc.Centrals[0].Username = "other"
		doc.Sections["north.mqtt"] = json.RawMessage(strings.Replace(string(doc.Sections["north.mqtt"]), `"a"`, `"b"`, 1))
	})
	if central.PasswordPlain != "ccu-s3cret" || central.APITokenPlain != "box-t0ken" || central.Username != "other" {
		t.Errorf("central after the round trip: password kept=%v token kept=%v username=%q",
			central.PasswordPlain == "ccu-s3cret", central.APITokenPlain == "box-t0ken", central.Username)
	}
	if !strings.Contains(mqtt, "mqtt-s3cret") || !strings.Contains(mqtt, `"b"`) {
		t.Errorf("MQTT section after the round trip: %s", mqtt)
	}
}

// TestConfigImportKeepsACredentialOnlyForItsAddress: a stored credential
// belongs to the address it was entered for. An import that names another
// one leaves it empty and says so.
func TestConfigImportKeepsACredentialOnlyForItsAddress(t *testing.T) {
	for name, edit := range map[string]func(*sqlite.CentralRow){
		"host":                func(r *sqlite.CentralRow) { r.Host = "192.0.2.66" },
		"port":                func(r *sqlite.CentralRow) { r.JSONRPCPort = 8080 },
		"interface port":      func(r *sqlite.CentralRow) { r.Ports = map[string]int{"HmIP-RF": 9999} },
		"TLS off":             func(r *sqlite.CentralRow) { r.TLS = false },
		"certificate ignored": func(r *sqlite.CentralRow) { r.TLSInsecureSkipVerify = true },
		"other certificate":   func(r *sqlite.CentralRow) { r.TLSFingerprint = "ab" },
		"interface list port": func(r *sqlite.CentralRow) { r.Interfaces = []config.InterfaceSpec{{Name: "HmIP-RF", Port: 9999}} },
	} {
		t.Run("central "+name, func(t *testing.T) {
			central, mqtt, stderr := importEditedExport(t, func(doc *configExportDoc) { edit(&doc.Centrals[0]) })
			if central.PasswordPlain != "" || central.APITokenPlain != "" {
				t.Error("the stored credentials moved to another address")
			}
			if !strings.Contains(stderr, `central "box"`) {
				t.Errorf("stderr does not name the central: %s", stderr)
			}
			if !strings.Contains(mqtt, "mqtt-s3cret") {
				t.Error("an unchanged section lost its password")
			}
		})
	}
	for name, section := range map[string]string{
		"null leaf":       `{"broker_url":"tcp://other.example:1883","password":null}`,
		"leaf left out":   `{"broker_url":"tcp://other.example:1883"}`,
		"key in capitals": `{"BROKER_URL":"tcp://other.example:1883","password":null}`,
	} {
		for _, redacted := range []bool{true, false} {
			t.Run(fmt.Sprintf("section %s redacted=%v", name, redacted), func(t *testing.T) {
				central, mqtt, stderr := importEditedExport(t, func(doc *configExportDoc) {
					doc.Redacted = redacted
					doc.Sections["north.mqtt"] = json.RawMessage(section)
				})
				// Written as empty rather than left out: a key a row does
				// not carry takes its value from config.yaml.
				if strings.Contains(mqtt, "mqtt-s3cret") || !strings.Contains(mqtt, `"password":""`) {
					t.Errorf("MQTT section = %s, want an empty password", mqtt)
				}
				if !strings.Contains(stderr, "north.mqtt.password") {
					t.Errorf("stderr does not name the field: %s", stderr)
				}
				if redacted && central.PasswordPlain != "ccu-s3cret" {
					t.Error("an unchanged central lost its password")
				}
			})
		}
	}
}
