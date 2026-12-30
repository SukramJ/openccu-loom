// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/secret"
	"github.com/SukramJ/openccu-loom/pkg/hmtypes"
)

// CentralsStore persists the CCU connection list. Replaces the
// YAML `centrals:` array on production daemons. Tests and the in-process
// CCU simulator continue to consume []config.CentralConfig directly.
type CentralsStore struct {
	db *sql.DB

	// cipher, when set, seals the password_plain column on write and
	// opens it on read (ADR 0027). Nil = plaintext (resilient fallback).
	cipher *secret.Cipher

	// plaintextAllowed reports the operator's security.allow_plaintext_secrets
	// choice. Nil means no caller installed a policy, which keeps the
	// unconditional plaintext fallback.
	plaintextAllowed func(context.Context) bool
}

// ErrPlaintextSecretNotAllowed is returned by [CentralsStore.Put] when a row
// carries a CCU password that cannot be sealed — no at-rest master key was
// resolved — and the operator has not set security.allow_plaintext_secrets.
// Callers surface it as a client error: the write is refused, not retried.
var ErrPlaintextSecretNotAllowed = errors.New(
	"sqlite: refusing to store a central password in cleartext: no at-rest master key is available and security.allow_plaintext_secrets is false",
)

// NewCentralsStore returns a store backed by db.
func NewCentralsStore(db *sql.DB) *CentralsStore {
	return &CentralsStore{db: db}
}

// SetCipher installs the at-rest cipher for the password_plain column.
// Call once at wiring time, before the store handles requests.
func (s *CentralsStore) SetCipher(c *secret.Cipher) { s.cipher = c }

// SetPlaintextSecretPolicy installs the operator's plaintext-fallback policy
// — the `security.allow_plaintext_secrets` flag. It is consulted on every
// write, so flipping the flag in the SPA governs the next save without a
// restart.
//
// The gate lives here rather than in each caller because the store is the one
// choke point every persisting path shares: the SPA's central CRUD, the
// onboarding wizard, the live-adopt orchestrator and the YAML seed. Without
// a policy the store keeps the unconditional ADR 0027 fallback, so the admin
// CLI and tests are unaffected.
func (s *CentralsStore) SetPlaintextSecretPolicy(allowed func(context.Context) bool) {
	s.plaintextAllowed = allowed
}

// sealPlain encrypts a CCU password or an API token for its plain
// column, or refuses the write when it would land in the clear against the
// operator's wish. An
// unavailable cipher (no master key resolved) passes the value through — that
// is ADR 0027's resilient fallback — and is exactly the case the security
// flag governs.
func (s *CentralsStore) sealPlain(ctx context.Context, v string) (string, error) {
	if v == "" {
		return v, nil
	}
	if s.cipher.Available() {
		return s.cipher.Seal(v)
	}
	if s.plaintextAllowed != nil && !s.plaintextAllowed(ctx) {
		return "", ErrPlaintextSecretNotAllowed
	}
	return v, nil
}

func (s *CentralsStore) openPlain(v string) (string, error) {
	if s.cipher == nil {
		return v, nil
	}
	return s.cipher.Open(v)
}

