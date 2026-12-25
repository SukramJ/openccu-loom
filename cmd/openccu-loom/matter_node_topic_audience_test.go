// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// TestNodeTopicAudienceFollowsGoFabricUIStream holds the hub's node
// topics to the audience go-fabric-ui's own stream gives each event: the
// pinned module's contract lists, under GET /node/stream, the events a
// request without admin rights receives (x-non-admin-events). A topic for
// a listed event reaches every connection; every other topic only an
// admin's. A go-fabric-ui bump that moves an event between the two, or a
// table entry that widens one, turns this red.
func TestNodeTopicAudienceFollowsGoFabricUIStream(t *testing.T) {
	t.Parallel()
	open := nonAdminNodeStreamEvents(t)
	if len(open) == 0 {
		t.Fatal("go-fabric-ui's contract lists no x-non-admin-events on GET /node/stream; the comparison would measure nothing")
	}
	for event, nt := range nodeTopics {
		want := auth.RoleAdmin
		if slices.Contains(open, event) {
			want = ""
		}
		if nt.audience != want {
			t.Errorf("%s: audience %q, want %q (go-fabric-ui x-non-admin-events %v)", nt.topic, nt.audience, want, open)
		}
	}
}

// nonAdminNodeStreamEvents reads x-non-admin-events of GET /node/stream
// from contract/openapi.yaml of the go-fabric-ui module go.mod pins.
func nonAdminNodeStreamEvents(t *testing.T) []string {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "go", "list", "-m", "-f", "{{.Dir}}", "thingfabric.dev/go-fabric-ui")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -m thingfabric.dev/go-fabric-ui: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "contract", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read go-fabric-ui contract: %v", err)
	}
	var doc struct {
		Paths map[string]struct {
			Get struct {
				NonAdmin []string `yaml:"x-non-admin-events"`
			} `yaml:"get"`
		} `yaml:"paths"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse go-fabric-ui contract: %v", err)
	}
	return doc.Paths["/node/stream"].Get.NonAdmin
}

// TestNodeTopicAudienceIsDeclaredInTheWSCatalogue holds assets/wsapi.json
// to the hub: every node topic the daemon publishes is declared there as a
// broadcast with the audience it is published with, so a client reads
// from the catalogue which node events its role receives.
func TestNodeTopicAudienceIsDeclaredInTheWSCatalogue(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "wsapi.json"))
	if err != nil {
		t.Fatalf("read wsapi.json: %v", err)
	}
	var doc struct {
		Commands []struct {
			Kind     string    `json:"kind"`
			Topic    string    `json:"topic"`
			Audience auth.Role `json:"audience"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse wsapi.json: %v", err)
	}
	declared := map[string]auth.Role{}
	for _, c := range doc.Commands {
		if c.Kind == "broadcast" {
			declared[c.Topic] = c.Audience
		}
	}
	for _, nt := range nodeTopics {
		got, ok := declared[nt.topic]
		switch {
		case !ok:
			t.Errorf("%s is published but not declared as a broadcast in wsapi.json", nt.topic)
		case got != nt.audience:
			t.Errorf("%s: wsapi.json declares audience %q, the hub publishes it for %q", nt.topic, got, nt.audience)
		}
	}
}
