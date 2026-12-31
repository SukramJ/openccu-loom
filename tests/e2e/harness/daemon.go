// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

//go:build e2e

package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"sukramj.dev/godevccu/pkg/litefake"
)

// AuthMode selects which authentication backend the harness wires
// into the daemon. The daemon supports them all in production; the
// harness lets each test pick the one it cares about.
type AuthMode int

const (
	// AuthBasic enables HTTP Basic against a single in-memory user.
	AuthBasic AuthMode = iota
	// AuthSession enables form-based login + cookie sessions.
	AuthSession
	// AuthToken enables API-token auth with one admin token.
	AuthToken
	// AuthOIDC wires the daemon's OIDC client to the harness's
	// MockOP. Implies that MockOP is started.
	AuthOIDC
)

// Default credentials baked into every harness daemon.
const (
	// CentralName is the one CCU the harness configures.
	CentralName = "ccu-e2e"

	AdminUser  = "admin"
	AdminPass  = "harness-admin-pw"
	AdminToken = "harness-admin-token" //nolint:gosec // test-only literal
)

// Options configures the harness. All fields are optional; zero
// values pick safe defaults (godevccu with DefaultDevices, MQTT off,
// AuthSession with admin/admin).
type Options struct {
	// Devices overrides the godevccu fleet. Empty = DefaultDevices.
	Devices []string

	// AuthMode selects the authentication backend.
	AuthMode AuthMode

	// NoLocalUser leaves the local admin out of the config, so the backend
	// of AuthMode is the only login.
	NoLocalUser bool

	// EnableMQTT brings up the embedded MQTT broker and wires the
	// MQTT bridge. Off by default — most tests do not need it.
	EnableMQTT bool

	// EnableMatter turns the Matter bridge on: a north.matter block with
	// an OS-chosen UDP port and DNS-SD switched off ("noop"), so the
	// node runs without multicast and without a commissioner. Start
	// returns once GET /api/v1/node/status reports the node listening.
	// The bridge exposes nothing until a test enables exposures
	// ([Harness.EnableAllExposures]).
	EnableMatter bool

	// StartupDeadline overrides the default 60 s budget for start-up —
	// both the wait for the daemon to report its bound REST address and
	// the wait for /api/v1/health to start returning 200. When zero, the
	// default applies and OPENCCU_LOOM_E2E_STARTUP_DEADLINE (a Go
	// duration) can override it without a rebuild.
	StartupDeadline time.Duration

	// CheckConnectionInterval shortens the central's keep-alive cadence
	// (15 s by default); zero or a negative value keeps the default. A
	// short value (e.g. 5 s) makes outage detection faster in tests that
	// exercise CCU disconnects.
	CheckConnectionInterval time.Duration

	// StartCCUNotReady boots godevccu in its "still warming up" state
	// (JSON-RPC 503, /ise/checkrega.cgi != "OK") so the daemon's
	// readiness-gated southbound bring-up waits before loading devices.
	// Flip it live with h.CCU().V().SetReady(true). The daemon's
	// north-bound surface still comes up immediately, so Start's
	// /api/v1/health wait is unaffected.
	StartCCUNotReady bool

	// Measurements writes the north.measurements block. Nil leaves
	// measurement forwarding off.
	Measurements *Measurements

	// Env is appended to the daemon's environment as KEY=VALUE entries,
	// on top of what the test process passes down. Use it for a value the
	// daemon reads from its environment, such as the token a
	// Measurements.TokenEnv names, without setting it process-wide for
	// every parallel test.
	Env []string

	// PublicURL sets north.rest.public_url — the externally-reachable
	// address an operator configures behind a reverse proxy. Empty is the
	// default deployment, where the daemon reports no Config-UI URL.
	PublicURL string

	// TrustedProxies sets north.rest.auth.trusted_proxies.
	TrustedProxies []string

	// BrokenTLSBehindIngress switches HTTPS on with certificate files that
	// do not exist, and names loopback as the address of Home Assistant's
	// Supervisor.
	BrokenTLSBehindIngress bool

	// Backend selects the south-bound system. The zero value is the
	// godevccu CCU; BackendOpenCCULite runs litefake instead, and
	// StartCCUNotReady then boots the box with occulited not yet up.
	Backend Backend

	// LiteScopes restricts the scopes of the API token the openccu-lite
	// fake accepts. Nil grants every scope.
	LiteScopes []string

	// NoCentral boots the daemon with an empty central list and no
	// simulated south system — the first-boot state the add-on
	// auto-onboarding (ADR 0077) acts on. The test brings its own box
	// (usually a litefake it points the onboarding at via the
	// OPENCCU_LOOM_LITE_ADDON_* environment overrides, which the daemon
	// child inherits from the test process).
	NoCentral bool

	// DelayNewDeviceCreation writes the central's
	// behavior.delay_new_device_creation. Nil leaves the key out, so the
	// daemon's own default applies — the state a fresh installation runs.
	DelayNewDeviceCreation *bool
	// SysvarValueChange writes the central's behavior.sysvar_value_change
	// (ADR 0095). Nil leaves the key out: the daemon default, off.
	SysvarValueChange *bool
	// KeySerial writes the central's key_serial, its key anchor (ADR 0096).
	// Empty leaves the key out: the first serial the central resolves is
	// pinned, the state of a fresh installation.
	KeySerial string
	// SysvarScanInterval writes behavior.sysvar_scan_interval. Zero leaves
	// the daemon default; a long one keeps the periodic refresh out of a
	// test that watches the pushed values.
	SysvarScanInterval time.Duration
	// WithoutValueChange boots godevccu without the ValueChange JSON-RPC
	// methods: a CCU whose firmware predates them.
	WithoutValueChange bool
}

