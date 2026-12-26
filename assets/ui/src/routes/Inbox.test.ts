// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, screen, fireEvent, within } from "@testing-library/svelte";

// ---------------------------------------------------------------------------
// Mutable mock fns
// ---------------------------------------------------------------------------

const mockListInbox = vi.fn();
const mockListRooms = vi.fn();
const mockListFunctions = vi.fn();
const mockAcceptInboxDevice = vi.fn();
const mockReleaseDevice = vi.fn();
const mockListReplaceCandidates = vi.fn();
const mockReplaceDevice = vi.fn();
const mockSearchWiredDevices = vi.fn();
const mockGetGroups = vi.fn();
const mockGroupSuitable = vi.fn();
const mockUpdateGroup = vi.fn();
const mockToastSuccess = vi.fn();
const mockToastError = vi.fn();
const mockConfirmAsk = vi.fn();
const mockCreateRoom = vi.fn();
const mockCreateFunction = vi.fn();

// ---------------------------------------------------------------------------
// Module mocks — hoisted before any import of the component
// ---------------------------------------------------------------------------

// A fleet that offers every feature: these cases are not about feature
// gating, and the real store would pull in the auth store.
const auth = vi.hoisted(() => ({ identity: { role: "admin" } }));
vi.mock("$lib/stores/auth.svelte", () => ({ authStore: auth }));

vi.mock("$lib/stores/centrals.svelte", () => ({
  centralStore: {
    items: [],
    offers: () => true,
    featureAvailable: () => true,
    centralsLacking: () => [],
    featureOf: () => undefined,
    byName: () => undefined,
  },
}));

vi.mock("$lib/api/client", () => ({
  api: {
    listInbox: (...args: unknown[]) => mockListInbox(...args),
    listRooms: (...args: unknown[]) => mockListRooms(...args),
    listFunctions: (...args: unknown[]) => mockListFunctions(...args),
    acceptInboxDevice: (...args: unknown[]) => mockAcceptInboxDevice(...args),
    releaseDevice: (...args: unknown[]) => mockReleaseDevice(...args),
    listReplaceCandidates: (...args: unknown[]) => mockListReplaceCandidates(...args),
    replaceDevice: (...args: unknown[]) => mockReplaceDevice(...args),
    searchWiredDevices: (...args: unknown[]) => mockSearchWiredDevices(...args),
    getGroups: (...args: unknown[]) => mockGetGroups(...args),
    groupSuitableMembers: (...args: unknown[]) => mockGroupSuitable(...args),
    updateGroup: (...args: unknown[]) => mockUpdateGroup(...args),
    createRoom: (...args: unknown[]) => mockCreateRoom(...args),
    createFunction: (...args: unknown[]) => mockCreateFunction(...args),
    listInstallModeInterfaces: vi.fn().mockResolvedValue([]),
    setInstallModeInterface: vi.fn(),
    pairDeviceInstallMode: vi.fn(),
  },
  ApiError: class ApiError extends Error {
    status: number;
    constructor(status: number, _body: unknown, message: string) {
      super(message);
      this.status = status;
    }
  },
}));

vi.mock("$lib/stores/confirm.svelte", () => ({
  confirmStore: { ask: (...args: unknown[]) => mockConfirmAsk(...args) },
}));

// The real Select wraps bits-ui's floating-portal listbox, which happy-dom
// cannot drive (see SelectStub.svelte).
vi.mock("$lib/components/ui/Select.svelte", async () => {
  const mod = await import("./__testutils__/SelectStub.svelte");
  return { default: mod.default };
});

vi.mock("$lib/i18n", () => ({
  t: (key: string, params?: Record<string, unknown>) => {
    if (params) {
      return Object.entries(params).reduce(
        (s, [k, v]) => s.replace(`{${k}}`, String(v)),
        key,
      );
    }
    return key;
  },
}));

