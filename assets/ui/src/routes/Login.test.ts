// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, fireEvent, waitFor, screen } from "@testing-library/svelte";

// ---------------------------------------------------------------------------
// Mutable mock fns
// ---------------------------------------------------------------------------

const mockLogin = vi.fn();
const mockInfo = vi.fn();

// ---------------------------------------------------------------------------
// Module mocks — hoisted before any import of the component
// ---------------------------------------------------------------------------

vi.mock("$lib/api/client", () => ({
  api: {
    info: (...args: unknown[]) => mockInfo(...args),
  },
}));

let authError: string | null = null;
let logoutFailed = false;
const mockLogout = vi.fn();

vi.mock("$lib/stores/auth.svelte", () => ({
  authStore: {
    login: (...args: unknown[]) => mockLogin(...args),
    logout: () => mockLogout(),
    get logoutFailed() {
      return logoutFailed;
    },
    get error() {
      return authError;
    },
  },
}));

vi.mock("$lib/i18n", () => ({
  t: (key: string, _params?: unknown) => key,
}));

// BrandMark renders an SVG logo; stub it out to avoid asset-import issues.
vi.mock("$lib/components/ui/BrandMark.svelte", () => ({
  default: vi.fn(),
}));

// ---------------------------------------------------------------------------
// Component under test — imported after mocks are registered
// ---------------------------------------------------------------------------

import Login from "./Login.svelte";

beforeEach(() => {
  vi.clearAllMocks();
  authError = null;
  logoutFailed = false;
  mockInfo.mockResolvedValue({ capabilities: [] });
  mockLogin.mockResolvedValue(undefined);
  location.hash = "";
});

afterEach(() => {
  cleanup();
});

// ---------------------------------------------------------------------------
// Basic rendering
// ---------------------------------------------------------------------------

describe("Login — rendering", () => {
  it("renders username/password fields and the submit button", () => {
    render(Login);

    expect(screen.getByLabelText("login.username")).toBeInTheDocument();
    expect(screen.getByLabelText("login.password")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "login.submit" })).toBeInTheDocument();
  });

  it("carries the Home Assistant Ingress prefix on the SSO link", async () => {
    mockInfo.mockResolvedValue({ capabilities: ["auth.oidc.v1"] });
    const original = globalThis.location;
    (globalThis as { location?: unknown }).location = {
      pathname: "/api/hassio_ingress/tok-xyz/app/",
      hash: "",
    } as Location;
    try {
      render(Login);
      const sso = await screen.findByRole("link", { name: "login.sso" });
      // Prefix-less /api/v1/... would bypass the Ingress proxy and 404
      // against the Home Assistant origin.
      expect(sso).toHaveAttribute(
        "href",
        "/api/hassio_ingress/tok-xyz/api/v1/auth/oidc/start",
      );
    } finally {
      (globalThis as { location?: unknown }).location = original;
    }
  });

  it("does not show the CCU hint when auth.ccu.v1 is absent from capabilities", async () => {
    mockInfo.mockResolvedValue({ capabilities: [] });
    render(Login);

    await waitFor(() => expect(mockInfo).toHaveBeenCalled());
    expect(screen.queryByText("login.ccu_hint")).toBeNull();
  });

  it("shows the CCU hint once api.info() reports the auth.ccu.v1 capability", async () => {
    mockInfo.mockResolvedValue({ capabilities: ["auth.ccu.v1"] });
    render(Login);

    await waitFor(() => {
      expect(screen.getByText("login.ccu_hint")).toBeInTheDocument();
    });
  });
});

// ---------------------------------------------------------------------------
// Single Sign-On link — offered only when the daemon reports auth.oidc.v1
// ---------------------------------------------------------------------------

