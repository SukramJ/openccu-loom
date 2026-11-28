import type { EventEnvelope } from "./types";
import { apiBase } from "./base";

/**
 * Small WebSocket client with exponential-backoff reconnect. Auth is
 * inherited from the session cookie the browser sends on the upgrade
 * request.
 *
 * Usage:
 *
 *   const ws = connectEvents();
 *   ws.onMessage((ev) => { ... });
 *   onDestroy(() => ws.close());
 */
export type EventStream = {
  onMessage(handler: (ev: EventEnvelope) => void): () => void;
  /** Register a callback that fires whenever the socket transitions between
   * connecting / open / closed. Returns an unsubscribe function. */
  onStateChange(
    handler: (s: "connecting" | "open" | "closed") => void,
  ): () => void;
  /**
   * Register a callback for the daemon's resync signal
   * (`{op:"replay_lost"}`): the stream cannot bring this client to the
   * current state, so whatever it holds must be reloaded over REST.
   *
   * The daemon sends it after a boot snapshot — it writes the model to
   * MQTT's retained topics and tells stream subscribers to reload rather
   * than replaying tens of thousands of frames at them — and when a
   * connection fell so far behind that queued events had to be dropped.
   *
   * Returns an unsubscribe function.
   */
  onResync(handler: () => void): () => void;
  /**
   * Register a callback for the round-trip time between this client and the
   * daemon, in milliseconds. The daemon measures it from the heartbeat this
   * client echoes and reports it on the following `ping`, so the first value
   * arrives one ping interval (30s) after connecting and updates once per
   * interval after that.
   *
   * This is the browser→daemon distance alone. It is unrelated to the
   * daemon→CCU latency the hub's `connection_latency_ms` metric reports, and
   * the two must never be shown as one number: over an Ingress tunnel or a
   * remote host this leg can dwarf the CCU's while the CCU is perfectly
   * healthy.
   *
   * Returns an unsubscribe function.
   */
  onLatency(handler: (rttMs: number) => void): () => void;
  close(): void;
  readonly state: () => "connecting" | "open" | "closed";
  /** Last measured round-trip to the daemon in ms, or null before the first
   * heartbeat completed. */
  readonly latencyMs: () => number | null;
};

// Wire shape the daemon sends. Distinct from the SPA-facing
// EventEnvelope so the normaliser below is the single place that
// reshapes server events into the discriminator the rest of the SPA
// already consumes ("data_point", "custom_data_point", "sysvar",
// "device_availability", "device_refreshed").
type WireEnvelope = {
  topic?: string;
  type?: string;
  ts?: string;
  payload?: unknown;
  // Control frames (`{op:"ping"}`) reuse the same channel.
  op?: string;
  // On a `ping`: the opaque token to echo back, and the round-trip the
  // daemon measured for the preceding heartbeat. Both are optional — a
  // daemon older than wsapi 1.2 sends neither.
  echo?: string;
  rtt_ms?: number;
};

type WireDataPointPayload = {
  central?: string;
  interface?: string;
  device_address?: string;
  channel?: number;
  parameter?: string;
  paramset_key?: string;
  value?: unknown;
  // display_value mirrors the REST data-point summary's field of the same
  // name (value * multiplier), present only for a non-trivial multiplier.
  display_value?: number;
};

/**
 * The server heartbeat frame `{op:"ping"}` the client must pong, or null when
 * raw is any other frame. Returns the frame rather than a boolean because the
 * pong has to carry its `echo` back verbatim for the daemon to time the
 * round-trip.
 */
function asControlPing(
  raw: unknown,
): { echo?: string; rtt_ms?: number } | null {
  if (typeof raw !== "object" || raw === null) return null;
  const frame = raw as { op?: unknown; echo?: unknown; rtt_ms?: unknown };
  if (frame.op !== "ping") return null;
  return {
    echo: typeof frame.echo === "string" ? frame.echo : undefined,
    rtt_ms: typeof frame.rtt_ms === "number" ? frame.rtt_ms : undefined,
  };
}

/**
 * The epoch of the daemon's `{op:"hello", epoch}` frame, or null for any
 * other frame.
 */
export function helloEpoch(raw: unknown): string | null {
  if (!raw || typeof raw !== "object") return null;
  const frame = raw as { op?: unknown; epoch?: unknown };
  if (frame.op !== "hello" || typeof frame.epoch !== "string" || frame.epoch === "") {
    return null;
  }
  return frame.epoch;
}