// Harness is the test-owned facade over a running daemon sub-process.
//
// The exposed surface is deliberately minimal: each accessor returns
// a client targeting one external interface. Internal types (the
// CentralRegistry, the EventBus, the SQLite store) are intentionally
// unreachable from tests — E2E is black-box.
type Harness struct {
	t *testing.T

	dataDir string
	cfgPath string

	cmd       *exec.Cmd
	cmdDone   chan struct{} // closed when cmd.Wait returns
	cmdErr    error         // populated by the wait goroutine before close
	stdoutBuf *syncBuffer
	stderrBuf *syncBuffer

	// opts and binPath are what [Harness.Restart] launches the next
	// daemon process with.
	opts    Options
	binPath string
	// bridgeMayStayDown skips the wait for the Matter node on the next
	// launch: a test that expects the bridge to stay off.
	bridgeMayStayDown bool
	// earlierLogs is the output of the daemon processes a Restart
	// replaced, kept for the failure dump.
	earlierLogs strings.Builder

	rest *RESTClient
	mqtt MQTTBroker
	op   MockOP
	ccu  *MockCCU
	lite *litefake.Fake

	// Effective listener addresses, populated before Start returns.
	restAddr   string // 127.0.0.1:<port>
	mqttBroker string // tcp://127.0.0.1:<port>, "" if MQTT disabled
	opIssuer   string // http://127.0.0.1:<port>, "" unless AuthOIDC

	stopOnce sync.Once
}

// startSidecars boots the optional collaborators a test asked for: the
// MQTT broker and the mock OpenID provider. Either may be unavailable on
// the host, in which case its address stays empty.
func (h *Harness) startSidecars(t *testing.T, opts Options) {
	t.Helper()
	if opts.EnableMQTT {
		h.mqtt = startMQTTBroker(t)
		if h.mqtt != nil {
			h.mqttBroker = h.mqtt.URL()
		}
	}
	if opts.AuthMode == AuthOIDC {
		h.op = startMockOP(t)
		if h.op != nil {
			h.opIssuer = h.op.IssuerURL()
		}
	}
}