describe("Login — SSO link", () => {
  it("renders the SSO link pointing at the OIDC start endpoint when auth.oidc.v1 is reported", async () => {
    mockInfo.mockResolvedValue({ capabilities: ["auth.oidc.v1"] });
    render(Login);

    const sso = await screen.findByRole("link", { name: "login.sso" });
    expect(sso.getAttribute("href")).toMatch(/\/auth\/oidc\/start$/);
  });

  it("does not render the SSO link when auth.oidc.v1 is absent from capabilities", async () => {
    mockInfo.mockResolvedValue({ capabilities: ["auth.ccu.v1"] });
    render(Login);

    // The CCU hint proves /info has answered before the absence is asserted.
    await screen.findByText("login.ccu_hint");
    expect(screen.queryByRole("link", { name: "login.sso" })).toBeNull();
  });

  it("does not render the SSO link when api.info() rejects", async () => {
    mockInfo.mockRejectedValue(new Error("unavailable"));
    render(Login);

    await waitFor(() => expect(mockInfo).toHaveBeenCalled());
    // Let the rejection settle before asserting the absence.
    await new Promise((r) => setTimeout(r, 0));
    expect(screen.queryByRole("link", { name: "login.sso" })).toBeNull();
  });

  it("does not render the SSO link while api.info() has not answered", () => {
    mockInfo.mockReturnValue(new Promise(() => {}));
    render(Login);

    expect(screen.queryByRole("link", { name: "login.sso" })).toBeNull();
  });
});

// ---------------------------------------------------------------------------
// Submit flow
// ---------------------------------------------------------------------------

describe("Login — submit flow", () => {
  // The form deliberately leaves the hash alone. It used to force
  // "#/devices", which made the configured start page unreachable after a
  // password login - App only applies it to an empty hash.
  it("submits the entered credentials to authStore.login without choosing a route", async () => {
    render(Login);

    await fireEvent.input(screen.getByLabelText("login.username"), {
      target: { value: "admin" },
    });
    await fireEvent.input(screen.getByLabelText("login.password"), {
      target: { value: "secret123" },
    });
    await fireEvent.click(screen.getByRole("button", { name: "login.submit" }));

    await waitFor(() => {
      expect(mockLogin).toHaveBeenCalledWith("admin", "secret123");
    });
    expect(location.hash).toBe("");
  });

  it("leaves the hash untouched when authStore.login rejects", async () => {
    mockLogin.mockRejectedValue(new Error("invalid"));

    render(Login);

    await fireEvent.input(screen.getByLabelText("login.username"), {
      target: { value: "admin" },
    });
    await fireEvent.input(screen.getByLabelText("login.password"), {
      target: { value: "wrong" },
    });
    await fireEvent.click(screen.getByRole("button", { name: "login.submit" }));

    await waitFor(() => {
      expect(mockLogin).toHaveBeenCalledWith("admin", "wrong");
    });
    expect(location.hash).toBe("");
  });
});

// ---------------------------------------------------------------------------
// Error banner — rendered from the store's current error state
// ---------------------------------------------------------------------------

describe("Login — error banner", () => {
  it("renders the store's error message inline when authStore.error is already set", () => {
    authError = "auth.error.invalid_credentials";
    render(Login);

    expect(screen.getByText("auth.error.invalid_credentials")).toBeInTheDocument();
  });

  it("renders no error banner when authStore.error is null", () => {
    authError = null;
    render(Login);

    expect(screen.queryByText("auth.error.invalid_credentials")).toBeNull();
  });
});

describe("Login — unconfirmed logout", () => {
  it("says the session may still be active and offers a retry", async () => {
    logoutFailed = true;
    render(Login);

    expect(screen.getByRole("alert")).toHaveTextContent("auth.logout_failed");
    await fireEvent.click(screen.getByRole("button", { name: "auth.logout_retry" }));
    expect(mockLogout).toHaveBeenCalledOnce();
  });

  it("shows nothing when the logout was confirmed", () => {
    render(Login);

    expect(screen.queryByText("auth.logout_failed")).toBeNull();
  });
});

describe("Login — refused SSO login", () => {
  afterEach(() => window.history.replaceState(null, "", "/"));

  it.each([
    ["no_role", "login.sso_no_role"],
    ["exchange_failed", "login.sso_failed"],
  ])("explains error=%s", (code, key) => {
    window.history.replaceState(null, "", `/?error=${code}#/login`);
    render(Login);
    expect(screen.getByRole("alert").textContent).toContain(key);
  });

  it("shows nothing without an error", () => {
    window.history.replaceState(null, "", "/#/login");
    render(Login);
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
