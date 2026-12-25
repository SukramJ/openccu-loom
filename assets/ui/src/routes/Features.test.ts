// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, screen } from "@testing-library/svelte";

const mockGetFeatureCatalog = vi.fn();
const store = vi.hoisted(() => ({
  items: [] as unknown[],
  error: null as string | null,
  refresh: async () => {},
  ensureStream: () => {},
  byName: () => undefined,
}));

vi.mock("$lib/api/client", () => ({
  api: { getFeatureCatalog: (...args: unknown[]) => mockGetFeatureCatalog(...args) },
  ApiError: class ApiError extends Error {},
}));

vi.mock("$lib/stores/centrals.svelte", () => ({ centralStore: store }));

vi.mock("$lib/i18n", () => ({
  t: (key: string, vars?: Record<string, unknown>) => (vars ? `${key} ${JSON.stringify(vars)}` : key),
}));

import Features from "./Features.svelte";

const catalog = {
  schema_version: 1,
  paths: { loom: { name: { en: "Via loom" } }, direct: { name: { en: "Direct" } } },
  variants: {
    ccu: { name: { en: "CCU" }, paths: ["direct", "loom"] },
    openccu: { name: { en: "OpenCCU" }, paths: ["direct", "loom"] },
    homegear: { name: { en: "Homegear" }, paths: ["direct"] },
  },
  features: [
    {
      key: "system.backup.create",
      group: "system",
      origin: "loom",
      delivery: "on_demand",
      name: { en: "Backup" },
      support: {
        "ccu/loom": { status: "unsupported" },
        "openccu/loom": { status: "supported" },
      },
    },
    {
      key: "device.links",
      group: "device",
      origin: "catalog",
      delivery: "on_demand",
      name: { en: "Direct links" },
      support: { "homegear/direct": { status: "supported" } },
    },
  ],
};

describe("Features", () => {
  beforeEach(() => {
    mockGetFeatureCatalog.mockResolvedValue(catalog);
    store.items = [
      {
        name: "main",
        variant: "ccu",
        system_type: "ccu",
        features: {
          "system.backup.create": {
            available: false,
            reason: "not_supported_by_system",
            delivery: "on_demand",
          },
        },
      },
    ];
  });
  afterEach(() => cleanup());

  it("compares the variants reachable through the daemon and marks the own column", async () => {
    render(Features);
    await waitFor(() => expect(screen.getAllByText("feature.cell.supported").length).toBeGreaterThan(0));
    // The own variant's column header says so; the other one does not.
    expect(screen.getAllByText('features.col.own_variant {"variant":"CCU"}').length).toBeGreaterThan(0);
    expect(screen.getAllByText("OpenCCU").length).toBeGreaterThan(0);
    // A variant only reachable directly is no column, and a feature
    // without a cell on this path is no row.
    expect(screen.queryByText("Homegear")).toBeNull();
    expect(screen.queryByText("Direct links")).toBeNull();
    expect(screen.getAllByText("features.state.unavailable").length).toBeGreaterThan(0);
  });

  it("shows the error state when the catalog does not load", async () => {
    mockGetFeatureCatalog.mockRejectedValue(new Error("boom"));
    render(Features);
    await waitFor(() => expect(screen.getAllByText(/boom/).length).toBeGreaterThan(0));
  });
});