// Start brings up godevccu, the embedded MQTT broker (if enabled),
// the mock OIDC OP (if AuthOIDC), and the openccu-loom daemon, all
// on loopback ephemeral ports. It returns once /api/v1/health
// reports 200.
//
// A t.Cleanup is registered to stop everything in reverse order.
// Test code must not call Stop directly except when exercising
// lifecycle behaviour explicitly.
func Start(t *testing.T, opts Options) *Harness {
	t.Helper()

	h := &Harness{
		t:         t,
		opts:      opts,
		stdoutBuf: newSyncBuffer(),
		stderrBuf: newSyncBuffer(),
	}
	// Before the Stop below: cleanups run in reverse order, and a data
	// directory removed under the running daemon is not empty.
	h.dataDir = t.TempDir()
	t.Cleanup(h.Stop)

	h.binPath = locateDaemonBinary(t)

	south := southInputs{Host: "127.0.0.1"}
	if opts.NoCentral {
		// No south system: the daemon starts with nothing configured.
	} else if opts.Backend == BackendOpenCCULite {
		h.lite = startLiteFake(t, opts.Devices, opts.StartCCUNotReady, opts.LiteScopes)
		south.Host, south.JSONRPC = liteHostPort(t, h.lite)
		south.Lite = true
	} else {
		h.ccu = startMockCCU(t, opts.Devices, opts.StartCCUNotReady, nil, opts.WithoutValueChange)
		xmlrpcAddr, ok := h.ccu.v.XMLRPCAddr().(*net.TCPAddr)
		if !ok {
			t.Fatalf("mock CCU XML-RPC address %T is not TCP", h.ccu.v.XMLRPCAddr())
		}
		south.XMLRPC = xmlrpcAddr.Port
		south.JSONRPC = jsonrpcPort(h.ccu)
	}

	h.startSidecars(t, opts)

	// Every daemon-side port is left to the OS: the daemon binds it and
	// reports what it got, rather than being handed a number a probe
	// listener held open a moment ago.
	//
	// Pre-allocation had a window between the probe's Close and the
	// daemon's Listen roughly a second wide — process spawn, migrations,
	// bring-up — and under a parallel CI run something else on the
	// machine took the port inside it often enough to redden unrelated
	// PRs with "address already in use". No amount of bookkeeping closes
	// that window; not unbinding does.
	//
	// The callback ports need no resolution here at all. Nothing in the
	// harness reads them back, and dynamic callback ports are a
	// supported production mode: the daemon re-advertises the effective
	// port to the CCU on every init() and reconnect. The REST port is
	// the one exception — the test client has to address it — and the
	// daemon logs it.

	restListen := restListenFor(t, opts.AuthMode)

	h.cfgPath = filepath.Join(h.dataDir, "config.yaml")
	cfgYAML := buildConfigYAML(configInputs{
		DataDir: h.dataDir,
		// ":0" and port 0 are the daemon's documented dynamic-port
		// modes. The UI shares the REST listener (ADR 0044), so its
		// address is configured but never bound.
		RESTListen: restListen,
		UIListen:   ":0",
		// A wide window, walked until something binds. `port: 0` would
		// mean the default 8120 here, not "let the OS choose".
		CallbackPortRange:       "20000-60000",
		BinPort:                 binPortFor(t),
		AuthMode:                opts.AuthMode,
		NoLocalUser:             opts.NoLocalUser,
		MQTTBroker:              h.mqttBroker,
		OIDCIssuer:              h.opIssuer,
		CCUHost:                 south.Host,
		CCUXMLRPC:               south.XMLRPC,
		CCUJSONRPC:              south.JSONRPC,
		Lite:                    south.Lite,
		NoCentral:               opts.NoCentral,
		CheckConnectionInterval: opts.CheckConnectionInterval,
		PublicURL:               opts.PublicURL,
		TrustedProxies:          opts.TrustedProxies,
		BrokenTLSBehindIngress:  opts.BrokenTLSBehindIngress,
		DelayNewDeviceCreation:  opts.DelayNewDeviceCreation,
		SysvarValueChange:       opts.SysvarValueChange,
		KeySerial:               opts.KeySerial,
		SysvarScanInterval:      opts.SysvarScanInterval,
		Measurements:            opts.Measurements,
		Matter:                  opts.EnableMatter,
	})
	if err := os.WriteFile(h.cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write config.yaml: %v", err)
	}

	h.launch(t)
	return h
}

