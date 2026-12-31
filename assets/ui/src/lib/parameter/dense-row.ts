// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

/**
 * The one-line row of the link page's short/long table: label on the left,
 * widget next to it, range and default below the widget or, with room, in a
 * third column. A link carries some forty parameters, so stacking the three
 * makes the page several screens long.
 *
 * The columns have fixed shares instead of `auto`, because every row is a
 * grid of its own and the widgets have to line up across rows. The row needs
 * an `@container` around it: its width is the table cell's, not the
 * viewport's.
 */
export const DENSE_ROW =
  "grid grid-cols-1 items-center gap-x-3 gap-y-0.5 " +
  "@xs:grid-cols-[minmax(0,2fr)_minmax(0,3fr)] " +
  "@xl:grid-cols-[minmax(0,13rem)_minmax(0,1fr)_minmax(0,10rem)]";

/** Places the range / default note in a dense row. */
export const DENSE_NOTE = "@xs:col-start-2 @xl:col-start-3";

/** The label cell: raw CCU names are one long word and must break. */
export const DENSE_LABEL = "min-w-0 [overflow-wrap:anywhere]";
