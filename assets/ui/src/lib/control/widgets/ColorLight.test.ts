// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
//
// RGBW_COLOR.COLOR of HM-LC-RGBW-WM is described as 0–255, but only
// 0–199 is the hue circle; 200 selects white.
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup, fireEvent, screen } from "@testing-library/svelte";
import type { DataPointSummary } from "$lib/api/types";
import type { ResolvedChannel } from "../resolver";

vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import ColorLight from "./ColorLight.svelte";

function channel(value: number, max = 255): ResolvedChannel {
  return {
    family: "RGBW_COLOR",
    slots: {
      COLOR: {
        parameter: "COLOR",
        type: "INTEGER",
        value,
        min: 0,
        max,
        observed: true,
        operations: { read: true, write: true, event: true },
        unique_id: "dp-color",
        usage: "data_point",
      } as DataPointSummary,
    },
    siblings: {},
  };
}

function show(resolved: ResolvedChannel) {
  const onSetSlot = vi.fn();
  render(ColorLight, { props: { resolved, title: "Strip", onSetSlot } });
  return onSetSlot;
}

afterEach(() => cleanup());

describe("ColorLight — COLOR range", () => {
  it("ends the slider at the hue circle, not at the described maximum", () => {
    show(channel(100));
    expect(screen.getByRole("slider").getAttribute("aria-valuemax")).toBe("199");
  });

  it("follows a data point that ends below the hue circle", () => {
    show(channel(10, 120));
    expect(screen.getByRole("slider").getAttribute("aria-valuemax")).toBe("120");
    expect(screen.queryByRole("button", { name: "light.mode.white" })).toBeNull();
  });

  it("writes white from its own button", async () => {
    const onSetSlot = show(channel(100));
    const white = screen.getByRole("button", { name: "light.mode.white" });
    expect(white.getAttribute("aria-pressed")).toBe("false");
    await fireEvent.click(white);
    expect(onSetSlot).toHaveBeenCalledExactlyOnceWith("COLOR", 200);
  });

  it("names white instead of a hue and keeps the thumb on the track", () => {
    show(channel(200));
    expect(screen.queryByText("control.hue 200")).toBeNull();
    expect(
      screen.getByRole("button", { name: "light.mode.white" }).getAttribute("aria-pressed"),
    ).toBe("true");
    expect(screen.getByRole("slider").getAttribute("aria-valuenow")).toBe("199");
  });
});
