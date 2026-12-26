// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SukramJ/openccu-loom/pkg/hmapi"
)

// MaxReportBytes caps a report's JSON rendering; what the cap cuts is
// named in the report's truncated list.
const MaxReportBytes = 2 << 20

// The probes of kind ccu-reachability (§2.2 of
// notes/concepts/diagnostic-reports-concept.md; ADR 0098).
const (
	ProbeReGaReady             = "rega-ready"
	ProbeListenersBound        = "callback-listeners-bound"
	ProbeContainerNetwork      = "container-network"
	ProbeAdvertisedHostLocal   = "advertised-host-local"
	ProbeAdvertisedHostRoute   = "advertised-host-route"
	ProbePingPongRoundTrip     = "ping-pong-round-trip"
	ProbeCCUAuth               = "ccu-auth"
	ProbeCallbackSourceAllowed = "callback-source-allowed"
)

// Env is what the host knows about a central beyond the recorder's cut:
// the software, the backend and the callback topology. The composition
// root supplies it per central.
type Env struct {
	Module     hmapi.ReportModule
	SystemType string
	Product    string
	Firmware   string
	// Interfaces maps a central-scoped interface id to its type, transport
	// and TLS flag.
	Interfaces map[string]hmapi.ReportInterface
	Listeners  []hmapi.ReportListener
	// Refusals is the callback receiver's log of refused connections; nil
	// when no receiver runs.
	Refusals *RefusalLog
	// AdvertisedHostOverride reports that the advertised host is the
	// operator's override rather than the egress detection.
	AdvertisedHostOverride bool
	AllowList              bool
	Deployment             string
	// Container reports that the daemon runs in a container.
	Container bool
	// LocalAddrs lists this host's addresses, loopback included; nil when
	// they cannot be read.
	LocalAddrs func() []netip.Addr
	// Phase is the central's readiness phase.
	Phase string
	// EgressTo returns the local address the kernel picks toward host; ""
	// when it cannot be determined.
	EgressTo func(host string) string
}

