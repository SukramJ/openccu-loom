// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/build"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/secret"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// wireConfigStoreCrypto resolves the at-rest cipher (ADR 0027) and wires
// it into the section + centrals stores so `config import` seals secrets
// and `config export` opens them (the export's own redaction / the
// --include-secrets flag then decide what actually leaves). Mirrors the
// daemon's wiring so the CLI and the running daemon agree on the key.
//
// It never creates a key: the daemon may take its key from an environment
// variable this shell does not have, and could not open what is sealed under
// another one. Without a key it fails when the database holds sealed values,
// and otherwise warns; the daemon seals clear values at its next start.
func wireConfigStoreCrypto(ctx context.Context, db *sql.DB, sectionStore *sqlite.ConfigSectionStore, centralsStore *sqlite.CentralsStore, dataDir string, stderr io.Writer) error {
	cipher, err := secret.LoadExisting(dataDir, os.Getenv)
	switch {
	case errors.Is(err, secret.ErrNoKey):
		sealed, serr := holdsSealedSecrets(ctx, db)
		if serr != nil {
			return serr
		}
		if sealed {
			return fmt.Errorf("the stored secrets are encrypted: set %s as the daemon has it: %w", secret.EnvKeyVar, err)
		}
		_, _ = fmt.Fprintf(stderr, "WARNING: no at-rest master key found; secrets are stored in the clear until the daemon starts with one (%s or <data_dir>/%s)\n", secret.EnvKeyVar, secret.KeyFileName)
		cipher = &secret.Cipher{}
	case err != nil:
		return err
	}
	centralsStore.SetCipher(cipher)
	sectionStore.SetSecretTransform(func(section string, value []byte, seal bool) ([]byte, error) {
		return configstore.TransformSectionJSON(cipher, configstore.Section(section), value, seal)
	})
	return nil
}

// runConfigCLI is the entry point for the `config` subcommand family.
func runConfigCLI(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		printConfigUsage(stderr)
		return errors.New("config: missing subcommand")
	}
	switch args[0] {
	case "export":
		return configExport(args[1:], stdout, stderr)
	case "import":
		return configImport(args[1:], stdout, stderr)
	default:
		printConfigUsage(stderr)
		return fmt.Errorf("config: unknown subcommand: %s", args[0])
	}
}

func printConfigUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: openccu-loom config <subcommand> [flags]")
	_, _ = fmt.Fprintln(w, "")
	_, _ = fmt.Fprintln(w, "subcommands:")
	_, _ = fmt.Fprintln(w, "  export   export config sections, centrals, user metadata, and token metadata to JSON")
	_, _ = fmt.Fprintln(w, "  import   import config sections and centrals from a JSON file")
}

// configExportDoc is the JSON document written by config export.
type configExportDoc struct {
	ExportedAt    string `json:"exported_at"`
	DaemonVersion string `json:"daemon_version"`
	// Redacted marks a document whose secrets were withheld (the default —
	// anything but --include-secrets). Import reads it to tell "the operator
	// never saw this credential" from "the operator cleared this credential",
	// which decides whether a null secret leaf keeps the stored value or
	// overwrites it. Without the marker an import of the default export would
	// replace every stored credential with null.
	Redacted bool                       `json:"redacted,omitempty"`
	Sections map[string]json.RawMessage `json:"sections"`
	Centrals []sqlite.CentralRow        `json:"centrals"`
	Users    []exportedUser             `json:"users"`
	Tokens   []exportedToken            `json:"tokens"`
}

// exportedUser carries subject + role only — no password hashes.
type exportedUser struct {
	Subject string `json:"subject"`
	Role    string `json:"role"`
}

// exportedToken carries fingerprint + subject + role — no plaintext secret.
type exportedToken struct {
	Fingerprint string `json:"fingerprint"`
	Subject     string `json:"subject"`
	Role        string `json:"role"`
}

