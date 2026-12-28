// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, afterEach } from "vitest";
import { t } from "$lib/i18n";
import { prefs } from "$lib/stores/preferences.svelte";

// These texts are not shown but written to the CCU, whose transports carry
// ISO-8859-1 only: the daemon refuses anything else before the call, so a
// typographic dash or quote here makes the suggested value unusable.
const WRITTEN_TO_CCU = ["links.wizard.default_name", "links.wizard.default_description"];

const initial = prefs.locale;
afterEach(() => {
  prefs.locale = initial;
});

describe("catalogue texts written to the CCU", () => {
  for (const locale of ["en", "de"] as const) {
    it.each(WRITTEN_TO_CCU)(`%s is ISO-8859-1 in ${locale}`, (key) => {
      prefs.locale = locale;
      const text = t(key, { sender: "A", receiver: "B" });
      expect(text).not.toBe(key);
      expect([...text].filter((c) => c.codePointAt(0)! > 0xff)).toEqual([]);
    });
  }
});