vi.mock("$lib/stores/toast.svelte", () => ({
  toastStore: {
    success: (...args: unknown[]) => mockToastSuccess(...args),
    error: (...args: unknown[]) => mockToastError(...args),
  },
}));

vi.mock("$lib/stores/preferences.svelte", () => ({
  prefs: { locale: "en", expertMode: false },
}));

// The inbox opens the add-device dialog, which reads the device list; the
// real store would pull in the auth store.
vi.mock("$lib/stores/devices.svelte", () => ({
  deviceStore: {
    items: [],
    loading: false,
    error: null,
    lastLoaded: null,
    refresh: vi.fn().mockResolvedValue(undefined),
    ensureStream: vi.fn(),
    close: vi.fn(),
  },
}));

vi.mock("$lib/stores/installMode.svelte", () => ({
  installModeStore: {
    active: false,
    remainingSeconds: null,
    interfaces: [],
    busy: false,
    banner: null,
    refresh: vi.fn(),
    toggle: vi.fn(),
    ensurePoll: vi.fn(),
    release: vi.fn(),
  },
}));

// ---------------------------------------------------------------------------
// Component under test
// ---------------------------------------------------------------------------

import Inbox from "./Inbox.svelte";
// installModeStore is mocked above as a plain object; importing it here
// (module cache dedup gives the same reference the component sees) lets
// individual tests populate .interfaces before render so selectedInterface
// defaults to a chosen interface via the component's own $effect. The real
// store type exposes `interfaces` as a read-only getter, so writes go
// through this cast — the mock backing it is a plain writable object.
import { installModeStore } from "$lib/stores/installMode.svelte";
import type { InstallModeInterfaceEntry } from "$lib/api/types";

function setStoreInterfaces(list: InstallModeInterfaceEntry[]) {
  (installModeStore as unknown as { interfaces: InstallModeInterfaceEntry[] }).interfaces =
    list;
}

// `active` drives the 3 s pairing poll; the real store exposes it as a
// read-only getter, so writes go through this cast the same way.
function setStoreActive(active: boolean) {
  (installModeStore as unknown as { active: boolean }).active = active;
}

const ONE_DEVICE = [{ address: "0009ABCD", model: "HmIP-STH", central: "" }];

// A BidCos-RF device is the only inbox interface that offers the
// "replace existing device" action (isReplaceable in Inbox.svelte) — the
// HmIP interface refuses the call.
const REPLACEABLE_DEVICE = [
  { address: "0009ABCD", model: "HM-Sec-SC", central: "", interface: "BidCos-RF" },
];

beforeEach(() => {
  vi.clearAllMocks();
  auth.identity.role = "admin";
  mockListInbox.mockResolvedValue(ONE_DEVICE);
  mockListRooms.mockResolvedValue([{ name: "Kitchen" }, { name: "Living Room" }]);
  mockListFunctions.mockResolvedValue([{ name: "Lights" }, { name: "Heating" }]);
  mockAcceptInboxDevice.mockResolvedValue(undefined);
  mockReleaseDevice.mockReset().mockResolvedValue(undefined);
  mockGetGroups.mockResolvedValue([]);
  mockGroupSuitable.mockResolvedValue({ assignable: [], leftover: [] });
  mockUpdateGroup.mockResolvedValue(undefined);
  mockListReplaceCandidates.mockResolvedValue([]);
  mockReplaceDevice.mockResolvedValue(undefined);
  mockConfirmAsk.mockResolvedValue(true);
  mockCreateRoom.mockResolvedValue(undefined);
  mockCreateFunction.mockResolvedValue(undefined);
  // Reset the plain-object store mock's mutable state: individual tests in
  // the "wired bus search" block below populate .interfaces before render.
  setStoreInterfaces([]);
  setStoreActive(false);
});

afterEach(() => {
  cleanup();
});

