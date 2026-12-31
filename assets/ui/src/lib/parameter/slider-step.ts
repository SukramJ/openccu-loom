// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import type { UISchemaParameter } from "$lib/api/types";
import { cleanFloat, multiplierOf } from "./display-value";

type SteppedParameter = Pick<
  UISchemaParameter,
  "name" | "type" | "min" | "max" | "default" | "multiplier"
>;

// Fewer positions than this make a slider useless: limits of 0 and 1 on a
// fraction would leave only its two ends.
const MIN_POSITIONS = 5;

function decimals(n: number): number {
  // cleanFloat drops binary noise, so the printed form is the declared one.
  return String(cleanFloat(n)).split(".")[1]?.length ?? 0;
}

/**
 * The slider's step in raw wire units.
 *
 * A CCU paramset description carries MIN, MAX and DEFAULT but no step, so
 * this is a grid for the slider and not a statement about the device's
 * resolution; the number field next to it takes any value.
 *
 * - Temperatures move by half a degree, the steps of the lists in the CCU
 *   WebUI (hmipChannelConfigDialogs.tcl, TEMPERATURE_MINIMUM / _MAXIMUM /
 *   _WINDOW_OPEN / _OFFSET), as long as the declared values are on that grid.
 * - Everything else moves by the decimals the declared values are written
 *   in, refined while the range would have hardly any position.
 */
export function sliderStep(param: SteppedParameter): number {
  if (param.type === "INTEGER") return 1;
  const declared = [param.min, param.max, param.default].filter(
    (v): v is number => typeof v === "number" && Number.isFinite(v),
  );
  if (
    /TEMPERATUR/.test(param.name.toUpperCase()) &&
    declared.every((v) => Number.isInteger(cleanFloat(v * 2)))
  ) {
    return 0.5;
  }
  // A fraction shown as a percentage moves by one displayed unit at most.
  const displayed = Math.ceil(Math.log10(Math.max(1, multiplierOf(param))));
  let digits = Math.max(displayed, ...declared.map(decimals));
  if (typeof param.min === "number" && typeof param.max === "number") {
    const range = param.max - param.min;
    while (range > 0 && cleanFloat(range * 10 ** digits) < MIN_POSITIONS) digits++;
  }
  return Number((10 ** -digits).toFixed(digits));
}

/** Move a raw value to the slider's grid, which starts at the minimum. */
export function snapToStep(param: SteppedParameter, raw: number): number {
  const step = sliderStep(param);
  const min = typeof param.min === "number" ? param.min : 0;
  const max = typeof param.max === "number" ? param.max : Infinity;
  const snapped = cleanFloat(min + Math.round((raw - min) / step) * step);
  return Math.min(max, Math.max(min, snapped));
}
