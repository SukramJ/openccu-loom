// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"fmt"
	"strings"
	"testing"
)

// TestTrustedProxies pins what `north.rest.auth.trusted_proxies` takes, and
// that a wrong entry is refused by name instead of being left out.
func TestTrustedProxies(t *testing.T) {
	t.Parallel()
	if got := Default().North.REST.Auth.TrustedProxies; len(got) != 0 {
		t.Errorf("default = %v, want none", got)
	}
	parse := func(entry string) (*Config, error) {
		return Parse(fmt.Appendf(nil, "north:\n  rest:\n    auth:\n      trusted_proxies: [%q]\n", entry))
	}
	for entry, want := range map[string]string{
		"192.168.1.5":     "192.168.1.5/32",
		"\t10.0.0.7/24":   "10.0.0.0/24",
		"fd00::5":         "fd00::5/128",
		"::ffff:10.0.0.1": "10.0.0.1/32",
	} {
		cfg, err := parse(entry)
		if err != nil {
			t.Errorf("%q: %v", entry, err)
			continue
		}
		got, err := ParseTrustedProxies(cfg.North.REST.Auth.TrustedProxies)
		if err != nil || len(got) != 1 || got[0].String() != want {
			t.Errorf("%q = %v, %v, want %s", entry, got, err, want)
		}
	}
	for _, entry := range []string{"", "proxy.example", "10.0.0.1:8080", "10.0.0.0/33", "0.0.0.0/0", "::/0", "::ffff:10.0.0.0/104", "fe80::1%eth0"} {
		if _, err := parse(entry); err == nil || !strings.Contains(err.Error(), "north.rest.auth.trusted_proxies[0]") {
			t.Errorf("%q: %v, want a refusal that names the setting", entry, err)
		}
	}
}