// Assemble renders a cut into a full report. Its diagnosis texts are the
// catalogue's English ones: a report is written for an issue; a surface
// that shows it localised reads the code through the catalogue.
func Assemble(c *Cut, env *Env, cat *Catalog, salt []byte) hmapi.DiagnosticReport {
	kind := c.Kind
	if kind == "" {
		kind = KindCCUReachability
	}
	r := hmapi.DiagnosticReport{
		Schema:  hmapi.ReportSchemaID,
		ID:      c.ID,
		Kind:    kind,
		Variant: hmapi.ReportVariantFull,
		Scope:   hmapi.DiagnosisScope{Central: c.Central, InterfaceID: c.InterfaceID},
		Trigger: c.Trigger,
		Start:   c.Start.UTC(),
		End:     c.End.UTC(),
		Outcome: c.Outcome,
		Module:  env.Module,
		Backend: hmapi.ReportBackend{
			SystemType: env.SystemType,
			Host:       c.Host,
			Product:    env.Product,
			Firmware:   env.Firmware,
			Interfaces: []hmapi.ReportInterface{},
		},
		Topology: topologyOf(c, env),
		Steps:    nonNilSlice(c.Steps),
		Calls:    nonNilSlice(c.Calls),
		Log:      nonNilSlice(c.Log),
		Compact:  c.Compact,
		Salt:     hex.EncodeToString(salt),
	}
	for _, it := range c.Interfaces {
		ri, ok := env.Interfaces[it.ID]
		if !ok {
			ri = hmapi.ReportInterface{ID: it.ID}
		}
		ri.ID = it.ID
		if it.Transport != "" {
			ri.Transport = it.Transport
		}
		r.Backend.Interfaces = append(r.Backend.Interfaces, ri)
	}
	if c.Diagnosis != nil {
		r.Diagnosis = diagnosisOf(c, cat)
	}
	if cc := c.Command; cc != nil {
		r.Scope.Device = cc.Address
		r.Target = commandTargetOf(cc, env.Phase)
		r.Commands = commandsOf(cc)
		// The probes are those of the reachability kind; a command report
		// carries its evidence in the writes.
		r.Findings = []hmapi.ReportFinding{}
		return r
	}
	r.Findings = Probe(c, env)
	return r
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func topologyOf(c *Cut, env *Env) hmapi.ReportTopology {
	t := hmapi.ReportTopology{
		Listeners:  nonNilSlice(slices.Clone(env.Listeners)),
		AllowList:  env.AllowList,
		Deployment: env.Deployment,
	}
	refused, _, _ := env.Refusals.refusalsIn(c.Start, c.End)
	for i := range t.Listeners {
		t.Listeners[i].Refused = refused[t.Listeners[i].Protocol]
	}
	switch {
	case c.AdvertisedHost == nil:
		t.AdvertisedHostSource = "none"
	case *c.AdvertisedHost == "":
		t.AdvertisedHostSource = "undetermined"
	case env.AdvertisedHostOverride:
		t.AdvertisedHost, t.AdvertisedHostSource = *c.AdvertisedHost, "override"
	default:
		t.AdvertisedHost, t.AdvertisedHostSource = *c.AdvertisedHost, "egress"
	}
	return t
}

// diagnosisOf is the cut's diagnosis with the catalogue's English texts,
// its placeholders filled, and the evidence of the signal records.
func diagnosisOf(c *Cut, cat *Catalog) *hmapi.ReportDiagnosis {
	d := c.Diagnosis
	rd := &hmapi.ReportDiagnosis{
		Code:           d.Code,
		Parent:         nonNilSlice(slices.Clone(d.Parent)),
		Responsibility: d.Responsibility,
		Shared:         nonNilSlice(slices.Clone(d.Shared)),
		Likely:         d.Likely,
		Severity:       d.Severity,
		Steps:          []hmapi.ReportGuideStep{},
		Evidence:       evidenceOf(c),
		Placeholders:   maps.Clone(d.Placeholders),
	}
	if rd.Placeholders == nil {
		rd.Placeholders = map[string]string{}
	}
	if e, ok := cat.entry(d.Code); ok {
		rd.Summary = fill(e.Summary["en"], d.Placeholders)
		for _, st := range e.Steps {
			rd.Steps = append(rd.Steps, hmapi.ReportGuideStep{ID: st.ID, Text: fill(st.Text["en"], d.Placeholders)})
		}
	}
	return rd
}

// fill replaces every {name} of text by its placeholder value.
func fill(text string, ph map[string]string) string {
	for k, v := range ph {
		text = strings.ReplaceAll(text, "{"+k+"}", v)
	}
	return text
}

// evidenceOf lists the signal records the verdict rests on, one line per
// field and interface.
func evidenceOf(c *Cut) []string {
	if c.Command != nil {
		return commandEvidence(c.Command)
	}
	ev := []string{}
	for _, id := range slices.Sorted(maps.Keys(c.Signals)) {
		s := c.Signals[id]
		add := func(k, v string) { ev = append(ev, id+": "+k+"="+v) }
		add("failure_reason", string(s.FailureReason))
		if s.ReGaMarker != nil {
			add("rega_marker", string(*s.ReGaMarker))
		}
		if s.Init != nil {
			add("init", string(*s.Init))
		}
		add("pong_missed", strconv.Itoa(s.PongMissed))
		add("listener_bound", strconv.FormatBool(s.ListenerBound))
		if s.CCUError != nil {
			add("ccu_error", strconv.Itoa(s.CCUError.Code)+" "+s.CCUError.Message)
		}
		if s.Stop != nil {
			add("stop", string(*s.Stop))
		}
	}
	return ev
}

// Probe runs the probes of kind ccu-reachability on a cut. A probe that
// cannot decide reports [hmapi.FindingResultProbeNoRun] with its reason,
// never a pass.
func Probe(c *Cut, env *Env) []hmapi.ReportFinding {
	local := probeAdvertisedLocal(c, env)
	route := probeAdvertisedRoute(c, env)
	return []hmapi.ReportFinding{
		probeReGa(c), probeListeners(c), probeContainer(env, route), local, route, probePingPong(c), probeAuth(c),
		probeSourceAllowed(c, env),
	}
}

// probeSourceAllowed reads the receiver's refusals passively. A failure
// names no code: the allow-list is the resolved CCU hosts, so a refused
// peer may be the CCU sending from another address (NAT, a second
// interface) as well as any other host, and only the operator can tell.
func probeSourceAllowed(c *Cut, env *Env) hmapi.ReportFinding {
	if !env.AllowList {
		return pass(ProbeCallbackSourceAllowed, "the allow-list is off: every source is accepted")
	}
	if env.Refusals == nil {
		return notRun(ProbeCallbackSourceAllowed, "no callback receiver runs")
	}
	byListener, total, truncated := env.Refusals.refusalsIn(c.Start, c.End)
	if total == 0 {
		if truncated {
			return notRun(ProbeCallbackSourceAllowed, "the refusal log no longer reaches back to the window's start")
		}
		return pass(ProbeCallbackSourceAllowed, "no connection was refused in the window")
	}
	peers, parts := 0, []string{}
	for _, l := range slices.Sorted(maps.Keys(byListener)) {
		n := 0
		for _, p := range byListener[l] {
			n += p.Count
		}
		peers += len(byListener[l])
		parts = append(parts, fmt.Sprintf("%s %d", l, n))
	}
	atLeast := ""
	if truncated {
		atLeast = "at least "
	}
	return fail(ProbeCallbackSourceAllowed, fmt.Sprintf(
		"the allowed callback sources refused %s%d connection(s) from %d peer(s) (%s); a CCU that sends from an address other than its configured host is refused too",
		atLeast, total, peers, strings.Join(parts, ", "),
	), "")
}

func notRun(probe, why string) hmapi.ReportFinding {
	return hmapi.ReportFinding{Probe: probe, Result: hmapi.FindingResultProbeNoRun, Detail: why}
}

func pass(probe, detail string) hmapi.ReportFinding {
	return hmapi.ReportFinding{Probe: probe, Result: hmapi.FindingResultPass, Detail: detail}
}

func fail(probe, detail, code string) hmapi.ReportFinding {
	return hmapi.ReportFinding{Probe: probe, Result: hmapi.FindingResultFail, Detail: detail, Diagnosis: code}
}

func anySignal(c *Cut) (Signals, bool) {
	for _, id := range slices.Sorted(maps.Keys(c.Signals)) {
		return c.Signals[id], true
	}
	return Signals{}, false
}

func probeReGa(c *Cut) hmapi.ReportFinding {
	s, ok := anySignal(c)
	if !ok || s.ReGaMarker == nil {
		return notRun(ProbeReGaReady, "no boot-marker outcome recorded in this window")
	}
	switch *s.ReGaMarker {
	case MarkerServing:
		return pass(ProbeReGaReady, "the boot marker answers OK")
	case MarkerNotServing:
		return fail(ProbeReGaReady, "the boot marker answers, not OK", "ccu-booting")
	case MarkerNoAnswer:
		return fail(ProbeReGaReady, "the boot marker does not answer", "ccu-unreachable")
	default:
		return notRun(ProbeReGaReady, "this system type has no boot marker")
	}
}

func probeListeners(c *Cut) hmapi.ReportFinding {
	if len(c.Signals) == 0 {
		return notRun(ProbeListenersBound, "no interface in scope")
	}
	var unbound []string
	for _, id := range slices.Sorted(maps.Keys(c.Signals)) {
		if !c.Signals[id].ListenerBound {
			unbound = append(unbound, id)
		}
	}
	if len(unbound) > 0 {
		return fail(ProbeListenersBound, "no listener bound for "+strings.Join(unbound, ", "), "callback-port-unavailable")
	}
	return pass(ProbeListenersBound, "every interface in scope has its listener")
}

func probeContainer(env *Env, route hmapi.ReportFinding) hmapi.ReportFinding {
	if !env.Container {
		return pass(ProbeContainerNetwork, "not running in a container")
	}
	switch route.Result {
	case hmapi.FindingResultPass:
		return pass(ProbeContainerNetwork, "running in a container; the advertised host is the route toward the CCU")
	case hmapi.FindingResultFail:
		return fail(ProbeContainerNetwork, "running in a container; the advertised host is not the route toward the CCU", "")
	default:
		return notRun(ProbeContainerNetwork, "running in a container; the route toward the CCU is unknown")
	}
}

func advertised(c *Cut) (host, why string, ok bool) {
	switch {
	case c.AdvertisedHost == nil:
		return "", "the central needs no callback", false
	case *c.AdvertisedHost == "":
		return "", "the advertised host could not be determined", false
	}
	return *c.AdvertisedHost, "", true
}

func probeAdvertisedLocal(c *Cut, env *Env) hmapi.ReportFinding {
	host, why, ok := advertised(c)
	if !ok {
		return notRun(ProbeAdvertisedHostLocal, why)
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return notRun(ProbeAdvertisedHostLocal, "the advertised host is a name, not an address")
	}
	if env.LocalAddrs == nil {
		return notRun(ProbeAdvertisedHostLocal, "this host's addresses could not be read")
	}
	if slices.Contains(env.LocalAddrs(), a.Unmap()) || a.IsLoopback() {
		return pass(ProbeAdvertisedHostLocal, "the advertised host "+host+" is an address of this host")
	}
	// Behind NAT this is legitimate, so the finding names no code.
	return fail(ProbeAdvertisedHostLocal, "the advertised host "+host+" is not an address of this host", "")
}

func probeAdvertisedRoute(c *Cut, env *Env) hmapi.ReportFinding {
	host, why, ok := advertised(c)
	if !ok {
		return notRun(ProbeAdvertisedHostRoute, why)
	}
	if env.EgressTo == nil || c.Host == "" {
		return notRun(ProbeAdvertisedHostRoute, "the route toward the CCU cannot be read")
	}
	egress := env.EgressTo(c.Host)
	if egress == "" {
		return notRun(ProbeAdvertisedHostRoute, "no route toward "+c.Host)
	}
	if egress == host {
		return pass(ProbeAdvertisedHostRoute, "the advertised host is the local address toward "+c.Host)
	}
	return fail(ProbeAdvertisedHostRoute, fmt.Sprintf("the local address toward %s is %s, the advertised host is %s", c.Host, egress, host), "")
}

func probePingPong(c *Cut) hmapi.ReportFinding {
	var missed []string
	for _, id := range slices.Sorted(maps.Keys(c.Signals)) {
		if c.Signals[id].PongMissed > 0 {
			missed = append(missed, id)
		}
	}
	if len(missed) > 0 {
		return fail(ProbePingPongRoundTrip, "keep-alive PONGs overdue on "+strings.Join(missed, ", "), "callback-unreachable-from-ccu")
	}
	var rtts []string
	for _, id := range slices.Sorted(maps.Keys(c.LastPong)) {
		rtts = append(rtts, id+" "+c.LastPong[id].Round(time.Millisecond).String())
	}
	if len(rtts) == 0 {
		// The connection pings on its own schedule and credits a PONG to
		// the ping it owes; an on-demand ping is not offered.
		return notRun(ProbePingPongRoundTrip, "no keep-alive PONG observed yet")
	}
	return pass(ProbePingPongRoundTrip, "last keep-alive round trip: "+strings.Join(rtts, ", "))
}

func probeAuth(c *Cut) hmapi.ReportFinding {
	for _, id := range slices.Sorted(maps.Keys(c.Signals)) {
		if c.Signals[id].FailureReason == FailureAuth {
			return fail(ProbeCCUAuth, "the CCU refused the central's credentials", "ccu-auth-refused")
		}
	}
	n := 0
	for _, v := range c.CallsOK {
		n += v
	}
	if n > 0 {
		return pass(ProbeCCUAuth, strconv.Itoa(n)+" calls succeeded since the bring-up")
	}
	// A login of its own would take a CCU session; the probe reads the
	// central's calls instead.
	return notRun(ProbeCCUAuth, "no call succeeded or was refused in this window")
}

// Fit shortens r until its JSON rendering is at most limit bytes: the log
// first, then the calls, then the steps, each from the middle so the
// start and the end of the window stay; every cut is named.
func Fit(r *hmapi.DiagnosticReport, limit int) {
	size := func() int {
		b, _ := json.Marshal(r)
		return len(b)
	}
	for range 64 {
		over := size() - limit
		if over <= 0 {
			return
		}
		switch {
		case len(r.Log) > 0:
			r.Log = dropMiddle(r, "log", r.Log, over)
		case len(r.Calls) > 0:
			r.Calls = dropMiddle(r, "calls", r.Calls, over)
		case len(r.Steps) > 0:
			r.Steps = dropMiddle(r, "steps", r.Steps, over)
		default:
			return
		}
	}
}

// dropMiddle drops entries from the middle of list, about enough to win
// over bytes, at least one.
func dropMiddle[T any](r *hmapi.DiagnosticReport, section string, list []T, over int) []T {
	b, _ := json.Marshal(list)
	per := max(len(b)/max(len(list), 1), 1)
	n := min(max(over/per+1, 1), len(list))
	mid := (len(list) - n) / 2
	out := slices.Delete(slices.Clone(list), mid, mid+n)
	for i := range r.Truncated {
		if r.Truncated[i].Section == section {
			r.Truncated[i].Dropped += n
			return out
		}
	}
	r.Truncated = append(r.Truncated, hmapi.ReportTruncation{Section: section, Dropped: n})
	return out
}