// openDialog renders the route, waits for the inbox row to load, opens the
// accept dialog and waits for the room/function catalogues to render.
async function openDialog() {
  render(Inbox);
  await waitFor(() => {
    expect(screen.getByText("inbox.accept")).toBeInTheDocument();
  });
  await fireEvent.click(screen.getByText("inbox.accept"));
  await waitFor(() => {
    expect(
      screen.getByLabelText("inbox.accept_dialog.rooms_label"),
    ).toBeInTheDocument();
  });
}

function submitButton(): HTMLElement {
  return screen.getByText("inbox.accept_dialog.submit");
}

function checkboxNextTo(label: string): HTMLInputElement {
  const el = screen.getByText(label);
  const input = el.querySelector('input[type="checkbox"]');
  if (!input) throw new Error(`no checkbox found next to label ${label}`);
  return input as HTMLInputElement;
}

// Selects a catalogue entry through the RoomFunctionSelect combobox: type into
// the input (id "inbox-rooms" / "inbox-functions"), then click its option.
async function pickFromCombo(comboId: string, option: string) {
  const input = document.getElementById(comboId) as HTMLInputElement;
  await fireEvent.input(input, { target: { value: option } });
  const list = await waitFor(() => {
    const el = document.getElementById(`${comboId}-list`);
    if (!el) throw new Error(`combobox ${comboId} did not open`);
    return el;
  });
  await fireEvent.click(within(list).getByRole("option", { name: option }));
}

// ---------------------------------------------------------------------------
// Dialog state → accept-config payload
// ---------------------------------------------------------------------------
// Inbox.svelte builds the accept body itself (confirmAccept) — this is the
// one piece of the accept flow that has no Go-side counterpart, so it is
// worth locking in at the component level.

describe("Inbox — accept dialog config payload", () => {
  it("performs a plain accept (undefined config) when every field is left blank", async () => {
    await openDialog();
    await fireEvent.click(submitButton());

    await waitFor(() => {
      expect(mockAcceptInboxDevice).toHaveBeenCalledWith("0009ABCD", "", undefined);
    });
  });

  it("builds a config object carrying only the fields the operator touched", async () => {
    await openDialog();

    const nameInput = document.querySelector("#accept-name") as HTMLInputElement;
    await fireEvent.input(nameInput, { target: { value: "Kitchen Switch" } });

    const includeChannels = checkboxNextTo("inbox.accept_dialog.include_channels");
    expect(includeChannels.disabled).toBe(false); // enabled now that a name is set
    await fireEvent.click(includeChannels);

    await pickFromCombo("inbox-rooms", "Kitchen");
    await pickFromCombo("inbox-functions", "Lights");

    await fireEvent.click(submitButton());

    await waitFor(() => {
      expect(mockAcceptInboxDevice).toHaveBeenCalledWith("0009ABCD", "", {
        name: "Kitchen Switch",
        include_channels: true,
        rooms: ["Kitchen"],
        functions: ["Lights"],
      });
    });
  });

  it("disables the include-channels checkbox until a name is entered", async () => {
    await openDialog();
    const includeChannels = checkboxNextTo("inbox.accept_dialog.include_channels");
    expect(includeChannels.disabled).toBe(true);

    const nameInput = document.querySelector("#accept-name") as HTMLInputElement;
    await fireEvent.input(nameInput, { target: { value: "Kitchen Switch" } });
    expect(checkboxNextTo("inbox.accept_dialog.include_channels").disabled).toBe(false);

    // Clearing the name back out re-disables it.
    await fireEvent.input(nameInput, { target: { value: "" } });
    expect(checkboxNextTo("inbox.accept_dialog.include_channels").disabled).toBe(true);
  });

  it("removing a previously selected room drops it from the payload", async () => {
    await openDialog();

    await pickFromCombo("inbox-rooms", "Kitchen"); // select → chip
    // Remove the chip via its ✕ button.
    await fireEvent.click(
      screen.getByRole("button", { name: "roomfn.remove_named" }),
    );

    await fireEvent.click(submitButton());

    await waitFor(() => {
      // Nothing was left selected → falls back to a plain accept.
      expect(mockAcceptInboxDevice).toHaveBeenCalledWith("0009ABCD", "", undefined);
    });
  });

  it("cancel closes the dialog without calling the API", async () => {
    await openDialog();
    await fireEvent.click(screen.getByText("common.cancel"));

    expect(mockAcceptInboxDevice).not.toHaveBeenCalled();
    await waitFor(() => {
      expect(screen.queryByText("inbox.accept_dialog.title")).toBeNull();
    });
  });

  it("still allows a plain accept when the room/function catalogue fails to load", async () => {
    mockListRooms.mockRejectedValueOnce(new Error("network down"));
    mockListFunctions.mockRejectedValueOnce(new Error("network down"));

    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.accept")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("inbox.accept"));

    await waitFor(() => {
      expect(mockToastError).toHaveBeenCalledWith(
        expect.stringContaining("inbox.accept_dialog.catalog_error"),
      );
    });
    // The dialog itself must still be usable — the combobox renders with an
    // empty catalogue (the operator could still create/type), and a plain
    // accept goes through.
    await waitFor(() => {
      expect(
        screen.getByLabelText("inbox.accept_dialog.rooms_label"),
      ).toBeInTheDocument();
    });
    await fireEvent.click(submitButton());
    await waitFor(() => {
      expect(mockAcceptInboxDevice).toHaveBeenCalledWith("0009ABCD", "", undefined);
    });
  });
});