// Restart stops the daemon process and starts a new one on the same
// config file and data directory, against the same simulated CCU and
// sidecars. It returns once the new process is healthy (and, with
// EnableMatter, its node listening).
//
// It is a daemon restart, not a fresh install: the database the first
// process seeded from config.yaml wins on the second boot, so the
// second process reaches the same CCU only because that CCU keeps its
// ports. Flip the CCU's readiness before the call
// (h.CCU().V().SetReady(false)) to put the restart through the
// readiness-gated bring-up. The REST client is replaced, so a session
// login has to be repeated.
func (h *Harness) Restart(t *testing.T) {
	t.Helper()
	h.stopProcess()
	h.relaunch(t)
}

// RestartAfter stops the daemon, runs between while it is down — with the
// data directory, the daemon binary and the config path, the window an
// operator's offline command runs in — and starts it again as Restart does.
func (h *Harness) RestartAfter(t *testing.T, between func(dataDir, bin, cfgPath string)) {
	t.Helper()
	h.stopProcess()
	between(h.dataDir, h.binPath, h.cfgPath)
	h.relaunch(t)
}

// RestartAfterWithoutBridge is RestartAfter for a start whose Matter bridge
// is expected to stay off: it waits for the daemon's health only, not for
// the node.
func (h *Harness) RestartAfterWithoutBridge(t *testing.T, between func(dataDir, bin, cfgPath string)) {
	t.Helper()
	h.bridgeMayStayDown = true
	defer func() { h.bridgeMayStayDown = false }()
	h.RestartAfter(t, between)
}

// DataDir is the daemon's data directory, where its database lies.
func (h *Harness) DataDir() string { return h.dataDir }

// Offline runs the daemon binary with args against the harness's
// configuration (`--config` appended) and returns its combined output and
// error, for the offline commands (`matter reset`, `secret rotate`). The
// command is bounded by a minute.
func (h *Harness) Offline(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.binPath, append(args, "--config", h.cfgPath)...) //nolint:gosec // G204: the locally built daemon binary
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// relaunch keeps the exited process's output for a failure report and
// starts the next process on the same configuration, data directory and
// simulated CCU.
func (h *Harness) relaunch(t *testing.T) {
	t.Helper()
	h.earlierLogs.WriteString(h.stdoutBuf.String())
	h.earlierLogs.WriteString(h.stderrBuf.String())
	h.stdoutBuf = newSyncBuffer()
	h.stderrBuf = newSyncBuffer()
	h.rest = nil
	h.launch(t)
}

