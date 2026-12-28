// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { afterEach, describe, expect, it } from "vitest";
import { configureHost } from "./install-host";
import { host } from "$lib/host/host";

const read = { method: "GET", path: "/devices/ABC", headers: {} };

function rejectWith(reason: unknown): void {
  configureHost({ transport: { request: () => Promise.reject(reason) } });
}

afterEach(() => configureHost({ transport: null }));

describe("component host: a transport that rejects", () => {
  it.each([
    [{ code: "central_unresolved", message: "no central reports CCU serial" }, "no central reports CCU serial"],
    [{ code: "unavailable" }, "unavailable"],
    [{ status: 1 }, "the host could not reach the daemon"],
    ["offline", "offline"],
  ])("turns %j into an Error with its text", async (reason, text) => {
    rejectWith(reason);
    const failure = await host()
      .request(read)
      .catch((err: unknown) => err);
    expect(failure).toBeInstanceOf(Error);
    expect((failure as Error).message).toBe(text);
  });

  it("passes an Error on unchanged", async () => {
    const reason = new Error("down");
    rejectWith(reason);
    await expect(host().request(read)).rejects.toBe(reason);
  });
});