// ---------------------------------------------------------------------------
// Deferred device creation — the pending-approval marker
// ---------------------------------------------------------------------------
// A device the daemon parked (delay_new_device_creation) is listed on the
// same inbox surface as a CCU inbox entry, but it carries no data points
// until it is accepted. The badge is the only thing telling those two
// states apart, so it is pinned here.

describe("Inbox — deferred device creation", () => {
  it("marks a device the daemon is holding back", async () => {
    mockListInbox.mockResolvedValue([
      { address: "0009ABCD", model: "HmIP-STH", central: "", pending_creation: true },
    ]);
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.pending_creation_badge")).toBeInTheDocument();
    });
  });

  it("does not mark a plain CCU inbox entry", async () => {
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.accept")).toBeInTheDocument();
    });
    expect(screen.queryByText("inbox.pending_creation_badge")).toBeNull();
  });

  it("accepts a deferred device through the same endpoint", async () => {
    mockListInbox.mockResolvedValue([
      { address: "0009ABCD", model: "HmIP-STH", central: "", pending_creation: true },
    ]);
    await openDialog();
    await fireEvent.click(submitButton());
    await waitFor(() => {
      expect(mockAcceptInboxDevice).toHaveBeenCalledTimes(1);
    });
    expect(mockAcceptInboxDevice.mock.calls[0][0]).toBe("0009ABCD");
    expect(mockToastSuccess).toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------
// Guided device replace — isReplaceable gating + confirm/submit flow
// ---------------------------------------------------------------------------
// Mirrors the accept-dialog coverage above: Inbox.svelte's replace dialog
// (openReplace/confirmReplace) is the one piece of client-only logic
// (interface gating, confirm-then-submit) with no Go-side counterpart.

describe("Inbox — replace workflow", () => {
  it("hides the replace action for a device on a non-BidCos interface", async () => {
    mockListInbox.mockResolvedValue([
      { address: "0009ABCD", model: "HmIP-STH", central: "", interface: "HmIP-RF" },
    ]);
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.accept")).toBeInTheDocument();
    });
    expect(screen.queryByText("inbox.replace.button")).toBeNull();
  });

  it("hides the replace action from an operator, whom the daemon refuses it", async () => {
    auth.identity.role = "operator";
    mockListInbox.mockResolvedValue(REPLACEABLE_DEVICE);
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.accept")).toBeInTheDocument();
    });
    expect(screen.queryByText("inbox.replace.button")).toBeNull();
  });

  it("opens the replace dialog for a BidCos device and lists candidates", async () => {
    mockListInbox.mockResolvedValue(REPLACEABLE_DEVICE);
    mockListReplaceCandidates.mockResolvedValue([
      { address: "OLD001", name: "Fenster", model: "HM-Sec-SC", model_matches: true },
    ]);

    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.replace.button")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("inbox.replace.button"));

    await waitFor(() => {
      expect(mockListReplaceCandidates).toHaveBeenCalledWith("0009ABCD", undefined);
      expect(screen.getByText("Fenster")).toBeInTheDocument();
    });
  });

  it("confirms a replace and forwards the chosen candidate to replaceDevice", async () => {
    mockListInbox.mockResolvedValue(REPLACEABLE_DEVICE);
    mockListReplaceCandidates.mockResolvedValue([
      { address: "OLD001", name: "Fenster", model: "HM-Sec-SC", model_matches: true },
    ]);

    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.replace.button")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("inbox.replace.button"));
    await waitFor(() => {
      expect(screen.getByText("Fenster")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("Fenster"));

    await waitFor(() => {
      expect(mockConfirmAsk).toHaveBeenCalled();
      expect(mockReplaceDevice).toHaveBeenCalledWith("0009ABCD", "OLD001", undefined);
      expect(mockToastSuccess).toHaveBeenCalled();
    });
  });

  it("does not call replaceDevice when the confirm dialog is dismissed", async () => {
    mockConfirmAsk.mockResolvedValue(false);
    mockListInbox.mockResolvedValue(REPLACEABLE_DEVICE);
    mockListReplaceCandidates.mockResolvedValue([
      { address: "OLD001", name: "Fenster", model: "HM-Sec-SC", model_matches: true },
    ]);

    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.replace.button")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("inbox.replace.button"));
    await waitFor(() => {
      expect(screen.getByText("Fenster")).toBeInTheDocument();
    });
    await fireEvent.click(screen.getByText("Fenster"));

    await waitFor(() => {
      expect(mockConfirmAsk).toHaveBeenCalled();
    });
    expect(mockReplaceDevice).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------
// Pairing lives in the add-device dialog
// ---------------------------------------------------------------------------
// The dialog is the one host of the pairing controls; the inbox only opens
// it. A pairing form back in the inbox would split the flow over two places
// again.

describe("Inbox — add device", () => {
  it("offers the add-device button and no pairing form of its own", async () => {
    setStoreInterfaces([
      { interface: "HmIP-RF", active: false, seconds: 0, observed: true, central: "" },
    ]);
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.accept")).toBeInTheDocument());

    expect(screen.getByText("devicelist.add_device")).toBeInTheDocument();
    expect(screen.queryByText("inbox.pair_serial_submit")).toBeNull();
    expect(screen.queryByText("add_device.start_pairing")).toBeNull();
    expect(screen.queryByText("inbox.install_mode_local_submit")).toBeNull();
  });

  it("opens the add-device dialog from the header", async () => {
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.accept")).toBeInTheDocument());
    await fireEvent.click(screen.getByText("devicelist.add_device"));
    expect(screen.getByRole("dialog", { name: "add_device.title" })).toBeInTheDocument();
  });
});

// ---------------------------------------------------------------------------
// Accept and release — the same helper the add-device dialog uses
// ---------------------------------------------------------------------------

describe("Inbox — accept and release", () => {
  const HELD = [
    { address: "0009ABCD", model: "HmIP-STH", central: "", pending_creation: true },
  ];

  it("offers accept-and-release as the primary action for a held device and sends both calls in order", async () => {
    const order: string[] = [];
    mockAcceptInboxDevice.mockImplementation(async () => void order.push("accept"));
    mockReleaseDevice.mockImplementation(async () => void order.push("release"));
    mockListInbox.mockResolvedValue(HELD);
    await openDialog();

    const nameInput = document.querySelector("#accept-name") as HTMLInputElement;
    await fireEvent.input(nameInput, { target: { value: "Bathroom" } });
    await pickFromCombo("inbox-rooms", "Kitchen");
    await fireEvent.click(screen.getByText("inbox.accept_release"));

    await waitFor(() => expect(order).toEqual(["accept", "release"]));
    expect(mockAcceptInboxDevice).toHaveBeenCalledWith("0009ABCD", "", {
      name: "Bathroom",
      rooms: ["Kitchen"],
    });
    expect(mockReleaseDevice).toHaveBeenCalledWith("0009ABCD", "");
    expect(mockToastSuccess).toHaveBeenCalledWith("inbox.accepted_released");
  });

  it("reports a release that failed after the accept as an error, never a success", async () => {
    mockListInbox.mockResolvedValue(HELD);
    mockReleaseDevice.mockRejectedValueOnce(new Error("upstream down"));
    await openDialog();
    await fireEvent.click(screen.getByText("inbox.accept_release"));

    await waitFor(() =>
      expect(mockToastError).toHaveBeenCalledWith("inbox.release_failed_after_accept"),
    );
    expect(mockAcceptInboxDevice).toHaveBeenCalledTimes(1);
    expect(mockToastSuccess).not.toHaveBeenCalled();
  });

  it("keeps a plain accept as the secondary action", async () => {
    mockListInbox.mockResolvedValue(HELD);
    await openDialog();
    await fireEvent.click(submitButton());

    await waitFor(() => expect(mockAcceptInboxDevice).toHaveBeenCalledTimes(1));
    expect(mockReleaseDevice).not.toHaveBeenCalled();
  });

  // A plain CCU inbox entry is not withheld once accepted: there is nothing
  // to release, and offering it would end in a not-found.
  it("offers no release for an entry the daemon does not hold", async () => {
    await openDialog();
    expect(screen.queryByText("inbox.accept_release")).toBeNull();
    await fireEvent.click(submitButton());
    await waitFor(() => expect(mockAcceptInboxDevice).toHaveBeenCalledTimes(1));
    expect(mockReleaseDevice).not.toHaveBeenCalled();
  });

  it("assigns the heating group before the release", async () => {
    const order: string[] = [];
    mockAcceptInboxDevice.mockImplementation(async () => void order.push("accept"));
    mockUpdateGroup.mockImplementation(async () => void order.push("group"));
    mockReleaseDevice.mockImplementation(async () => void order.push("release"));
    mockListInbox.mockResolvedValue(HELD);
    mockGetGroups.mockResolvedValue([
      {
        central: "ccu",
        groups: [{ id: 5, name: "Heating", type_id: "hmip.heating.group", members: [] }],
      },
    ]);
    mockGroupSuitable.mockResolvedValue({ assignable: [{ address: "0009ABCD:1" }], leftover: [] });

    await openDialog();
    const list = await waitFor(() => {
      const el = screen.getByText("inbox.accept_dialog.group_label").parentElement;
      const listbox = el?.querySelector('[role="listbox"]');
      if (!listbox) throw new Error("group picker not shown");
      return listbox as HTMLElement;
    });
    await fireEvent.click(within(list).getByRole("option", { name: "Heating" }));
    await fireEvent.click(screen.getByText("inbox.accept_release"));

    await waitFor(() => expect(order).toEqual(["accept", "group", "release"]));
  });
});

describe("Inbox — group assignment on accept", () => {
  it("adds the accepted device's assignable channel to the chosen group", async () => {
    mockGetGroups.mockResolvedValue([
      {
        central: "ccu",
        groups: [
          {
            id: 5,
            name: "Heating",
            type_id: "hmip.heating.group",
            forbid_single_operation: false,
            members: [{ address: "OLD0000001:1" }],
          },
        ],
      },
    ]);
    mockGroupSuitable.mockResolvedValue({
      assignable: [{ address: "0009ABCD:1" }],
      leftover: [],
    });

    await openDialog();
    const list = await waitFor(() => {
      const el = screen.getByText("inbox.accept_dialog.group_label").parentElement;
      const listbox = el?.querySelector('[role="listbox"]');
      if (!listbox) throw new Error("group picker not shown");
      return listbox as HTMLElement;
    });
    await fireEvent.click(within(list).getByRole("option", { name: "Heating" }));
    await fireEvent.click(submitButton());

    await waitFor(() => {
      expect(mockUpdateGroup).toHaveBeenCalledWith(
        5,
        {
          name: "Heating",
          forbid_single_operation: false,
          members: ["OLD0000001:1", "0009ABCD:1"],
        },
        expect.anything(),
      );
    });
  });
});

// ---------------------------------------------------------------------------
// Creating a room / function from the accept dialog
// ---------------------------------------------------------------------------

// Types a brand-new name into one of the two comboboxes and clicks its
// "create" entry.
async function createInCombo(comboId: string, name: string, createKey: string) {
  const input = document.getElementById(comboId) as HTMLInputElement;
  await fireEvent.input(input, { target: { value: name } });
  const list = await waitFor(() => {
    const el = document.getElementById(`${comboId}-list`);
    if (!el) throw new Error(`combobox ${comboId} did not open`);
    return el;
  });
  await fireEvent.click(within(list).getByText(createKey));
}

describe("Inbox — creating a CCU room from the accept dialog", () => {
  it("surfaces a rejected create instead of failing silently", async () => {
    // The CCU refuses a duplicate name with 409, an unwired room admin with
    // 503 and a ReGa failure with 502. The combobox discards the promise it
    // gets back, so an uncaught rejection reaches nothing at all.
    const { ApiError } = await import("$lib/api/client");
    mockCreateRoom.mockRejectedValueOnce(
      new ApiError(409, null, "room already exists"),
    );
    await openDialog();

    await createInCombo("inbox-rooms", "Cellar", "roomfn.create.room");

    await waitFor(() => {
      expect(mockToastError).toHaveBeenCalledWith("room already exists");
    });
    expect(mockToastSuccess).not.toHaveBeenCalled();
    // The chip must not appear for a room the CCU never created.
    expect(screen.queryByLabelText("roomfn.remove_named")).toBeNull();
  });

  it("toasts success and offers the new room as a chip when the CCU accepts", async () => {
    await openDialog();

    await createInCombo("inbox-rooms", "Cellar", "roomfn.create.room");

    await waitFor(() => {
      expect(mockCreateRoom).toHaveBeenCalledWith("Cellar", "");
    });
    expect(mockToastSuccess).toHaveBeenCalledWith("roomfn.created.room");
    expect(mockToastError).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------
// Pairing poll
// ---------------------------------------------------------------------------

describe("Inbox — pairing poll", () => {
  it("refreshes the candidate list without tearing the table down", async () => {
    // The poll runs for the whole ~60 s teach-in window. Raising `loading`
    // swaps the table for the loading placeholder, so the operator watching
    // for the device they just paired loses the list — and the focus in its
    // search box — roughly twenty times a minute.
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      setStoreActive(true);
      render(Inbox);

      const table = await waitFor(() => screen.getByRole("table"));
      expect(mockListInbox).toHaveBeenCalledTimes(1);

      await vi.advanceTimersByTimeAsync(3100);

      await waitFor(() => expect(mockListInbox).toHaveBeenCalledTimes(2));
      // Same DOM node: a `loading` flip destroys the {#if} branch and builds
      // a fresh table (and a fresh search input) instead of patching rows.
      expect(screen.getByRole("table")).toBe(table);
    } finally {
      vi.useRealTimers();
    }
  });
});

// ---------------------------------------------------------------------------
// Dialog keyboard handling
// ---------------------------------------------------------------------------

describe("Inbox — accept dialog keyboard handling", () => {
  it("moves focus into the dialog and closes it on Escape", async () => {
    await openDialog();

    // Focus has to leave the row button behind the overlay, or assistive
    // technology never enters the aria-modal dialog.
    const dialog = screen.getByRole("dialog");
    await waitFor(() => {
      expect(dialog.contains(document.activeElement)).toBe(true);
    });

    // Escape is handled on the window: the keydown never travels through the
    // overlay's own subtree, so a handler bound there can never see it.
    await fireEvent.keyDown(document.activeElement as HTMLElement, {
      key: "Escape",
    });

    await waitFor(() => {
      expect(screen.queryByRole("dialog")).toBeNull();
    });
  });
});

// ---------------------------------------------------------------------------
// The onboarding wizard's last step.
//
// A device flagged awaiting_release is ALREADY accepted and materialised: it
// has its channels and data points here and can be named and placed. What is
// left is publishing it to the ecosystems. Offering "accept" for it would ask
// the operator to accept a device that is already accepted, and the two states
// must not read the same — which is why the German label for the pending state
// is "Wartet auf Übernahme" and not "Wartet auf Freigabe".
// ---------------------------------------------------------------------------

describe("Inbox — awaiting release", () => {
  const AWAITING = [
    {
      address: "000ABCDE",
      model: "HmIP-STH",
      central: "",
      interface: "HmIP-RF",
      awaiting_release: true,
    },
  ];

  it("marks a device that is accepted but not yet published", async () => {
    mockListInbox.mockResolvedValue(AWAITING);
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.awaiting_release_badge")).toBeInTheDocument();
    });
    // The pending badge must NOT appear too: the two states are different
    // asks, and showing both would tell the operator to accept a device
    // that is already accepted.
    expect(screen.queryByText("inbox.pending_creation_badge")).toBeNull();
  });

  it("offers release instead of accept", async () => {
    mockListInbox.mockResolvedValue(AWAITING);
    render(Inbox);
    await waitFor(() => {
      expect(screen.getByText("inbox.release")).toBeInTheDocument();
    });
    expect(screen.queryByText("inbox.accept")).toBeNull();
  });

  it("releases through the release endpoint, not the accept one", async () => {
    mockListInbox.mockResolvedValue(AWAITING);
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.release")).toBeInTheDocument());

    await fireEvent.click(screen.getByText("inbox.release"));

    await waitFor(() => {
      expect(mockReleaseDevice).toHaveBeenCalledWith("000ABCDE", "");
    });
    expect(mockAcceptInboxDevice).not.toHaveBeenCalled();
    expect(mockToastSuccess).toHaveBeenCalled();
  });

  // The device page lives under #/devices/<address>; a singular #/device/
  // route matches nothing and lands on the device list.
  it("opens the device page to configure it", async () => {
    mockListInbox.mockResolvedValue(AWAITING);
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.configure")).toBeInTheDocument());

    await fireEvent.click(screen.getByText("inbox.configure"));
    expect(location.hash).toBe("#/devices/000ABCDE");
  });

  it("surfaces a failed release instead of swallowing it", async () => {
    mockListInbox.mockResolvedValue(AWAITING);
    mockReleaseDevice.mockRejectedValueOnce(new Error("upstream down"));
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.release")).toBeInTheDocument());

    await fireEvent.click(screen.getByText("inbox.release"));

    await waitFor(() => expect(mockToastError).toHaveBeenCalled());
    expect(mockToastSuccess).not.toHaveBeenCalled();
  });

  // Negative control for the whole block: a plain CCU inbox entry keeps the
  // accept action and gains no release button. Without this the tests above
  // would pass on a view that showed "release" for everything.
  it("leaves a plain inbox entry on the accept path", async () => {
    render(Inbox);
    await waitFor(() => expect(screen.getByText("inbox.accept")).toBeInTheDocument());
    expect(screen.queryByText("inbox.release")).toBeNull();
    expect(screen.queryByText("inbox.awaiting_release_badge")).toBeNull();
  });
});