// launch starts one daemon process on h.cfgPath and waits until it has
// reported its REST address and turned healthy.
func (h *Harness) launch(t *testing.T) {
	t.Helper()
	opts := h.opts
	ctx, cancel := context.WithCancel(context.Background())
	h.cmd = exec.CommandContext(ctx, h.binPath, "run", "--config", h.cfgPath) //nolint:gosec // G204: launching the locally built daemon binary is the harness's purpose
	h.cmd.Stdout = h.stdoutBuf
	h.cmd.Stderr = h.stderrBuf
	if len(opts.Env) > 0 {
		h.cmd.Env = append(os.Environ(), opts.Env...)
	}
	if runtime.GOOS != "windows" {
		// New process group so SIGTERM addresses children too.
		h.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := h.cmd.Start(); err != nil {
		cancel()
		t.Fatalf("start openccu-loom: %v", err)
	}
	// The goroutine holds this process's cmd and channel, not h's fields:
	// a Restart replaces those for the next process.
	cmd, done := h.cmd, make(chan struct{})
	h.cmdDone = done
	go func() {
		h.cmdErr = cmd.Wait()
		close(done)
		cancel()
	}()

	// Resolve the REST address from the daemon's own report before
	// anything tries to reach it.
	restAddr, err := awaitRESTAddr(h, opts.StartupDeadline)
	if err != nil {
		t.Logf("daemon stdout:\n%s", h.stdoutBuf.String())
		t.Logf("daemon stderr:\n%s", h.stderrBuf.String())
		t.Fatalf("resolving the daemon's REST address: %v", err)
	}
	h.restAddr = restAddr

	deadline := startupDeadline(opts.StartupDeadline)
	if err := waitForHealth(h.t, h.restAddr, deadline, h.cmdDone); err != nil {
		t.Logf("daemon stdout:\n%s", h.stdoutBuf.String())
		t.Logf("daemon stderr:\n%s", h.stderrBuf.String())
		t.Fatalf("daemon did not become healthy within %s: %v", deadline, err)
	}
	if opts.EnableMatter && !h.bridgeMayStayDown {
		if err := h.waitForMatterListening(deadline); err != nil {
			t.Logf("daemon stdout:\n%s", h.stdoutBuf.String())
			t.Logf("daemon stderr:\n%s", h.stderrBuf.String())
			t.Fatalf("Matter node did not come up within %s: %v", deadline, err)
		}
	}
}

// southInputs is where the daemon's central points: the simulated CCU's
// ports, or the litefake box's single web port.
type southInputs struct {
	Host    string
	XMLRPC  int
	JSONRPC int
	Lite    bool
}

// Stop signals the daemon, waits for the process to exit, and
// dumps captured output on test failure. Idempotent.
func (h *Harness) Stop() {
	if h == nil {
		return
	}
	h.stopOnce.Do(func() {
		h.stopProcess()
		if h.t != nil && h.t.Failed() {
			if h.earlierLogs.Len() > 0 {
				h.t.Logf("output of the daemon processes a restart replaced:\n%s", h.earlierLogs.String())
			}
			h.t.Logf("daemon stdout:\n%s", h.stdoutBuf.String())
			h.t.Logf("daemon stderr:\n%s", h.stderrBuf.String())
		}
	})
}

// stopProcess signals the current daemon process and waits for it to
// exit. It is a no-op once the process has exited.
func (h *Harness) stopProcess() {
	if h.cmd == nil || h.cmd.Process == nil {
		return
	}
	_ = h.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-h.cmdDone:
	case <-time.After(5 * time.Second):
		_ = h.cmd.Process.Kill()
		<-h.cmdDone
	}
}

// REST returns a client targeting the daemon's REST listener.
func (h *Harness) REST() *RESTClient {
	if h.rest == nil {
		h.rest = newRESTClient("http://" + h.restAddr)
	}
	return h.rest
}

// MQTT returns the embedded broker. Nil if Options.EnableMQTT was
// false.
func (h *Harness) MQTT() MQTTBroker { return h.mqtt }

// OP returns the mock OIDC OP. Nil unless AuthMode == AuthOIDC.
func (h *Harness) OP() MockOP { return h.op }

// CCU returns the godevccu mock — exposed for tests that need to
// inject events directly (e.g. WS-push smoke). Nil when the harness runs
// BackendOpenCCULite; use Lite there.
func (h *Harness) CCU() *MockCCU { return h.ccu }

// RESTBase returns the daemon's REST base URL, e.g.
// "http://127.0.0.1:53122".
func (h *Harness) RESTBase() string { return "http://" + h.restAddr }

// Logs returns what the daemon has written to stdout and stderr so far.
// A test reads it to wait for an event the north-bound surface cannot
// show, such as a callback the daemon has received and handled.
func (h *Harness) Logs() string {
	return h.stdoutBuf.String() + h.stderrBuf.String()
}

// UIBase returns the base URL of the server-rendered bootstrap surface
// (login / setup / about / health / OIDC). Since 0.14.0 it is folded onto the
// REST listener (ADR 0044) — there is no separate UI listener anymore — so
// this returns the REST base.
func (h *Harness) UIBase() string { return "http://" + h.restAddr }

// locateDaemonBinary resolves the path to ./bin/openccu-loom relative
// to the repo root. Tests fail with a clear message if the binary
// has not been built yet.
func locateDaemonBinary(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("OPENCCU_LOOM_E2E_BINARY"); p != "" {
		return p
	}
	// repo root = three levels up from this file (tests/e2e/harness/).
	_, thisFile, _, _ := runtime.Caller(0)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
	bin := filepath.Join(repoRoot, "bin", "openccu-loom")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	info, err := os.Stat(bin)
	if err != nil {
		t.Fatalf("openccu-loom binary not found at %s: %v\n"+
			"run `make build` before `make e2e`, or set OPENCCU_LOOM_E2E_BINARY",
			bin, err)
	}
	assertBinaryNotStale(t, bin, info.ModTime(), repoRoot)
	return bin
}