// CentralRow is one row of the centrals table. Mirrors the runtime
// [config.CentralConfig] shape but holds password material as
// either an env-var name (preferred) or plaintext fallback.
type CentralRow struct {
	Name string `json:"name"`
	// SystemType is "ccu" (also the empty value), "openccu-lite" or "auto".
	SystemType string `json:"system_type,omitempty"`
	Host       string `json:"host"`
	// Serial is the CCU's stable hardware serial, set when the central is
	// adopted from SSDP/UPnP discovery. Empty for YAML / manually-entered
	// rows. Used to match a discovered CCU regardless of its (mutable) host.
	Serial string `json:"serial,omitempty"`
	// KeySerial is the central's key anchor (ADR 0096): the serial every
	// hub, internal and virtual-remote key is built from. Pinned from the
	// first serial the central resolves ([CentralsStore.PinKeySerial]) and
	// kept across a move to new hardware; an operator may set it.
	KeySerial     string `json:"key_serial,omitempty"`
	Port          int    `json:"port,omitempty"`
	JSONRPCPort   int    `json:"json_rpc_port,omitempty"`
	Username      string `json:"username,omitempty"`
	PasswordEnv   string `json:"password_env,omitempty"`   // env var name; empty when plaintext used
	PasswordPlain string `json:"password_plain,omitempty"` // password fallback; sealed at rest when a master key exists, otherwise gated by allow_plaintext_secrets
	// APITokenEnv / APITokenPlain hold an openccu-lite central's API token
	// the way PasswordEnv / PasswordPlain hold a CCU password: an env var
	// name, or the value sealed at rest.
	APITokenEnv   string `json:"api_token_env,omitempty"`
	APITokenPlain string `json:"api_token_plain,omitempty"`
	// APITokenFile names a file the token is read from per request instead
	// of storing it — a path, not a secret; the file's owner guards the
	// credential (occulited writes the add-on token 0600).
	APITokenFile          string                  `json:"api_token_file,omitempty"`
	TLS                   bool                    `json:"tls,omitempty"`
	TLSInsecureSkipVerify bool                    `json:"tls_insecure_skip_verify,omitempty"`
	TLSFingerprint        string                  `json:"tls_fingerprint,omitempty"`
	PrimaryInterface      string                  `json:"primary_interface,omitempty"`
	Interfaces            []config.InterfaceSpec  `json:"interfaces"`
	Ports                 map[string]int          `json:"ports,omitempty"`
	Visibility            config.VisibilityConfig `json:"visibility,omitzero"`
	Behavior              config.CentralBehavior  `json:"behavior,omitzero"`
	Enabled               bool                    `json:"enabled"`
	CreatedAt             time.Time               `json:"created_at,omitzero"`
	UpdatedAt             time.Time               `json:"updated_at,omitzero"`
}

// SealedCentralColumns names the columns of the centrals table that hold a
// value sealed under the master key. Whatever moves the table to another key
// re-seals each of them: one left behind makes every read of the table fail.
func SealedCentralColumns() []string { return []string{"password_plain", "api_token_plain"} }

// Credentials returns the fields behind [SealedCentralColumns], in its order.
func (r *CentralRow) Credentials() []*string {
	return []*string{&r.PasswordPlain, &r.APITokenPlain}
}

// SameEndpoint reports whether r and o send their credentials to the same
// place: same host and ports, same TLS settings.
func (r *CentralRow) SameEndpoint(o *CentralRow) bool {
	return r.Host == o.Host && r.Port == o.Port && r.JSONRPCPort == o.JSONRPCPort &&
		maps.Equal(r.Ports, o.Ports) && maps.Equal(interfacePorts(r.Interfaces), interfacePorts(o.Interfaces)) &&
		r.TLS == o.TLS && r.TLSInsecureSkipVerify == o.TLSInsecureSkipVerify && r.TLSFingerprint == o.TLSFingerprint
}

// interfacePorts maps each interface with a port of its own to that port.
func interfacePorts(specs []config.InterfaceSpec) map[string]int {
	out := map[string]int{}
	for _, s := range specs {
		if s.Port != 0 {
			out[s.Name] = s.Port
		}
	}
	return out
}

// ErrCentralNotFound is returned for missing rows.
var ErrCentralNotFound = errors.New("sqlite: central not found")

