// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"flag"
	"io"
	"os"
	"time"
)

// defaultHost is the daemon REST base URL used when --host is not given.
const defaultHost = "http://localhost:8119"

// connFlags is the connection flag set shared by the devices, sysvar,
// program, paramset and alarm command groups. Centralising it here means the
// off-argv credential fallback, custom-CA support, TLS opt-out, and the
// plaintext-credential warning behave identically across those groups; cache,
// events and export-def define their own flag sets.
type connFlags struct {
	host     string
	token    string
	user     string
	password string
	cacert   string
	insecure bool
	timeout  time.Duration
	jsonOut  bool
}

// bind registers the shared connection flags on fs.
func (f *connFlags) bind(fs *flag.FlagSet) {
	fs.StringVar(&f.host, "host", defaultHost, "daemon REST base URL")
	fs.StringVar(&f.token, "token", "", "API bearer token (or set "+envToken+")")
	fs.StringVar(&f.user, "user", "", "basic-auth username")
	fs.StringVar(&f.password, "password", "", "basic-auth password (or set "+envPassword+")")
	fs.StringVar(&f.cacert, "cacert", "", "path to a PEM CA bundle to trust for TLS")
	fs.BoolVar(&f.insecure, "insecure", false, "skip TLS certificate verification (dangerous; off by default)")
	fs.DurationVar(&f.timeout, "timeout", 60*time.Second, "request timeout")
	fs.BoolVar(&f.jsonOut, "json", false, "emit raw JSON instead of a human-readable table")
}

// requestContext derives the per-request context from the configured timeout.
//
// A zero timeout means "no deadline" — the same meaning it already has for
// [clientConfig.timeout] and for `events tail -timeout 0`. Handing 0 to
// context.WithTimeout would instead produce a context whose deadline is
// already past, failing every request before a socket is opened.
func (f *connFlags) requestContext() (context.Context, context.CancelFunc) {
	return deadlineContext(f.timeout)
}

// deadlineContext is the one place that turns a configured timeout into a
// context, so every command group means the same thing by it — including the
// groups that define their own flag set rather than binding [connFlags].
func deadlineContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	if timeout <= 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), timeout)
}

// client resolves off-argv credentials, warns if they would cross a plaintext
// link, and builds a daemonClient with the configured TLS trust. stderr carries
// the interactive prompt and the plaintext warning; stdin is used only when it
// is an interactive terminal.
func (f *connFlags) client(stderr io.Writer) (*daemonClient, error) {
	token, user, password := resolveCredentials(f.token, f.user, f.password, os.Stdin, stderr)
	warnIfPlaintextCredentials(f.host, token, user, stderr)
	return newDaemonClient(clientConfig{
		baseURL:  f.host,
		token:    token,
		user:     user,
		password: password,
		cacert:   f.cacert,
		insecure: f.insecure,
		timeout:  f.timeout,
		stderr:   stderr,
	})
}
