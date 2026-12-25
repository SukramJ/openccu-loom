// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Package oidc implements the OpenID Connect login flow with PKCE
// (RFC 7636 + RFC 8252):
//
//   - `/api/v1/auth/oidc/start` starts the authorization-code flow by redirecting
//     the browser to the IdP.
//   - `/api/v1/auth/oidc/callback` receives the authorization code, swaps
//     it for tokens, validates the ID token, and issues a local
//     session.
//
// `Issuer`, `ClientID` and `RedirectURL` are required.
// Every other endpoint comes from the well-known document at
// `<issuer>/.well-known/openid-configuration`.
package oidc
