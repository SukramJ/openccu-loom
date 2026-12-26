// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Per-device maintenance store. Tracks the pending data points of the
// `:0` channel (CONFIG_PENDING, UPDATE_PENDING) without an API call per
// device. The device page reads the pending state from it for its header
// badge, and ChannelPanel reloads its form when the pending state clears.
//
// The store does NOT bulk-fetch on mount. Instead, it lazily mirrors the
// `data_point` envelopes of these parameters arriving on the WS bus. The
// subscription starts at the first use, so the store
// knows only the values that have changed since then.
//
// A device that has reported neither since then counts as not pending.

import { subscribe } from "./events.svelte";
import type { DataPointChangedEvent } from "$lib/api/types";

const TRACKED = new Set(["CONFIG_PENDING", "UPDATE_PENDING"]);

type DeviceMaintenance = Record<string, unknown>;

const state = $state<{ byDevice: Record<string, DeviceMaintenance> }>({
  byDevice: {},
});

// Per-device "settled" callback list — fires when CONFIG_PENDING (and
// UPDATE_PENDING) transitions from a truthy state to a falsy one. This
// is the moment a queued MASTER write actually landed on the device,
// so any panel that displays MASTER (or post-write VALUES) wants to
// re-fetch its data.
const settledHandlers = new Map<string, Set<() => void>>();

let bound = false;

function ensureBound() {
  if (bound) return;
  bound = true;
  subscribe((env) => {
    if (env.type !== "data_point") return;
    // The discriminated union narrows to the data_point branch but
    // the cast keeps payload typing tight under noUncheckedIndexedAccess.
    const p = env.payload as DataPointChangedEvent;
    if (!p.channel_address?.endsWith(":0")) return;
    if (!TRACKED.has(p.parameter)) return;
    const addr = p.channel_address.slice(0, -2);
    const prev = state.byDevice[addr] ?? {};
    const previousValue = prev[p.parameter];
    const next = { ...state.byDevice };
    next[addr] = { ...prev, [p.parameter]: p.value };
    state.byDevice = next;
    // Detect a true→false transition and fan-out to subscribers. Only fire
    // the first time we observe the transition (prev was truthy AND next
    // is falsy).
    if (Boolean(previousValue) === true && Boolean(p.value) === false) {
      const handlers = settledHandlers.get(addr);
      if (handlers) {
        for (const fn of handlers) fn();
      }
    }
  });
}

export const maintenanceStore = {
  /**
   * True iff CONFIG_PENDING or UPDATE_PENDING is currently set on the
   * device. The header badge of the device page reads this.
   */
  isPending(address: string): boolean {
    ensureBound();
    const m = state.byDevice[address];
    if (!m) return false;
    return Boolean(m.CONFIG_PENDING) || Boolean(m.UPDATE_PENDING);
  },
  /**
   * Register a callback that fires when CONFIG_PENDING / UPDATE_PENDING
   * for `address` transitions from true to false — the moment a
   * queued MASTER write actually flushes to the device. Returns an
   * idempotent unsubscribe closure.
   */
  onSettled(address: string, fn: () => void): () => void {
    ensureBound();
    let set = settledHandlers.get(address);
    if (!set) {
      set = new Set();
      settledHandlers.set(address, set);
    }
    set.add(fn);
    return () => {
      const s = settledHandlers.get(address);
      if (!s) return;
      s.delete(fn);
      if (s.size === 0) settledHandlers.delete(address);
    };
  },
};
