// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/svelte";

const listSessions = vi.fn();
const endSessions = vi.fn();
const ask = vi.fn();

vi.mock("$lib/api/client", () => ({
  api: {
    listSessions: (...a: unknown[]) => listSessions(...a),
    endSessions: (...a: unknown[]) => endSessions(...a),
  },
  ApiError: class ApiError extends Error {},
}));
vi.mock("$lib/stores/toast.svelte", () => ({ toastStore: { success: vi.fn(), error: vi.fn() } }));
vi.mock("$lib/stores/confirm.svelte", () => ({ confirmStore: { ask: (...a: unknown[]) => ask(...a) } }));
vi.mock("$lib/stores/preferences.svelte", () => ({ prefs: { locale: "en" } }));
vi.mock("$lib/i18n", () => ({ t: (key: string) => key }));

import SessionsAdmin from "./SessionsAdmin.svelte";

const ANNA = {
  scheme: "oidc", subject: "anna", role: "admin", sessions: 2,
  since: "2026-01-01T00:00:00Z", until: "2026-01-01T12:00:00Z",
};

describe("SessionsAdmin", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    listSessions.mockResolvedValue([ANNA]);
    endSessions.mockResolvedValue({ ended: 2 });
  });
  afterEach(cleanup);

  it("ends the sessions of the principal, provider included, and reloads", async () => {
    ask.mockResolvedValue(true);
    render(SessionsAdmin);
    await fireEvent.click((await screen.findAllByText("sessions.end"))[0]);
    await waitFor(() => expect(endSessions).toHaveBeenCalledWith("oidc", "anna"));
    await waitFor(() => expect(listSessions).toHaveBeenCalledTimes(2));
  });

  it("does nothing when the question is declined", async () => {
    ask.mockResolvedValue(false);
    render(SessionsAdmin);
    await fireEvent.click((await screen.findAllByText("sessions.end"))[0]);
    await waitFor(() => expect(ask).toHaveBeenCalled());
    expect(endSessions).not.toHaveBeenCalled();
  });
});
