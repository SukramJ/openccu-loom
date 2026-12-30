// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package diagnosis

import (
	"context"
	"encoding/json"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"sukramj.dev/go-hmrpc/ccu"

	"github.com/SukramJ/openccu-loom/internal/central/events"
	"github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/pkg/hmapi"
	"github.com/SukramJ/openccu-loom/pkg/hmevent"
)

func mustRules(t *testing.T) *RedactionRules {
	t.Helper()
	rs, err := LoadRedactionRules()
	if err != nil {
		t.Fatalf("LoadRedactionRules: %v", err)
	}
	return rs
}

// Every identifier class of the rule list leaves no trace of its value in
// the public variant: structured through its attribute key, and in free
// text once the structured pass made it known (or by its pattern).
func TestRedactorReplacesEveryIdentifierClass(t *testing.T) {
	t.Parallel()
	rs := mustRules(t)
	cases := []struct {
		class, key, value, tokenPrefix string
	}{
		{"host", "host", "ccu3-wohnzimmer.fritz.box", "host#"},
		{"host-ip", "host", "192.168.17.4", "ipv4-private#"},
		{"ccu_serial", "serial", "PEQ0123456", "ccu_serial#"},
		{"device", "address", "00021BE9957782:4", "device#"},
		{"sysvar", "sysvar", "Anwesenheit Markus", "sysvar#"},
		{"program", "program", "Rollladen abends", "program#"},
		{"central", "central", "wohnzimmer", "central#"},
		{"url", "url", "https://user:pw@ccu.example.net:2001/api?sid=abc", "https://host#"},
	}
	for _, tc := range cases {
		t.Run(tc.class, func(t *testing.T) {
			t.Parallel()
			red := rs.New(nil)
			got := red.Attr(tc.key, tc.value)
			if !strings.HasPrefix(got, tc.tokenPrefix) {
				t.Fatalf("Attr(%s, %q) = %q, want a %s token", tc.key, tc.value, got, tc.tokenPrefix)
			}
			text := red.Text("failed at " + tc.value + " again")
			if strings.Contains(text, tc.value) {
				t.Fatalf("Text kept the identifier: %q", text)
			}
		})
	}
	// Pattern-only classes, never named by a key.
	patterns := []struct{ class, text, leak string }{
		{"device", "event from 0021BE9957782F:1 dropped", "0021BE9957782F"},
		{"mac", "peer b8:27:eb:12:34:56 seen", "b8:27:eb:12:34:56"},
		{"opaque", "token 0123456789abcdef0123456789abcdef01 refused", "0123456789abcdef0123456789abcdef01"},
		{"ip", "dial tcp 10.1.2.3:2010: refused", "10.1.2.3"},
		{"url", "GET http://ccu.local/config.cgi failed", "ccu.local"},
	}
	for _, tc := range patterns {
		got := rs.New(nil).Text(tc.text)
		if strings.Contains(got, tc.leak) {
			t.Errorf("%s: Text(%q) = %q, kept %q", tc.class, tc.text, got, tc.leak)
		}
	}
}

// An interface id keeps the interface name and loses the central part.
func TestRedactorKeepsTheInterfaceNameOfAnInterfaceID(t *testing.T) {
	t.Parallel()
	red := mustRules(t).New(nil)
	tok := red.Token("central", "wohnzimmer")
	got := red.Attr("interface_id", "wohnzimmer-HmIP-RF")
	if got != tok+"-HmIP-RF" {
		t.Fatalf("Attr(interface_id) = %q, want %q", got, tok+"-HmIP-RF")
	}
}

// A key the rule list does not classify is hidden: a key added later stays
// hidden until it is classified. A descriptive key and a plain value stay.
func TestRedactorHidesAnUnclassifiedKey(t *testing.T) {
	t.Parallel()
	red := mustRules(t).New(nil)
	if got := red.Attr("brand_new_key", "Keller links"); !strings.HasPrefix(got, "value#") {
		t.Errorf("unclassified key: %q, want a value token", got)
	}
	if got := red.Attr("state", "connected"); got != "connected" {
		t.Errorf("descriptive key: %q", got)
	}
	for _, v := range []string{"42", "true", "1.5s"} {
		if got := red.Attr("brand_new_key", v); got != v {
			t.Errorf("plain value %q became %q", v, got)
		}
	}
}

