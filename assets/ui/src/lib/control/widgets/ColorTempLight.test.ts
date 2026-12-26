// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup, fireEvent, screen } from "@testing-library/svelte";
import type { DataPointSummary } from "$lib/api/types";
import type { ResolvedChannel } from "../resolver";

vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import ColorTempLight from "./ColorTempLight.svelte";
import UniversalLight from "./UniversalLight.svelte";

function dp(parameter: string, overrides: Partial<DataPointSummary>): DataPointSummary {
  return {
    parameter,
    observed: true,
    operations: { read: true, write: true, event: true },
    unique_id: `dp-${parameter}`,
    usage: "data_point",
    ...overrides,
  } as DataPointSummary;
}

const KELVIN = dp("COLOR_TEMPERATURE", { type: "INTEGER", value: 7000, min: 1000, max: 10200 });

afterEach(() => cleanup());

function kelvinRange() {
  const slider = screen
    .getAllByRole("slider")
    .find((s) => s.getAttribute("aria-valuenow") === "7000")!;
  return [slider.getAttribute("aria-valuemin"), slider.getAttribute("aria-valuemax")];
}

describe("colour temperature range", () => {
  it("ColorTempLight takes the bounds of the data point", () => {
    const resolved: ResolvedChannel = {
      family: "COLORTEMP",
      slots: { COLOR_TEMPERATURE: KELVIN },
      siblings: {},
    };
    render(ColorTempLight, { props: { resolved, title: "Lamp", onSetSlot: vi.fn() } });
    expect(kelvinRange()).toEqual(["1000", "10200"]);
  });

  it("UniversalLight takes the bounds of the data point", () => {
    const resolved: ResolvedChannel = {
      family: "UNIVERSAL_LIGHT_RECEIVER",
      slots: { COLOR_TEMPERATURE: KELVIN },
      siblings: {},
    };
    render(UniversalLight, { props: { resolved, title: "Lamp", onSetSlot: vi.fn() } });
    expect(kelvinRange()).toEqual(["1000", "10200"]);
  });
});

describe("DUAL_WHITE_COLOR", () => {
  // HM-LC-DW-WM channel 2: LEVEL is a FLOAT from 0 to 1, LEVEL_REAL its
  // read-only counterpart; there is no kelvin slot.
  it("shows and writes the white tone on LEVEL", async () => {
    const onSetSlot = vi.fn();
    const resolved: ResolvedChannel = {
      family: "DUAL_WHITE_COLOR",
      slots: {
        LEVEL: dp("LEVEL", { type: "FLOAT", value: 0.4, min: 0, max: 1 }),
        LEVEL_REAL: dp("LEVEL_REAL", {
          type: "FLOAT",
          value: 0.4,
          operations: { read: true, write: false, event: true },
        }),
      },
      siblings: {},
    };
    render(ColorTempLight, { props: { resolved, title: "Lamp", onSetSlot } });
    expect(screen.getByText("40 %")).toBeTruthy();
    await fireEvent.keyDown(screen.getByRole("slider"), { key: "End" });
    expect(onSetSlot).toHaveBeenCalledExactlyOnceWith("LEVEL", 1);
  });
});
