// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// The @thingfabric/fabric-ui context for the Matter area, one per SPA session.
//
// The Matter pages (status, pairing, fabrics, selection, endpoints,
// surface, diagnostics, topology) come from the package and read this context; the Matter
// route provides it above them. It is a module singleton rather than a
// per-mount object because the navigation gates outside the route (the
// sidebar, the navigation-views editor, the landing-page picker) and the
// reports page ask the same node store whether the bridge is enabled — one status, one source.
//
// Everything host-specific is wired here: the session-aware fetch with the
// CSRF header, the Ingress-aware API root, loom's catalogues layered over
// the package's, the shared toast and confirm stores, and the WebSocket hub
// in place of the package's own event stream.
import { createClient, createFabricUI, createTranslator, type StreamEvent, type Translate } from "@thingfabric/fabric-ui";
import { apiBase } from "$lib/api/base";
import { loomFetch } from "$lib/api/client";
import type { EventEnvelope } from "$lib/api/types";
import { catalogs } from "$lib/i18n";
import { confirmStore } from "./confirm.svelte";
import { onResync as onHubResync, subscribe as subscribeHub } from "./events.svelte";
import { prefs } from "./preferences.svelte";
import { toastStore } from "./toast.svelte";

/**
 * The hrefs of the Matter pages under loom's hash router, and the
 * prefix of one endpoint's page, which the endpoints page links each
 * endpoint to with its number appended.
 */
export const matterRoutes = {
  status: "#/matter",
  pair: "#/matter/pair",
  fabrics: "#/matter/fabrics",
  selection: "#/matter/selection",
  endpoints: "#/matter/endpoints",
  endpoint: "#/matter/endpoint/",
  surface: "#/matter/surface",
  diagnostics: "#/matter/diagnostics",
  topology: "#/matter/topology",
} as const;

// The daemon publishes the node events on the hub as `node.<event>` with
// the stream event's data as payload; the package's store takes them as
// `{ type: <event>, data }`. Every other envelope is not ours.
const NODE_PREFIX = "node.";

export function nodeEventFromEnvelope(ev: EventEnvelope): StreamEvent | null {
  if (!ev.type.startsWith(NODE_PREFIX)) return null;
  return { type: ev.type.slice(NODE_PREFIX.length), data: ev.payload } as StreamEvent;
}

// loomFetch and the catalogues are looked up on first use rather than at
// import, so importing this module (the sidebar does, for the nav gate)
// touches neither the client's nor the i18n module's exports before a page
// renders — a partial mock of either in a component test stays enough.
let translate: Translate | null = null;

export const fabricUI = createFabricUI({
  client: createClient(apiBase(), (input, init) => loomFetch(input, init)),
  // The locale getter reads reactive state, so the pages re-render on a
  // language switch; loom's keys win over the package's on a collision.
  t: (key, vars) => (translate ??= createTranslator(() => prefs.locale, catalogs))(key, vars),
  toast: {
    info: (m) => void toastStore.info(m),
    success: (m) => void toastStore.success(m),
    error: (m) => void toastStore.error(m),
  },
  confirm: (o) => confirmStore.ask(o),
  routes: matterRoutes,
  subscribe: nodeSubscription,
});

/**
 * The node store's event subscription over loom's WebSocket hub: the
 * node.* envelopes as the package's stream events, and the hub's resync
 * signal as the store's onResync. The hub signals a resync when the stream
 * has a gap it cannot replay (a daemon restart, a connection that fell too
 * far behind); without it the Matter pages would keep showing fabrics and
 * windows that changed during the gap.
 */
export function nodeSubscription(onEvent: (ev: StreamEvent) => void, onResync?: () => void): () => void {
  const offEvents = subscribeHub((ev) => {
    const node = nodeEventFromEnvelope(ev);
    if (node) onEvent(node);
  });
  const offResync = onResync ? onHubResync(onResync) : undefined;
  return () => {
    offEvents();
    offResync?.();
  };
}