// Put creates or replaces a row.
func (s *CentralsStore) Put(ctx context.Context, r CentralRow) error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return errors.New("sqlite: central name required")
	}
	// The name is a path segment of the callback URL this central announces
	// to its CCU, so a row the callback router cannot match must never be
	// persisted — it would come back on every restart as a CCU that pushes
	// nothing.
	if err := hmtypes.ValidateCentralName(r.Name); err != nil {
		return fmt.Errorf("sqlite: %w", err)
	}
	if r.Host == "" {
		return errors.New("sqlite: central host required")
	}
	ifJSON, err := json.Marshal(r.Interfaces)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: marshal interfaces: %w", err)
	}
	if r.Ports == nil {
		r.Ports = map[string]int{}
	}
	portsJSON, err := json.Marshal(r.Ports)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: marshal ports: %w", err)
	}
	visJSON, err := json.Marshal(r.Visibility)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: marshal visibility: %w", err)
	}
	behJSON, err := json.Marshal(r.Behavior)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: marshal behavior: %w", err)
	}
	sealedPlain, err := s.sealPlain(ctx, r.PasswordPlain)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: seal password: %w", err)
	}
	sealedToken, err := s.sealPlain(ctx, r.APITokenPlain)
	if err != nil {
		return fmt.Errorf("sqlite: centrals: seal api token: %w", err)
	}
	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO centrals
		 (name, host, serial, port, json_rpc_port, username, password_env, password_plain,
		  tls, tls_insecure_skip_verify, primary_interface, interfaces_json,
		  ports_json, visibility_json, behavior_json, enabled, created_at, updated_at,
		  system_type, api_token_env, api_token_plain, tls_fingerprint, api_token_file, key_serial)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(name) DO UPDATE SET
		   host=excluded.host, serial=excluded.serial, port=excluded.port,
		   json_rpc_port=excluded.json_rpc_port,
		   username=excluded.username, password_env=excluded.password_env,
		   password_plain=excluded.password_plain, tls=excluded.tls,
		   tls_insecure_skip_verify=excluded.tls_insecure_skip_verify,
		   primary_interface=excluded.primary_interface,
		   interfaces_json=excluded.interfaces_json, ports_json=excluded.ports_json,
		   visibility_json=excluded.visibility_json, behavior_json=excluded.behavior_json,
		   enabled=excluded.enabled, updated_at=excluded.updated_at,
		   system_type=excluded.system_type, api_token_env=excluded.api_token_env,
		   api_token_plain=excluded.api_token_plain, tls_fingerprint=excluded.tls_fingerprint,
		   api_token_file=excluded.api_token_file, key_serial=excluded.key_serial`,
		r.Name, r.Host, r.Serial, r.Port, r.JSONRPCPort, r.Username, r.PasswordEnv, sealedPlain,
		boolToInt(r.TLS), boolToInt(r.TLSInsecureSkipVerify), r.PrimaryInterface,
		string(ifJSON), string(portsJSON), string(visJSON), string(behJSON), boolToInt(r.Enabled),
		now, now,
		r.SystemType, r.APITokenEnv, sealedToken, r.TLSFingerprint, r.APITokenFile, r.KeySerial)
	if err != nil {
		return fmt.Errorf("sqlite: centrals upsert: %w", err)
	}
	return nil
}

// RecordSerial records a central's live serial whenever it differs from the
// stored one, touching no other column (so it never round-trips the sealed
// password). It is called once a central's canonical serial has been resolved
// from the live system — the same form SSDP discovery produces — so a central
// configured by host (e.g. localhost, where a host match against the discovered
// IP can never succeed) is still recognised as already-configured by serial,
// and so is a central that moved to new hardware (ADR 0096). Returns true when
// a row was updated; a no-op (false) when the name is unknown or the serial is
// unchanged.
func (s *CentralsStore) RecordSerial(ctx context.Context, centralName, serial string) (bool, error) {
	centralName = strings.TrimSpace(centralName)
	serial = strings.TrimSpace(serial)
	if centralName == "" || serial == "" {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE centrals SET serial = ?, updated_at = ? WHERE name = ? AND serial <> ?`,
		serial, time.Now().UTC(), centralName, serial)
	if err != nil {
		return false, fmt.Errorf("sqlite: centrals record serial: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// PinKeySerial records a central's key anchor (ADR 0096) only when none is
// stored, touching no other column. A pinned anchor is never replaced here:
// it is what keeps a central's keys when it moves to new hardware, and only
// an operator's edit changes it. Returns true when a row was updated; false
// when the name is unknown or an anchor is already pinned.
func (s *CentralsStore) PinKeySerial(ctx context.Context, centralName, keySerial string) (bool, error) {
	centralName = strings.TrimSpace(centralName)
	keySerial = strings.TrimSpace(keySerial)
	if centralName == "" || keySerial == "" {
		return false, nil
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE centrals SET key_serial = ?, updated_at = ? WHERE name = ? AND key_serial = ''`,
		keySerial, time.Now().UTC(), centralName)
	if err != nil {
		return false, fmt.Errorf("sqlite: centrals pin key serial: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetSystemType records the system type a central configured as `auto`
// resolved to, touching no other column. It changes only a row still set
// to auto, so an operator's explicit choice made meanwhile wins. Returns
// true when a row was updated.
func (s *CentralsStore) SetSystemType(ctx context.Context, centralName, systemType string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE centrals SET system_type = ?, updated_at = ? WHERE name = ? AND system_type = 'auto'`,
		systemType, time.Now().UTC(), centralName)
	if err != nil {
		return false, fmt.Errorf("sqlite: centrals set system type: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Delete removes a row by name.
func (s *CentralsStore) Delete(ctx context.Context, centralName string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM centrals WHERE name = ?`, centralName)
	if err != nil {
		return fmt.Errorf("sqlite: centrals delete: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrCentralNotFound
	}
	return nil
}

// Get returns one row by name.
func (s *CentralsStore) Get(ctx context.Context, centralName string) (CentralRow, error) {
	var r CentralRow
	if err := s.scanRow(s.db.QueryRowContext(ctx, selectCentralsSQL+` WHERE name = ?`, centralName), &r); err != nil {
		return CentralRow{}, err
	}
	return r, nil
}

// List returns every row sorted by name.
func (s *CentralsStore) List(ctx context.Context) ([]CentralRow, error) {
	rows, err := s.db.QueryContext(ctx, selectCentralsSQL+` ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: centrals list: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []CentralRow
	for rows.Next() {
		var r CentralRow
		if err := s.scanRow(rows, &r); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

const selectCentralsSQL = `SELECT name, host, serial, port, json_rpc_port, username, password_env,
		    password_plain, tls, tls_insecure_skip_verify, primary_interface,
		    interfaces_json, ports_json, visibility_json, behavior_json, enabled,
		    created_at, updated_at, system_type, api_token_env, api_token_plain,
		    tls_fingerprint, api_token_file, key_serial FROM centrals`

// scannable is implemented by both *sql.Row and *sql.Rows so the
// scanner is shared between Get and List.
type scannable interface {
	Scan(dest ...any) error
}

func (s *CentralsStore) scanRow(row scannable, r *CentralRow) error {
	var (
		ifJSON, portsJSON, visJSON, behJSON string
		tls, insec, enabled                 int
	)
	err := row.Scan(&r.Name, &r.Host, &r.Serial, &r.Port, &r.JSONRPCPort, &r.Username,
		&r.PasswordEnv, &r.PasswordPlain, &tls, &insec, &r.PrimaryInterface,
		&ifJSON, &portsJSON, &visJSON, &behJSON, &enabled, &r.CreatedAt, &r.UpdatedAt,
		&r.SystemType, &r.APITokenEnv, &r.APITokenPlain, &r.TLSFingerprint, &r.APITokenFile, &r.KeySerial)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrCentralNotFound
	}
	if err != nil {
		return fmt.Errorf("sqlite: centrals scan: %w", err)
	}
	r.TLS = tls != 0
	r.TLSInsecureSkipVerify = insec != 0
	r.Enabled = enabled != 0
	if r.PasswordPlain, err = s.openPlain(r.PasswordPlain); err != nil {
		return fmt.Errorf("sqlite: centrals: open password: %w", err)
	}
	if r.APITokenPlain, err = s.openPlain(r.APITokenPlain); err != nil {
		return fmt.Errorf("sqlite: centrals: open api token: %w", err)
	}
	if err := json.Unmarshal([]byte(ifJSON), &r.Interfaces); err != nil {
		return fmt.Errorf("sqlite: centrals: parse interfaces: %w", err)
	}
	r.Interfaces = config.StoredInterfaces(r.SystemType, r.Interfaces)
	if err := json.Unmarshal([]byte(portsJSON), &r.Ports); err != nil {
		return fmt.Errorf("sqlite: centrals: parse ports: %w", err)
	}
	if err := json.Unmarshal([]byte(visJSON), &r.Visibility); err != nil {
		return fmt.Errorf("sqlite: centrals: parse visibility: %w", err)
	}
	if err := json.Unmarshal([]byte(behJSON), &r.Behavior); err != nil {
		return fmt.Errorf("sqlite: centrals: parse behavior: %w", err)
	}
	return nil
}

// Count returns the number of central rows.
func (s *CentralsStore) Count(ctx context.Context) (int, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM centrals`).Scan(&n); err != nil {
		return 0, fmt.Errorf("sqlite: centrals count: %w", err)
	}
	return n, nil
}