// A token is stable within one salt and unrelated across salts.
func TestRedactorTokensAreKeyedByTheSalt(t *testing.T) {
	t.Parallel()
	rs := mustRules(t)
	salt := rs.NewSalt()
	a := rs.New(salt).Token("device", "00021BE9957782")
	b := rs.New(salt).Token("device", "00021BE9957782")
	c := rs.New(nil).Token("device", "00021BE9957782")
	if a != b {
		t.Errorf("same salt, two tokens: %q %q", a, b)
	}
	if a == c {
		t.Errorf("fresh salt, same token %q", a)
	}
}

func sampleCut() Cut {
	adv := "192.168.17.9"
	start := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	return Cut{
		ID: "ccu-0011223344556677", Central: "wohnzimmer", InterfaceID: "wohnzimmer-HmIP-RF",
		Trigger: hmapi.ReportTriggerOffline, Outcome: hmapi.ReportOutcomeFailed, Start: start, End: start.Add(time.Minute),
		Host: "192.168.17.4", AdvertisedHost: &adv,
		Interfaces: []InterfaceTopology{{ID: "wohnzimmer-HmIP-RF", ListenerBound: true, Port: 8120}},
		Signals:    map[string]Signals{"wohnzimmer-HmIP-RF": {FailureReason: FailureNone, PongMissed: 3, ListenerBound: true, AdvertisedHost: &adv}},
		Diagnosis: &hmevent.Diagnosis{
			Code: "callback-unreachable-from-ccu", Kind: KindCCUReachability, Severity: "error", Responsibility: "environment",
			Likely: true, Scope: hmevent.DiagnosisScope{CentralName: "wohnzimmer", InterfaceID: "wohnzimmer-HmIP-RF"},
			Placeholders: map[string]string{"central": "wohnzimmer", "interface_id": "wohnzimmer-HmIP-RF", "advertised_host": adv},
		},
		Steps: []hmapi.ReportStep{{Number: 1, Name: "state registering -> connected", Start: start, Result: "ok"}},
		Calls: []hmapi.ReportCall{
			{At: start, Method: "init", Interface: "HmIP-RF", Outcome: "error", Error: "dial tcp 192.168.17.4:2010: refused"},
			// A fault that names a device no structured field names.
			{At: start, Method: "updateFirmware", Interface: "BidCos-RF", Outcome: "fault", Error: "Bootloader in device " + sampleSerial + " didn't start"},
		},
		Log: []hmapi.ReportLogRecord{{
			At: start, Level: "DEBUG", Message: "event for 0021BE9957782F:1 from wohnzimmer",
			Attrs: map[string]string{"central": "wohnzimmer", "peer": "192.168.17.4:2010", "sysvar": "Anwesenheit Markus", "new_key": "Keller"},
		}},
		LastPong: map[string]time.Duration{},
		CallsOK:  map[string]int{},
	}
}

// sampleSerial is a BidCos serial only a call's error text names.
const sampleSerial = "KEQ0000099"

// sampleRefusedPeer is a peer the sample allow-list refused inside the
// sample cut's window.
const sampleRefusedPeer = "192.168.17.77"

func sampleEnv() Env {
	refusals := NewRefusalLog()
	at := time.Date(2026, 12, 17, 10, 0, 10, 0, time.UTC)
	refusals.Record("xmlrpc", netip.MustParseAddr(sampleRefusedPeer), at)
	refusals.Record("xmlrpc", netip.MustParseAddr(sampleRefusedPeer), at.Add(time.Second))
	return Env{
		AllowList:  true,
		Refusals:   refusals,
		Module:     hmapi.ReportModule{Version: "test"},
		SystemType: "ccu", Product: "OpenCCU", Firmware: "3.79.6",
		Interfaces: map[string]hmapi.ReportInterface{"wohnzimmer-HmIP-RF": {Type: "HmIP-RF", Transport: "xmlrpc"}},
		Listeners:  []hmapi.ReportListener{{Protocol: "xmlrpc", Port: 8120, Bound: true}},
		Deployment: "standalone",
		LocalAddrs: func() []netip.Addr { return []netip.Addr{netip.MustParseAddr("192.168.17.9")} },
		EgressTo:   func(string) string { return "192.168.17.9" },
	}
}

