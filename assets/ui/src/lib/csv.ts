// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Client-side CSV building for tables the browser exports itself.

/**
 * Encodes one CSV cell. A spreadsheet evaluates a cell by its first
 * character, so one that would start a formula gets a leading apostrophe,
 * which makes it literal text. Same rule as the daemon's own CSV export.
 */
export function csvField(v: string): string {
  const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v;
  return /[",\r\n]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
}

/** Joins rows of cells into a CSV document with CRLF line ends. */
export function toCsv(rows: string[][]): string {
  return rows.map((r) => r.map(csvField).join(",")).join("\r\n");
}
