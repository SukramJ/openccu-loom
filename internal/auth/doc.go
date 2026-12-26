// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package auth implements the authentication surface every north-
// bound adapter shares: identity resolution, credential validation,
// and the two HTTP middlewares the REST router composes (Resolve +
// Require).
//
// Schemes:
//   - HTTP Basic, backed by the [UserStore]
//   - Bearer (API Token), backed by the [TokenStore]
//   - the session cookie, backed by the [SessionStore]
//   - the passthrough resolvers of ingress.go and occulite.go
package auth