/**
 * True for the daemon's resync signal `{op:"replay_lost"}` — the stream
 * has a gap this client cannot reconstruct and must reload from REST.
 */
function isResyncSignal(raw: unknown): boolean {
  return (
    typeof raw === "object" &&
    raw !== null &&
    (raw as { op?: unknown }).op === "replay_lost"
  );
}

/**
 * Map a wire envelope to the SPA's internal `EventEnvelope` shape.
 * Returns null when the frame is a control op (`ping`/`pong`) or not
 * recognisable. Centralising the mapping keeps consumer components
 * (QuickControlTab, SensorChannelList, ChannelPanel, maintenanceStore)
 * decoupled from the wire format — they keep using
 * `env.type === "data_point"` and reading `payload.channel_address`.
 *
 * Every discriminator the `EventEnvelope` union names must be produced
 * here for some wire type; a declared shape nothing emits is a live
 * feature that has never fired. Frames without a normalized shape fall
 * through with their wire type and payload untouched.
 */
function normalizeEvent(raw: unknown): EventEnvelope | null {
  if (!raw || typeof raw !== "object") return null;
  const wire = raw as WireEnvelope;
  if (wire.op) return null; // ping/pong/etc.
  const type = wire.type ?? "";
  if (type === "datapoint.value_changed" && wire.payload) {
    const p = wire.payload as WireDataPointPayload;
    if (
      typeof p.device_address !== "string" ||
      typeof p.channel !== "number" ||
      typeof p.parameter !== "string"
    ) {
      return null;
    }
    return {
      type: "data_point",
      payload: {
        central: p.central ?? "",
        interface: p.interface ?? "",
        channel_address: `${p.device_address}:${p.channel}`,
        parameter: p.parameter,
        value: p.value,
        display_value: p.display_value,
      },
    };
  }
  if (type === "custom_data_point.state_changed" && wire.payload) {
    const p = wire.payload as {
      central?: string;
      device_address?: string;
      channel?: number;
      name?: string;
      kind?: string;
      state?: Record<string, unknown>;
    };
    if (
      typeof p.device_address !== "string" ||
      typeof p.name !== "string" ||
      typeof p.channel !== "number"
    ) {
      return null;
    }
    return {
      type: "custom_data_point",
      payload: {
        central: p.central ?? "",
        device_address: p.device_address,
        channel: p.channel,
        name: p.name,
        kind: p.kind,
        state: p.state ?? {},
      },
    };
  }
  if (type === "hub.sysvar_changed" && wire.payload) {
    const p = wire.payload as {
      central?: string;
      name?: string;
      value?: unknown;
    };
    if (typeof p.name !== "string") return null;
    return {
      type: "sysvar",
      payload: {
        central: p.central ?? "",
        name: p.name,
        value: p.value,
      },
    };
  }
  if (type === "device.availability_changed" && wire.payload) {
    const p = wire.payload as {
      central?: string;
      device_address?: string;
      available?: boolean;
    };
    if (
      typeof p.device_address !== "string" ||
      typeof p.available !== "boolean"
    ) {
      return null;
    }
    return {
      type: "device_availability",
      payload: {
        central: p.central ?? "",
        address: p.device_address,
        available: p.available,
      },
    };
  }
  if (type === "device.refreshed" && wire.payload) {
    const p = wire.payload as {
      central?: string;
      device_address?: string;
      refreshed_at?: string;
    };
    if (
      typeof p.device_address !== "string" ||
      typeof p.refreshed_at !== "string"
    ) {
      return null;
    }
    return {
      type: "device_refreshed",
      payload: {
        central: p.central ?? "",
        address: p.device_address,
        refreshed_at: p.refreshed_at,
      },
    };
  }
  // Pass-through for events the SPA doesn't actively normalise yet —
  // consumers branch on `env.type` and silently ignore unknown ones.
  return { type, payload: wire.payload } as EventEnvelope;
}

