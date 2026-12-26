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
		// Three asterisks at the end of a login are no mask.
		{"x***@host:1883", "<unparsable broker_url>"},
		{"tcp://user***@host:1883", "tcp://***@host:1883"},
	}
	for _, c := range cases {
		got := RedactBrokerURL(c.in)
		if got != c.want {
			t.Errorf("RedactBrokerURL(%q) = %q, want %q", c.in, got, c.want)
		}
		if again := RedactBrokerURL(got); again != got {
			t.Errorf("redacting %q again changes it to %q", got, again)
		}
		if redacted := URLIsRedacted(got); redacted != (got != c.in) {
			t.Errorf("URLIsRedacted(%q) = %v", got, redacted)
		}
		if got != c.in && !(NorthMQTT{BrokerURL: got}).BrokerURLHasCredentials() {
			t.Errorf("an import would store %q", got)
		}
	}
}

// TestRedactURLWithPathAndQuery covers what a webhook URL has and a broker URL
// has not: an `@` behind the host, which belongs to no login.
func TestRedactURLWithPathAndQuery(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in, want, origin string
	}{
		{"https://h/a/b?token=t#f", "https://h/a/b?token=t#f", "https://h"},
		{"https://u:p@h:8443/a%2Fb?x=1&to=a@b", "https://***@h:8443/a%2Fb?x=1&to=a@b", "https://h:8443"},
		{"https://token@h/@me", "https://***@h/@me", "https://h"},
		{"https://h/@me?to=a@b", "https://h/@me?to=a@b", "https://h"},
		{"https://u:p@h?next=//***@x", "https://***@h?next=//***@x", "https://h"},
		{"https://h?next=//***@x", "https://h?next=//***@x", "https://h"},
		{"https://u:p%zz@h/a", "<unparsable url>", "<unparsable url>"},
		{"u:p@h/a", "***@h/a", "<unparsable url>"},
	} {
		got := RedactURL("north.webhook.url", c.in)
		if got != c.want {
			t.Errorf("RedactURL(%q) = %q, want %q", c.in, got, c.want)
		}
		if again := RedactURL("north.webhook.url", got); again != got {
			t.Errorf("redacting %q again changes it to %q", got, again)
		}
		if redacted := URLIsRedacted(got); redacted != (got != c.in) {
			t.Errorf("URLIsRedacted(%q) = %v", got, redacted)
		}
		if origin := URLOrigin(c.in); origin != c.origin {
			t.Errorf("URLOrigin(%q) = %q, want %q", c.in, origin, c.origin)
		}
	}
}