// assertBinaryNotStale refuses to run against a daemon older than the sources
// under test.
//
// The suite starts a prebuilt ./bin/openccu-loom rather than building from the
// tree, so nothing otherwise connects a test run to the code it claims to
// exercise. A binary left over from an earlier session turns the whole suite
// into a measurement of history: it passes or fails on behaviour that no
// longer exists, and it does so silently. That cost a full investigation —
// a month-old binary reproduced a port-conflict bug that had long since been
// fixed, while the same tests were green in CI, which builds fresh every run.
//
// The check is deliberately coarse. It compares the binary against the newest
// Go source in the tree rather than trying to be a build system; a false
// "rebuild first" is a five-second inconvenience, a false pass is a wrong
// conclusion nobody notices.
func assertBinaryNotStale(t *testing.T, bin string, builtAt time.Time, repoRoot string) {
	t.Helper()
	// An explicitly supplied binary is the caller's responsibility: whoever
	// sets the variable has said which binary they mean. CI does NOT set it —
	// .github/workflows/e2e.yml runs `make build-all` and then `go test`, so
	// the check applies there too, and passes because the build follows the
	// checkout.
	if os.Getenv("OPENCCU_LOOM_E2E_BINARY") != "" {
		return
	}
	newest, newestPath := newestGoSource(repoRoot)
	if newestPath == "" || !newest.After(builtAt) {
		return
	}
	t.Fatalf("%s was built %s, but %s changed %s — the suite would test a stale daemon.\n"+
		"Run `make build` first, or set OPENCCU_LOOM_E2E_BINARY to the binary you mean to test.",
		bin, builtAt.Format(time.RFC3339), newestPath, newest.Format(time.RFC3339))
}

// newestGoSource returns the newest modification time among the Go sources the
// daemon is built from, and the file carrying it. Vendored and generated trees
// are skipped: they change for reasons that do not affect the binary's
// behaviour and would produce a rebuild demand nobody can satisfy.
func newestGoSource(repoRoot string) (newest time.Time, path string) {
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		root := filepath.Join(repoRoot, dir)
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // an unreadable subtree must not fail the suite
			}
			if d.IsDir() {
				if name := d.Name(); name == "testdata" || name == "spa_dist" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			info, statErr := d.Info()
			if statErr != nil {
				// A file that vanished mid-walk (an editor's swap file, a
				// concurrent build) says nothing about staleness; skipping it
				// is the whole intent, so the error is deliberately dropped.
				return nil //nolint:nilerr // see comment: a vanished file is not a staleness signal
			}
			if info.ModTime().After(newest) {
				newest, path = info.ModTime(), p
			}
			return nil
		})
	}
	return newest, path
}

// waitForHealth polls GET /api/v1/health until it returns 200 OK or
// the deadline elapses. It also bails out if the daemon process
// exits, so a misconfigured daemon fails fast instead of timing out.
// `exited` is the harness's cmdDone channel and must be closed (not
// sent on) so multiple watchers can observe the same signal.
func waitForHealth(t *testing.T, restAddr string, deadline time.Duration, exited <-chan struct{}) error {
	t.Helper()
	url := "http://" + restAddr + "/api/v1/health"
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	expire := time.NewTimer(deadline)
	defer expire.Stop()

	hc := &http.Client{Timeout: 1 * time.Second}
	var last string
	for {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, url, http.NoBody)
		// Health is mounted unauthenticated; no auth header needed.
		resp, err := hc.Do(req)
		if err != nil {
			last = err.Error()
		} else {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
			last = fmt.Sprintf("%s %s", resp.Status, body)
		}
		select {
		case <-tick.C:
			continue
		case <-expire.C:
			return fmt.Errorf("startup deadline elapsed; last answer of %s: %s", url, last)
		case <-exited:
			return errors.New("daemon exited before becoming healthy")
		}
	}
}

