// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, fireEvent } from "@testing-library/svelte";
import type { UISchema } from "$lib/api/types";

const { mockUiSchema, mockPutParamset, mockSetValue, mockGetDevice } = vi.hoisted(
  () => ({
    mockUiSchema: vi.fn(),
    mockPutParamset: vi.fn(),
    mockSetValue: vi.fn(),
    mockGetDevice: vi.fn(),
  }),
);

vi.mock("$lib/stores/auth.svelte", () => ({ authStore: { identity: null } }));
vi.mock("$lib/api/client", () => ({
  api: {
    uiSchema: (...args: unknown[]) => mockUiSchema(...args),
    listDataPoints: vi.fn().mockResolvedValue([]),
    openEditSession: vi.fn().mockRejectedValue(new Error("sessions not wired")),
    heartbeatEditSession: vi.fn().mockResolvedValue(null),
    closeEditSession: vi.fn().mockResolvedValue(undefined),
    putParamset: (...args: unknown[]) => mockPutParamset(...args),
    putLinkParamset: vi.fn().mockResolvedValue(undefined),
    setValue: (...args: unknown[]) => mockSetValue(...args),
    takeOverEditSession: vi.fn(),
    getDevice: (...args: unknown[]) => mockGetDevice(...args),
  },
  ApiError: class ApiError extends Error {
    status: number;
    constructor(status: number, _body: unknown, message: string) {
      super(message);
      this.status = status;
    }
  },
  friendlyError: (err: unknown) => (err instanceof Error ? err.message : String(err)),
}));

vi.mock("$lib/i18n", () => ({
  t: (key: string) => key,
}));

const mockToastWarn = vi.fn();
vi.mock("$lib/stores/toast.svelte", () => ({
  toastStore: {
    success: vi.fn(),
    error: vi.fn(),
    warn: (...args: unknown[]) => mockToastWarn(...args),
    info: vi.fn(),
    push: vi.fn(),
  },
}));

vi.mock("$lib/stores/confirm.svelte", () => ({
  confirmStore: { ask: vi.fn().mockResolvedValue(false) },
}));

vi.mock("$lib/stores/events.svelte", () => ({
  onResync: () => () => {},
  subscribe: () => () => {},
}));

import ChannelPanel from "./ChannelPanel.svelte";
import { prefs } from "$lib/stores/preferences.svelte";

function masterSchema(value: unknown = 5): UISchema {
  return {
    channel: {
      address: "0001ABCD:1",
      number: 1,
      type: "SWITCH",
      device_address: "0001ABCD",
    },
    parameters: [
      {
        name: "TEMPERATURE_OFFSET",
        label: "Temperature offset",
        type: "FLOAT",
        unit: "°C",
        operations: { read: true, write: true, event: true },
        flags: { visible: true, internal: false, service: false },
        observed: true,
        value,
      },
    ],
  } as UISchema;
}

function buttons(text: string): HTMLButtonElement[] {
  return Array.from(document.querySelectorAll("button")).filter(
    (b) => b.textContent?.trim() === text,
  ) as HTMLButtonElement[];
}

async function renderAndDirty(
  value = "42",
  extra: { paramset?: "MASTER" | "LINK"; peer?: string } = {},
) {
  const view = render(ChannelPanel, {
    props: {
      address: "0001ABCD",
      channel: 1,
      paramset: extra.paramset ?? "MASTER",
      peer: extra.peer,
      locale: "en",
    },
  });
  await waitFor(() => expect(mockUiSchema).toHaveBeenCalled());
  const input = await waitFor(() => {
    const el = document.querySelector('input[type="number"]') as HTMLInputElement | null;
    expect(el).toBeTruthy();
    return el as HTMLInputElement;
  });
  await fireEvent.input(input, { target: { value } });
  await waitFor(() => expect(buttons("channel.save_n").length).toBeGreaterThan(0));
  await fireEvent.click(buttons("channel.save_n")[0]);
  return view;
}

const originalPreview = prefs.writePreview;

beforeEach(() => {
  vi.clearAllMocks();
  prefs.writePreview = true;
  mockPutParamset.mockResolvedValue(undefined);
  mockSetValue.mockResolvedValue(undefined);
  mockGetDevice.mockResolvedValue({ rx_mode: { always: true } });
  mockUiSchema.mockResolvedValue(masterSchema());
});