export function connectEvents(): EventStream {
  let socket: WebSocket | null = null;
  let closed = false;
  let attempt = 0;
  const handlers = new Set<(ev: EventEnvelope) => void>();
  const stateHandlers = new Set<
    (s: "connecting" | "open" | "closed") => void
  >();
  const resyncHandlers = new Set<() => void>();
  const latencyHandlers = new Set<(rttMs: number) => void>();
  // Last round-trip the daemon reported for this connection. Reset on
  // reconnect: the new socket may take a different path (a laptop that moved
  // from WiFi to mobile data), so the old reading describes a route that no
  // longer exists.
  let lastLatencyMs: number | null = null;
  let current: "connecting" | "open" | "closed" = "connecting";
  // Highest cursor this stream has seen. The daemon stamps every event
  // with a monotonic `seq` and replays buffered events above the `since`
  // a subscribe carries, so carrying the cursor across a reconnect is
  // what closes the gap a laptop sleep, a WiFi blip or an Ingress
  // bounce opens. 0 means "no cursor yet" — seq starts at 1.
  let lastSeq = 0;
  // The daemon lifetime `lastSeq` belongs to, from the `{op:"hello"}` frame
  // every connection opens with. seq restarts at 0 with the daemon, so a
  // cursor alone can land inside a restarted daemon's sequence and be
  // answered with a replay of the wrong events; sending the epoch with it
  // turns that into replay_lost. null until the first hello.
  let lastEpoch: string | null = null;
  // A boot snapshot signals once per central, so a multi-CCU daemon
  // emits a short burst. Coalesce it into one reload.
  let resyncTimer: ReturnType<typeof setTimeout> | null = null;

  const url = buildURL();

  function buildURL(): string {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    return `${proto}//${location.host}${apiBase()}/events`;
  }

  function setState(next: "connecting" | "open" | "closed") {
    if (current === next) return;
    current = next;
    for (const h of stateHandlers) h(current);
  }

  /**
   * Absorb the daemon's cursor from any frame that carries one — events
   * and the `replay_done` acknowledgement alike. The daemon assigns
   * `seq` in ascending order, so taking only the higher value costs
   * nothing and keeps a malformed frame from rewinding the resume point
   * into events this client has already seen.
   */
  function noteSeq(raw: unknown): void {
    if (!raw || typeof raw !== "object") return;
    const seq = (raw as { seq?: unknown }).seq;
    if (typeof seq === "number" && Number.isFinite(seq) && seq > lastSeq) {
      lastSeq = seq;
    }
  }

  function connect() {
    if (closed) return;
    setState("connecting");
    socket = new WebSocket(url);
    socket.addEventListener("open", () => {
      attempt = 0;
      setState("open");
      // Subscribe broadly. The hub uses topic-based fan-out — without
      // an explicit subscription the server would drop every event on
      // the floor for this client. The SPA wants the full firehose
      // (devices, hub, central, interfaces) so the wildcard catches
      // future event topics too.
      //
      // A reconnect carries the cursor so the daemon either replays the
      // events this client missed or answers `replay_lost`, which drives
      // the reload path below. A subscribe without `since` gets neither,
      // leaving the views holding pre-outage state. The first connect has
      // nothing to resume from.
      const frame: {
        op: string;
        topics: string[];
        since?: number;
        since_epoch?: string;
      } = {
        op: "subscribe",
        topics: ["*"],
      };
      if (lastSeq > 0) {
        frame.since = lastSeq;
        if (lastEpoch !== null) frame.since_epoch = lastEpoch;
      }
      try {
        socket?.send(JSON.stringify(frame));
      } catch {
        // Subscribing is best-effort: a transient send error here is
        // recovered by the close→reconnect path.
      }
    });
    socket.addEventListener("message", (msg) => {
      let parsed: unknown;
      try {
        parsed = JSON.parse(msg.data);
      } catch {
        return;
      }
      // The server heartbeats with {op:"ping"} every 30s and closes the socket
      // when no client frame arrives within its 60s read deadline. On an idle
      // page nothing else is sent, so without this pong the connection is torn
      // down and re-established every minute — the live indicator flickers.
      // (Browsers do not auto-answer application-level pings, only protocol
      // PING control frames, which this server does not use.)
      const ping = asControlPing(parsed);
      if (ping) {
        // Echo the daemon's token back verbatim so it can time this
        // connection. A daemon that sends no token gets the bare pong the
        // heartbeat has always been.
        const pong: { op: string; echo?: string } = { op: "pong" };
        if (ping.echo !== undefined) pong.echo = ping.echo;
        try {
          socket?.send(JSON.stringify(pong));
        } catch {
          // A transient send failure is recovered by the close→reconnect path.
        }
        if (ping.rtt_ms !== undefined && Number.isFinite(ping.rtt_ms)) {
          lastLatencyMs = ping.rtt_ms;
          for (const h of latencyHandlers) h(ping.rtt_ms);
        }
        return;
      }
      const epoch = helloEpoch(parsed);
      if (epoch !== null) {
        // The hello is the connection's first frame, ahead of every event,
        // so each seq noted from here on belongs to this epoch. The cursor
        // the subscribe above carried was sent with the previous one.
        lastEpoch = epoch;
        return;
      }
      noteSeq(parsed);
      if (isResyncSignal(parsed)) {
        // `oldest_seq` is the anchor to resume above: everything below it
        // either arrived or was dropped and this client cannot tell
        // which. Adopting it verbatim — not only when it grows — is what
        // recovers from a daemon restart, whose seq counter starts over
        // at 0 and would otherwise leave a permanently unreachable
        // cursor behind.
        const anchor = (parsed as { oldest_seq?: unknown }).oldest_seq;
        if (typeof anchor === "number" && Number.isFinite(anchor)) {
          lastSeq = anchor;
        }
        if (resyncTimer !== null) clearTimeout(resyncTimer);
        resyncTimer = setTimeout(() => {
          resyncTimer = null;
          for (const h of resyncHandlers) h();
        }, 250);
        return;
      }
      const env = normalizeEvent(parsed);
      if (!env) return;
      for (const h of handlers) h(env);
    });
    socket.addEventListener("close", () => {
      setState("closed");
      // The next socket measures a fresh route; keeping the old figure would
      // display a latency for a connection that no longer exists.
      lastLatencyMs = null;
      if (closed) return;
      // Exponential backoff capped at 15 s.
      const delay = Math.min(15000, 500 * 2 ** Math.min(attempt, 5));
      attempt += 1;
      setTimeout(connect, delay);
    });
    socket.addEventListener("error", () => {
      // The `close` listener drives the retry — silence errors here.
    });
  }

  connect();

  return {
    onMessage(handler) {
      handlers.add(handler);
      return () => handlers.delete(handler);
    },
    onStateChange(handler) {
      stateHandlers.add(handler);
      return () => stateHandlers.delete(handler);
    },
    onResync(handler) {
      resyncHandlers.add(handler);
      return () => resyncHandlers.delete(handler);
    },
    onLatency(handler) {
      latencyHandlers.add(handler);
      return () => latencyHandlers.delete(handler);
    },
    close() {
      closed = true;
      if (resyncTimer !== null) {
        clearTimeout(resyncTimer);
        resyncTimer = null;
      }
      socket?.close();
    },
    state: () => current,
    latencyMs: () => lastLatencyMs,
  };
}