// syncBuffer is a goroutine-safe wrapper around bytes.Buffer used to
// capture sub-process stdout / stderr. exec.Cmd writes to it from
// its own goroutines; t.Logf reads from the test goroutine.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func newSyncBuffer() *syncBuffer { return &syncBuffer{} }

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// restListenFor returns the value to configure as north.rest.listen.
//
// "127.0.0.1:0" is the rule: the daemon binds its own port and reports it, so
// nothing can take the port between a probe unbinding it and the daemon binding
// it. The loopback address belongs to it: macOS can give a listener on all
// addresses a port that another program already holds on 127.0.0.1, and the
// requests of the test then reach that program.
// The OIDC runs are the exception, and only because of the redirect_uri: it
// has to name the port the callback route is served on, and it is written
// into the config the daemon reads before it binds anything. Templating ":0"
// there advertises 127.0.0.1:0 — a dead address — to the provider, so those
// runs pin the listener to a port reserved for this process instead.
func restListenFor(t *testing.T, mode AuthMode) string {
	t.Helper()
	if mode != AuthOIDC {
		return "127.0.0.1:0"
	}
	ln, port := pickFreeListener(t)
	if err := ln.Close(); err != nil {
		t.Fatalf("releasing the reserved REST port: %v", err)
	}
	return fmt.Sprintf(":%d", port)
}

// startupDeadline resolves how long start-up may take.
//
// An explicit Options.StartupDeadline wins. Otherwise the default is
// generous: every e2e test spawns its own daemon + godevccu, and under
// parallel CI load the fleet-loading start-up can exceed a tight budget (a
// loaded runner was observed taking >30 s). 60 s is a "genuinely stuck"
// bound, not a performance assertion, and OPENCCU_LOOM_E2E_STARTUP_DEADLINE
// (a Go duration, e.g. "90s") raises it without a rebuild.
//
// Both halves of start-up go through here. The wait for the bound REST
// address used to cap itself at a hardcoded minute, so on the very runner the
// env var exists for the harness still failed before the override could
// apply.
func startupDeadline(explicit time.Duration) time.Duration {
	if explicit > 0 {
		return explicit
	}
	deadline := 60 * time.Second
	if v := os.Getenv("OPENCCU_LOOM_E2E_STARTUP_DEADLINE"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			deadline = d
		}
	}
	return deadline
}

// awaitRESTAddr reads the daemon's own report of the address its REST
// server bound, from the structured log it writes at start-up.
//
// The daemon is the only thing that knows: it was configured with ":0",
// and the OS chose. Waiting for the line also makes the failure legible
// — a daemon that dies before it binds produces "no rest.listen line"
// with its output attached, rather than a test that hangs against an
// address nothing is listening on.
func awaitRESTAddr(h *Harness, deadline time.Duration) (string, error) {
	deadline = startupDeadline(deadline)
	const poll = 20 * time.Millisecond
	until := time.Now().Add(deadline)
	for {
		if addr := restAddrFrom(h.stdoutBuf.String()); addr != "" {
			return addr, nil
		}
		select {
		case <-h.cmdDone:
			// One last look: the line may have arrived in the same
			// breath as the exit.
			if addr := restAddrFrom(h.stdoutBuf.String()); addr != "" {
				return addr, nil
			}
			return "", errors.New("daemon exited before reporting its REST address")
		default:
		}
		if time.Now().After(until) {
			return "", fmt.Errorf("no rest.listen line within %s", deadline)
		}
		time.Sleep(poll)
	}
}

// restAddrFrom scans structured log output for the REST listener's
// bound address, returning "" until it appears.
//
// The daemon logs `{"msg":"rest.listen","addr":"127.0.0.1:45123",…}`.
// A wildcard bind reports "[::]:45123" or "0.0.0.0:45123"; the test
// client talks to loopback, so only the port is taken from the line.
func restAddrFrom(out string) string {
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.Contains(line, `"rest.listen"`) {
			continue
		}
		var rec struct {
			Msg  string `json:"msg"`
			Addr string `json:"addr"`
		}
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue
		}
		if rec.Msg != "rest.listen" || rec.Addr == "" {
			continue
		}
		_, port, err := net.SplitHostPort(rec.Addr)
		if err != nil || port == "" || port == "0" {
			continue
		}
		return net.JoinHostPort("127.0.0.1", port)
	}
	return ""
}
