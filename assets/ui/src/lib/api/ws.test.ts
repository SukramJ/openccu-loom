// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";

// Minimal WebSocket stand-in: records sent frames and lets a test drive the
// open/message events connectEvents subscribes to.
type Listener = (e: unknown) => void;
class MockWebSocket {
  static instances: MockWebSocket[] = [];
  sent: string[] = [];
  private listeners: Record<string, Listener[]> = {};
  readyState = 1;
  constructor(public url: string) {
    MockWebSocket.instances.push(this);
  }
  addEventListener(type: string, cb: Listener) {
    (this.listeners[type] ??= []).push(cb);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {}
  emit(type: string, e?: unknown) {
    for (const cb of this.listeners[type] ?? []) cb(e);
  }
}

beforeEach(() => {
  MockWebSocket.instances = [];
  vi.stubGlobal("WebSocket", MockWebSocket as unknown as typeof WebSocket);
});
afterEach(() => vi.unstubAllGlobals());

import { connectEvents } from "./ws";

describe("connectEvents normalises device.refreshed", () => {
  it("reshapes the wire frame into the device_refreshed envelope the stores key on", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const got: unknown[] = [];
    stream.onMessage((ev) => got.push(ev));
    sock.emit("open");

    sock.emit("message", {
      data: JSON.stringify({
        topic: "device.ABC123.lifecycle",
        type: "device.refreshed",
        payload: {
          central: "ccu1",
          interface_id: "HmIP-RF",
          device_address: "ABC123",
          refreshed_at: "2030-05-01T10:05:00Z",
        },
      }),
    });

    expect(got).toEqual([
      {
        type: "device_refreshed",
        payload: { central: "ccu1", address: "ABC123", refreshed_at: "2030-05-01T10:05:00Z" },
      },
    ]);
    stream.close();
  });

  it("drops a device.refreshed frame without a device address or time", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const got: unknown[] = [];
    stream.onMessage((ev) => got.push(ev));
    sock.emit("open");

    sock.emit("message", {
      data: JSON.stringify({
        type: "device.refreshed",
        payload: { central: "ccu1", device_address: "ABC123" },
      }),
    });

    expect(got).toEqual([]);
    stream.close();
  });
});

describe("connectEvents heartbeat", () => {
  it("replies pong to the server ping so an idle socket is not torn down", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    expect(sock).toBeTruthy();

    sock.emit("open");
    sock.sent.length = 0; // drop the initial subscribe frame
    sock.emit("message", { data: JSON.stringify({ op: "ping" }) });

    expect(sock.sent).toContain(JSON.stringify({ op: "pong" }));
    stream.close();
  });

  it("echoes the ping token back so the daemon can time this connection", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    sock.sent.length = 0;

    sock.emit("message", { data: JSON.stringify({ op: "ping", echo: "4711" }) });

    expect(sock.sent).toContain(JSON.stringify({ op: "pong", echo: "4711" }));
    stream.close();
  });

  it("reports the round-trip the daemon measured, and nothing before it", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const seen: number[] = [];
    stream.onLatency((ms) => seen.push(ms));
    sock.emit("open");

    // A daemon older than wsapi 1.2 sends no rtt_ms at all — the client must
    // report nothing rather than inventing a figure. Without this control the
    // next assertion would pass against a client that emits on every ping.
    sock.emit("message", { data: JSON.stringify({ op: "ping", echo: "1" }) });
    expect(seen).toEqual([]);
    expect(stream.latencyMs()).toBeNull();

    sock.emit("message", {
      data: JSON.stringify({ op: "ping", echo: "2", rtt_ms: 12.5 }),
    });

    expect(seen).toEqual([12.5]);
    expect(stream.latencyMs()).toBe(12.5);
    stream.close();
  });

  it("forgets the round-trip on disconnect, because the next socket is a new route", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    sock.emit("message", {
      data: JSON.stringify({ op: "ping", echo: "1", rtt_ms: 40 }),
    });
    expect(stream.latencyMs()).toBe(40);

    sock.emit("close");

    expect(stream.latencyMs()).toBeNull();
    stream.close();
  });

  it("does not surface a ping frame as a data event", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const received: unknown[] = [];
    stream.onMessage((e) => received.push(e));

    sock.emit("open");
    sock.emit("message", { data: JSON.stringify({ op: "ping" }) });

    expect(received).toHaveLength(0);
    stream.close();
  });
});

