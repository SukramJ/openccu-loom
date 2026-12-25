// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
//
// Every list persists its CCU filter and hides the filter's select while
// its rows name at most one CCU. A stored filter that names another CCU
// then empties the list, so the select has to stay on screen for as long
// as the filter is set.
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, screen, fireEvent, within } from "@testing-library/svelte";

vi.mock("$lib/stores/centrals.svelte", () => ({
  centralStore: {
    items: ["ccu-a", "ccu-b"].map((name) => ({ name, readiness: { ready: true } })),
    offers: () => true,
    featureAvailable: () => true,
    centralsLacking: () => [],
    featureOf: () => undefined,
    byName: () => undefined,
    refresh: vi.fn(),
    ensureStream: vi.fn(),
  },
}));

vi.mock("$lib/stores/devices.svelte", () => ({
  deviceStore: {
    items: [
      {
        address: "D1",
        name: "Device of A",
        model: "X",
        central: "ccu-a",
        interface_id: "BidCos-RF",
        available: true,
        channels_count: 1,
      },
    ],
    loading: false,
    error: null,
    refresh: vi.fn().mockResolvedValue(undefined),
    ensureStream: vi.fn(),
  },
}));

// The matrix below the signal list has its own endpoint and test.
vi.mock("$lib/components/signal/RSSIMatrixSection.svelte", () => ({ default: () => ({}) }));

// Every endpoint answers without rows: which rows a view shows does not
// matter here, only that they do not name the stored CCU.
const answers: Record<string, unknown> = vi.hoisted(() => ({
  getSecuritySnapshot: { severity: "ok", classes: [], engine_healthy: true, zones: [] },
  rssiInfo: { devices: [] },
}));
vi.mock("$lib/api/client", () => ({
  api: new Proxy(
    {},
    {
      get: (_target, name) => () => Promise.resolve(answers[String(name)] ?? []),
    },
  ),
  ApiError: class ApiError extends Error {},
  friendlyError: (err: unknown) => String(err),
  setUnauthorizedHandler: vi.fn(),
}));

vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

vi.mock("$lib/components/ui/Select.svelte", async () => {
  const mod = await import("./__testutils__/SelectStub.svelte");
  return { default: mod.default };
});

import FirmwareList from "./FirmwareList.svelte";
import GroupList from "./GroupList.svelte";
import Inbox from "./Inbox.svelte";
import LinkList from "./LinkList.svelte";
import ProgramList from "./ProgramList.svelte";
import SignalQualityList from "./SignalQualityList.svelte";
import SysvarList from "./SysvarList.svelte";
import DeviceList from "./DeviceList.svelte";
import SecuritySources from "./security/SecuritySources.svelte";
import { deviceListFilters } from "$lib/stores/deviceListFilters.svelte";

beforeEach(() => localStorage.clear());
afterEach(() => cleanup());

function listboxWith(option: string): HTMLElement {
  const found = screen
    .queryAllByRole("listbox")
    .find((box) => within(box).queryByRole("option", { name: option, selected: true }));
  expect(found, `a select showing "${option}"`).toBeDefined();
  return found!;
}

describe("persisted CCU filter", () => {
  it.each<[string, string, () => unknown, string]>([
    ["Inbox", "inbox:central", () => render(Inbox), "common.all_ccus"],
    ["FirmwareList", "firmware:central", () => render(FirmwareList), "common.all_ccus"],
    ["GroupList", "groups:central", () => render(GroupList), "common.all_ccus"],
    ["SysvarList", "sysvars:central", () => render(SysvarList), "common.all_ccus"],
    ["SignalQualityList", "signal:central", () => render(SignalQualityList), "common.all_ccus"],
    ["ProgramList", "programs:central", () => render(ProgramList), "common.all_ccus"],
    ["LinkList", "links:central", () => render(LinkList), "common.all_ccus"],
    ["SecuritySources", "security-sources:central", () => render(SecuritySources), "security.sources.filter.all"],
    ["SecuritySources zones", "security-sources:zone", () => render(SecuritySources), "security.sources.filter.all"],
  ])("%s keeps the select that clears it", async (_name, key, show, all) => {
    localStorage.setItem(key, "ccu-b");
    show();

    const box = await waitFor(() => listboxWith("ccu-b"));
    await fireEvent.click(within(box).getByText(all));
    await waitFor(() => expect(localStorage.getItem(key)).toBe(""));
  });

  it("DeviceList keeps the select for a configured CCU without devices", async () => {
    deviceListFilters.centralFilter = "ccu-b";
    render(DeviceList);

    const box = await waitFor(() => listboxWith("ccu-b"));
    await fireEvent.click(within(box).getByText("common.all_ccus"));
    await waitFor(() => expect(deviceListFilters.centralFilter).toBe(""));
  });
});
