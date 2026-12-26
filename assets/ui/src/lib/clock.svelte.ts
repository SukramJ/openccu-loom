// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Shared wall clock for relative times ("3 minutes ago"). One interval serves
// every mounted view; it runs while at least one view uses it. The live
// frames move the timestamps themselves; this only keeps the distance to
// "now" honest between frames.

export const CLOCK_INTERVAL_MS = 30_000;

const clock = $state({ now: new Date() });
let users = 0;
let timer: ReturnType<typeof setInterval> | undefined;

/**
 * Returns the shared clock. Call it during component initialisation: it
 * registers the caller for as long as the component is mounted.
 */
export function useClock(): { readonly now: Date } {
  $effect(() => {
    users += 1;
    if (users === 1) {
      clock.now = new Date();
      timer = setInterval(() => {
        clock.now = new Date();
      }, CLOCK_INTERVAL_MS);
    }
    return () => {
      users -= 1;
      if (users === 0) {
        clearInterval(timer);
        timer = undefined;
      }
    };
  });
  return clock;
}
