// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

/**
 * The choices of a filter whose value is persisted, for a list derived from
 * the rows on screen. A stored value regularly names something no row
 * carries any more: a CCU that was renamed or removed, or one whose last
 * row went. It stays among the choices, and the view shows the select while
 * it is set, so the filter never hides every row with no control to clear
 * it.
 */
export function withStoredChoice(list: string[], stored: string): string[] {
  return stored && !list.includes(stored) ? [...list, stored] : list;
}
