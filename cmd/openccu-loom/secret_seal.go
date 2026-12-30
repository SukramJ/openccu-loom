// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	gosql "database/sql"
	"fmt"

	"github.com/SukramJ/openccu-loom/internal/configstore"
	"github.com/SukramJ/openccu-loom/internal/secret"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
)

// holdsSealedSecrets reports whether the database has a configuration secret
// that is sealed under some master key.
func holdsSealedSecrets(ctx context.Context, db *gosql.DB) (bool, error) {
	// A cipher without a key passes clear values and refuses sealed ones.
	noKey := &secret.Cipher{}
	sealed := false
	err := eachStoredSecret(ctx, db, func(value storedSecret) error {
		if _, err := value.transform(noKey, false); err != nil {
			sealed = true
		}
		return nil
	})
	return sealed, err
}

// sealClearSecrets seals every configuration secret that is stored in the
// clear and returns how many rows it changed. An installation that got its
// master key after its first settings would otherwise keep those in the clear
// until somebody saves them again.
func sealClearSecrets(ctx context.Context, db *gosql.DB, cipher *secret.Cipher) (int, error) {
	if !cipher.Available() {
		return 0, nil
	}
	changed := 0
	err := eachStoredSecret(ctx, db, func(value storedSecret) error {
		sealed, err := value.transform(cipher, true)
		if err != nil || sealed == value.value {
			return err
		}
		if _, err := db.ExecContext(ctx, value.update, sealed, value.key); err != nil {
			return fmt.Errorf("seal %s: %w", value.key, err)
		}
		changed++
		return nil
	})
	return changed, err
}

// storedSecret is one row that may hold a configuration secret: a config
// section, or a credential column of a central.
type storedSecret struct {
	key, value, update string
	section            bool
}

func (s storedSecret) transform(c *secret.Cipher, seal bool) (string, error) {
	if s.section {
		out, err := configstore.TransformSectionJSON(c, configstore.Section(s.key), []byte(s.value), seal)
		return string(out), err
	}
	if seal {
		return c.Seal(s.value)
	}
	return c.Open(s.value)
}

func eachStoredSecret(ctx context.Context, db *gosql.DB, fn func(storedSecret) error) error {
	type source struct {
		query, update string
		section       bool
	}
	columns := sqlite.SealedCentralColumns()
	sources := make([]source, 0, 1+len(columns))
	sources = append(sources, source{
		query:   `SELECT section, value_json FROM config_sections`,
		update:  `UPDATE config_sections SET value_json = ? WHERE section = ?`,
		section: true,
	})
	for _, col := range columns {
		sources = append(sources, source{
			query:  `SELECT name, ` + col + ` FROM centrals WHERE ` + col + ` <> ''`,
			update: `UPDATE centrals SET ` + col + ` = ? WHERE name = ?`,
		})
	}
	var all []storedSecret
	for _, src := range sources {
		rows, err := db.QueryContext(ctx, src.query)
		if err != nil {
			return err
		}
		for rows.Next() {
			s := storedSecret{update: src.update, section: src.section}
			if err := rows.Scan(&s.key, &s.value); err != nil {
				_ = rows.Close()
				return err
			}
			all = append(all, s)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return err
		}
	}
	for _, s := range all {
		if err := fn(s); err != nil {
			return err
		}
	}
	return nil
}
