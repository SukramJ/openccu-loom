// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package configstore

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/secret"
)

// loadTestCipher returns an available Cipher backed by an auto-generated
// key file in t's temp directory.
func loadTestCipher(t *testing.T) *secret.Cipher {
	t.Helper()
	c, err := secret.Load(t.TempDir(), func(string) string { return "" }, nil)
	if err != nil {
		t.Fatalf("secret.Load: %v", err)
	}
	if !c.Available() {
		t.Fatal("cipher not available — auto key-file creation failed")
	}
	return c
}

// TestTransformSectionJSONMQTTRoundTrip seals secret fields in a north.mqtt
// payload and verifies that the sealed form hides the plaintext while the
// unsealed form recovers it exactly.
func TestTransformSectionJSONMQTTRoundTrip(t *testing.T) {
	t.Parallel()
	c := loadTestCipher(t)

	raw := []byte(`{"broker_url":"tcp://x:1883","password":"hunter2","topic_base":"t"}`)

	sealed, err := TransformSectionJSON(c, SectionMQTT, raw, true)
	if err != nil {
		t.Fatalf("TransformSectionJSON seal: %v", err)
	}

	// Sealed payload must not expose the plaintext password.
	if strings.Contains(string(sealed), "hunter2") {
		t.Errorf("sealed payload contains plaintext password: %s", sealed)
	}
	// Sealed payload must carry the enc:v1: marker somewhere.
	if !strings.Contains(string(sealed), "enc:v1:") {
		t.Errorf("sealed payload does not contain enc:v1: marker: %s", sealed)
	}
	// Non-secret field must survive the seal round-trip.
	if !strings.Contains(string(sealed), "tcp://x:1883") {
		t.Errorf("sealed payload lost broker_url: %s", sealed)
	}

	opened, err := TransformSectionJSON(c, SectionMQTT, sealed, false)
	if err != nil {
		t.Fatalf("TransformSectionJSON open: %v", err)
	}

	var got struct {
		BrokerURL string `json:"broker_url"`
		Password  string `json:"password"`
		TopicBase string `json:"topic_base"`
	}
	if err := json.Unmarshal(opened, &got); err != nil {
		t.Fatalf("unmarshal opened: %v", err)
	}
	if got.Password != "hunter2" {
		t.Errorf("password after open: %q want hunter2", got.Password)
	}
	if got.BrokerURL != "tcp://x:1883" {
		t.Errorf("broker_url after open: %q want tcp://x:1883", got.BrokerURL)
	}
	if got.TopicBase != "t" {
		t.Errorf("topic_base after open: %q want t", got.TopicBase)
	}
}

// TestTransformSectionJSONMatterPasscodeRoundTrip verifies that an integer
// secret (the Matter commissioning passcode) is sealed as a string and
// decoded back to a number, while non-secret siblings (string and number)
// are preserved.
func TestTransformSectionJSONMatterPasscodeRoundTrip(t *testing.T) {
	t.Parallel()
	c := loadTestCipher(t)

	raw := []byte(`{"node_label":"bridge","commissioning":{"passcode":20202021,"iterations":2000}}`)

	sealed, err := TransformSectionJSON(c, SectionMatter, raw, true)
	if err != nil {
		t.Fatalf("TransformSectionJSON seal: %v", err)
	}
	if strings.Contains(string(sealed), "20202021") {
		t.Errorf("sealed payload exposes passcode: %s", sealed)
	}
	if !strings.Contains(string(sealed), "enc:v1:") {
		t.Errorf("sealed payload missing enc:v1: marker: %s", sealed)
	}
	// Non-secret siblings must survive untouched.
	if !strings.Contains(string(sealed), "bridge") || !strings.Contains(string(sealed), "2000") {
		t.Errorf("sealed payload lost a non-secret field: %s", sealed)
	}

	opened, err := TransformSectionJSON(c, SectionMatter, sealed, false)
	if err != nil {
		t.Fatalf("TransformSectionJSON open: %v", err)
	}
	var got struct {
		NodeLabel     string `json:"node_label"`
		Commissioning struct {
			Passcode   uint32 `json:"passcode"`
			Iterations int    `json:"iterations"`
		} `json:"commissioning"`
	}
	if err := json.Unmarshal(opened, &got); err != nil {
		t.Fatalf("unmarshal opened: %v", err)
	}
	if got.Commissioning.Passcode != 20202021 {
		t.Errorf("passcode after open: %d want 20202021", got.Commissioning.Passcode)
	}
	if got.Commissioning.Iterations != 2000 {
		t.Errorf("iterations after open: %d want 2000", got.Commissioning.Iterations)
	}
	if got.NodeLabel != "bridge" {
		t.Errorf("node_label after open: %q want bridge", got.NodeLabel)
	}
}

