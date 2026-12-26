// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"log/slog"
	"net"

	"github.com/SukramJ/openccu-loom/internal/auth"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/deployment"
)

// defaultSupervisorCIDR is the Home Assistant Supervisor's Docker subnet —
// the network Ingress requests originate from. Used when the operator does
// not pin a TrustedProxyCIDR.
const defaultSupervisorCIDR = "172.30.32.0/23"

// buildIngressTrust resolves the HA Ingress auth-passthrough policy (ADR 0044)
// from config + the resolved deployment. The returned value is inert (the
// middleware is a no-op) unless the feature resolves enabled AND the daemon
// runs as the Home Assistant add-on AND a valid trusted CIDR resolves.
//
// It emits a one-shot startup log so the security posture is visible: the
// passthrough is only safe while the add-on keeps `panel_admin: true` (the
// daemon does not check the user itself: it reads none of the X-Remote-User-*
// headers the Supervisor forwards).
func buildIngressTrust(cfg *config.Config, logger *slog.Logger) auth.IngressTrust {
	if logger == nil {
		logger = slog.Default()
	}
	hc := cfg.North.REST.Auth.HAIngress
	supervised := deploymentKind() == deployment.HAAddon
	// Tri-state: nil defaults to the deployment — ON in the HA add-on
	// (Ingress is admin-only via panel_admin: true), OFF elsewhere. An explicit
	// value overrides.
	enabled := supervised
	if hc.Enabled != nil {
		enabled = *hc.Enabled
	}
	if !enabled {
		return auth.IngressTrust{}
	}

	cidrStr := hc.TrustedProxyCIDR
	if cidrStr == "" {
		cidrStr = defaultSupervisorCIDR
	}
	_, cidr, err := net.ParseCIDR(cidrStr)
	if err != nil {
		logger.Warn("auth.ingress.bad_cidr — passthrough disabled",
			slog.String("cidr", cidrStr), slog.String("err", err.Error()))
		return auth.IngressTrust{}
	}

	role := ingressRole(hc.Role)
	if !supervised {
		// Enabled but not running as the add-on: the Supervisor-subnet trust
		// assumption does not hold, so the middleware stays inert.
		logger.Warn("auth.ingress.enabled_but_not_supervised — passthrough inert (not the supervised add-on)")
		return auth.IngressTrust{Enabled: true, Supervised: false, TrustedCIDR: cidr, Role: role}
	}
	logger.Warn("auth.ingress.enabled — HA Ingress requests from the trusted subnet are accepted as authenticated; security depends on config.yaml panel_admin: true",
		slog.String("trusted_cidr", cidrStr), slog.String("role", string(role)))
	return auth.IngressTrust{Enabled: true, Supervised: true, TrustedCIDR: cidr, Role: role}
}

// ingressRole maps the config role string to an [auth.Role]; unknown/empty
// defaults to admin (the common HA-admin case).
func ingressRole(s string) auth.Role {
	switch auth.Role(s) {
	case auth.RoleViewer:
		return auth.RoleViewer
	case auth.RoleOperator:
		return auth.RoleOperator
	default:
		return auth.RoleAdmin
	}
}
