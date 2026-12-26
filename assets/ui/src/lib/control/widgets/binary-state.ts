// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Which slot carries the state of a channel the BinarySensor tile shows,
// and how that state reads. The slot inventory per family is that of the
// paramset descriptions the CCU delivers: only part of the families call
// their slot STATE.

import type { DataPointSummary } from "$lib/api/types";
import type { ControlFamily } from "../families";
import type { ResolvedChannel } from "../resolver";

/** i18n keys for the two values of a BOOL state: [true, false]. */
type BoolLabels = readonly [string, string];

type StateSlot = {
  slot: string;
  /** Family the slot belongs to where it is not the channel's dominant one. */
  family?: ControlFamily;
  /** Captions of a BOOL whose description settles what `true` means.
   *  Without them the state reads "<parameter>: yes / no". */
  labels?: BoolLabels;
  /** value_list tokens that highlight the tile. An ENUM without them
   *  shows its label and stays neutral. */
  activeTokens?: readonly string[];
};

const ACTIVE_IDLE: BoolLabels = ["control.active", "control.idle"];
const OPEN_CLOSED: BoolLabels = ["enum.OPEN", "enum.CLOSED"];
const AUTHORIZED: BoolLabels = ["control.authorized", "control.not_authorized"];

// SMOKE_DETECTOR_ALARM_STATUS of the HmIP smoke detectors; the BidCos
// detectors carry a BOOL in the same slot.
const SMOKE_STATE: StateSlot = {
  slot: "STATE",
  family: "DANGER",
  labels: ACTIVE_IDLE,
  activeTokens: ["PRIMARY_ALARM", "INTRUSION_ALARM", "SECONDARY_ALARM"],
};
const CONTACT_STATE: StateSlot = {
  slot: "STATE",
  labels: OPEN_CLOSED,
  activeTokens: ["OPEN", "TILTED"],
};
const LOCK_STATE: StateSlot = { slot: "LOCK_STATE" };
const ACCESS_STATE: StateSlot = { slot: "STATE", labels: AUTHORIZED };
const ARM_STATE: StateSlot = {
  slot: "ARMSTATE",
  family: "ARMING",
  activeTokens: ["EXTSENS_ARMED", "ALLSENS_ARMED"],
};
const LOW_BATTERY: StateSlot = { slot: "LOWBAT" };

const DEFAULT_STATE: readonly StateSlot[] = [{ slot: "STATE", labels: ACTIVE_IDLE }];

// Ordered candidates: the first one the channel has is the state, the
// others are read out beside it. A family that is absent uses STATE.
// WIN_SC (settings and commands) and EVENT_INTERFACE (key events) have no
// such slot, so their channels show no state.
const STATE_SLOTS: Partial<Record<ControlFamily, readonly StateSlot[]>> = {
  ACCESS_RECEIVER: [ACCESS_STATE],
  ACCESS_TRANSCEIVER: [ACCESS_STATE],
  ARMING: [ARM_STATE],
  AUTO_RELOCK_TRANSCEIVER: [{ slot: "AUTO_RELOCK_STATE" }],
  BATTERIE: [LOW_BATTERY],
  DANGER: [SMOKE_STATE],
  // HM-Sec-Sir-WM channel 4 reports the arming state beside its device
  // status; the two status slots make DEVICE the dominant family.
  DEVICE: [ARM_STATE, { slot: "SABOTAGE", activeTokens: ["SABOTAGE"] }, LOW_BATTERY],
  DOOR_LOCK_STATE_TRANSCEIVER: [LOCK_STATE],
  DOOR_LOCK_STATE_TRANSMITTER: [LOCK_STATE],
  DOOR_SENSOR: [CONTACT_STATE],
  DOOR_STATE_TRANSCEIVER: [CONTACT_STATE],
  MAINTENANCE: [{ slot: "UNREACH" }],
  MOTIONDETECTOR_TRANSCEIVER: [{ slot: "MOTION_DETECTION_STATE", labels: ACTIVE_IDLE }],
  RAIN_DETECTION_TRANSMITTER: [{ slot: "RAINING", labels: ACTIVE_IDLE }],
  RHS: [CONTACT_STATE],
  // HmIP-SWSD-2: DIRT_LEVEL and SMOKE_LEVEL make SMOKE_DETECTOR dominant,
  // while the alarm state stays in DANGER.STATE.
  SMOKE_DETECTOR: [SMOKE_STATE],
  WATER_DETECTION_TRANSMITTER: [{ slot: "ALARMSTATE", labels: ACTIVE_IDLE }],
  WIN_SC_SECURE: [CONTACT_STATE],
  WIN_SC_SENSOR: [{ slot: "TIPTRONIC_STATE" }],
};

export type BinaryState = {
  dp: DataPointSummary;
  labels?: BoolLabels;
  activeTokens: readonly string[];
};

/** The state data point of the channel, or undefined when it has none. */
export function binaryState(resolved: ResolvedChannel): BinaryState | undefined {
  for (const candidate of STATE_SLOTS[resolved.family] ?? DEFAULT_STATE) {
    const dp = candidateDP(resolved, candidate);
    if (dp) return { dp, labels: candidate.labels, activeTokens: candidate.activeTokens ?? [] };
  }
  return undefined;
}

/** The channel's other readable slots, shown as readouts below the state. */
export function binaryReadouts(
  resolved: ResolvedChannel,
  state: DataPointSummary | undefined,
): DataPointSummary[] {
  return Object.values(resolved.slots).filter(
    (dp) =>
      dp !== state &&
      (dp.operations.read || dp.operations.event) &&
      (dp.type ?? "").toUpperCase() !== "ACTION" &&
      (dp.usage === undefined || dp.usage === "data_point"),
  );
}

function candidateDP(resolved: ResolvedChannel, c: StateSlot): DataPointSummary | undefined {
  const slots =
    c.family === undefined || c.family === resolved.family
      ? resolved.slots
      : resolved.siblings[c.family];
  return slots?.[c.slot];
}