// exportedSections renders the stored config sections for the export
// document, redacting secrets unless the operator asked for them.
//
// The section store decrypts on read (see wireConfigStoreCrypto), so copying a
// row verbatim writes the operator's MQTT / OIDC / Matter credentials into a
// file whose whole purpose is to be handed around. Redaction is per leaf, not
// per section: "north.mqtt" carries a broker URL next to a password.
func exportedSections(rows []sqlite.SectionRow, includeSecrets bool) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(rows))
	for _, r := range rows {
		value := r.ValueJSON
		if !includeSecrets {
			value = configstore.RedactSectionSecrets(configstore.Section(r.Section), value)
		}
		out[r.Section] = json.RawMessage(value)
	}
	return out
}

// exportedCentrals lists the centrals, without their credentials unless
// includeSecrets is set.
func exportedCentrals(ctx context.Context, store *sqlite.CentralsStore, includeSecrets bool) ([]sqlite.CentralRow, error) {
	centrals, err := store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("config export: list centrals: %w", err)
	}
	if !includeSecrets {
		for i := range centrals {
			for _, secret := range centrals[i].Credentials() {
				*secret = ""
			}
		}
	}
	return centrals, nil
}

func configExport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("config export", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config.yaml")
	outPath := fs.String("out", "", "output file (default: stdout)")
	includeSecrets := fs.Bool("include-secrets", false, "include plaintext passwords for centrals (when stored)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	bc, err := loadBootstrapForCLI(*configPath, stderr)
	if err != nil {
		return err
	}

	ctx := context.Background()
	dbPath := dbDSN(bc.DataDir)
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("config export: open db: %w", err)
	}
	defer func() { _ = db.Close() }()

	sectionStore := sqlite.NewConfigSectionStore(db)
	centralsStore := sqlite.NewCentralsStore(db)
	if err := wireConfigStoreCrypto(ctx, db, sectionStore, centralsStore, bc.DataDir, stderr); err != nil {
		return fmt.Errorf("config export: %w", err)
	}
	userStore := sqlite.NewUserStore(db)
	tokenStore := sqlite.NewTokenStore(db)

	// Collect sections.
	sectionRows, err := sectionStore.List(ctx)
	if err != nil {
		return fmt.Errorf("config export: list sections: %w", err)
	}
	sections := exportedSections(sectionRows, *includeSecrets)

	// Collect centrals — optionally redact plaintext passwords.
	centrals, err := exportedCentrals(ctx, centralsStore, *includeSecrets)
	if err != nil {
		return err
	}

	// Collect users (subject + role only).
	userRows, err := userStore.List(ctx)
	if err != nil {
		return fmt.Errorf("config export: list users: %w", err)
	}
	users := make([]exportedUser, 0, len(userRows))
	for _, u := range userRows {
		users = append(users, exportedUser{Subject: u.Subject, Role: string(u.Role)})
	}

	// Collect tokens (fingerprint + subject + role only).
	tokenRows, err := tokenStore.List(ctx)
	if err != nil {
		return fmt.Errorf("config export: list tokens: %w", err)
	}
	tokens := make([]exportedToken, 0, len(tokenRows))
	for _, t := range tokenRows {
		tokens = append(tokens, exportedToken{Fingerprint: t.Fingerprint, Subject: t.Subject, Role: string(t.Role)})
	}

	doc := configExportDoc{
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		DaemonVersion: build.Version,
		Redacted:      !*includeSecrets,
		Sections:      sections,
		Centrals:      centrals,
		Users:         users,
		Tokens:        tokens,
	}

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("config export: marshal: %w", err)
	}
	data = append(data, '\n')

	if *outPath == "" {
		_, err = stdout.Write(data)
		return err
	}
	out, err := createPrivateFile(*outPath)
	if err != nil {
		return fmt.Errorf("config export: write %s: %w", *outPath, err)
	}
	defer out.Abort()
	if _, err := out.Write(data); err != nil {
		return fmt.Errorf("config export: write %s: %w", *outPath, err)
	}
	if err := out.Commit(); err != nil {
		return fmt.Errorf("config export: write %s: %w", *outPath, err)
	}
	_, _ = fmt.Fprintf(stderr, "config exported to %s\n", *outPath)
	return nil
}