// The public variant carries no identifier of the full one and no salt.
func TestPublicVariantLeaksNoIdentifier(t *testing.T) {
	t.Parallel()
	rs := mustRules(t)
	c, env := sampleCut(), sampleEnv()
	full := Assemble(&c, &env, mustCatalog(t), rs.NewSalt())
	pub := Public(&full, rs)
	b, _ := json.Marshal(pub)
	md := Markdown(&pub)
	for _, leak := range []string{"wohnzimmer", "192.168.17.4", "192.168.17.9", "0021BE9957782F", "Anwesenheit Markus", "Keller", sampleRefusedPeer, sampleSerial} {
		if strings.Contains(string(b), leak) {
			t.Errorf("public JSON contains %q", leak)
		}
		if strings.Contains(md, leak) {
			t.Errorf("public Markdown contains %q", leak)
		}
	}
	if pub.Salt != "" || pub.Variant != hmapi.ReportVariantPublic {
		t.Errorf("salt %q variant %q", pub.Salt, pub.Variant)
	}
	if !strings.Contains(string(b), "HmIP-RF") {
		t.Error("the interface name did not survive")
	}
	if !strings.Contains(string(b), "Bootloader in device device#") {
		t.Error("the fault text around the serial did not survive")
	}
	// The same full report renders the same public tokens twice.
	again := Public(&full, rs)
	if again.Scope.Central != pub.Scope.Central {
		t.Errorf("tokens differ across renderings: %q %q", again.Scope.Central, pub.Scope.Central)
	}
}

// A probe that cannot decide says probe-not-run with its reason, never
// pass: an empty cut decides nothing but the container probe.
func TestProbeNotRunNeverCountsAsPass(t *testing.T) {
	t.Parallel()
	c := Cut{Signals: map[string]Signals{}}
	env := Env{}
	// The container probe and the source allow-list probe decide from the
	// host's facts: with no container and no allow-list there is nothing
	// left to run.
	decidable := map[string]bool{ProbeContainerNetwork: true, ProbeCallbackSourceAllowed: true}
	for _, f := range Probe(&c, &env) {
		if decidable[f.Probe] {
			continue
		}
		if f.Result != hmapi.FindingResultProbeNoRun {
			t.Errorf("%s: %s on an empty cut, want probe-not-run", f.Probe, f.Result)
		}
		if f.Detail == "" {
			t.Errorf("%s: probe-not-run without a reason", f.Probe)
		}
	}
}

// The probes read the cut: overdue PONGs fail the round trip, a matching
// egress passes the route, and a refused peer in the window fails the
// source allow-list probe.
func TestProbesReadTheCut(t *testing.T) {
	t.Parallel()
	c, env := sampleCut(), sampleEnv()
	got := map[string]hmapi.ReportFinding{}
	for _, f := range Probe(&c, &env) {
		got[f.Probe] = f
	}
	want := map[string]string{
		ProbePingPongRoundTrip:     hmapi.FindingResultFail,
		ProbeAdvertisedHostRoute:   hmapi.FindingResultPass,
		ProbeAdvertisedHostLocal:   hmapi.FindingResultPass,
		ProbeListenersBound:        hmapi.FindingResultPass,
		ProbeCallbackSourceAllowed: hmapi.FindingResultFail,
	}
	for p, w := range want {
		if got[p].Result != w {
			t.Errorf("%s = %s, want %s", p, got[p].Result, w)
		}
	}
	env.EgressTo = func(string) string { return "10.0.0.2" }
	for _, f := range Probe(&c, &env) {
		if f.Probe == ProbeAdvertisedHostRoute && f.Result != hmapi.FindingResultFail {
			t.Errorf("a different egress: %s", f.Result)
		}
	}
}

// The size cap names what it cut, and the result fits.
func TestFitNamesWhatItCut(t *testing.T) {
	t.Parallel()
	r := hmapi.DiagnosticReport{Schema: hmapi.ReportSchemaID}
	for i := range 5000 {
		r.Log = append(r.Log, hmapi.ReportLogRecord{Message: strings.Repeat("x", 200), Level: "DEBUG", At: time.Unix(int64(i), 0)})
	}
	Fit(&r, 64<<10)
	b, _ := json.Marshal(r)
	if len(b) > 64<<10 {
		t.Fatalf("%d bytes after Fit", len(b))
	}
	if len(r.Truncated) != 1 || r.Truncated[0].Section != "log" || r.Truncated[0].Dropped != 5000-len(r.Log) {
		t.Fatalf("truncated = %+v with %d log records left", r.Truncated, len(r.Log))
	}
	if !r.Log[0].At.Equal(time.Unix(0, 0)) || !r.Log[len(r.Log)-1].At.Equal(time.Unix(4999, 0)) {
		t.Error("the window's start and end did not survive")
	}
}

