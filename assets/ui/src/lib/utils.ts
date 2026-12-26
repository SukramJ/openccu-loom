// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors. Portions derived from shadcn-svelte, Copyright 2023 Hunter Johnston, 2023 CokaKoala, 2023 shadcn, MIT.

import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";
import { host } from "$lib/host/host";

/**
 * Tailwind class composition helper, the `cn` of shadcn/ui and shadcn-svelte.
 * Allows conditional classes with `clsx` and resolves conflicts
 * (e.g. `bg-red-500 bg-blue-500` → `bg-blue-500`) via tailwind-merge.
 */
export function cn(...inputs: ClassValue[]): string {
  return twMerge(clsx(inputs));
}

/**
 * Read a string from the host's storage (localStorage in the SPA), returning `fallback` when the key is
 * absent or storage is unavailable. Pair with {@link saveLS} to persist a
 * per-view filter across reloads.
 */
export function loadLS(key: string, fallback = ""): string {
  try {
    return host().storage.getItem(key) ?? fallback;
  } catch {
    return fallback;
  }
}

/** Best-effort write to localStorage; ignores a disabled or full store. */
export function saveLS(key: string, value: string): void {
  try {
    host().storage.setItem(key, value);
  } catch {
    // storage unavailable — the value simply does not persist.
  }
}

/**
 * Build a case-insensitive text predicate over a free-text search term.
 *
 * A text matches when it contains the term literally or, where the term is a
 * valid regular expression, when that expression matches; so a device list
 * can be searched by patterns like `BidCos-RF\.MEQ` or `MEQ|HEQ`. An invalid
 * pattern (e.g. an unbalanced paren mid-typing) leaves the literal match
 * alone. An empty term matches everything.
 */
export function makeTextMatcher(term: string): (text: string) => boolean {
  const q = term.trim();
  if (!q) return () => true;
  let re: RegExp | null = null;
  try {
    re = new RegExp(q, "i");
  } catch {
    re = null;
  }
  const lower = q.toLowerCase();
  // The literal substring match is an additional pass, never a fallback
  // that a valid-but-different-meaning regex disables. A CCU-style name
  // like "Wohnzimmer (Decke)" compiles as a regex (the parens become a
  // capture group) and then matches nothing containing that literal
  // text, which would otherwise empty the whole list for an exact,
  // pasted-in name — the common case, not the power-user one.
  return (text: string) => {
    const t = text.toLowerCase();
    if (t.includes(lower)) return true;
    return re ? re.test(text) : false;
  };
}