// TestTransformSectionJSONNoTargetPassthrough verifies that sections with no
// struct target (SectionLocale, SectionSecurity) are returned byte-for-byte
// unchanged on both seal and open.
func TestTransformSectionJSONNoTargetPassthrough(t *testing.T) {
	t.Parallel()
	c := loadTestCipher(t)

	for _, sec := range []Section{SectionLocale, SectionSecurity} {
		t.Run(string(sec), func(t *testing.T) {
			t.Parallel()
			raw := []byte(`{"locale":"de"}`)

			sealed, err := TransformSectionJSON(c, sec, raw, true)
			if err != nil {
				t.Fatalf("seal: %v", err)
			}
			if !bytes.Equal(sealed, raw) {
				t.Errorf("seal changed payload for %s: got %s want %s", sec, sealed, raw)
			}

			opened, err := TransformSectionJSON(c, sec, raw, false)
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			if !bytes.Equal(opened, raw) {
				t.Errorf("open changed payload for %s: got %s want %s", sec, opened, raw)
			}
		})
	}
}

// TestTransformSectionJSONUnavailableCipherPassthrough verifies that an
// unavailable Cipher (zero-value &secret.Cipher{}) leaves values in plaintext
// on seal — resilient fallback per ADR 0027.
func TestTransformSectionJSONUnavailableCipherPassthrough(t *testing.T) {
	t.Parallel()
	unavailable := &secret.Cipher{}
	if unavailable.Available() {
		t.Fatal("expected unavailable cipher, got available")
	}

	raw := []byte(`{"broker_url":"tcp://x:1883","password":"hunter2","topic_base":"t"}`)

	sealed, err := TransformSectionJSON(unavailable, SectionMQTT, raw, true)
	if err != nil {
		t.Fatalf("seal with unavailable cipher: %v", err)
	}
	// With no key the password must survive unchanged (plaintext passthrough).
	if strings.Contains(string(sealed), "enc:v1:") {
		t.Errorf("unavailable cipher produced encrypted output: %s", sealed)
	}
	if !strings.Contains(string(sealed), "hunter2") {
		t.Errorf("unavailable cipher clobbered plaintext password: %s", sealed)
	}
}

// TestEveryConfigBackedSectionHasASealingTarget pins the reach of the at-rest
// secret transform (ADR 0027). TransformSectionJSON derives the paths it seals
// by reflecting over the struct sectionTarget returns; a section without one
// is silently skipped, so a cfg:"secret" field added to it later would be
// written to the database in the clear with nothing failing anywhere.
//
// The two exemptions are sections whose payload is not a config sub-tree at
// all: locale is a single language tag, and security is not config-backed
// (marshalSection reports ok=false for it) — neither can grow a secret leaf
// without first growing a struct, which lands here.
func TestEveryConfigBackedSectionHasASealingTarget(t *testing.T) {
	t.Parallel()

	exempt := map[Section]string{
		SectionLocale:   "single non-secret language tag, no config sub-tree",
		SectionSecurity: "not config-backed — marshalSection reports ok=false",
	}

	for _, sec := range AllSections() {
		if _, ok := exempt[sec]; ok {
			continue
		}
		if _, ok, err := marshalSection(sec, config.Default()); err != nil || !ok {
			t.Errorf("marshalSection(%s): ok=%v err=%v — a section that serialises "+
				"nothing belongs in the exempt list with a reason", sec, ok, err)
			continue
		}
		if sectionTarget(sec) == nil {
			t.Errorf("section %s is serialised into a config_sections row but has no "+
				"sealing target: a cfg:\"secret\" field added to it would be stored "+
				"in the clear", sec)
		}
	}
}

// TestTransformSectionJSONSealsURLsWithAHiddenPart pins that a URL which holds
// a login or a token is sealed, reads back the same, and stays legible in the
// database when it holds neither.
func TestTransformSectionJSONSealsURLsWithAHiddenPart(t *testing.T) {
	t.Parallel()
	c := loadTestCipher(t)
	for _, tc := range []struct {
		section Section
		payload string
		sealed  bool
	}{
		{"north.webhook", `{"url":"https://h/hook/T0ken"}`, true},
		{"north.webhook", `{"url":"https://h"}`, false},
		{"north.measurements", `{"endpoint":"http://u:T0ken@influx:8086"}`, true},
		{"north.measurements", `{"endpoint":"http://influx:8086/x"}`, false},
		{"north.rest", `{"tracing":{"otlp_endpoint":"http://u:T0ken@h"}}`, true},
	} {
		stored, err := TransformSectionJSON(c, tc.section, []byte(tc.payload), true)
		if err != nil {
			t.Fatal(err)
		}
		if sealed := strings.Contains(string(stored), "enc:v1:"); sealed != tc.sealed || sealed && strings.Contains(string(stored), "T0ken") {
			t.Errorf("%s is stored as %s", tc.payload, stored)
		}
		if opened, err := TransformSectionJSON(c, tc.section, stored, false); err != nil || string(opened) != tc.payload {
			t.Errorf("%s reads back as %s, %v", tc.payload, opened, err)
		}
	}
}

// TestDecodedNumberErrorHidesTheSecret pins that a secret which is no number
// does not reach the error, and with it the log.
func TestDecodedNumberErrorHidesTheSecret(t *testing.T) {
	t.Parallel()
	c := loadTestCipher(t)
	sealed, err := c.Seal("s3cret-text")
	if err != nil {
		t.Fatal(err)
	}
	_, err = TransformSectionJSON(c, "north.matter", []byte(`{"commissioning":{"passcode":"`+sealed+`"},"passcode":"`+sealed+`"}`), false)
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v", err)
	}
}
