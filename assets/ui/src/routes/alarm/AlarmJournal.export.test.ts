// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup, fireEvent, screen } from "@testing-library/svelte";

vi.mock("$lib/api/client", () => ({
  api: {
    listAlarmJournal: vi.fn().mockResolvedValue([
      {
        id: 1,
        when: "2026-01-02T03:04:05Z",
        zone_id: "z1",
        class: "arm",
        event: "armed",
        actor: "=1+1",
        source: "@x",
      },
    ]),
  },
  friendlyError: (e: unknown) => String(e),
}));
vi.mock("$lib/stores/alarmPanel.svelte", () => ({
  alarmPanelStore: { zonesConfig: [{ id: "z1", name: "+zone" }], journal: [] },
}));
vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import AlarmJournal from "./AlarmJournal.svelte";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("AlarmJournal CSV export", () => {
  it("writes formula-leading cells as literal text", async () => {
    let blob: Blob | undefined;
    vi.spyOn(URL, "createObjectURL").mockImplementation((b) => {
      blob = b as Blob;
      return "blob:x";
    });
    vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});

    render(AlarmJournal);
    await screen.findAllByText("=1+1");
    await fireEvent.click(screen.getByRole("button", { name: /alarm\.journal\.export_csv/ }));

    const row = (await blob!.text()).split("\r\n")[1];
    expect(row).toContain("'+zone");
    expect(row).toContain("'=1+1");
    expect(row).toContain("'@x");
  });
});