/**
 * The opener of a relayed event source: delivers each raw frame of the
 * daemon's event stream as it arrived on the wire and returns the function
 * that closes the source.
 */
export type FrameSource = (onFrame: (raw: unknown) => void) => () => void;

/**
 * An EventStream over frames a host relays instead of a socket this client
 * owns — the web component inside Home Assistant, where the integration
 * holds the daemon connection (ADR 0089). The relay answers the heartbeat
 * and resumes after a reconnect itself, so this side neither pongs nor
 * carries a cursor and reports no latency; it interprets the same frames
 * the socket path does: the resync signal and the events.
 *
 * Without a source the stream stays "closed" and delivers nothing; the
 * editor then shows what it loaded and what its own writes return.
 */
export function streamFromFrames(source: FrameSource | null): EventStream {
  const handlers = new Set<(ev: EventEnvelope) => void>();
  const stateHandlers = new Set<(s: "connecting" | "open" | "closed") => void>();
  const resyncHandlers = new Set<() => void>();
  let current: "connecting" | "open" | "closed" = source ? "open" : "closed";
  const close = source
    ? source((raw) => {
        if (asControlPing(raw)) return;
        if (isResyncSignal(raw)) {
          for (const h of resyncHandlers) h();
          return;
        }
        const env = normalizeEvent(raw);
        if (!env) return;
        for (const h of handlers) h(env);
      })
    : () => {};
  return {
    onMessage(handler) {
      handlers.add(handler);
      return () => handlers.delete(handler);
    },
    onStateChange(handler) {
      stateHandlers.add(handler);
      return () => stateHandlers.delete(handler);
    },
    onResync(handler) {
      resyncHandlers.add(handler);
      return () => resyncHandlers.delete(handler);
    },
    onLatency() {
      return () => {};
    },
    close() {
      if (current === "closed") return;
      close();
      current = "closed";
      for (const h of stateHandlers) h(current);
    },
    state: () => current,
    latencyMs: () => null,
  };
}
