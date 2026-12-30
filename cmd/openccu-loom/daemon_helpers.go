// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package main

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/SukramJ/openccu-loom/internal/central"
	"github.com/SukramJ/openccu-loom/internal/central/adapter"
	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/internal/netroute"
	"github.com/SukramJ/openccu-loom/internal/north/rest/handlers"
	sqlitestore "github.com/SukramJ/openccu-loom/internal/store/sqlite"
	"github.com/SukramJ/openccu-loom/internal/wiring"
)

// configuredCentralNames returns the names of every configured central,
// in configuration order. The list is the DB-overlaid one, so a CCU the
// operator adopted through the SPA is included.
func configuredCentralNames(cfg *config.Config) []string {
	names := make([]string, 0, len(cfg.Centrals))
	for i := range cfg.Centrals {
		names = append(names, cfg.Centrals[i].Name)
	}
	return names
}

// liveCentralNames returns every central the daemon currently serves: the
// boot-config tier in configuration order, followed by any central registered
// since. Both tiers are needed — a runtime adopt writes the registry and the
// centrals table but never cfg.Centrals, while the config tier still names a
// central whose bring-up has not registered it yet.
func liveCentralNames(cfg *config.Config, reg *central.Registry) []string {
	names := configuredCentralNames(cfg)
	if reg == nil {
		return names
	}
	seen := make(map[string]struct{}, len(names))
	for _, n := range names {
		seen[n] = struct{}{}
	}
	for _, n := range reg.Names() {
		if _, dup := seen[n]; dup {
			continue
		}
		seen[n] = struct{}{}
		names = append(names, n)
	}
	return names
}

// callbackAllowlistRefresh is how often the source-IP allowlist is
// re-derived. It bounds two windows: how long a CCU adopted through the
// admin surface is refused, and how long a CCU whose DHCP lease or DNS
// record moved keeps being refused.
const callbackAllowlistRefresh = 30 * time.Second

// callbackAllowlistTimeout bounds one refresh. A central being adopted waits
// for it, and a name server that does not answer must not hold that up long.
const callbackAllowlistTimeout = 5 * time.Second

// newCallbackAllowlist returns the source-IP allowlist for both callback
// listeners, or nil (accept-all) when cfg.Callback.RestrictSourceIPs is
// false.
//
// The result is a resolver, not a snapshot. The CCU set is not fixed at boot:
// adding a central is an explicitly restart-free operation, and the
// orchestrator wires it live without touching cfg.Centrals. A listener frozen
// on the boot-time set therefore drops every callback from that CCU — with
// only a DEBUG line and no fallback poll, so it presents as a central that
// comes up, reports live, and then never updates a value. Re-resolving also
// covers an existing CCU whose address changed under it.
//
// Both tiers are consulted, as in [hasConfiguredCentral]: the boot config
// (YAML plus the DB rows layered in at boot) and the SQLite centrals table a
// runtime adopt writes. Loopback is always included so a co-located CCU
// (pushing from 127.0.0.1) keeps working. A host that is an IP literal
// becomes a /32 or /128; a hostname is resolved to all of its A/AAAA records,
// and one that fails to resolve keeps the addresses it had, with a warning.
//
// reg makes a central adopted or restarted at runtime known at once, before
// its CCU is told where to call back: the first callbacks come during that
// very call. Its row is stored by then.
//
// Resolution runs on its own goroutine, ticking until ctx is done, so no DNS
// lookup ever blocks an Accept. The first list is resolved synchronously, so
// the listener is never briefly open.
func newCallbackAllowlist(
	ctx context.Context,
	cfg *config.Config,
	centrals *sqlitestore.CentralsStore,
	reg *central.Registry,
	logger *slog.Logger,
) func() []netip.Prefix {
	if !cfg.Callback.SourceIPsRestricted() {
		return nil
	}
	live := newLiveCallbackAllowlist(ctx, cfg, centrals, logger, callbackAllowlistRefresh)
	if reg == nil {
		return live.prefixes
	}
	booted := make(map[string]struct{})
	for _, name := range reg.Names() {
		booted[name] = struct{}{}
	}
	remove := reg.OnRegisterDeclared(wiring.Seam{
		Name:         "callback.allowlist",
		Collaborator: "*callbackAllowlist",
		Phase:        wiring.PhasePerCentral,
		Why:          "the CCU of a central added at runtime is refused on the callback ports until the next refresh, and its first callbacks come at once",
	}, func(u *central.Unit) func() {
		if _, known := booted[u.Name()]; known {
			// Covered by the first resolve; only a restart needs a new one.
			delete(booted, u.Name())
			return nil
		}
		live.refresh(ctx)
		return nil
	})
	context.AfterFunc(ctx, remove)
	return live.prefixes
}

