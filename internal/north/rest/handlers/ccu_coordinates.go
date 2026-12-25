// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package handlers

import (
	"context"

	"github.com/SukramJ/openccu-loom/internal/auth"
)

// hideCCUCoordinates reports whether the caller must not see a configured
// CCU's network coordinates — its host, hostname, WebUI URL and
// per-interface ports. The serial follows its own, lower bar
// ([hideCCUSerial]).
//
// The rule has one definition because the values leave the daemon through
// several projections: the sanitized config snapshot and the CCU system report
// ask this function, [maskCentralRow] applies the same role test to
// `/centrals`, and the LAN discovery list is served to admins only. A
// projection that carries one of the values and does not narrow it opens the
// policy for all of them.
//
// Why admin and not operator: an operator drives devices, an admin owns the
// deployment. Knowing which host answers on which port is deployment
// knowledge — it is what an attacker who has phished a viewer session needs to
// reach the CCU directly, bypassing this daemon's own authorization entirely.
//
// An absent identity means authentication is switched off for this daemon;
// there is no viewer to distinguish from an admin then, so nothing is hidden.
func hideCCUCoordinates(ctx context.Context) bool {
	id, ok := auth.IdentityFrom(ctx)
	return ok && !id.HasRole(auth.RoleAdmin)
}

// hideCCUSerial reports whether the caller must not see a configured CCU's
// serial. Operators see it, viewers do not.
//
// The serial identifies the appliance but does not say where it is reached,
// and a client that drives devices needs it as its stable key: the Home
// Assistant integration keys its config entry and every hub routing key on
// it. Paired credentials are never admin — neither the daemon's own pairing
// nor a box token paired at an openccu-lite box (ADR 0080) — so an admin-only
// serial left every paired client unable to finish its setup.
func hideCCUSerial(ctx context.Context) bool {
	id, ok := auth.IdentityFrom(ctx)
	return ok && !id.HasRole(auth.RoleOperator)
}
