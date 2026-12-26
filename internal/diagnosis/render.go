// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// Public returns the public variant of a full report: every identifier
// replaced by a token keyed by the report's salt, the salt itself
// omitted. The structured fields go first, so the free-text pass finds
// every identifier they name.
func Public(full *hmapi.DiagnosticReport, rules *RedactionRules) hmapi.DiagnosticReport {
	var r hmapi.DiagnosticReport
	b, _ := json.Marshal(full)
	_ = json.Unmarshal(b, &r)
	salt, _ := hex.DecodeString(r.Salt)
	red := rules.New(salt)

	r.Scope.Central = red.Token(classCentral, r.Scope.Central)
	r.Backend.Host = red.Token(classHost, r.Backend.Host)
	if r.Topology.AdvertisedHost != "" {
		r.Topology.AdvertisedHost = red.Token(classHost, r.Topology.AdvertisedHost)
	}
	for i := range r.Topology.Listeners {
		for j, p := range r.Topology.Listeners[i].Refused {
			if p.Peer != "" {
				r.Topology.Listeners[i].Refused[j].Peer = red.Token(classHost, p.Peer)
			}
		}
	}
	if r.Diagnosis != nil {
		for _, k := range slices.Sorted(maps.Keys(r.Diagnosis.Placeholders)) {
			if class, ok := rules.identifier[k]; ok && class != classURL {
				red.Token(class, r.Diagnosis.Placeholders[k])
			}
		}
	}
	if r.Scope.Device != "" {
		r.Scope.Device = red.Token("device", r.Scope.Device)
	}

	r.Scope.InterfaceID = red.Text(r.Scope.InterfaceID)
	for i := range r.Backend.Interfaces {
		r.Backend.Interfaces[i].ID = red.Text(r.Backend.Interfaces[i].ID)
	}
	for i := range r.Topology.Listeners {
		r.Topology.Listeners[i].Error = red.Text(r.Topology.Listeners[i].Error)
	}
	for i := range r.Steps {
		r.Steps[i].Name = red.Text(r.Steps[i].Name)
		r.Steps[i].Error = red.Text(r.Steps[i].Error)
	}
	for i := range r.Calls {
		r.Calls[i].Error = red.Text(r.Calls[i].Error)
	}
	for i := range r.Log {
		l := &r.Log[i]
		l.Message = red.Text(l.Message)
		for k, v := range l.Attrs {
			l.Attrs[k] = red.Attr(k, v)
		}
	}
	if d := r.Diagnosis; d != nil {
		for k, v := range d.Placeholders {
			d.Placeholders[k] = red.Attr(k, v)
		}
		d.Summary = red.Text(d.Summary)
		for i := range d.Steps {
			d.Steps[i].Text = red.Text(d.Steps[i].Text)
		}
		for i := range d.Evidence {
			d.Evidence[i] = red.Text(d.Evidence[i])
		}
	}
	for i := range r.Findings {
		r.Findings[i].Detail = red.Text(r.Findings[i].Detail)
	}
	publicCommands(&r, red)
	r.Variant = hmapi.ReportVariantPublic
	r.Salt = ""
	return r
}

// Markdown renders a report as issue text: the diagnosis, its steps and
// the evidence first, then the findings, the context and the timeline,
// with the calls and the log folded.
func Markdown(r *hmapi.DiagnosticReport) string {
	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	code := "no diagnosis"
	if r.Diagnosis != nil {
		code = r.Diagnosis.Code
	}
	w("## %s: %s\n\n", r.Kind, code)
	if d := r.Diagnosis; d != nil {
		w("%s\n\n", d.Summary)
		w("- responsibility: %s", d.Responsibility)
		if d.Likely {
			w(" (likely: inferred, not observed)")
		}
		w("\n- severity: %s\n", d.Severity)
		if len(d.Parent) > 0 {
			w("- parent: %s\n", strings.Join(d.Parent, " → "))
		}
		if len(d.Steps) > 0 {
			w("\n### Steps\n\n")
			for i, s := range d.Steps {
				w("%d. %s\n", i+1, s.Text)
			}
		}
		if len(d.Evidence) > 0 {
			w("\n### Evidence\n\n")
			for _, e := range d.Evidence {
				w("- `%s`\n", e)
			}
		}
	}
	markdownFindings(w, r)
	markdownCommands(w, r)
	markdownContext(w, r)
	markdownRecord(w, r)
	w("\n<sub>%s · %s · %s</sub>\n", r.Schema, r.ID, r.Variant)
	return b.String()
}

