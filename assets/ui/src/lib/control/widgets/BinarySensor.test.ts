// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
//
// The families routed to BinarySensor do not share one slot name: the
// state sits in the slot their paramset description names, and an ENUM
// state arrives as value_list index. The channels below carry the slots
// of the recorded descriptions of the named models.
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup, screen } from "@testing-library/svelte";
import type { DataPointSummary } from "$lib/api/types";
import { resolveChannel } from "../resolver";

vi.mock("$lib/i18n", () => ({
  t: (key: string, vars?: Record<string, unknown>) =>
    vars ? `${key}::${JSON.stringify(vars)}` : key,
}));

import BinarySensor from "./BinarySensor.svelte";

function dp(
  parameter: string,
  control: string,
  value: unknown,
  overrides: Partial<DataPointSummary> = {},
): DataPointSummary {
  return {
    parameter,
    control,
    type: "BOOL",
    value,
    observed: true,
    operations: { read: true, write: false, event: true },
    unique_id: `dp-${parameter}`,
    usage: "data_point",
    ...overrides,
  } as DataPointSummary;
}

function show(dps: DataPointSummary[], secondary?: string) {
  const resolved = resolveChannel(dps)!;
  return render(BinarySensor, { props: { resolved, title: "Tile", secondary } });
}

/** The tile's icon carries the title as its label and flips its glyph. */
function highlighted(container: HTMLElement): boolean {
  return container.textContent!.includes("●");
}

afterEach(() => cleanup());

const ALARM = ["IDLE_OFF", "PRIMARY_ALARM", "INTRUSION_ALARM", "SECONDARY_ALARM"];

describe("BinarySensor — state slot per family", () => {
  it.each([
    ["motion", [dp("MOTION", "MOTIONDETECTOR_TRANSCEIVER.MOTION_DETECTION_STATE", true)], "control.active", true],
    ["no motion", [dp("MOTION", "MOTIONDETECTOR_TRANSCEIVER.MOTION_DETECTION_STATE", false)], "control.idle", false],
    ["rain", [dp("RAINING", "RAIN_DETECTION_TRANSMITTER.RAINING", true)], "control.active", true],
    ["water", [dp("ALARMSTATE", "WATER_DETECTION_TRANSMITTER.ALARMSTATE", true)], "control.active", true],
    ["contact as BOOL", [dp("STATE", "DOOR_SENSOR.STATE", true)], "enum.OPEN", true],
    [
      "contact as ENUM index",
      [dp("STATE", "DOOR_SENSOR.STATE", 0, { type: "ENUM", value_list: ["CLOSED", "OPEN"] })],
      "Closed",
      false,
    ],
    [
      "handle tilted",
      [dp("STATE", "RHS.STATE", 1, { type: "ENUM", value_list: ["CLOSED", "TILTED", "OPEN"] })],
      "Tilted",
      true,
    ],
    [
      "smoke alarm",
      [dp("SMOKE_DETECTOR_ALARM_STATUS", "DANGER.STATE", 1, { type: "ENUM", value_list: ALARM })],
      "Primary Alarm",
      true,
    ],
    ["low battery", [dp("LOWBAT", "BATTERIE.LOWBAT", true)], "LOWBAT: common.yes", true],
    ["access", [dp("STATE", "ACCESS_RECEIVER.STATE", false)], "control.not_authorized", false],
    [
      "auto-relock",
      [dp("AUTO_RELOCK_STATE", "AUTO_RELOCK_TRANSCEIVER.AUTO_RELOCK_STATE", false)],
      "AUTO_RELOCK_STATE: common.no",
      false,
    ],
  ])("%s", (_name, dps, text, active) => {
    const { container } = show(dps);
    expect(screen.getByText(text)).toBeTruthy();
    expect(highlighted(container)).toBe(active);
  });

  it("shows the lock state by its label without calling a value active", () => {
    const { container } = show([
      dp("LOCK_STATE", "DOOR_LOCK_STATE_TRANSCEIVER.LOCK_STATE", 2, {
        type: "ENUM",
        value_list: ["UNKNOWN", "LOCKED", "UNLOCKED"],
      }),
    ]);
    expect(screen.getByText("Unlocked")).toBeTruthy();
    expect(highlighted(container)).toBe(false);
  });

  it("reads the alarm of HmIP-SWSD-2 from DANGER beside its level slots", () => {
    const { container } = show([
      dp("SMOKE_DETECTOR_ALARM_STATUS", "DANGER.STATE", 2, { type: "ENUM", value_list: ALARM }),
      dp("SMOKE_DETECTOR_COMMAND", "SMOKE_DETECTOR.COMMAND", null, {
        type: "ENUM",
        operations: { read: false, write: true, event: false },
      }),
      dp("DIRT_LEVEL", "SMOKE_DETECTOR.DIRT_LEVEL", 0.1, { type: "FLOAT" }),
      dp("SMOKE_LEVEL", "SMOKE_DETECTOR.SMOKE_LEVEL", 0.2, { type: "FLOAT" }),
    ]);
    expect(screen.getByText("Intrusion Alarm")).toBeTruthy();
    expect(highlighted(container)).toBe(true);
    expect(screen.getByText("DIRT_LEVEL")).toBeTruthy();
    // A write-only slot reports nothing, so it gets no readout.
    expect(screen.queryByText("SMOKE_DETECTOR_COMMAND")).toBeNull();
  });

  it("reads the arming state of HM-Sec-Sir-WM beside its device status", () => {
    show([
      dp("ARMSTATE", "ARMING.ARMSTATE", 2, {
        type: "ENUM",
        value_list: ["DISARMED", "EXTSENS_ARMED", "ALLSENS_ARMED", "ALARM_BLOCKED"],
      }),
      dp("ERROR_SABOTAGE", "DEVICE.SABOTAGE", 0, {
        type: "ENUM",
        value_list: ["NO_ERROR", "SABOTAGE"],
      }),
      dp("LOWBAT", "DEVICE.LOWBAT", false),
    ]);
    expect(screen.getByText("Allsens Armed")).toBeTruthy();
    expect(screen.getByText("No Error")).toBeTruthy();
  });
});

describe("BinarySensor — unknown state and channel type", () => {
  it("claims no state before the first report", () => {
    show([dp("MOTION", "MOTIONDETECTOR_TRANSCEIVER.MOTION_DETECTION_STATE", false, { observed: false })]);
    expect(screen.getByText("—")).toBeTruthy();
  });

  it("claims no state on a channel without a state slot", () => {
    show([dp("HANDLE_LOCK", "WIN_SC.HANDLE_LOCK", true)]);
    expect(screen.getByText("—")).toBeTruthy();
  });

  it("keeps the state visible beside the channel type", () => {
    show([dp("RAINING", "RAIN_DETECTION_TRANSMITTER.RAINING", true)], "Rain sensor");
    expect(screen.getByText("Rain sensor · control.active")).toBeTruthy();
  });
});