func configImport(args []string, stdout, stderr io.Writer) error { //nolint:funlen // single-purpose CLI command handler with many flag/validate branches
	fs := flag.NewFlagSet("config import", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to config.yaml")
	mergeMode := fs.Bool("merge", false, "merge: upsert sections and centrals, leave users/tokens untouched (default)")
	replaceMode := fs.Bool("replace", false, "replace: delete all sections and centrals first, then upsert")
	dryRun := fs.Bool("dry-run", false, "report changes without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 {
		return errors.New("config import: missing <file> argument")
	}
	importFile := fs.Arg(0)

	if *mergeMode && *replaceMode {
		return errors.New("config import: --merge and --replace are mutually exclusive")
	}
	// Default is merge.
	if !*replaceMode {
		*mergeMode = true
	}

	raw, err := os.ReadFile(importFile) //nolint:gosec // operator-supplied path
	if err != nil {
		return fmt.Errorf("config import: read file: %w", err)
	}
	var doc configExportDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("config import: parse: %w", err)
	}

	if err := validateImportedMQTT(doc); err != nil {
		return err
	}
	// The masked URL of a redacted document can stand for the stored one, so
	// that document is checked once the stored values are merged into it.
	if !doc.Redacted {
		if err := validateImportedURLs(doc); err != nil {
			return err
		}
	}

	// Warn that a redacted document cannot carry credentials back.
	if doc.Redacted {
		_, _ = fmt.Fprintln(stderr,
			"config import: this file was exported without --include-secrets — every secret in it is "+
				"withheld; the values already stored in the database are kept for those fields while the "+
				"address they belong to stays the same")
	}

	// Warn that user/token entries are always skipped.
	if len(doc.Users) > 0 || len(doc.Tokens) > 0 {
		_, _ = fmt.Fprintln(stderr,
			"config import: user and token entries in the file are skipped — "+
				"importing users without bcrypt hashes would be a privilege escalation risk; "+
				"manage users and tokens via the SPA or the REST API")
	}

	if *dryRun {
		_, _ = fmt.Fprintf(stdout, "config import (dry-run): would import %d section(s) and %d central(s)\n",
			len(doc.Sections), len(doc.Centrals))
		printImportedAddresses(stdout, doc)
		if *replaceMode {
			_, _ = fmt.Fprintln(stdout, "config import (dry-run): existing sections and centrals would be deleted first")
		}
		return nil
	}

	bc, err := loadBootstrapForCLI(*configPath, stderr)
	if err != nil {
		return err
	}

	ctx := context.Background()
	dbPath := dbDSN(bc.DataDir)
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("config import: open db: %w", err)
	}
	defer func() { _ = db.Close() }()

	sectionStore := sqlite.NewConfigSectionStore(db)
	centralsStore := sqlite.NewCentralsStore(db)
	if err := wireConfigStoreCrypto(ctx, db, sectionStore, centralsStore, bc.DataDir, stderr); err != nil {
		return fmt.Errorf("config import: %w", err)
	}

	// A redacted document carries JSON null for every secret leaf and an empty
	// credential per central; the stored values are the only place those credentials
	// still exist. Read them before --replace deletes anything, so both modes
	// fall back to them and an import that is refused changes nothing.
	var (
		storedSections map[string][]byte
		storedCentrals map[string]sqlite.CentralRow
	)
	storedSections, storedCentrals, err = snapshotStoredSecrets(ctx, sectionStore, centralsStore)
	// A full document needs nothing from the database, so it still imports
	// into one whose key is lost; without the stored addresses every secret it
	// leaves out counts as one for another address.
	if err != nil && doc.Redacted {
		return err
	}
	for _, section := range slices.Sorted(maps.Keys(doc.Sections)) {
		value, cleared := configstore.ImportSection(
			configstore.Section(section), doc.Sections[section], storedSections[section], doc.Redacted)
		doc.Sections[section] = value
		for _, path := range cleared {
			_, _ = fmt.Fprintf(stderr, "config import: %s is left empty: %s differs from the stored one; enter it again if it is needed\n",
				path, config.SecretAddressPaths()[path])
		}
	}
	if doc.Redacted {
		if err := validateImportedURLs(doc); err != nil {
			return err
		}
	}

	if *replaceMode {
		if err := deleteAllConfigRows(ctx, sectionStore, centralsStore); err != nil {
			return err
		}
	}

	if err := upsertImportedSections(ctx, sectionStore, doc); err != nil {
		return err
	}
	if err := upsertImportedCentrals(ctx, centralsStore, doc, storedCentrals, stderr); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(stdout, "config import: imported %d section(s) and %d central(s)\n",
		len(doc.Sections), len(doc.Centrals))
	return nil
}

