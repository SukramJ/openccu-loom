// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

package adapter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"sukramj.dev/go-hmrpc/ccu"
	"sukramj.dev/go-hmrpc/value"

	"github.com/SukramJ/openccu-loom/internal/config"
	"github.com/SukramJ/openccu-loom/pkg/hmenum"
)

// A system whose interface set changes at runtime — an openccu-lite box on
// which an add-on is installed, updated or removed — reports the change on
// the connection's watcher (ADR 0097, point 1). The watcher's hook only
// books it: the connection must not be called from the watcher's
// goroutine. A reconciliation on a goroutine of the generation then reads
// the add-on interfaces the profile reports and attaches every one the
// generation does not carry yet. Changes reported before the generation has
// its hub and pipeline wait until wireGeneration arms the following.
//
// An interface the system no longer reports stays attached: the connection
// reports it down, its devices go unavailable and keep their keys, and a
// re-add brings it back on its own. An add-on update (removed, then added)
// therefore does not churn the entities a consumer holds; an uninstalled
// add-on stays visible as down until the next generation.

// interfaceSetChanged is the watcher's interface-set hook: it books the
// change and starts a reconciliation once the generation is armed.
func (g *ccuGeneration) interfaceSetChanged(iface hmenum.Interface, appeared bool) {
	g.logger.Info("wire.interface_set.changed",
		slog.String("central", g.cc.Name),
		slog.String("interface", string(iface)),
		slog.Bool("appeared", appeared))
	g.setMu.Lock()
	g.setPending = true
	g.startReconcileLocked()
	g.setMu.Unlock()
}

// armInterfaceSet lets the generation follow its system's interface set,
// and runs the reconciliation a change reported before asked for.
func (g *ccuGeneration) armInterfaceSet() {
	g.setMu.Lock()
	g.setArmed = true
	g.startReconcileLocked()
	g.setMu.Unlock()
}

// startReconcileLocked starts the reconciliation goroutine when a change is
// pending, the generation is armed and none runs. The caller holds setMu.
// At most one runs; a change reported while it runs makes it run once more.
func (g *ccuGeneration) startReconcileLocked() {
	if !g.setPending || !g.setArmed || g.setRunning || g.ctx.Err() != nil {
		return
	}
	g.setRunning = true
	g.wg.Add(1)
	SafeGo("interface_set."+g.cc.Name, func() {
		defer g.wg.Done()
		for {
			g.setMu.Lock()
			if !g.setPending || g.ctx.Err() != nil {
				g.setRunning = false
				g.setMu.Unlock()
				return
			}
			g.setPending = false
			g.setMu.Unlock()
			g.reconcileInterfaces()
		}
	})
}

// reconcileInterfaces attaches every add-on interface the profile reports
// that the generation does not carry yet.
func (g *ccuGeneration) reconcileInterfaces() {
	for _, iface := range g.profile.addonInterfaces(g) {
		g.mu.Lock()
		_, held := g.ifaces[iface]
		g.mu.Unlock()
		if held {
			continue
		}
		if err := g.attachInterface(iface); err != nil {
			g.logger.Warn("wire.interface.attach_failed",
				slog.String("central", g.cc.Name),
				slog.String("interface", string(iface)),
				slog.String("err", err.Error()))
		}
	}
}

// attachInterface adds iface to the running generation. Its local side is
// wired and booked before the connection carries it, so the watcher's state
// hook finds the interface from its first state on: the first connected
// state starts its ingest, a first failure settles it, as for an interface
// the connection was built with. The interface joins the readiness tally
// and the periodic value reconciliation. A connection that refuses it takes
// the local side back.
func (g *ccuGeneration) attachInterface(iface hmenum.Interface) error {
	g.mu.Lock()
	pipeline, hub := g.pipeline, g.hub
	g.mu.Unlock()
	caller := connectionCaller{conn: g.conn, name: string(iface)}
	ci, err := g.wireInterface(g.ctx, iface, caller, hub, pipeline)
	if err != nil {
		return err
	}
	g.mu.Lock()
	g.ifaces[iface] = ci
	g.served[iface] = true
	// Clip first: the slice may still share a backing array with the
	// configuration the generation was copied from.
	g.cc.Interfaces = append(slices.Clip(g.cc.Interfaces), config.InterfaceSpec{Name: string(iface)})
	g.mu.Unlock()

	if err := g.conn.AddInterface(ccu.Interface{Name: string(iface)}); err != nil {
		g.mu.Lock()
		delete(g.ifaces, iface)
		delete(g.served, iface)
		g.cc.Interfaces = slices.DeleteFunc(slices.Clone(g.cc.Interfaces), func(s config.InterfaceSpec) bool {
			return strings.TrimSpace(s.Name) == string(iface)
		})
		g.mu.Unlock()
		g.teardownInterface(ci)
		if errors.Is(err, ccu.ErrInterfaceExists) {
			// The connection carries it under another spelling already.
			return nil
		}
		return fmt.Errorf("add interface: %w", err)
	}
	g.logger.Info("wire.interface.attached",
		slog.String("central", g.cc.Name),
		slog.String("interface", string(iface)))
	return nil
}

// connectionCaller calls an interface through the connection, resolving
// it at every call: the interface's local side is wired before the
// connection carries it. A call before that fails with the connection's
// ccu.ErrUnknownInterface.
type connectionCaller struct {
	conn *ccu.Connection
	name string
}

// Call implements [hmrpc.Caller].
func (c connectionCaller) Call(ctx context.Context, method string, params ...value.Value) (value.Value, error) {
	caller, err := c.conn.Caller(c.name)
	if err != nil {
		return nil, err
	}
	return caller.Call(ctx, method, params...)
}