// newLiveCallbackAllowlist is [newCallbackAllowlist] past the switch,
// with the refresh cadence as a parameter so the loop can be exercised
// without waiting out the production interval.
func newLiveCallbackAllowlist(
	ctx context.Context,
	cfg *config.Config,
	centrals *sqlitestore.CentralsStore,
	logger *slog.Logger,
	refresh time.Duration,
) *callbackAllowlist {
	live := &callbackAllowlist{cfg: cfg, centrals: centrals, logger: logger, known: make(map[string][]netip.Prefix)}
	live.refresh(ctx)
	go live.run(ctx, refresh)
	return live
}

// callbackAllowlist holds the most recently resolved prefix set. Readers are
// the two listeners' accept paths, which must never block; the writers are the
// refresh goroutine and a central that registers.
type callbackAllowlist struct {
	cfg      *config.Config
	centrals *sqlitestore.CentralsStore
	logger   *slog.Logger

	// refreshMu makes one refresh a whole: an older look at the centrals
	// must not replace the result of a newer one. It guards rows and known.
	refreshMu sync.Mutex
	// rows is the last list of centrals the store returned.
	rows []sqlitestore.CentralRow
	// known holds the last addresses of each host name.
	known map[string][]netip.Prefix

	mu      sync.RWMutex
	current []netip.Prefix
}

// prefixes reports the current allowlist. It satisfies
// [receiver.Config.PeerAllowlist].
func (a *callbackAllowlist) prefixes() []netip.Prefix {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.current
}

// refresh resolves the centrals and replaces the list.
func (a *callbackAllowlist) refresh(ctx context.Context) {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, callbackAllowlistTimeout)
	defer cancel()
	prefixes := a.resolve(ctx)
	a.mu.Lock()
	a.current = prefixes
	a.mu.Unlock()
}

// run re-resolves the allowlist until ctx is cancelled — the daemon context,
// so the refresh outlives a callback-listener restart and stops at shutdown.
func (a *callbackAllowlist) run(ctx context.Context, refresh time.Duration) {
	ticker := time.NewTicker(refresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.refresh(ctx)
		}
	}
}

func (a *callbackAllowlist) resolve(ctx context.Context) []netip.Prefix {
	out := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
	}
	// A CCU on this machine that calls the advertised public address comes
	// from that address, not from loopback.
	if own, err := netip.ParseAddr(a.cfg.Callback.PublicHost); err == nil {
		own = own.Unmap()
		out = append(out, netip.PrefixFrom(own, own.BitLen()))
	}
	seen := make(map[string]struct{}, len(a.cfg.Centrals))
	for i := range a.cfg.Centrals {
		out = a.appendHost(ctx, out, seen, a.cfg.Centrals[i].Name, a.cfg.Centrals[i].Host)
	}
	if a.centrals == nil {
		return out
	}
	rows, err := a.centrals.List(ctx)
	if err != nil {
		// A transient store error must not drop a central added at runtime,
		// so the last list holds.
		a.logger.Warn("callback.allowlist.centrals.list", slog.String("err", err.Error()))
		rows = a.rows
	}
	a.rows = rows
	for i := range rows {
		if !rows[i].Enabled {
			continue
		}
		out = a.appendHost(ctx, out, seen, rows[i].Name, rows[i].Host)
	}
	return out
}

