// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package rest

import (
	"net/http"

	"thingfabric.dev/go-fabric-ui/fabricui"
)

// NodeAPI mounts go-fabric-ui's node routes under o.Prefix on a mux of
// their own and returns it, with one loom rule set: the node's own window
// may be replaced.
//
// An uncommissioned node opens its own commissioning window at start
// (go-fabric's facade, adopted in ADR 0084 phase 3) — on the configured
// credentials, or on credentials nobody holds when none are configured.
// Without the rule, go-fabric-ui's POST /node/pairing/window answers 409
// while any window is open, so the operator's first request after a boot
// is refused by the boot window, and with no configured passcode the
// bridge cannot be paired at all until that window times out.
//
// fabricui.Options.ReplaceOwnWindow replaces the node's own window — the
// boot window, go-fabric's reopened one, and an operator window past its
// duration — and still answers 409 for an operator window that runs and
// for a commissioner's (AdministratorCommissioning) window. The handler
// decides it after the request's admission, body, duration and topology
// checks, under the lock that serialises the opens, so a refused request
// leaves the window as it was.
func NodeAPI(o fabricui.Options) (http.Handler, error) {
	o.ReplaceOwnWindow = true
	mux := http.NewServeMux()
	if err := fabricui.Mount(mux, o); err != nil {
		return nil, err
	}
	return mux, nil
}
