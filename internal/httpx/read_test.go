// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package httpx

import (
	"bytes"
	"testing"
)

// endless is a peer that never stops sending; it counts what was taken.
type endless struct{ taken int64 }

func (e *endless) Read(p []byte) (int, error) {
	e.taken += int64(len(p))
	return len(p), nil
}

// TestReadLimitedStopsAnEndlessBody: a body past the limit is refused after
// one byte more than the limit; one of exactly the limit is returned whole.
func TestReadLimitedStopsAnEndlessBody(t *testing.T) {
	t.Parallel()
	const limit = 4096
	var body endless
	if _, err := ReadLimited(&body, limit); err == nil {
		t.Error("an endless body was accepted")
	}
	if body.taken != limit+1 {
		t.Errorf("read %d bytes, want %d", body.taken, limit+1)
	}
	want := bytes.Repeat([]byte{1}, limit)
	if got, err := ReadLimited(bytes.NewReader(want), limit); err != nil || !bytes.Equal(got, want) {
		t.Errorf("a body of exactly the limit: %d bytes, %v", len(got), err)
	}
}
