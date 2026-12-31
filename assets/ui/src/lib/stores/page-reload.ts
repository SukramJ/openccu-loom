// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

let reload: (() => void) | null = null;

/**
 * Says that the page is ours to load anew. The SPA's entry calls it; the
 * editor element does not, because the page around it belongs to Home
 * Assistant.
 */
export function ownThePage(): void {
  reload = () => location.reload();
}

/** Loads the page anew, and with it every store. Answers false when the page is not ours. */
export function reloadPage(): boolean {
  if (reload === null) return false;
  reload();
  return true;
}
