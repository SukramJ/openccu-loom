// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { describe, it, expect } from "vitest";
import { sliderStep, snapToStep } from "./slider-step";

const float = (name: string, min: number, max: number, def?: number) => ({
  name,
  type: "FLOAT" as const,
  min,
  max,
  default: def,
});

describe("sliderStep", () => {
  it.each([
    // Temperatures in half degrees, as the CCU WebUI lists them.
    [float("TEMPERATURE_LOWERING", 5, 25, 17), 0.5],
    [float("TEMPERATURE_MINIMUM", 4.5, 14.5, 5), 0.5],
    [float("TEMPERATURE_OFFSET", -3.5, 3.5, 0), 0.5],
    [float("P1_TEMPERATURE_FRIDAY_10", 5, 30, 17), 0.5],
    // Declared off the half-degree grid, so the grid is not theirs.
    [float("TEMPERATUREFALL_VALUE", 0.5, 2.5, 1.4), 0.1],
    [float("TEMPERATURE_OFFSET", -12.8, 12.7, 0), 0.1],
    // Otherwise the decimals the CCU declares.
    [float("TWO_POINT_HYSTERESIS", 0, 2, 0.4), 0.1],
    [float("LOW_BAT_LIMIT", 0, 25.2, 2.2), 0.1],
    [float("LONGITUDE", -180, 180, 7.46), 0.01],
    [float("METER_CONSTANT_GAS", 0.001, 65.536, 0.01), 0.001],
    [float("ON_TIME", 0, 108000, 111600), 1],
    // Whole-number limits on a fraction leave no positions in between.
    [float("VALVE_MAXIMUM_POSITION", 0, 1, 1), 0.1],
    [float("VOLTAGE_0", 0, 0.2, 0), 0.01],
    [float("NO_DEFAULT", 0, 10), 1],
    // Shown as a percentage: one percent.
    [{ ...float("LEVEL", 0, 1), multiplier: 100 }, 0.01],
    [{ ...float("BOOST_TIME", 0, 30, 5), type: "INTEGER" as const }, 1],
  ])("%o → %d", (param, step) => {
    expect(sliderStep(param)).toBe(step);
  });
});

describe("snapToStep", () => {
  it("moves a value to the grid that starts at the minimum", () => {
    const eco = float("TEMPERATURE_LOWERING", 5, 25, 17);
    expect(snapToStep(eco, 16.74065)).toBe(16.5);
    expect(snapToStep(eco, 24.9)).toBe(25);
    expect(snapToStep(float("X", 0.1, 25.6, 0.5), 0.30000000000000004)).toBe(0.3);
  });

  it("stays inside the limits", () => {
    const p = float("X", 0, 10, 2);
    expect(snapToStep(p, -3)).toBe(0);
    expect(snapToStep(p, 12)).toBe(10);
  });
});
