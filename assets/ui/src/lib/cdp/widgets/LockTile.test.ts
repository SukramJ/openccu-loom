// @vitest-environment happy-dom
//
// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.
//
// The lock tile shows what the daemon says about the lock (`is_locked`), not
// the wire: STATE is true while an RF lock is open, and an HmIP lock has no
// STATE at all.

import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import type { CustomDPSummary, EventEnvelope } from "$lib/api/types";

const mocks = vi.hoisted(() => ({
  listDataPoints: vi.fn(),
  listCustomDataPoints: vi.fn(),
  invoke: vi.fn(),
  push: undefined as undefined | ((ev: unknown) => void),
}));

vi.mock("$lib/api/client", () => ({
  api: {
    listDataPoints: (...a: unknown[]) => mocks.listDataPoints(...a),
    listCustomDataPoints: (...a: unknown[]) => mocks.listCustomDataPoints(...a),
    invokeCustomDataPoint: (...a: unknown[]) => mocks.invoke(...a),
  },
  friendlyError: (err: unknown) => String(err),
}));
vi.mock("$lib/stores/events.svelte", () => ({
  onResync: () => () => {},
  subscribe: (fn: (ev: unknown) => void) => {
    mocks.push = fn;
    return () => {};
  },
}));
vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import LockTile from "./LockTile.svelte";

const ADDRESS = "KEQ0000001";

async function show(isLocked: boolean | null, dataPoints: unknown[] = []) {
  const cdp = {
    name: "STATE",
    kind: "lock",
    channel_no: 1,
    capabilities: { open: true },
    state: { is_locked: isLocked },
  } as unknown as CustomDPSummary;
  mocks.listDataPoints.mockResolvedValue(dataPoints);
  mocks.listCustomDataPoints.mockResolvedValue([cdp]);
  render(LockTile, { props: { address: ADDRESS, cdp } });
  await waitFor(() => expect(mocks.listCustomDataPoints).toHaveBeenCalled());
}

const button = (label: string) =>
  screen.getByLabelText(label) as HTMLButtonElement;

beforeEach(() => vi.clearAllMocks());
afterEach(() => cleanup());

describe("LockTile", () => {
  it("shows an open RF lock (STATE=true) as unlocked and offers to lock it", async () => {
    await show(false, [{ parameter: "STATE", value: true, observed: true }]);
    await waitFor(() => expect(screen.getByText("control.unlocked")).toBeTruthy());
    expect(button("lock.lock").disabled).toBe(false);
    expect(button("lock.unlock").disabled).toBe(true);
  });

  it("shows a locked HmIP lock, which has no STATE, and offers to unlock it", async () => {
    await show(true, [{ parameter: "LOCK_STATE", value: 1, observed: true }]);
    await waitFor(() => expect(screen.getByText("control.locked")).toBeTruthy());
    await fireEvent.click(button("lock.unlock"));
    expect(mocks.invoke).toHaveBeenCalledWith(ADDRESS, "STATE", "unlock");
  });

  it("offers both commands while the state is not known", async () => {
    await show(null);
    await waitFor(() =>
      expect(screen.getByText("control.status_unknown")).toBeTruthy(),
    );
    expect(button("lock.lock").disabled).toBe(false);
    expect(button("lock.unlock").disabled).toBe(false);
  });

  it("follows a pushed state and ignores that of another device", async () => {
    await show(true);
    await waitFor(() => expect(screen.getByText("control.locked")).toBeTruthy());
    const push = (device_address: string) =>
      mocks.push?.({
        type: "custom_data_point",
        payload: { central: "", device_address, channel: 1, name: "STATE", state: { is_locked: false } },
      } as unknown as EventEnvelope);
    push("OTHER00001");
    expect(screen.queryByText("control.unlocked")).toBeNull();
    push(ADDRESS);
    await waitFor(() => expect(screen.getByText("control.unlocked")).toBeTruthy());
  });
});
