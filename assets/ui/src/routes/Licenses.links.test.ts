// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup, screen } from "@testing-library/svelte";

vi.mock("$lib/api/client", () => ({
  api: {
    getSBOM: vi.fn().mockResolvedValue({
      components: [
        {
          name: "pkg",
          externalReferences: [
            { type: "website", url: "https://example.org/" },
            { type: "vcs", url: "javascript:void(0)" },
          ],
        },
      ],
    }),
    sbomDownloadUrl: () => "/sbom",
  },
  ApiError: class extends Error {},
}));
vi.mock("$lib/stores/info.svelte", () => ({
  infoStore: { info: null, refresh: vi.fn().mockResolvedValue(undefined) },
}));
vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import Licenses from "./Licenses.svelte";

afterEach(() => cleanup());

describe("Licenses component URLs", () => {
  it("links only http(s) URLs and shows the others as text", async () => {
    render(Licenses);
    const links = await screen.findAllByRole("link", { name: "licenses.links.website" });
    expect(links[0]).toHaveAttribute("href", "https://example.org/");
    expect(screen.queryByRole("link", { name: "licenses.links.vcs" })).toBeNull();
    expect(screen.getAllByText(/javascript:void\(0\)/).length).toBeGreaterThan(0);
  });
});