// appendHost adds host's addresses to out, skipping hosts already covered so
// a central present in both tiers is resolved once.
func (a *callbackAllowlist) appendHost(ctx context.Context, out []netip.Prefix, seen map[string]struct{}, name, host string) []netip.Prefix {
	if host == "" {
		return out
	}
	if _, dup := seen[host]; dup {
		return out
	}
	seen[host] = struct{}{}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		return append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		a.logger.Warn("callback.allowlist.resolve.failed",
			slog.String("central", name),
			slog.String("host", host))
		return append(out, a.known[host]...)
	}
	prefixes := make([]netip.Prefix, 0, len(ips))
	for _, ip := range ips {
		if addr, ok := netip.AddrFromSlice(ip.IP); ok {
			addr = addr.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	a.known[host] = prefixes
	return append(out, prefixes...)
}

// callbackHostFor resolves the host the CCU `cc` should push callbacks
// to. An explicit cfg.Callback.PublicHost wins (the operator's NAT
// override, applied to every central); otherwise the host is detected
// per-central as the egress interface toward THAT central, so the
// advertised address is reachable from each CCU independently — loopback
// for a co-located CCU, the LAN IP for an external one. Returns "" when
// the host cannot be determined; the caller then skips callbacks for
// that central (it still works, just without push events).
func callbackHostFor(cfg *config.Config, cc *config.CentralConfig) string {
	if cfg.Callback.PublicHost != "" {
		return cfg.Callback.PublicHost
	}
	return egressHostToward(cc.Host)
}

// egressHostToward is the local address the kernel picks toward host
// (netroute.EgressToward); "" when it cannot be determined.
func egressHostToward(host string) string { return netroute.EgressToward(host) }

// pickFirstCentral returns the first configured central's name, or "" when
// none is configured. It is only the MQTT bridge's default central name;
// anything that acts on a specific CCU must resolve the name it means.
func pickFirstCentral(cfg *config.Config) string {
	if len(cfg.Centrals) == 0 {
		return ""
	}
	return cfg.Centrals[0].Name
}

// singleCentralName returns the name of the registered central when
// the registry contains exactly one entry, otherwise the empty
// string. The REST router uses the result to pre-populate
// `central_name` in every request's [hmreqctx.RequestContext]. Multi-
// central deployments leave the request scope unset and rely on
// per-handler resolution.
func singleCentralName(reg *central.Registry) string {
	names := reg.Names()
	if len(names) == 1 {
		return names[0]
	}
	return ""
}

// Compile-time check that the config adapter satisfies the REST port.
var _ handlers.ConfigReader = (*adapter.ConfigAdapter)(nil)

// detectSupervisedRestart reports whether the daemon is running
// under a supervisor that will restart it after a clean shutdown.
// The check is cheap + heuristic — we do not try to verify the
// supervisor's restart policy; we look for tight markers that
// imply the daemon's IMMEDIATE parent (or runtime) is a
// supervisor, not just the terminal session.
//
// Signals (any one fires):
//
//   - OPENCCU_LOOM_SUPERVISOR=1 — explicit operator override.
//   - JOURNAL_STREAM set AND getppid()==1 — systemd attached the
//     daemon's stdout/stderr to journald and re-parented it to PID 1
//     (the unambiguous "I am a systemd service" signal; INVOCATION_ID
//     alone is too lax because gnome-terminal inherits it).
//   - getppid()==1 AND /run/systemd/system exists — fallback when
//     JOURNAL_STREAM was suppressed but systemd is still PID 1.
//   - KUBERNETES_SERVICE_HOST set — Kubernetes injects it into
//     every Pod and the kubelet always restarts dead containers.
//   - /.dockerenv exists — Docker / Podman containers; restart
//     policy is operator-chosen but presence is the usual signal.
//
// Missing all of these means the binary is running on bare metal
// from a shell. The SPA disables the Restart-Daemon button in
// that case so an operator does not accidentally take the daemon
// permanently offline.
func detectSupervisedRestart() bool {
	if os.Getenv("OPENCCU_LOOM_SUPERVISOR") == "1" {
		return true
	}
	ppid := os.Getppid()
	if ppid == 1 {
		if os.Getenv("JOURNAL_STREAM") != "" {
			return true
		}
		if _, err := os.Stat("/run/systemd/system"); err == nil {
			return true
		}
	}
	if os.Getenv("KUBERNETES_SERVICE_HOST") != "" {
		return true
	}
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	return false
}
