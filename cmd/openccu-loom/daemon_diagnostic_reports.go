// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"runtime"
	"strings"

	"github.com/SukramJ/openccu-loom/internal/audit"
	"github.com/SukramJ/openccu-loom/internal/build"
	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/diagnosis"
	"github.com/SukramJ/openccu-loom/internal/netroute"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// reportEnv is the host side of a CCU diagnostic report (ADR 0098): what
// the daemon knows about a central beyond its recorder. The report service
// exists before the central registry and the callback receiver (the
// recorders it serves are built with the registry), so the two are filled
// in once they exist; the service reads them only when a cut arrives,
// which needs a running south-bound side.
type reportEnv struct {
	cfg *config.Config
	// reg and cb are filled in by runDaemon as soon as each exists.
	reg *central.Registry
	cb  *callbackReceiver
}

// env returns the facts of central.
func (e *reportEnv) env(name string) diagnosis.Env {
	env := diagnosis.Env{
		Module: hmapi.ReportModule{
			Version: build.Version, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		},
		Interfaces:             map[string]hmapi.ReportInterface{},
		AdvertisedHostOverride: e.cfg.Callback.PublicHost != "",
		AllowList:              e.cfg.Callback.SourceIPsRestricted(),
		Deployment:             string(deploymentKind()),
		Container:              inContainer(),
		LocalAddrs:             netroute.LocalAddrs,
		EgressTo:               netroute.EgressToward,
		Listeners:              e.listeners(),
	}
	if e.cb != nil {
		env.Refusals = e.cb.refusals
	}
	cc := e.centralConfig(name)
	if cc == nil {
		return env
	}
	env.SystemType = string(cc.SystemType)
	if env.SystemType == "" {
		env.SystemType = string(hmenum.SystemTypeCCU)
	}
	if e.reg != nil {
		if u, ok := e.reg.Get(name); ok {
			si := u.SystemInformation()
			env.Product, env.Firmware = si.Model, si.Version
			env.Phase = string(u.Readiness().Phase)
		}
	}
	for _, spec := range cc.Interfaces {
		// The transport comes with the recorder's topology, where the
		// south profile decides it.
		iface := hmenum.Interface(strings.TrimSpace(spec.Name))
		id := central.WireInterfaceID(name, iface)
		env.Interfaces[id] = hmapi.ReportInterface{ID: id, Type: string(iface), TLS: cc.TLS}
	}
	return env
}

// centralConfig returns the configuration of central name, nil when the
// daemon's configuration does not name it.
func (e *reportEnv) centralConfig(name string) *config.CentralConfig {
	for i := range e.cfg.Centrals {
		if e.cfg.Centrals[i].Name == name {
			return &e.cfg.Centrals[i]
		}
	}
	return nil
}

// listeners reports the two callback listeners: effective port and bind
// error.
func (e *reportEnv) listeners() []hmapi.ReportListener {
	if e.cb == nil {
		return nil
	}
	x := hmapi.ReportListener{Protocol: "xmlrpc", Port: e.cb.xmlrpcPort(), Bound: e.cb.xmlrpcPort() > 0}
	if e.cb.xmlrpcErr != nil {
		x.Error = e.cb.xmlrpcErr.Error()
	}
	b := hmapi.ReportListener{Protocol: "binrpc", Port: e.cb.binrpcPort(), Bound: e.cb.binrpcPort() > 0}
	if e.cb.binrpcErr != nil {
		b.Error = e.cb.binrpcErr.Error()
	}
	return []hmapi.ReportListener{x, b}
}

// recorder returns the diagnosis recorder of central name.
func (e *reportEnv) recorder(name string) (*diagnosis.Recorder, bool) {
	if e.reg == nil {
		return nil, false
	}
	u, ok := e.reg.Get(name)
	if !ok {
		return nil, false
	}
	return u.Diagnoses, true
}

// inContainer reports a container or a Kubernetes pod, by the markers the
// runtimes leave.
func inContainer() bool {
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// wireDiagnosticReports builds the report service over the daemon
// database. It returns nil when there is no database or the shared rules
// do not load: the recorders then cut no report, and the diagnoses carry
// no report id.
func wireDiagnosticReports(ctx context.Context, db *sql.DB, env *reportEnv, auditRec audit.Recorder, logger *slog.Logger) *diagnosis.Reports {
	if db == nil {
		return nil
	}
	rules, err := diagnosis.LoadRedactionRules()
	if err != nil {
		logger.Error("diagnosis.reports.rules", slog.String("err", err.Error()))
		return nil
	}
	cat, err := diagnosis.LoadCatalog()
	if err != nil {
		logger.Error("diagnosis.reports.catalog", slog.String("err", err.Error()))
		return nil
	}
	svc, err := diagnosis.NewReports(ctx, &diagnosis.ReportsConfig{
		Store:    sqlitestore.NewDiagnosticReportsStore(db),
		Rules:    rules,
		Catalog:  cat,
		Env:      env.env,
		Recorder: env.recorder,
		Logger:   logger,
		Audit:    auditRec,
	})
	if err != nil {
		logger.Error("diagnosis.reports.start", slog.String("err", err.Error()))
		return nil
	}
	return svc
}

// reportSink is svc as the recorders' sink: nil when there is no service,
// so a recorder never holds a typed-nil sink.
func reportSink(svc *diagnosis.Reports) diagnosis.ReportSink {
	if svc == nil {
		return nil
	}
	return svc
}
