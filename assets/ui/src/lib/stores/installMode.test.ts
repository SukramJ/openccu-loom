// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach } from "vitest";

const { mockList, mockKnown, mockSet } = vi.hoisted(() => ({
  mockList: vi.fn(),
  mockKnown: vi.fn(),
  mockSet: vi.fn(),
}));

vi.mock("$lib/api/client", () => ({
  api: {
    listInstallModeInterfaces: (...args: unknown[]) => mockList(...args),
    listInterfaces: (...args: unknown[]) => mockKnown(...args),
    setInstallModeInterface: (...args: unknown[]) => mockSet(...args),
  },
  ApiError: class ApiError extends Error {
    status = 0;
  },
}));

vi.mock("$lib/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) =>
    params ? `${key}:${Object.values(params).join(",")}` : key,
}));

import { installModeStore } from "./installMode.svelte";

// A mixed fleet: an openccu-lite system and a CCU both expose HmIP-RF, so
// the interface name alone cannot say which radio to open.
const TWO_CENTRALS = [
  { central: "a", interface: "HmIP-RF", active: false, seconds: 0, observed: true },
  { central: "b", interface: "HmIP-RF", active: false, seconds: 0, observed: true },
];

// The same two radios as GET /interfaces names them.
const KNOWN = TWO_CENTRALS.map((e) => ({
  id: `${e.central}-${e.interface}`,
  name: `${e.central}-${e.interface}`,
  connected: true,
  interface: e.interface,
  central_id: e.central,
  pairing: "window",
}));

beforeEach(() => {
  vi.clearAllMocks();
  mockKnown.mockResolvedValue(KNOWN);
});

function known(interfaceName: string, central: string, pairing?: string) {
  return {
    id: `${central}-${interfaceName}`,
    name: `${central}-${interfaceName}`,
    connected: true,
    interface: interfaceName,
    central_id: central,
    ...(pairing ? { pairing } : {}),
  };
}

describe("installModeStore.choices — what can be paired on", () => {
  it("joins the countdown by central and interface, in the daemon's order", async () => {
    mockKnown.mockResolvedValue([
      known("BidCos-Wired", "a", "search"),
      known("HmIP-RF", "a", "window"),
      known("VirtualDevices", "a"),
      known("HmIP-RF", "b", "window"),
    ]);
    mockList.mockResolvedValue([
      { ...TWO_CENTRALS[1], active: true, seconds: 40 },
      TWO_CENTRALS[0],
    ]);
    await installModeStore.refresh();

    expect(installModeStore.choices).toEqual([
      { central: "a", interface: "BidCos-Wired", pairing: "search", active: false, seconds: 0 },
      { central: "a", interface: "HmIP-RF", pairing: "window", active: false, seconds: 0 },
      { central: "b", interface: "HmIP-RF", pairing: "window", active: true, seconds: 40 },
    ]);
  });

  it("offers the bus search on a central whose only interface is BidCos-Wired", async () => {
    mockKnown.mockResolvedValue([known("BidCos-Wired", "a", "search")]);
    mockList.mockResolvedValue([]);
    await installModeStore.refresh();
    expect(installModeStore.choices.map((c) => c.pairing)).toEqual(["search"]);
  });

  it("offers nothing when the interfaces cannot be read, and keeps the running window", async () => {
    mockKnown.mockRejectedValue(new Error("503"));
    mockList.mockResolvedValue([{ ...TWO_CENTRALS[0], active: true, seconds: 12 }]);
    await installModeStore.refresh();
    expect(installModeStore.choices).toEqual([]);
    expect(installModeStore.active).toBe(true);
    expect(installModeStore.remainingSeconds).toBe(12);
  });

  it("offers nothing on a daemon without an interface", async () => {
    mockKnown.mockResolvedValue(null);
    mockList.mockResolvedValue([]);
    await installModeStore.refresh();
    expect(installModeStore.choices).toEqual([]);
  });
});

describe("installModeStore.toggle — central targeting", () => {
  it("opens the install mode on the named central of two same-named interfaces", async () => {
    mockList.mockResolvedValue(TWO_CENTRALS);
    mockSet.mockResolvedValue(TWO_CENTRALS);
    await installModeStore.refresh();

    await installModeStore.toggle({ interface: "HmIP-RF", central: "b" });

    expect(mockSet).toHaveBeenCalledWith(
      "HmIP-RF",
      true,
      expect.objectContaining({ central: "b", seconds: 60 }),
    );
    // With two centrals the banner has to say which one it is about.
    expect(installModeStore.banner).toContain("HmIP-RF · b");
  });

  it("sends the entry's central with a single central too", async () => {
    const one = [TWO_CENTRALS[0]];
    mockKnown.mockResolvedValue([KNOWN[0]]);
    mockList.mockResolvedValue(one);
    mockSet.mockResolvedValue(one);
    await installModeStore.refresh();

    await installModeStore.toggle({ interface: "HmIP-RF" });

    expect(mockSet).toHaveBeenCalledWith(
      "HmIP-RF",
      true,
      expect.objectContaining({ central: "a" }),
    );
    expect(installModeStore.banner).not.toContain("·");
  });

  it("stops the window on the central whose entry is active", async () => {
    const running = [
      TWO_CENTRALS[0],
      { ...TWO_CENTRALS[1], active: true, seconds: 40 },
    ];
    mockList.mockResolvedValue(running);
    mockSet.mockResolvedValue(TWO_CENTRALS);
    await installModeStore.refresh();

    await installModeStore.toggle({ interface: "HmIP-RF", central: "b" });

    // b's entry is the running one, so the toggle is a stop; matching by
    // interface name alone would have read a's idle entry and started.
    expect(mockSet).toHaveBeenCalledWith(
      "HmIP-RF",
      false,
      expect.objectContaining({ central: "b" }),
    );
  });
});
