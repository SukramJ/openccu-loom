// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";

vi.mock("$lib/api/client", () => ({
  api: { me: vi.fn(), login: vi.fn(), logout: vi.fn() },
  ApiError: class ApiError extends Error {
    constructor(
      public readonly status: number,
      public readonly body: unknown,
      message: string,
    ) {
      super(message);
    }
  },
  setUnauthorizedHandler: vi.fn(),
}));
vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));
vi.mock("$lib/stores/events.svelte", () => ({ shutdown: vi.fn() }));

vi.mock("$lib/stores/page-reload", () => ({ reloadPage: vi.fn() }));

import { api, ApiError } from "$lib/api/client";
import { reloadPage } from "$lib/stores/page-reload";
import { toastStore } from "$lib/stores/toast.svelte";
import { authStore } from "./auth.svelte";

const meMock = vi.mocked(api.me);
const loginMock = vi.mocked(api.login);
const logoutMock = vi.mocked(api.logout);
const identity = { subject: "admin", role: "admin" } as never;

async function signIn(extra: object = {}) {
  loginMock.mockResolvedValueOnce({ ...(identity as object), ...extra } as never);
  await authStore.login("admin", "secret");
  toastStore.error("action failed");
  expect(toastStore.items).toHaveLength(1);
}

beforeEach(() => {
  vi.resetAllMocks();
  toastStore.dismissAll();
});
afterEach(() => vi.useRealTimers());

describe("logout the daemon did not confirm", () => {
  it.each([
    ["a network error", new Error("network")],
    ["a 403", new ApiError(403, {}, "forbidden")],
    ["a 500", new ApiError(500, {}, "boom")],
  ])("is reported after %s, and a retry clears the report", async (_n, err) => {
    await signIn();
    logoutMock.mockRejectedValueOnce(err);
    await authStore.logout();
    expect(authStore.authenticated).toBe(false);
    expect(authStore.logoutFailed).toBe(true);

    logoutMock.mockResolvedValueOnce(undefined as never);
    await authStore.logout();
    expect(authStore.logoutFailed).toBe(false);
  });

  it("treats a 401 as already signed out", async () => {
    await signIn();
    logoutMock.mockRejectedValueOnce(new ApiError(401, {}, "unauthorized"));
    await authStore.logout();
    expect(authStore.logoutFailed).toBe(false);
  });

  it("drops the report on the next sign-in", async () => {
    await signIn();
    logoutMock.mockRejectedValueOnce(new Error("network"));
    await authStore.logout();
    await signIn();
    expect(authStore.logoutFailed).toBe(false);
  });
});

describe("toasts go when the identity goes", () => {
  it("on logout", async () => {
    await signIn();
    await authStore.logout();
    expect(toastStore.items).toEqual([]);
  });

  it("on an expired session", async () => {
    await signIn();
    meMock.mockRejectedValueOnce(new ApiError(401, {}, "unauthorized"));
    await authStore.expire();
    expect(toastStore.items).toEqual([]);
  });

  it("on a probe answered with 401", async () => {
    await signIn();
    meMock.mockRejectedValueOnce(new ApiError(401, {}, "unauthorized"));
    await authStore.probe();
    expect(toastStore.items).toEqual([]);
  });

  it("when the deadline passes", async () => {
    vi.useFakeTimers();
    await signIn({ expires_at: new Date(Date.now() + 60_000).toISOString() });
    vi.advanceTimersByTime(90_000);
    expect(authStore.authenticated).toBe(false);
    expect(toastStore.items).toEqual([]);
  });
});

describe("what onSignedOut registered", () => {
  it("runs on a logout and on an expired session, not on a login", async () => {
    vi.resetModules();
    const { authStore: store } = await import("./auth.svelte");
    const fn = vi.fn();
    store.onSignedOut(fn);
    loginMock.mockResolvedValue(identity);
    await store.login("admin", "secret");
    expect(fn).not.toHaveBeenCalled();
    await store.logout();
    expect(fn).toHaveBeenCalledTimes(1);
    await store.login("admin", "secret");
    meMock.mockRejectedValueOnce(new ApiError(401, {}, "unauthorized"));
    await store.expire();
    expect(fn).toHaveBeenCalledTimes(2);
  });

  it("is the reset of the Matter pages in the entry of the SPA", async () => {
    const spa = (await import("../../main.ts?raw")).default;
    expect(spa).toContain("authStore.onSignedOut(() => fabricUI.reset());");
  });
});

describe("a login after another user", () => {
  it.each([
    ["another user", { subject: "guest" }, true, 1],
    ["the same user with another role", { role: "viewer" }, true, 1],
    ["the same user", {}, true, 0],
    ["another user in a page that is not ours", { subject: "guest" }, false, 1],
  ])("loads the page anew for %s", async (_n, extra, ours, reloads) => {
    vi.resetModules();
    vi.mocked(reloadPage).mockReturnValue(ours);
    const { authStore: store } = await import("./auth.svelte");
    loginMock.mockResolvedValueOnce(identity);
    await store.login("admin", "secret");
    logoutMock.mockResolvedValueOnce(undefined as never);
    await store.logout();
    expect(reloadPage).not.toHaveBeenCalled();
    loginMock.mockResolvedValueOnce({ ...(identity as object), ...extra } as never);
    await store.login("x", "secret");
    expect(reloadPage).toHaveBeenCalledTimes(reloads);
    expect(store.identity === null).toBe(ours && reloads === 1);
  });
});

it("only the entry of the SPA lets the page be loaded anew", async () => {
  const spa = (await import("../../main.ts?raw")).default;
  const editor = (await import("../../component/main.ts?raw")).default;
  expect(spa).toContain("ownThePage();");
  expect(editor).not.toContain("ownThePage");
});
