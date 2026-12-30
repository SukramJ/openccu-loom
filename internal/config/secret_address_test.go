// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"slices"
	"testing"
)

// secretsWithoutAddress are the secrets that belong to no address in a
// section, each with the reason. The two of a central are bound to its
// endpoint by the centrals store.
var secretsWithoutAddress = []string{
	"north.rest.auth.users",                 // checked by the daemon at a login
	"north.rest.auth.tokens",                // checked by the daemon at a request
	"north.webhook.inbound.token",           // checked by the daemon at a request
	"north.matter.commissioning.passcode",   // the bridge's own setup code
	"north.matter.attestation.dac_key_path", // a local file
	"centrals.password",
	"centrals.api_token",
}

// TestEverySecretNamesItsAddress: a secret field is either bound to the
// address it is sent to or listed above, so a new one is not forgotten by an
// import; and every bound address is a field of the same section.
func TestEverySecretNamesItsAddress(t *testing.T) {
	t.Parallel()
	bound := SecretAddressPaths()
	fields := map[string]bool{}
	for _, f := range ClassifyFields(&Config{}) {
		fields[f.Path] = true
		if f.Class != FieldSecret {
			continue
		}
		if _, ok := bound[f.Path]; ok == slices.Contains(secretsWithoutAddress, f.Path) {
			t.Errorf("%s: want it either in SecretAddressPaths or in secretsWithoutAddress", f.Path)
		}
	}
	for secret, address := range bound {
		if !fields[secret] || !fields[address] {
			t.Errorf("SecretAddressPaths names an unknown field: %s -> %s", secret, address)
		}
	}
}