// sinkFunc collects the recorder's cuts.
type sinkFunc struct {
	mu   sync.Mutex
	cuts []Cut
}

func (s *sinkFunc) Keep(c Cut) {
	s.mu.Lock()
	s.cuts = append(s.cuts, c)
	s.mu.Unlock()
}

// A diagnosis that opens names the report the recorder cut for it, pinned;
// when it clears the same report is cut again, compact and unpinned.
func TestADiagnosisNamesThePinnedReportThatProvesIt(t *testing.T) {
	t.Parallel()
	sink := &sinkFunc{}
	h := &harness{t: t, bus: events.NewBus()}
	h.rec = NewRecorder(tCentral, h.bus, mustCatalog(t), WithReportSink(sink))
	host := "192.0.2.10"
	h.rec.ObserveTopology(Topology{Host: "ccu.example", AdvertisedHost: &host, Interfaces: []InterfaceTopology{{ID: tRF, ListenerBound: true, Port: 8120}}})
	h.rec.ObserveConnection(tRF, connected("HmIP-RF"))
	h.rec.ObserveConnection(tRF, ccu.PongMissed{Interface: "HmIP-RF", Missed: 3})
	h.rec.ObserveConnection(tRF, ccu.ConnectionLost{Interface: "HmIP-RF", Cause: ccu.CausePongMissed})

	open := h.rec.Open()
	if len(open) != 1 || open[0].ReportID == "" {
		t.Fatalf("open = %+v, want one diagnosis with a report id", open)
	}
	if len(sink.cuts) != 1 {
		t.Fatalf("%d cuts, want 1", len(sink.cuts))
	}
	c := sink.cuts[0]
	if c.ID != open[0].ReportID || !c.Pinned || c.Trigger != hmapi.ReportTriggerOffline || len(c.Steps) == 0 {
		t.Fatalf("cut = id %s pinned %t trigger %s steps %d", c.ID, c.Pinned, c.Trigger, len(c.Steps))
	}

	h.rec.ObserveConnection(tRF, ccu.PongReceived{Interface: "HmIP-RF"})
	if len(h.rec.Open()) != 0 {
		t.Fatal("diagnosis still open after a PONG")
	}
	if len(sink.cuts) != 2 {
		t.Fatalf("%d cuts, want the re-cut", len(sink.cuts))
	}
	re := sink.cuts[1]
	if re.ID != c.ID || re.Pinned || !re.Compact || re.Trigger != hmapi.ReportTriggerRecovered || re.Outcome != hmapi.ReportOutcomeRecovered {
		t.Fatalf("re-cut = %+v", re)
	}
}

// A diagnosis before the first registration is a start-up failure.
func TestADiagnosisBeforeTheFirstRegistrationIsCutAsStart(t *testing.T) {
	t.Parallel()
	sink := &sinkFunc{}
	rec := NewRecorder(tCentral, events.NewBus(), mustCatalog(t), WithReportSink(sink))
	rec.ObserveTopology(Topology{Host: "ccu.example", Interfaces: []InterfaceTopology{{ID: tRF, ListenerBound: false, Port: 8120}}})
	if len(sink.cuts) == 0 || sink.cuts[0].Trigger != hmapi.ReportTriggerStart {
		t.Fatalf("cuts = %+v, want a start cut", sink.cuts)
	}
}

func openReportStore(t *testing.T) *sqlite.DiagnosticReportsStore {
	t.Helper()
	db, err := sqlite.Open(context.Background(), sqlite.FileDSN(filepath.Join(t.TempDir(), "r.db")))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return sqlite.NewDiagnosticReportsStore(db)
}

