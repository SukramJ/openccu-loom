// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, fireEvent, waitFor } from "@testing-library/svelte";

const state = vi.hoisted(() => ({ role: "admin", centrals: [] as unknown[] }));
const list = vi.hoisted(() => vi.fn());
const upload = vi.hoisted(() => vi.fn());
const remove = vi.hoisted(() => vi.fn());
const offers = vi.hoisted(() => vi.fn());
const download = vi.hoisted(() => vi.fn());
const changelog = vi.hoisted(() => vi.fn());
const config = vi.hoisted(() => vi.fn());
const putSection = vi.hoisted(() => vi.fn());

vi.mock("$lib/stores/auth.svelte", () => ({
  authStore: { get identity() { return { role: state.role }; } },
}));
vi.mock("$lib/stores/centrals.svelte", () => ({
  centralStore: { get items() { return state.centrals; }, byName: () => undefined },
}));
vi.mock("$lib/stores/confirm.svelte", () => ({ confirmStore: { ask: vi.fn() } }));
vi.mock("$lib/api/client", () => ({
  api: {
    listDeviceFirmwareFiles: list,
    uploadDeviceFirmwareFile: upload,
    deleteDeviceFirmwareFile: remove,
    listDeviceFirmwareOffers: offers,
    downloadDeviceFirmwareFile: download,
    getDeviceFirmwareChangelog: changelog,
    getEffectiveConfig: config,
    putConfigSection: putSection,
  },
  ApiError: class ApiError extends Error {
    constructor(public readonly status: number, public readonly body: unknown, message: string) {
      super(message);
    }
  },
}));

import { ApiError } from "$lib/api/client";
import { confirmStore } from "$lib/stores/confirm.svelte";
import { toastStore } from "$lib/stores/toast.svelte";
import FirmwareFiles from "./FirmwareFiles.svelte";

const swdo = { id: "321", name: "HmIP-SWDO-I", version: "1.18.10", min_system_version: "3.65.11" };
const sthd = { id: "313", name: "HmIP-STHD", version: "3.2.0" };
const ccu = (name: string, available: boolean) => ({ name, features: { "device.firmware_files": { available } } });

function pick(container: HTMLElement) {
  const input = container.querySelector<HTMLInputElement>('input[type="file"]')!;
  const file = new File(["x"], "sthd.tgz");
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  return fireEvent.change(input).then(() => file);
}