// validateImportedMQTT applies the save-only MQTT checks to the north.mqtt
// section of an import: an import writes the section as a save on the
// settings page does, so it is refused for what a save is refused for — a
// broker_url with a user name or password — before anything is written.
// The check runs on the URL whether or not the section enables MQTT, since
// a section that leaves `enabled` out takes it from the stored row.
func validateImportedMQTT(doc configExportDoc) error {
	raw, ok := doc.Sections[string(configstore.SectionMQTT)]
	if !ok || len(raw) == 0 {
		return nil
	}
	var m config.NorthMQTT
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("config import: section %s: %w", configstore.SectionMQTT, err)
	}
	if m.BrokerURLHasCredentials() {
		return fmt.Errorf("config import: %w", config.ErrMQTTBrokerURLCredentials)
	}
	return nil
}

// validateImportedURLs refuses a document with a URL that still carries the
// mask of a withheld login, as a save on the settings page does.
func validateImportedURLs(doc configExportDoc) error {
	for section, raw := range doc.Sections {
		sec := configstore.Section(section)
		if len(raw) == 0 || !slices.ContainsFunc(config.LoginURLPaths(), func(path string) bool {
			return strings.HasPrefix(path, section+".")
		}) {
			continue
		}
		var cfg config.Config
		if err := configstore.ApplySectionToConfig(sec, raw, &cfg); err != nil {
			return fmt.Errorf("config import: section %s: %w", section, err)
		}
		if err := cfg.ValidateURLsForSave(section); err != nil {
			return fmt.Errorf("config import: %w", err)
		}
	}
	return nil
}

// deleteAllConfigRows clears every stored section and central, the first half
// of an import in --replace mode.
func deleteAllConfigRows(
	ctx context.Context,
	sectionStore *sqlite.ConfigSectionStore,
	centralsStore *sqlite.CentralsStore,
) error {
	existing, err := sectionStore.List(ctx)
	if err != nil {
		return fmt.Errorf("config import: list sections: %w", err)
	}
	for _, r := range existing {
		if err := sectionStore.Delete(ctx, r.Section); err != nil {
			return fmt.Errorf("config import: delete section %s: %w", r.Section, err)
		}
	}
	existingCentrals, err := centralsStore.List(ctx)
	if err != nil {
		return fmt.Errorf("config import: list centrals: %w", err)
	}
	for i := range existingCentrals {
		if err := centralsStore.Delete(ctx, existingCentrals[i].Name); err != nil {
			return fmt.Errorf("config import: delete central %s: %w", existingCentrals[i].Name, err)
		}
	}
	return nil
}