// Retention keeps the newest reports per scope, and a pinned report, the
// one behind an open diagnosis, survives it; the boot unpins every report.
func TestThePinnedReportSurvivesRetention(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openReportStore(t)
	svc, err := NewReports(ctx, &ReportsConfig{
		Store: store, Rules: mustRules(t), Catalog: mustCatalog(t),
		Env: func(string) Env { return sampleEnv() },
	})
	if err != nil {
		t.Fatal(err)
	}
	pinned := sampleCut()
	pinned.ID, pinned.Pinned = "ccu-pinned", true
	pinned.End = pinned.Start
	if _, err := svc.store(ctx, &pinned); err != nil {
		t.Fatal(err)
	}
	for i := range KeepPerScope + 5 {
		c := sampleCut()
		c.ID = newReportID()
		c.End = c.Start.Add(time.Duration(i+1) * time.Second)
		if _, err := svc.store(ctx, &c); err != nil {
			t.Fatal(err)
		}
	}
	heads, err := svc.List(ctx, "wohnzimmer", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != KeepPerScope+1 {
		t.Fatalf("%d kept, want %d plus the pinned one", len(heads), KeepPerScope)
	}
	if _, ok, _ := svc.Get(ctx, "ccu-pinned", hmapi.ReportVariantFull); !ok {
		t.Fatal("the pinned report did not survive retention")
	}
	svc.Close()

	// Negative control: without its pin the oldest report goes.
	svc2, err := NewReports(ctx, &ReportsConfig{
		Store: store, Rules: mustRules(t), Catalog: mustCatalog(t),
		Env: func(string) Env { return sampleEnv() },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer svc2.Close()
	c := sampleCut()
	c.ID, c.End = newReportID(), c.Start.Add(time.Hour)
	if _, err := svc2.store(ctx, &c); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := svc2.Get(ctx, "ccu-pinned", hmapi.ReportVariantFull); ok {
		t.Fatal("an unpinned oldest report survived retention")
	}
}

// The source allow-list probe reads the receiver's refusals in the cut's
// window, names no code, and the listener carries the refused peers.
func TestSourceAllowListProbeReadsTheRefusalsOfTheWindow(t *testing.T) {
	t.Parallel()
	c := sampleCut()
	probe := func(env *Env) hmapi.ReportFinding {
		t.Helper()
		for _, f := range Probe(&c, env) {
			if f.Probe == ProbeCallbackSourceAllowed {
				return f
			}
		}
		t.Fatal("no callback-source-allowed finding")
		return hmapi.ReportFinding{}
	}

	env := sampleEnv()
	f := probe(&env)
	if f.Result != hmapi.FindingResultFail || f.Diagnosis != "" {
		t.Fatalf("refusals in the window: %s diagnosis %q, want fail without a code", f.Result, f.Diagnosis)
	}
	if !strings.Contains(f.Detail, "2 connection(s) from 1 peer(s) (xmlrpc 2)") {
		t.Errorf("detail %q", f.Detail)
	}
	full := Assemble(&c, &env, mustCatalog(t), mustRules(t).NewSalt())
	l := full.Topology.Listeners[0]
	if len(l.Refused) != 1 || l.Refused[0].Peer != sampleRefusedPeer || l.Refused[0].Count != 2 {
		t.Errorf("listener refused %+v, want one peer refused twice", l.Refused)
	}

	outside := Env{AllowList: true, Refusals: NewRefusalLog()}
	outside.Refusals.Record("binrpc", netip.MustParseAddr(sampleRefusedPeer), c.Start.Add(-time.Second))
	if f := probe(&outside); f.Result != hmapi.FindingResultPass {
		t.Errorf("a refusal before the window: %s, want pass", f.Result)
	}
	if f := probe(&Env{AllowList: false}); f.Result != hmapi.FindingResultPass {
		t.Errorf("allow-list off: %s, want pass", f.Result)
	}
	if f := probe(&Env{AllowList: true}); f.Result != hmapi.FindingResultProbeNoRun {
		t.Errorf("no receiver: %s, want probe-not-run", f.Result)
	}

	// A log that has overwritten the window's start cannot vouch for it.
	full256 := Env{AllowList: true, Refusals: NewRefusalLog()}
	for i := range refusalLogSize {
		full256.Refusals.Record("xmlrpc", netip.MustParseAddr(sampleRefusedPeer), c.End.Add(time.Duration(i+1)*time.Second))
	}
	if f := probe(&full256); f.Result != hmapi.FindingResultProbeNoRun {
		t.Errorf("truncated log without a refusal in the window: %s, want probe-not-run", f.Result)
	}
	full256.Refusals.Record("xmlrpc", netip.MustParseAddr(sampleRefusedPeer), c.Start.Add(time.Second))
	if f := probe(&full256); f.Result != hmapi.FindingResultFail || !strings.Contains(f.Detail, "at least 1 ") {
		t.Errorf("truncated log with a refusal: %s %q, want a fail with a lower bound", f.Result, f.Detail)
	}
}
