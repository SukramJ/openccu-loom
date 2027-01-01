// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { describe, expect, it } from "vitest";
import { confirmStore } from "./confirm.svelte";

describe("a confirmation whose asker is gone", () => {
  it("closes as cancelled", async () => {
    const asker = new AbortController();
    const answer = confirmStore.ask({ title: "a", signal: asker.signal });
    expect(confirmStore.pending).not.toBeNull();
    asker.abort();
    expect(confirmStore.pending).toBeNull();
    await expect(answer).resolves.toBe(false);
  });

  it("leaves a later question open", async () => {
    const asker = new AbortController();
    const first = confirmStore.ask({ title: "a", signal: asker.signal });
    const second = confirmStore.ask({ title: "b" });
    await expect(first).resolves.toBe(false);
    asker.abort();
    expect(confirmStore.pending?.options.title).toBe("b");
    confirmStore.resolve(true);
    await expect(second).resolves.toBe(true);
  });

  it("is not asked when it is gone already", async () => {
    await expect(confirmStore.ask({ title: "a", signal: AbortSignal.abort() })).resolves.toBe(false);
    expect(confirmStore.pending).toBeNull();
  });
});