// upsertImportedSections writes the document's sections.
func upsertImportedSections(
	ctx context.Context,
	sectionStore *sqlite.ConfigSectionStore,
	doc configExportDoc,
) error {
	for section, valueJSON := range doc.Sections {
		if _, err := sectionStore.Put(ctx, section, valueJSON, "cli-import"); err != nil {
			return fmt.Errorf("config import: put section %s: %w", section, err)
		}
	}
	return nil
}

// printImportedAddresses lists the addresses a document sets, so an operator
// sees where the daemon would log in before importing a file.
func printImportedAddresses(w io.Writer, doc configExportDoc) {
	for i := range doc.Centrals {
		_, _ = fmt.Fprintf(w, "config import (dry-run): central %q at %q\n", doc.Centrals[i].Name, doc.Centrals[i].Host)
	}
	paths := append(config.LoginURLPaths(), slices.Collect(maps.Values(config.SecretAddressPaths()))...)
	slices.Sort(paths)
	for _, path := range slices.Compact(paths) {
		for section, raw := range doc.Sections {
			var cfg config.Config
			if !strings.HasPrefix(path, section+".") || configstore.ApplySectionToConfig(configstore.Section(section), raw, &cfg) != nil {
				continue
			}
			if v := cfg.StringAt(path); v != "" {
				_, _ = fmt.Fprintf(w, "config import (dry-run): %s = %q\n", path, config.RedactURL(path, v))
			}
		}
	}
}

// upsertImportedCentrals writes the document's centrals. An empty credential
// in a redacted document is a withheld one, not a cleared one, so the stored
// login survives the round-trip; an operator who wants it gone clears it on
// the stored row. It stays with its endpoint: a central the document moves to
// another host, port or TLS setting is stored without it.
func upsertImportedCentrals(
	ctx context.Context,
	centralsStore *sqlite.CentralsStore,
	doc configExportDoc,
	stored map[string]sqlite.CentralRow,
	stderr io.Writer,
) error {
	for i := range doc.Centrals {
		row := doc.Centrals[i]
		if prev, ok := stored[row.Name]; ok && doc.Redacted {
			keep, dropped := row.SameEndpoint(&prev), false
			from := prev.Credentials()
			for j, secret := range row.Credentials() {
				switch {
				case *secret != "" || *from[j] == "":
				case keep:
					*secret = *from[j]
				default:
					dropped = true
				}
			}
			if dropped {
				_, _ = fmt.Fprintf(stderr, "config import: central %q is stored without its login: host, port or TLS settings differ from the stored ones; enter it again\n", row.Name)
			}
		}
		if err := centralsStore.Put(ctx, row); err != nil {
			return fmt.Errorf("config import: put central %s: %w", row.Name, err)
		}
	}
	return nil
}

// snapshotStoredSecrets reads the section payloads and central rows currently
// in the database, keyed for the redacted-import merge. Both stores decrypt on
// read (see wireConfigStoreCrypto), so the snapshot carries the cleartext the
// import has to preserve; it never leaves the process.
func snapshotStoredSecrets(
	ctx context.Context,
	sectionStore *sqlite.ConfigSectionStore,
	centralsStore *sqlite.CentralsStore,
) (sections map[string][]byte, centrals map[string]sqlite.CentralRow, err error) {
	rows, err := sectionStore.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("config import: list sections: %w", err)
	}
	sections = make(map[string][]byte, len(rows))
	for _, r := range rows {
		sections[r.Section] = r.ValueJSON
	}

	centralRows, err := centralsStore.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("config import: list centrals: %w", err)
	}
	centrals = make(map[string]sqlite.CentralRow, len(centralRows))
	for i := range centralRows {
		centrals[centralRows[i].Name] = centralRows[i]
	}
	return sections, centrals, nil
}

// dbDSN returns the DSN for the daemon SQLite database given a DataDir.
// It routes through [sqlite.FileDSN] so the CLI opens the database with the
// same connection pragmas (foreign_keys in particular) as the daemon.
func dbDSN(dataDir string) string {
	return sqlite.FileDSN(filepath.Join(dataDir, "openccu-loom.db"))
}
