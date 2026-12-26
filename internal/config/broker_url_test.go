// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package config

import "testing"

func TestRedactBrokerURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"tcp://user:pass@host:1883", "tcp://***@host:1883"},
		{"tcp://host:1883", "tcp://host:1883"},
		{"", ""},
		{"host:1883", "host:1883"},
		// A password with an `@`: the userinfo ends at the last one, as
		// url.Parse splits it, so nothing of the password survives.
		{"tcp://user:p@ss@broker:1883", "tcp://***@broker:1883"},
		// A URL with an `@` that does not parse is not shown at all.
		{"mqtt://u:p%zz@broker:1883", "<unparsable broker_url>"},
		// No scheme: url.Parse reads the user name as the scheme and the
		// rest as an opaque part.
		{"user:pass@host:1883", "***@host:1883"},
		{"user@host", "***@host"},
		{"//user:pass@host:1883", "//***@host:1883"},
	}
	for _, c := range cases {
		got := RedactBrokerURL(c.in)
		if got != c.want {
			t.Errorf("RedactBrokerURL(%q) = %q, want %q", c.in, got, c.want)
		}
		if again := RedactBrokerURL(got); again != got {
			t.Errorf("redacting %q again changes it to %q", got, again)
		}
		if redacted := BrokerURLIsRedacted(got); redacted != (got != c.in) {
			t.Errorf("BrokerURLIsRedacted(%q) = %v", got, redacted)
		}
		if got != c.in && !(NorthMQTT{BrokerURL: got}).BrokerURLHasCredentials() {
			t.Errorf("an import would store %q", got)
		}
	}
}