describe("connectEvents event normalisation", () => {
  // Every discriminator the EventEnvelope union names must be reachable
  // from a real broadcast — a variant no wire type produces is a live
  // feature that has never fired and looks identical to a working one.
  function received(frame: unknown): unknown[] {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[MockWebSocket.instances.length - 1];
    const out: unknown[] = [];
    stream.onMessage((e) => out.push(e));
    sock.emit("open");
    sock.emit("message", { data: JSON.stringify(frame) });
    stream.close();
    return out;
  }

  it("normalises datapoint.value_changed into the data_point shape", () => {
    expect(
      received({
        type: "datapoint.value_changed",
        payload: {
          central: "ccu1",
          interface: "HmIP-RF",
          device_address: "ABC0000001",
          channel: 4,
          parameter: "STATE",
          value: true,
        },
      }),
    ).toEqual([
      {
        type: "data_point",
        payload: {
          central: "ccu1",
          interface: "HmIP-RF",
          channel_address: "ABC0000001:4",
          parameter: "STATE",
          value: true,
        },
      },
    ]);
  });

  it("carries display_value through the datapoint.value_changed normalisation", () => {
    // display_value is the daemon's value*multiplier projection (LEVEL,
    // DIRT_LEVEL, TIME_OF_OPERATION, ...); it has to survive this
    // normalisation step unchanged or every SPA consumer downstream of
    // ws.ts loses live coherence with its REST-seeded display.
    expect(
      received({
        type: "datapoint.value_changed",
        payload: {
          central: "ccu1",
          interface: "HmIP-RF",
          device_address: "ABC0000001",
          channel: 4,
          parameter: "LEVEL",
          value: 0.42,
          display_value: 42,
        },
      }),
    ).toEqual([
      {
        type: "data_point",
        payload: {
          central: "ccu1",
          interface: "HmIP-RF",
          channel_address: "ABC0000001:4",
          parameter: "LEVEL",
          value: 0.42,
          display_value: 42,
        },
      },
    ]);
  });

  it("normalises hub.sysvar_changed into the sysvar shape", () => {
    expect(
      received({
        type: "hub.sysvar_changed",
        payload: {
          central: "ccu1",
          name: "Anwesenheit",
          value_type: "BOOL",
          previous: false,
          value: true,
        },
      }),
    ).toEqual([
      {
        type: "sysvar",
        payload: { central: "ccu1", name: "Anwesenheit", value: true },
      },
    ]);
  });

  it("drops a sysvar frame without a name rather than emitting a broken payload", () => {
    expect(
      received({ type: "hub.sysvar_changed", payload: { central: "ccu1" } }),
    ).toEqual([]);
  });

  it("normalises device.availability_changed into the device_availability shape", () => {
    expect(
      received({
        type: "device.availability_changed",
        payload: {
          central: "ccu1",
          interface_id: "HmIP-RF",
          device_address: "ABC0000001",
          available: false,
        },
      }),
    ).toEqual([
      {
        type: "device_availability",
        payload: {
          central: "ccu1",
          address: "ABC0000001",
          available: false,
        },
      },
    ]);
  });

  it("drops an availability frame without an address rather than emitting a broken payload", () => {
    expect(
      received({
        type: "device.availability_changed",
        payload: { central: "ccu1", available: true },
      }),
    ).toEqual([]);
  });

  it("passes an unnormalised broadcast through with its wire type", () => {
    expect(
      received({ type: "hub.service_message", payload: { count: 3 } }),
    ).toEqual([{ type: "hub.service_message", payload: { count: 3 } }]);
  });
});

describe("connectEvents resync signal", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  it("invokes the resync handler on replay_lost", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    let resyncs = 0;
    stream.onResync(() => resyncs++);

    sock.emit("open");
    sock.emit("message", {
      data: JSON.stringify({ op: "replay_lost", oldest_seq: 42 }),
    });
    vi.advanceTimersByTime(300);

    expect(resyncs).toBe(1);
    stream.close();
  });

  it("coalesces a burst into one resync", () => {
    // A multi-CCU daemon signals once per central as each finishes its
    // boot snapshot. Reloading once per signal would refetch the whole
    // SPA state several times in a row.
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    let resyncs = 0;
    stream.onResync(() => resyncs++);

    sock.emit("open");
    for (let i = 0; i < 5; i++) {
      sock.emit("message", { data: JSON.stringify({ op: "replay_lost" }) });
    }
    vi.advanceTimersByTime(300);

    expect(resyncs).toBe(1);
    stream.close();
  });

  it("does not surface replay_lost as a data event", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const received: unknown[] = [];
    stream.onMessage((e) => received.push(e));

    sock.emit("open");
    sock.emit("message", { data: JSON.stringify({ op: "replay_lost" }) });
    vi.advanceTimersByTime(300);

    expect(received).toHaveLength(0);
    stream.close();
  });

  it("drops a pending resync when the stream is closed", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    let resyncs = 0;
    stream.onResync(() => resyncs++);

    sock.emit("open");
    sock.emit("message", { data: JSON.stringify({ op: "replay_lost" }) });
    stream.close();
    vi.advanceTimersByTime(300);

    expect(resyncs).toBe(0);
  });
});

