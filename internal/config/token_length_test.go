// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import (
	"slices"
	"testing"
)

// TestShortTokens pins which tokens are too short, that a new one is refused
// on a save and that one in use stays.
func TestShortTokens(t *testing.T) {
	t.Parallel()
	const short, long = "fifteen-letters", "sixteen-letters!"
	mk := func(webhook, token string) *Config {
		c := &Config{}
		c.North.Webhook.Inbound.Token = webhook
		if token != "" {
			c.North.REST.Auth.Tokens = map[string]string{token: "admin"}
		}
		return c
	}
	for _, tc := range []struct {
		webhook, token string
		want           []string
	}{
		{"", "", nil},
		{long, long, nil},
		{short, long, []string{"north.webhook.inbound.token"}},
		{long, short, []string{"north.rest.auth.tokens"}},
	} {
		c := mk(tc.webhook, tc.token)
		if got := c.ShortTokens(); !slices.Equal(got, tc.want) {
			t.Errorf("%q %q: short = %v, want %v", tc.webhook, tc.token, got, tc.want)
		}
		if err := c.ValidateTokensForSave(mk("", "")); (err != nil) != (tc.want != nil) {
			t.Errorf("%q %q: saving = %v", tc.webhook, tc.token, err)
		}
		if err := c.ValidateTokensForSave(c); err != nil {
			t.Errorf("%q %q: saving what is in use = %v", tc.webhook, tc.token, err)
		}
	}
}
