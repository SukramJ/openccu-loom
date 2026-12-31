// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build ignore

// editor_signature — the signature of the device editor's web component
// (ADR 0089). Run from the repo root:
//
//	go run ./script/editor_signature.go create-key
//	go run ./script/editor_signature.go sign <component dir>
//	go run ./script/editor_signature.go verify <component dir>
//
// create-key is for the maintainer, once per key: it creates the GitHub
// environment only version tags may use, stores a new private key there as a
// secret, shows it once on the terminal for a backup and writes the public
// half to internal/editorsign/key.json. sign and verify run in release.yml;
// sign reads the private key from EDITOR_SIGNING_KEY.
package main

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/editorsign"
)

const (
	repo        = "SukramJ/openccu-loom"
	environment = "editor-signing"
	secretName  = "EDITOR_SIGNING_KEY"
	keyFile     = "internal/editorsign/key.json"
	tagPattern  = "v*"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "editor_signature:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "create-key":
		return createKey()
	case len(args) == 2 && args[0] == "sign":
		return sign(args[1])
	case len(args) == 2 && args[0] == "verify":
		return verify(args[1])
	}
	return errors.New("usage: editor_signature create-key | sign <component dir> | verify <component dir>")
}

func sign(dir string) error {
	key, err := editorsign.ReleaseKey()
	if err != nil {
		return err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv(secretName)))
	if err != nil || len(seed) != ed25519.SeedSize {
		// The decoder's error quotes its input, so it is not passed on.
		return fmt.Errorf("%s is not set to a base64 key of %d bytes", secretName, ed25519.SeedSize)
	}
	module, err := os.ReadFile(filepath.Join(dir, "editor.js"))
	if err != nil {
		return err
	}
	sig, err := editorsign.Sign(ed25519.NewKeyFromSeed(seed), key, module)
	if err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, editorsign.SignatureFile), sig)
}

func verify(dir string) error {
	key, err := editorsign.ReleaseKey()
	if err != nil {
		return err
	}
	module, err := os.ReadFile(filepath.Join(dir, "editor.js"))
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(filepath.Join(dir, editorsign.SignatureFile))
	if err != nil {
		return err
	}
	var sig editorsign.Signature
	if err := json.Unmarshal(raw, &sig); err != nil {
		return err
	}
	if err := editorsign.Verify(key, sig, module); err != nil {
		return err
	}
	fmt.Printf("%s: signed with %s\n", dir, sig.KeyID)
	return nil
}

func createKey() error {
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("run from the repository root: %w", err)
	}
	var key editorsign.Key
	if err := json.Unmarshal(raw, &key); err != nil {
		return err
	}
	if len(key.Public) != 0 {
		return fmt.Errorf("%s already holds %s; for a new key set a new key_id and an empty public_key first", keyFile, key.ID)
	}
	// The private key goes to the terminal itself, never to stdout, so a
	// redirected or recorded run cannot keep it.
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("run this in a terminal of your own: %w", err)
	}
	defer tty.Close()

	if err := protectEnvironment(); err != nil {
		return err
	}
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	secret := base64.StdEncoding.EncodeToString(private.Seed())
	fmt.Fprintf(tty, "\nPrivate key %s, for your password manager. It is shown only now:\n\n  %s\n\nPress Enter when it is stored. ", key.ID, secret)
	if _, err := bufio.NewReader(tty).ReadString('\n'); err != nil {
		return err
	}
	fmt.Fprint(tty, "\033[H\033[2J\033[3J")
	if _, err := gh([]byte(secret), "secret", "set", secretName, "--repo", repo, "--env", environment); err != nil {
		return err
	}
	key.Public = public
	if err := writeJSON(keyFile, key); err != nil {
		return err
	}
	fmt.Printf("Stored the private key as %s in the environment %s.\nPublic key %s: %s (written to %s)\n",
		secretName, environment, key.ID, base64.StdEncoding.EncodeToString(public), keyFile)
	return nil
}

// protectEnvironment creates the environment and limits it to version tags,
// so no branch and no pull request can read the secret. It checks the result,
// because an environment without that limit is open to every branch.
func protectEnvironment() error {
	path := "repos/" + repo + "/environments/" + environment
	policy := []byte(`{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}`)
	if _, err := gh(policy, "api", "-X", "PUT", path, "--input", "-"); err != nil {
		return err
	}
	list := func() (string, error) {
		out, err := gh(nil, "api", path+"/deployment-branch-policies", "--jq", `.branch_policies[] | .type + " " + .name`)
		return strings.TrimSpace(string(out)), err
	}
	got, err := list()
	if err != nil {
		return err
	}
	if got == "" {
		rule := []byte(`{"name":"` + tagPattern + `","type":"tag"}`)
		if _, err := gh(rule, "api", "-X", "POST", path+"/deployment-branch-policies", "--input", "-"); err != nil {
			return err
		}
		if got, err = list(); err != nil {
			return err
		}
	}
	if want := "tag " + tagPattern; got != want {
		return fmt.Errorf("environment %s allows %q, want only %q", environment, got, want)
	}
	return nil
}

func gh(stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.Command("gh", args...)
	cmd.Stdin = bytes.NewReader(stdin)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh %s %s: %w", args[0], args[1], err)
	}
	return out, nil
}

func writeJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}