describe("FirmwareFiles", () => {
  let success: ReturnType<typeof vi.spyOn>;
  let error: ReturnType<typeof vi.spyOn>;

  beforeEach(() => {
    state.role = "admin";
    state.centrals = [ccu("lite", false), ccu("ccu", true)];
    list.mockReset().mockResolvedValue([swdo]);
    upload.mockReset();
    remove.mockReset();
    changelog.mockReset();
    offers.mockReset();
    download.mockReset();
    config.mockReset().mockResolvedValue({ config: {}, sources: {} });
    putSection.mockReset().mockResolvedValue({});
    vi.mocked(confirmStore.ask).mockReset().mockResolvedValue(true);
    success = vi.spyOn(toastStore, "success");
    error = vi.spyOn(toastStore, "error");
  });
  afterEach(() => {
    cleanup();
    vi.restoreAllMocks();
  });

  it("lists the files of the CCU that offers them", async () => {
    const { findByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await findByText("3.65.11");
    expect(list.mock.calls).toEqual([["ccu"]]);
  });

  it("shows nothing to a non-admin and where no CCU offers it", async () => {
    state.role = "operator";
    expect(render(FirmwareFiles).container.querySelector("section")).toBeNull();
    cleanup();
    state.role = "admin";
    state.centrals = [ccu("lite", false)];
    expect(render(FirmwareFiles).container.querySelector("section")).toBeNull();
    expect(list).not.toHaveBeenCalled();
  });

  it("uploads the picked file, reloads and tells the page", async () => {
    upload.mockResolvedValue({ file: sthd, refresh_failed: [] });
    const onChanged = vi.fn();
    const { container, findByText } = render(FirmwareFiles, { onChanged });
    await findByText("HmIP-SWDO-I");
    const file = await pick(container);
    await waitFor(() => expect(onChanged).toHaveBeenCalledOnce());
    expect(upload).toHaveBeenCalledWith("ccu", file);
    expect(list).toHaveBeenCalledTimes(2);
    expect(success.mock.calls[0][0]).toContain("HmIP-STHD 3.2.0");
    expect(error).not.toHaveBeenCalled();
  });

  it("names an interface that did not take the change up", async () => {
    upload.mockResolvedValue({ file: sthd, refresh_failed: ["HmIP-RF"] });
    const { container, findByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await pick(container);
    await waitFor(() => expect(error).toHaveBeenCalledOnce());
    expect(error.mock.calls[0][0]).toContain("HmIP-RF");
  });

  it.each([
    ["needs_newer_system", "3.90.1", "3.90.1"],
    ["not_an_archive", undefined, ".tgz"],
    ["a_reason_of_a_newer_daemon", undefined, "as the daemon words it"],
  ])("explains the rejection %s", async (reason, min, want) => {
    upload.mockRejectedValue(new ApiError(422, { errors: [{ field: "file", reason, min }] }, "as the daemon words it"));
    const { container, findByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await pick(container);
    await waitFor(() => expect(error).toHaveBeenCalledOnce());
    expect(error.mock.calls[0][0]).toContain(want);
  });

  it("deletes only after the confirmation", async () => {
    remove.mockResolvedValue({ file: swdo, refresh_failed: [] });
    vi.mocked(confirmStore.ask).mockResolvedValueOnce(false);
    const { findByText, getByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await fireEvent.click(getByText("Delete"));
    expect(remove).not.toHaveBeenCalled();
    await fireEvent.click(getByText("Delete"));
    await waitFor(() => expect(remove).toHaveBeenCalledWith("ccu", "321"));
    expect(vi.mocked(confirmStore.ask).mock.calls[1][0]).toMatchObject({ destructive: true });
  });

  it("switches the daily search on, and back when that is not saved", async () => {
    const { findByRole } = render(FirmwareFiles);
    const toggle = await findByRole("switch");
    expect(toggle.getAttribute("aria-checked")).toBe("false");
    await fireEvent.click(toggle);
    await waitFor(() => expect(toggle.getAttribute("aria-checked")).toBe("true"));
    expect(putSection).toHaveBeenCalledWith("device_firmware", { daily_check: true });

    putSection.mockRejectedValue(new Error("offline"));
    await waitFor(() => expect((toggle as HTMLButtonElement).disabled).toBe(false));
    await fireEvent.click(toggle);
    await waitFor(() => expect(error).toHaveBeenCalledOnce());
    expect(toggle.getAttribute("aria-checked")).toBe("true");
  });

  it("shows a file's changelog", async () => {
    changelog.mockResolvedValue("Version 1.18.10\nfixes");
    const { findByText, getByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await fireEvent.click(getByText("Changelog"));
    await findByText(/fixes/);
    expect(changelog).toHaveBeenCalledWith("ccu", "321");
  });

  it("searches at eQ-3 only on request and stores an offer", async () => {
    offers.mockResolvedValue([
      { name: "HmIP-STHD", version: "3.2.0", installed_version: "3.0.0", device_count: 2, stored: false },
      { name: "HmIP-FSM", version: "1.22.8", installed_version: "1.20.0", device_count: 1, stored: true },
    ]);
    download.mockResolvedValue({ file: sthd, refresh_failed: [] });
    const { findByText, getAllByText, getByText, queryByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    expect(offers).not.toHaveBeenCalled();
    await fireEvent.click(getByText("Search at eQ-3…"));
    await fireEvent.click(await findByText("Store on the CCU"));
    await waitFor(() => expect(getAllByText("On the CCU")).toHaveLength(2));
    expect(download.mock.calls).toEqual([["ccu", "HmIP-STHD"]]);
    expect(queryByText("Store on the CCU")).toBeNull();
    expect(list).toHaveBeenCalledTimes(2);
  });

  it("says when eQ-3 does not answer", async () => {
    offers.mockRejectedValue(new ApiError(502, { errors: [{ field: "source", reason: "source_unavailable" }] }, "bad gateway"));
    const { findByText, getByText } = render(FirmwareFiles);
    await findByText("HmIP-SWDO-I");
    await fireEvent.click(getByText("Search at eQ-3…"));
    await findByText(/eQ-3 firmware server did not answer/);
  });
});