afterEach(() => {
  prefs.writePreview = originalPreview;
  cleanup();
});

describe("ChannelPanel — write preview", () => {
  // A MASTER write is device configuration the operator cannot inspect from
  // the device itself, so nothing must reach the CCU until the preview is
  // confirmed.
  it("writes nothing until the preview is confirmed", async () => {
    await renderAndDirty();
    await waitFor(() => {
      expect(buttons("channel.preview.write").length).toBe(1);
    });
    expect(mockPutParamset).not.toHaveBeenCalled();
  });

  it("performs the write once the preview is confirmed", async () => {
    await renderAndDirty();
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(1));
    await fireEvent.click(buttons("channel.preview.write")[0]);
    await waitFor(() => {
      expect(mockPutParamset).toHaveBeenCalledWith(
        "0001ABCD:1",
        "MASTER",
        { TEMPERATURE_OFFSET: 42 },
        undefined,
      );
    });
  });

  it("cancelling the preview leaves the edit staged and writes nothing", async () => {
    await renderAndDirty();
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(1));
    await fireEvent.click(buttons("common.cancel")[0]);
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(0));
    expect(mockPutParamset).not.toHaveBeenCalled();
    // The change is still staged, so the operator can adjust and retry.
    expect(buttons("channel.save_n").length).toBeGreaterThan(0);
  });

  it("writes straight through when the preference is off", async () => {
    prefs.writePreview = false;
    await renderAndDirty();
    await waitFor(() => {
      expect(mockPutParamset).toHaveBeenCalled();
    });
    expect(buttons("channel.preview.write").length).toBe(0);
  });

  // The request line is the one thing in the dialog nothing else in the app
  // would contradict. The MASTER and LINK literals below pin what the dialog
  // renders; the final test pins the same literals against the URLs the real
  // client builds. The LINK path is `/link-ps/`, not the `/link-paramsets/`
  // its method name suggests.
  it("names the request path the client will actually call", async () => {
    await renderAndDirty();
    const dialog = await waitFor(() => {
      const el = document.querySelector('[role="dialog"]');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(dialog.textContent).toContain(
      "PUT /api/v1/devices/0001ABCD:1/paramsets/MASTER",
    );
  });

  it("names the LINK request path with the peer", async () => {
    await renderAndDirty("42", { paramset: "LINK", peer: "0002EFGH:3" });
    const dialog = await waitFor(() => {
      const el = document.querySelector('[role="dialog"]');
      expect(el).toBeTruthy();
      return el as HTMLElement;
    });
    expect(dialog.textContent).toContain(
      "PUT /api/v1/devices/0001ABCD:1/link-ps/0002EFGH:3",
    );
    expect(dialog.textContent).not.toContain("link-paramsets");
  });

  // The dialog literals above are only worth anything if the real client
  // calls the same paths, so build the URLs with the un-mocked client.
  it("matches the URLs the real client builds for MASTER and LINK writes", async () => {
    const actual = await vi.importActual<typeof import("$lib/api/client")>(
      "$lib/api/client",
    );
    const urls: string[] = [];
    const fetchSpy = vi.fn(async (input: RequestInfo | URL) => {
      urls.push(String(input));
      return new Response("{}", {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchSpy);
    try {
      await actual.api.putParamset("0001ABCD:1", "MASTER", { X: 1 });
      await actual.api.putLinkParamset("0001ABCD:1", "0002EFGH:3", { X: 1 });
    } finally {
      vi.unstubAllGlobals();
    }
    expect(urls.length).toBe(2);
    expect(urls[0]).toMatch(/\/api\/v1\/devices\/0001ABCD%3A1\/paramsets\/MASTER$/);
    expect(urls[1]).toMatch(/\/api\/v1\/devices\/0001ABCD%3A1\/link-ps\/0002EFGH%3A3$/);
  });

  // VALUES is a control write, not configuration: its effect is the point,
  // and a dialog in front of a light switch is friction with nothing behind
  // it.
  it("never previews a VALUES write", async () => {
    render(ChannelPanel, {
      props: { address: "0001ABCD", channel: 1, paramset: "VALUES", locale: "en" },
    });
    await waitFor(() => expect(mockUiSchema).toHaveBeenCalled());
    const input = await waitFor(() => {
      const el = document.querySelector('input[type="number"]') as HTMLInputElement | null;
      expect(el).toBeTruthy();
      return el as HTMLInputElement;
    });
    await fireEvent.input(input, { target: { value: "7" } });
    await waitFor(() => expect(buttons("channel.save_n").length).toBeGreaterThan(0));
    await fireEvent.click(buttons("channel.save_n")[0]);

    await waitFor(() => {
      expect(mockSetValue).toHaveBeenCalledWith("0001ABCD", 1, "TEMPERATURE_OFFSET", 7);
    });
    expect(buttons("channel.preview.write").length).toBe(0);
  });
});

describe("ChannelPanel — read-back", () => {
  // rfd clamps an out-of-range value to MAX and answers ok; a plain success
  // toast on top of that is a lie the operator has no way to catch.
  it("warns when the device kept a different value than was written", async () => {
    mockUiSchema
      .mockResolvedValueOnce(masterSchema(5))
      // The reload after the write reports what the device actually kept.
      .mockResolvedValue(masterSchema(30));

    await renderAndDirty("42");
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(1));
    await fireEvent.click(buttons("channel.preview.write")[0]);

    await waitFor(() => {
      expect(mockToastWarn).toHaveBeenCalledWith(
        "channel.readback.title",
        "channel.readback.body",
      );
    });
  });

  it("stays quiet when the device kept what was written", async () => {
    mockUiSchema
      .mockResolvedValueOnce(masterSchema(5))
      .mockResolvedValue(masterSchema(42));

    await renderAndDirty("42");
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(1));
    await fireEvent.click(buttons("channel.preview.write")[0]);

    await waitFor(() => expect(mockPutParamset).toHaveBeenCalled());
    expect(mockToastWarn).not.toHaveBeenCalled();
  });
});

describe("ChannelPanel — server read-back report", () => {
  async function saveThroughPreview() {
    await renderAndDirty("42");
    await waitFor(() => expect(buttons("channel.preview.write").length).toBe(1));
    await fireEvent.click(buttons("channel.preview.write")[0]);
    await waitFor(() => expect(mockPutParamset).toHaveBeenCalled());
  }

  // The daemon reads the paramset back straight after the write; its report
  // is the primary source, even where the later reload happens to agree.
  it("warns from the server's divergences when the reload looks clean", async () => {
    mockUiSchema.mockResolvedValueOnce(masterSchema(5)).mockResolvedValue(masterSchema(42));
    mockPutParamset.mockResolvedValue({
      written: ["TEMPERATURE_OFFSET"],
      readback_divergences: [{ parameter: "TEMPERATURE_OFFSET", sent: 42, stored: 30 }],
    });
    await saveThroughPreview();
    await waitFor(() => {
      expect(mockToastWarn).toHaveBeenCalledWith("channel.readback.title", "channel.readback.body");
    });
  });

  it("trusts an empty server report over a diverging reload", async () => {
    mockUiSchema.mockResolvedValueOnce(masterSchema(5)).mockResolvedValue(masterSchema(30));
    mockPutParamset.mockResolvedValue({ written: ["TEMPERATURE_OFFSET"], readback_divergences: [] });
    await saveThroughPreview();
    await waitFor(() => expect(mockUiSchema).toHaveBeenCalledTimes(2));
    await new Promise((r) => setTimeout(r, 0));
    expect(mockToastWarn).not.toHaveBeenCalled();
  });

  // A failed server read says nothing about divergences: it is surfaced, and
  // the reload comparison stands in for the report.
  it("surfaces readback_error and falls back to the reload comparison", async () => {
    mockUiSchema.mockResolvedValueOnce(masterSchema(5)).mockResolvedValue(masterSchema(30));
    mockPutParamset.mockResolvedValue({
      written: ["TEMPERATURE_OFFSET"],
      readback_divergences: [],
      readback_error: "getParamset timed out",
    });
    await saveThroughPreview();
    await waitFor(() => {
      expect(mockToastWarn).toHaveBeenCalledWith(
        "channel.readback.error_title",
        "getParamset timed out",
      );
      expect(mockToastWarn).toHaveBeenCalledWith("channel.readback.title", "channel.readback.body");
    });
  });
});
