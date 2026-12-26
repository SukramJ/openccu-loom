// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, afterEach } from "vitest";
import { render, cleanup } from "@testing-library/svelte";
import { tick } from "svelte";

vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import ConfirmDialog from "./ConfirmDialog.svelte";
import { confirmStore } from "$lib/stores/confirm.svelte";

afterEach(() => {
  cleanup();
  // Resolve any dialog left pending by a failing assertion so state
  // doesn't leak between tests.
  confirmStore.resolve(false);
});

describe("ConfirmDialog — focus trap", () => {
  it("moves focus into the dialog (cancel button) when it opens", async () => {
    const trigger = document.createElement("button");
    trigger.textContent = "open";
    document.body.appendChild(trigger);
    trigger.focus();
    expect(document.activeElement).toBe(trigger);

    render(ConfirmDialog);
    void confirmStore.ask({ title: "Delete?" });
    await tick();
    // The focus move is queued past the current microtask.
    await Promise.resolve();
    await tick();

    const buttons = document.querySelectorAll('[role="dialog"] button');
    expect(buttons.length).toBe(2);
    expect(document.activeElement).toBe(buttons[0]);

    trigger.remove();
  });

  it("renders the optional checkbox and reflects its toggled value", async () => {
    render(ConfirmDialog);
    void confirmStore.ask({
      title: "Run?",
      checkbox: { label: "Only when condition met", checked: false },
    });
    await tick();
    await Promise.resolve();
    await tick();

    expect(confirmStore.checkboxChecked).toBe(false);
    // The Switch renders as a role="switch" button inside the dialog.
    const toggle = document.querySelector<HTMLElement>(
      '[role="dialog"] [role="switch"]',
    );
    expect(toggle).not.toBeNull();
    expect(document.body.textContent).toContain("Only when condition met");

    toggle?.click();
    await tick();
    expect(confirmStore.checkboxChecked).toBe(true);

    confirmStore.resolve(true);
  });

  it("omits the checkbox when no checkbox option is given", async () => {
    render(ConfirmDialog);
    void confirmStore.ask({ title: "Plain?" });
    await tick();
    await Promise.resolve();
    await tick();

    expect(
      document.querySelector('[role="dialog"] [role="switch"]'),
    ).toBeNull();
    confirmStore.resolve(false);
  });

  it("restores focus to the triggering element on close", async () => {
    const trigger = document.createElement("button");
    trigger.textContent = "open";
    document.body.appendChild(trigger);
    trigger.focus();

    render(ConfirmDialog);
    const promise = confirmStore.ask({ title: "Delete?" });
    await tick();
    await Promise.resolve();
    await tick();

    confirmStore.resolve(false);
    await promise;
    await tick();

    expect(document.activeElement).toBe(trigger);

    trigger.remove();
  });
});

describe("ConfirmDialog — keyboard", () => {
  it("does not confirm when Enter is pressed while cancel holds focus", async () => {
    render(ConfirmDialog);
    let settled: boolean | undefined;
    void confirmStore
      .ask({ title: "Delete?", destructive: true })
      .then((ok) => (settled = ok));
    await tick();
    await Promise.resolve();
    await tick();

    const buttons = document.querySelectorAll<HTMLElement>(
      '[role="dialog"] button',
    );
    expect(document.activeElement).toBe(buttons[0]);

    const enter = new KeyboardEvent("keydown", {
      key: "Enter",
      bubbles: true,
      cancelable: true,
    });
    buttons[0].dispatchEvent(enter);
    await tick();
    await Promise.resolve();
    await Promise.resolve();

    expect(settled).toBeUndefined();
    // The browser turns Enter on a focused <button> into a click. Suppressing
    // it would make Cancel unreachable by keyboard while a global handler
    // confirmed instead.
    expect(enter.defaultPrevented).toBe(false);

    confirmStore.resolve(false);
  });

  it("cancels on Escape", async () => {
    render(ConfirmDialog);
    let settled: boolean | undefined;
    void confirmStore.ask({ title: "Delete?" }).then((ok) => (settled = ok));
    await tick();
    await Promise.resolve();
    await tick();

    window.dispatchEvent(
      new KeyboardEvent("keydown", {
        key: "Escape",
        bubbles: true,
        cancelable: true,
      }),
    );
    await tick();
    await Promise.resolve();
    await Promise.resolve();

    expect(settled).toBe(false);
  });
});