describe("connectEvents resume cursor", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => vi.useRealTimers());

  /** Drives the close→backoff→reconnect path and returns the fresh socket. */
  function reconnect(sock: MockWebSocket): MockWebSocket {
    sock.emit("close");
    vi.advanceTimersByTime(20000);
    const next = MockWebSocket.instances[MockWebSocket.instances.length - 1];
    next.emit("open");
    return next;
  }

  function subscribeFrame(sock: MockWebSocket): Record<string, unknown> {
    const raw = sock.sent.find((s) => s.includes('"subscribe"'));
    expect(raw).toBeTruthy();
    return JSON.parse(raw as string);
  }

  it("subscribes without a cursor on the first connect", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];

    sock.emit("open");

    expect(subscribeFrame(sock)).toEqual({ op: "subscribe", topics: ["*"] });
    stream.close();
  });

  it("resumes from the highest seq it saw after a reconnect", () => {
    // Without the cursor the daemon replays nothing and sends no
    // replay_lost, so every event during the outage is lost behind a
    // badge that has already turned green again.
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    sock.emit("message", {
      data: JSON.stringify({
        seq: 7,
        type: "hub.service_message",
        payload: { count: 1 },
      }),
    });

    const next = reconnect(sock);

    expect(subscribeFrame(next)).toEqual({
      op: "subscribe",
      topics: ["*"],
      since: 7,
    });
    stream.close();
  });

  it("keeps the cursor monotonic across out-of-order frames", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    for (const seq of [11, 4]) {
      sock.emit("message", {
        data: JSON.stringify({ seq, type: "hub.service_message", payload: {} }),
      });
    }

    expect(subscribeFrame(reconnect(sock)).since).toBe(11);
    stream.close();
  });

  it("adopts the anchor from replay_lost so the next resume starts above the gap", () => {
    // The daemon's seq counter is process-local and restarts at 0, so a
    // cursor from before a restart is above its top and can only be
    // answered with replay_lost. Holding on to the higher cursor would
    // make every later reconnect lose the stream again.
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    sock.emit("message", {
      data: JSON.stringify({ seq: 900, type: "hub.service_message", payload: {} }),
    });
    sock.emit("message", {
      data: JSON.stringify({ op: "replay_lost", oldest_seq: 3 }),
    });

    expect(subscribeFrame(reconnect(sock)).since).toBe(3);
    stream.close();
  });

  it("resumes with the epoch the cursor was read in", () => {
    // seq restarts with the daemon. Without the epoch a cursor that lands
    // inside a restarted daemon's sequence is answered with a replay of
    // the new lifetime's events instead of replay_lost.
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    sock.emit("open");
    sock.emit("message", { data: JSON.stringify({ op: "hello", epoch: "A" }) });
    sock.emit("message", {
      data: JSON.stringify({ seq: 7, type: "hub.service_message", payload: {} }),
    });

    const next = reconnect(sock);

    expect(subscribeFrame(next)).toEqual({
      op: "subscribe",
      topics: ["*"],
      since: 7,
      since_epoch: "A",
    });
    stream.close();
  });

  it("adopts the new connection's epoch for the cursors it reads", () => {
    const stream = connectEvents();
    const first = MockWebSocket.instances[0];
    first.emit("open");
    first.emit("message", { data: JSON.stringify({ op: "hello", epoch: "A" }) });
    first.emit("message", {
      data: JSON.stringify({ seq: 7, type: "hub.service_message", payload: {} }),
    });

    const second = reconnect(first);
    second.emit("message", { data: JSON.stringify({ op: "hello", epoch: "B" }) });
    second.emit("message", {
      data: JSON.stringify({ op: "replay_lost", oldest_seq: 2, epoch: "B" }),
    });

    expect(subscribeFrame(reconnect(second))).toEqual({
      op: "subscribe",
      topics: ["*"],
      since: 2,
      since_epoch: "B",
    });
    stream.close();
  });

  it("does not surface the hello frame as a data event", () => {
    const stream = connectEvents();
    const sock = MockWebSocket.instances[0];
    const seen: unknown[] = [];
    stream.onMessage((e) => seen.push(e));
    sock.emit("open");
    sock.emit("message", { data: JSON.stringify({ op: "hello", epoch: "A" }) });

    expect(seen).toEqual([]);
    stream.close();
  });
});