type mdWriter func(format string, args ...any)

func markdownFindings(w mdWriter, r *hmapi.DiagnosticReport) {
	if len(r.Findings) > 0 {
		w("\n### Probes\n\n| Probe | Result | Detail |\n|---|---|---|\n")
		for _, f := range r.Findings {
			w("| %s | %s | %s |\n", f.Probe, f.Result, cell(f.Detail))
		}
	}
}

func markdownContext(w mdWriter, r *hmapi.DiagnosticReport) {
	w("\n### Context\n\n")
	w("- scope: central `%s`", r.Scope.Central)
	if r.Scope.InterfaceID != "" {
		w(", interface `%s`", r.Scope.InterfaceID)
	}
	w("\n- trigger: %s, outcome: %s, window %s – %s\n", r.Trigger, r.Outcome,
		r.Start.Format("2006-01-02T15:04:05Z07:00"), r.End.Format("2006-01-02T15:04:05Z07:00"))
	w("- module: %s (%s, %s/%s)\n", r.Module.Version, r.Module.GoVersion, r.Module.OS, r.Module.Arch)
	w("- backend: %s", r.Backend.SystemType)
	if r.Backend.Product != "" {
		w(" %s", r.Backend.Product)
	}
	if r.Backend.Firmware != "" {
		w(" %s", r.Backend.Firmware)
	}
	w(" at `%s`\n", r.Backend.Host)
	for _, it := range r.Backend.Interfaces {
		w("  - `%s` %s via %s, tls=%t\n", it.ID, it.Type, it.Transport, it.TLS)
	}
	w("- advertised host: `%s` (%s), allow-list %t, deployment %s\n",
		r.Topology.AdvertisedHost, r.Topology.AdvertisedHostSource, r.Topology.AllowList, r.Topology.Deployment)
	for _, l := range r.Topology.Listeners {
		w("  - listener %s port %d bound=%t %s\n", l.Protocol, l.Port, l.Bound, l.Error)
		for _, p := range l.Refused {
			w("    - refused `%s` ×%d, last %s\n", p.Peer, p.Count, p.Last.Format("15:04:05"))
		}
	}
}

func markdownRecord(w mdWriter, r *hmapi.DiagnosticReport) {
	if len(r.Steps) > 0 {
		w("\n### Timeline\n\n| # | Time | Step | Result | Error |\n|---|---|---|---|---|\n")
		for _, s := range r.Steps {
			w("| %d | %s | %s | %s | %s |\n", s.Number, s.Start.Format("15:04:05.000"), cell(s.Name), s.Result, cell(s.Error))
		}
	}
	if len(r.Calls) > 0 {
		w("\n<details><summary>Calls (%d)</summary>\n\n| Time | Method | Interface | ms | Outcome | Fault |\n|---|---|---|---|---|---|\n", len(r.Calls))
		for _, c := range r.Calls {
			fault := ""
			if c.FaultCode != nil {
				fault = fmt.Sprintf("%d %s", *c.FaultCode, c.Error)
			} else if c.Error != "" {
				fault = c.Error
			}
			w("| %s | %s | %s | %d | %s | %s |\n", c.At.Format("15:04:05.000"), c.Method, c.Interface, c.DurationMS, c.Outcome, cell(fault))
		}
		w("\n</details>\n")
	}
	if len(r.Log) > 0 {
		w("\n<details><summary>Log (%d)</summary>\n\n```\n", len(r.Log))
		for _, l := range r.Log {
			w("%s %s %s", l.At.Format("15:04:05.000"), l.Level, l.Message)
			for _, k := range slices.Sorted(maps.Keys(l.Attrs)) {
				w(" %s=%s", k, l.Attrs[k])
			}
			w("\n")
		}
		w("```\n\n</details>\n")
	}
	for _, t := range r.Truncated {
		w("\n_%s: %d entries cut by the size cap._\n", t.Section, t.Dropped)
	}
}

// cell makes s safe for one Markdown table cell.
func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.Join(strings.Fields(s), " ")
}
