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

// defaultSupervisorCIDR is the address of the Home Assistant Supervisor on its
// Docker network, the one host Ingress requests come from
// (../supervisor/supervisor/docker/network.py:188). The rest of that network
// belongs to the other add-ons, which are not the Supervisor. Used when the
// operator does not pin a TrustedProxyCIDR.
const defaultSupervisorCIDR = "172.30.32.2/32"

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
	enabled, supervised := ingressLoginEnabled(cfg)
	if !enabled {
		return auth.IngressTrust{}
	}

	cidrStr := hc.TrustedProxyCIDR
	if cidrStr == "" {
		cidrStr = defaultSupervisorCIDR
	}
	_, cidr, err := net.ParseCIDR(cidrStr)
	if err != nil {
		// The default trusts the one address no installation can do without.
		// Switching the login off instead would lock out an add-on whose
		// operator has no other one.
		logger.Warn("auth.ingress.bad_cidr — using the Supervisor's address",
			slog.String("cidr", cidrStr), slog.String("err", err.Error()))
		cidrStr = defaultSupervisorCIDR
		_, cidr, _ = net.ParseCIDR(cidrStr) // a valid constant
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

// ingressLoginEnabled resolves the switch of the passthrough and whether the
// daemon runs as the Home Assistant add-on, without which it stays inert.
//
// Tri-state: nil defaults to the deployment — ON in the HA add-on (Ingress is
// admin-only via panel_admin: true), OFF elsewhere. An explicit value
// overrides.
func ingressLoginEnabled(cfg *config.Config) (enabled, supervised bool) {
	supervised = deploymentKind() == deployment.HAAddon
	if e := cfg.North.REST.Auth.HAIngress.Enabled; e != nil {
		return *e, supervised
	}
	return supervised, supervised
}

// ingressPort is the port the Supervisor's proxy asks, the fixed ingress_port
// of packaging/ha-addon/openccu-loom/config.yaml.
const ingressPort = "8119"

// ingressLoginActive reports whether an operator can log in through Home
// Assistant. With the REST port moved the sidebar panel reaches nothing, and
// the direct address is the only way in.
func ingressLoginActive(cfg *config.Config) bool {
	enabled, supervised := ingressLoginEnabled(cfg)
	if !enabled || !supervised {
		return false
	}
	_, port, err := net.SplitHostPort(cfg.North.REST.Listen)
	return err == nil && port == ingressPort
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
