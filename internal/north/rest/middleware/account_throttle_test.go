// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestAnIPv6NetworkSharesABudget pins that a host which picks a new address
// of its /64 for every attempt runs into a limit, whatever names it tries,
// while another network and an address known from a login are not affected.
func TestAnIPv6NetworkSharesABudget(t *testing.T) {
	t.Parallel()
	limiter := NewLoginRateLimiter()
	from := func(address string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", http.NoBody)
		r.RemoteAddr = "[" + address + "]:1"
		return r
	}
	const known = "2001:db8::ffff"
	attempt, wait := limiter.ReserveAccount(from(known), "anna")
	if wait > 0 {
		t.Fatal("first attempt refused")
	}
	attempt.Succeeded()

	allowed := 0
	for i := range 100 {
		if ok, _ := limiter.allow(limiter.clientIP(from(fmt.Sprintf("2001:db8::%x", i+1)))); ok {
			allowed++
		}
	}
	if allowed < networkBurst || allowed > networkBurst+10 {
		t.Errorf("%d of 100 attempts allowed, want about %d", allowed, networkBurst)
	}
	if ok, _ := limiter.allow("2001:db8:0:1::1"); !ok {
		t.Error("another network is refused")
	}
	if ok, _ := limiter.allow(known); !ok {
		t.Error("the known address is refused")
	}
}
