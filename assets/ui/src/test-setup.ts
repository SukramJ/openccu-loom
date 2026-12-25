// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// Jest-dom matchers (toBeInTheDocument, toHaveTextContent, …)
// are registered here so every test file that runs in the
// happy-dom environment can use them without a per-file import.
import "@testing-library/jest-dom/vitest";
import { Storage } from "happy-dom";

// Node 25 and newer define `localStorage` and `sessionStorage` as own
// getters on globalThis without a flag. Unless the process was started with
// `--localstorage-file`, Node 26 answers `undefined` for `localStorage` and
// writes an ExperimentalWarning to stderr. Where a DOM environment leaves
// such a getter in place, every bare `localStorage.…` in a test fails with
// "Cannot read properties of undefined (reading 'clear')". Node 24, which
// CI pins, has no such globals.
//
// Vitest 5.1.2 puts the storage of its window over Node's getters, so this
// block then finds nothing to do. It stands for an environment that does
// not: `window` is the same object as globalThis there, so
// window.localStorage is the same empty getter, and a fresh Storage from
// happy-dom takes its place. It is also a no-op in the `node` environment,
// which has no window.
if (typeof window !== "undefined") {
  const global = globalThis as Record<string, unknown>;
  for (const key of ["localStorage", "sessionStorage"] as const) {
    if (global[key] === undefined) {
      Object.defineProperty(globalThis, key, {
        value: new Storage(),
        configurable: true,
        writable: true,
      });
    }
  }
}
