// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Shared channel-type heuristics for the Übersicht tab. CdpTilesPanel,
// ChannelTiles and ChannelStatusBadge route their per-channel rendering
// decisions through these helpers. The switch, light, cover, lock and
// valve prefixes are close to the daemon's schedule-domain table
// (domainFromActorType in internal/central/adapter/schedules.go), which
// knows neither climate nor siren.

export type Domain =
  | "switch"
  | "light"
  | "cover"
  | "climate"
  | "lock"
  | "valve"
  | "siren"
  | null;

/**
 * Classify a channel's type string into a homematic actor domain.
 * Sensor / transmitter channels share prefixes with their actor
 * counterparts (SWITCH_TRANSMITTER vs SWITCH_VIRTUAL_RECEIVER, etc.);
 * the writability of the operative parameter must be checked
 * separately by the caller.
 */
export function detectDomain(type: string | undefined): Domain {
  const s = (type ?? "").toUpperCase();
  if (!s) return null;
  if (s.startsWith("DIMMER") || s.includes("DIMMER") || s.startsWith("LIGHT"))
    return "light";
  if (s.startsWith("BLIND") || s.startsWith("SHUTTER") || s.startsWith("COVER"))
    return "cover";
  if (s.startsWith("DOOR_LOCK") || s.startsWith("KEYMATIC")) return "lock";
  if (
    s.startsWith("CLIMATECONTROL") ||
    s.includes("HEATING_CLIMATECONTROL") ||
    s.includes("THERMOSTAT")
  )
    return "climate";
  if (s.startsWith("VALVE") || s === "WATER_VALVE" || s.startsWith("WATER_VALVE"))
    return "valve";
  if (
    s.startsWith("SIREN") ||
    s.startsWith("ACOUSTIC_SIGNAL") ||
    s.startsWith("ALARM_ACTUATOR")
  )
    return "siren";
  if (s.startsWith("SWITCH") || s.startsWith("ENERGIE_METER")) return "switch";
  return null;
}

/**
 * The CCU parameter a control of the domain writes when the user
 * interacts.
 */
export function operativeParameter(d: Exclude<Domain, null>): string {
  switch (d) {
    case "switch":
    case "lock":
    case "siren":
      return "STATE";
    case "light":
    case "cover":
    case "valve":
      return "LEVEL";
    case "climate":
      return "SET_POINT_TEMPERATURE";
  }
}

/**
 * Channels that the Übersicht tab skips entirely — they have their
 * own dedicated UI block (maintenance grid, schedule sub-tab, device-
 * pseudo channel goes to the Konfigurieren tab).
 */
export function isOverviewExcluded(args: {
  address: string;
  number: number;
  type?: string;
}): boolean {
  if (args.address.endsWith(":0")) return true;
  if (args.number < 0) return true; // device-level pseudo-channel
  const t = (args.type ?? "").toUpperCase();
  if (t.endsWith("WEEK_PROFILE")) return true;
  return false;
}

/**
 * Virtual-remote models — the CCU-internal 50-key pseudo devices whose
 * press parameters are real, clickable actions. Mirrors the daemon's
 * device-model classification so the device detail renders the key grid
 * for exactly these models.
 */
const VIRTUAL_REMOTE_MODELS = new Set(["HM-RCV-50", "HMW-RCV-50", "HmIP-RCV-50"]);

export function isVirtualRemoteModel(model: string | undefined): boolean {
  return VIRTUAL_REMOTE_MODELS.has((model ?? "").trim());
}

/**
 * True for the channel types the Übersicht panel renders as a dense
 * status-badge stripe instead of a full control tile: the
 * `*_TRANSMITTER` / `*_TRANSCEIVER` suffixes, the sensor types listed in
 * STATUS_CHANNEL_TYPES, and every type that classifies as no actor domain
 * (`detectDomain`). The type name decides; whether a parameter of the
 * channel is writable is not looked at.
 */
export function isStatusOnlyChannelType(type: string | undefined): boolean {
  const t = (type ?? "").toUpperCase();
  if (!t) return false;
  if (t.endsWith("_TRANSMITTER") || t.endsWith("_TRANSCEIVER")) return true;
  if (t === "MAINTENANCE") return true;
  if (STATUS_CHANNEL_TYPES.has(t)) return true;
  // Channels that don't map onto any known actor domain are read-only by
  // definition for our purposes — they live in the status stripe.
  if (detectDomain(t) === null) return true;
  return false;
}

/**
 * Explicit allow-list of sensor channel types whose name does not follow
 * the `_TRANSMITTER` / `_TRANSCEIVER` convention. Most of these come from
 * the older RF / BidCos firmware vocabulary.
 */
const STATUS_CHANNEL_TYPES = new Set([
  "SHUTTER_CONTACT",
  "TILT_SENSOR",
  "SMOKE_DETECTOR",
  "WATER_DETECTION_TRANSMITTER",
  "WATERDETECTIONSENSOR",
  "RAIN_DETECTION_TRANSMITTER",
  "RAINDETECTOR",
  "MOTION_DETECTOR",
  "MOTIONDETECTOR",
  "PRESENCEDETECTOR",
  "WEATHER",
  "WEATHER_RECEIVER",
  "CLIMATECONTROL_FLOOR_TRANSCEIVER",
  "POWERMETER",
  "POWERMETER_IGL",
  "ROTARY_HANDLE_SENSOR",
  "DOOR_SENSOR",
  "WINDOW_SENSOR",
  "ACCESS_TRANSCEIVER",
]);

/**
 * The parameters a collapsed status badge shows inline, in order of
 * priority. ChannelStatusBadge takes the first two that are observed and
 * falls back to the first observed value when none of them is.
 */
export const STATUS_HEADLINE_KEYS = [
  "ACTUAL_TEMPERATURE",
  "TEMPERATURE",
  "HUMIDITY",
  "STATE",
  "LEVEL",
  "ILLUMINATION",
  "BRIGHTNESS",
  "MOTION",
  "RAINING",
  "POWER",
] as const;
