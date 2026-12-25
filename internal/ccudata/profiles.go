// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package ccudata

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"strings"

	openccudata "sukramj.dev/go-openccu-data"
)

// ProfileStore holds the receiver-profile catalogue extracted from the
// WebUI's easymode TCL files. Every receiver type
// has its own `.json.gz` artifact; `_receiver_type_aliases.json` maps
// alternative receiver names onto canonical ones.
//
// The payload per receiver type is kept as raw JSON, so no Go type has to
// follow the document's shape. The UI-schema adapter takes a receiver's document
// through [ProfileStore.Resolve] for the profile block of a link schema; the
// link-profile store decodes the same archives from [ProfilesFS] on its own.
type ProfileStore struct {
	// Receivers maps `<RECEIVER_TYPE>` → raw JSON of that receiver's
	// profile document (one entry per `.json.gz` file in the embedded
	// archive).
	Receivers map[string]json.RawMessage
	// Aliases maps a receiver type to the canonical type whose
	// profile definition should be used. Sourced from
	// `_receiver_type_aliases.json`.
	Aliases map[string]string
}

// Resolve returns the raw profile document for the given receiver type,
// following the alias table first. `ok` is false when neither the
// direct key nor an alias target is known.
func (s *ProfileStore) Resolve(receiverType string) (json.RawMessage, bool) {
	if s == nil {
		return nil, false
	}
	target := receiverType
	if alias, ok := s.Aliases[target]; ok {
		target = alias
	}
	raw, ok := s.Receivers[target]
	return raw, ok
}

// LoadProfilesEmbedded walks the embedded `profiles/` directory and
// decodes every `<name>.json.gz` into the store. The sibling
// `_receiver_type_aliases.json` is parsed into the alias table; a missing
// one leaves the table empty. The first file that cannot be read or decoded
// ends the walk with an error, together with the store as far as it was
// loaded, so the caller can go on with that part.
func LoadProfilesEmbedded() (*ProfileStore, error) {
	store := emptyProfileStore()

	aliasesRaw, err := openccudata.ReadFile("profiles/_receiver_type_aliases.json")
	if err == nil {
		if err := json.Unmarshal(aliasesRaw, &store.Aliases); err != nil {
			return store, fmt.Errorf("ccudata: decode aliases: %w", err)
		}
	}

	names, err := openccudata.ReadDir("profiles")
	if err != nil {
		return store, fmt.Errorf("ccudata: list embedded profiles: %w", err)
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".json.gz") {
			continue
		}
		raw, err := decodeEmbeddedGzip("profiles/" + name)
		if err != nil {
			return store, fmt.Errorf("ccudata: decode profile %s: %w", name, err)
		}
		// Display strings may carry the WebUI's HTML references and
		// percent sequences; they are decoded once here — see [unescapeUITextJSON].
		plain, err := unescapeUITextJSON(raw)
		if err != nil {
			return store, fmt.Errorf("ccudata: unescape profile %s: %w", name, err)
		}
		key := strings.TrimSuffix(name, ".json.gz")
		store.Receivers[key] = plain
	}
	return store, nil
}

// decodeEmbeddedGzip reads a gzipped JSON file from the embed and
// returns the raw JSON body.
func decodeEmbeddedGzip(name string) (json.RawMessage, error) {
	compressed, err := openccudata.ReadFile(name)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(gz); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func emptyProfileStore() *ProfileStore {
	return &ProfileStore{
		Receivers: map[string]json.RawMessage{},
		Aliases:   map[string]string{},
	}
}
