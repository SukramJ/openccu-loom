// @vitest-environment happy-dom
//
// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.
//
// The polarity of the lock tile. LOCK.STATE is true while the lock is open:
// the CCU WebUI writes 0 for its close button and 1 for its open button
// (OpenCCU-Base/src/webui/www_source/ise/js/iseButtonsKeyMatic.js:43-49,
// 60-73). DOOROPENER.STATE is an action that opens the door
// (DoorOpener.js:46); there is nothing to lock.

import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/svelte";
import type { ResolvedChannel } from "../resolver";

vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import Lock from "./Lock.svelte";

function channel(
  family: string,
  value: unknown,
  observed = true,
): ResolvedChannel {
  return {
    family,
    slots: {
      STATE: {
        parameter: "STATE",
        value,
        observed,
        operations: { read: true, write: true, event: true },
      },
    },
  } as unknown as ResolvedChannel;
}

function show(resolved: ResolvedChannel) {
  const onSetSlot = vi.fn();
  render(Lock, { props: { resolved, title: "Door", onSetSlot } });
  return onSetSlot;
}

afterEach(() => cleanup());

describe("Lock tile", () => {
  it("shows STATE=true as unlocked and locks by writing false", async () => {
    const onSetSlot = show(channel("LOCK", true));
    expect(screen.getByText("control.unlocked")).toBeTruthy();
    await fireEvent.click(screen.getByLabelText("lock.lock"));
    expect(onSetSlot).toHaveBeenCalledExactlyOnceWith("STATE", false);
  });

  it("shows STATE=false as locked and unlocks by writing true", async () => {
    const onSetSlot = show(channel("LOCK", false));
    expect(screen.getByText("control.locked")).toBeTruthy();
    await fireEvent.click(screen.getByLabelText("lock.unlock"));
    expect(onSetSlot).toHaveBeenCalledExactlyOnceWith("STATE", true);
  });

  it("offers both commands while the state is not known", async () => {
    const onSetSlot = show(channel("LOCK", undefined, false));
    await fireEvent.click(screen.getByLabelText("lock.lock"));
    await fireEvent.click(screen.getByLabelText("lock.unlock"));
    expect(onSetSlot.mock.calls).toEqual([
      ["STATE", false],
      ["STATE", true],
    ]);
  });

  it("gives a door opener the open command alone", async () => {
    const onSetSlot = show(channel("DOOROPENER", false));
    expect(screen.queryByLabelText("lock.lock")).toBeNull();
    expect(screen.queryByLabelText("lock.unlock")).toBeNull();
    expect(screen.queryByText("control.locked")).toBeNull();
    await fireEvent.click(screen.getByLabelText("lock.open_door"));
    expect(onSetSlot).toHaveBeenCalledExactlyOnceWith("STATE", true);
  });
});
