// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, screen, fireEvent } from "@testing-library/svelte";

// ---------------------------------------------------------------------------
// Mutable mock fns — this spec only exercises the reliability +
// values-cache admin panel; everything else on the page gets a
// minimal, non-throwing default so the component mounts cleanly.
// ---------------------------------------------------------------------------

const {
  mockHealth,
  mockListInterfaces,
  mockIncidents,
  mockListLogLevels,
  mockListCaptures,
  mockStartCapture,
  mockListRpcRecordings,
  mockDiagnostics,
  mockGetReliability,
  mockGetValuesCacheStats,
  mockResetValuesCache,
  mockGetWarnings,
  mockSilenceWarning,
  mockUnsilenceWarning,
  mockToastSuccess,
  mockToastError,
  mockConfirmAsk,
  mockListCentralsV2,
  mockProbeCentral,
  mockAuth,
} = vi.hoisted(() => ({
  mockHealth: vi.fn(),
  mockListInterfaces: vi.fn(),
  mockIncidents: vi.fn(),
  mockListLogLevels: vi.fn(),
  mockListCaptures: vi.fn(),
  mockStartCapture: vi.fn(),
  mockListRpcRecordings: vi.fn(),
  mockDiagnostics: vi.fn(),
  mockGetReliability: vi.fn(),
  mockGetValuesCacheStats: vi.fn(),
  mockResetValuesCache: vi.fn(),
  mockGetWarnings: vi.fn(),
  mockSilenceWarning: vi.fn(),
  mockUnsilenceWarning: vi.fn(),
  mockToastSuccess: vi.fn(),
  mockToastError: vi.fn(),
  mockConfirmAsk: vi.fn(),
  mockListCentralsV2: vi.fn(),
  mockProbeCentral: vi.fn(),
  mockAuth: { identity: { role: "admin" } as { role: string } | null },
}));

vi.mock("$lib/api/client", () => ({
  api: {
    health: (...args: unknown[]) => mockHealth(...args),
    listInterfaces: (...args: unknown[]) => mockListInterfaces(...args),
    incidents: (...args: unknown[]) => mockIncidents(...args),
    listLogLevels: (...args: unknown[]) => mockListLogLevels(...args),
    listCaptures: (...args: unknown[]) => mockListCaptures(...args),
    startCapture: (...args: unknown[]) => mockStartCapture(...args),
    listRpcRecordings: (...args: unknown[]) => mockListRpcRecordings(...args),
    diagnostics: (...args: unknown[]) => mockDiagnostics(...args),
    getReliability: (...args: unknown[]) => mockGetReliability(...args),
    getValuesCacheStats: (...args: unknown[]) => mockGetValuesCacheStats(...args),
    resetValuesCache: (...args: unknown[]) => mockResetValuesCache(...args),
    getWarnings: (...args: unknown[]) => mockGetWarnings(...args),
    silenceWarning: (...args: unknown[]) => mockSilenceWarning(...args),
    unsilenceWarning: (...args: unknown[]) => mockUnsilenceWarning(...args),
    listCentralsV2: (...args: unknown[]) => mockListCentralsV2(...args),
    probeCentral: (...args: unknown[]) => mockProbeCentral(...args),
    startCentralPairing: vi.fn(),
    getCentralPairing: vi.fn(),
    cancelCentralPairing: vi.fn(),
    updateCentralV2: vi.fn(),
    captureDownloadURL: () => "",
    rpcRecordingDownloadUrl: () => "",
  },
  ApiError: class ApiError extends Error {
    status: number;
    constructor(status: number, _body: unknown, message: string) {
      super(message);
      this.status = status;
    }
  },
}));

// Partial catalogue rather than an echo: the status/severity cells resolve
// through t() and fall back to the raw token on a miss, so an always-echoing
// stub would make the two branches indistinguishable.
vi.mock("$lib/i18n", () => {
  const catalog: Record<string, string> = {
    "diagnostics.capture_status.stopped": "Stopped",
    "diagnostics.incident_severity.critical": "Critical",
    "health.status.degraded": "Degraded",
  };
  return { t: (key: string) => catalog[key] ?? key };
});

vi.mock("$lib/stores/toast.svelte", () => ({
  toastStore: { success: mockToastSuccess, error: mockToastError },
}));

vi.mock("$lib/stores/confirm.svelte", () => ({
  confirmStore: { ask: mockConfirmAsk },
}));

vi.mock("$lib/stores/auth.svelte", () => ({ authStore: mockAuth }));

vi.mock("$lib/stores/centrals.svelte", () => ({
  centralStore: { byName: () => undefined, refresh: vi.fn() },
}));

import Diagnostics from "./Diagnostics.svelte";

beforeEach(() => {
  vi.clearAllMocks();
  mockHealth.mockResolvedValue({ status: "healthy", components: [] });
  mockListInterfaces.mockResolvedValue([]);
  mockIncidents.mockResolvedValue([]);
  mockListLogLevels.mockResolvedValue(null);
  mockListCaptures.mockResolvedValue([]);
  mockListRpcRecordings.mockResolvedValue([]);
  mockDiagnostics.mockResolvedValue({});
  mockGetReliability.mockResolvedValue([]);
  mockGetValuesCacheStats.mockResolvedValue({
    rows: 0,
    value_json_bytes: 0,
    restored_rows: 0,
    cast_failures: 0,
    gc_rows_deleted: 0,
    flush_batches: 0,
    flushed_entries: 0,
  });
  mockGetWarnings.mockResolvedValue([]);
  mockSilenceWarning.mockResolvedValue(undefined);
  mockUnsilenceWarning.mockResolvedValue(undefined);
  mockConfirmAsk.mockResolvedValue(true);
  mockAuth.identity = { role: "admin" };
  mockListCentralsV2.mockResolvedValue([]);
  mockProbeCentral.mockResolvedValue({ system_type: "ccu", ready: true });
});

afterEach(() => cleanup());

describe("Diagnostics — page load", () => {
  it("renders the health status once load() resolves", async () => {
    mockHealth.mockResolvedValue({
      status: "healthy",
      components: [{ name: "central-01", status: "healthy" }],
    });
    render(Diagnostics);

    await waitFor(() => expect(mockHealth).toHaveBeenCalled());
    await waitFor(() => {
      expect(screen.getByText("central-01")).toBeInTheDocument();
    });
  });

  it("shows ErrorState with retry when health() fails", async () => {
    mockHealth.mockRejectedValueOnce(new Error("daemon unreachable"));
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText(/daemon unreachable/)).toBeInTheDocument();
    });

    mockHealth.mockResolvedValueOnce({ status: "healthy", components: [] });
    const retryButtons = screen.getAllByText("common.reload");
    retryButtons[0].dispatchEvent(new MouseEvent("click", { bubbles: true }));

    await waitFor(() => expect(mockHealth).toHaveBeenCalledTimes(2));
    await waitFor(() => {
      expect(screen.queryByText(/daemon unreachable/)).not.toBeInTheDocument();
    });
  });
});

describe("Diagnostics — reliability panel", () => {
  it("renders a row per (central, interface) breaker snapshot", async () => {
    mockGetReliability.mockResolvedValue([
      { central: "alpha", interface: "HmIP-RF", circuit_state: 0 },
      { central: "alpha", interface: "BidCos-RF", circuit_state: 1 },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockGetReliability).toHaveBeenCalled());
    await waitFor(() => {
      expect(screen.getByText("HmIP-RF")).toBeInTheDocument();
      expect(screen.getByText("BidCos-RF")).toBeInTheDocument();
    });
  });

  it("shows ErrorState with retry when the reliability read fails", async () => {
    mockGetReliability.mockRejectedValueOnce(new Error("breaker read failed"));
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText(/breaker read failed/)).toBeInTheDocument();
    });

    mockGetReliability.mockResolvedValueOnce([]);
    const retryButtons = screen.getAllByText("common.reload");
    retryButtons[retryButtons.length - 1].dispatchEvent(
      new MouseEvent("click", { bubbles: true }),
    );

    await waitFor(() => expect(mockGetReliability).toHaveBeenCalledTimes(2));
  });
});

describe("Diagnostics — interfaces panel", () => {
  it("renders duty cycle as a percentage badge and blanks unknown values", async () => {
    mockListInterfaces.mockResolvedValue([
      {
        id: "BidCos-RF",
        name: "BidCos-RF",
        connected: true,
        interface: "BidCos-RF",
        duty_cycle: 85,
      },
      {
        id: "HmIP-RF",
        name: "HmIP-RF",
        connected: true,
        interface: "HmIP-RF",
      },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockListInterfaces).toHaveBeenCalled());
    await waitFor(() => {
      // BidCos-RF surfaces its duty cycle as a percentage badge.
      expect(screen.getByText("85%")).toBeInTheDocument();
    });
    // HmIP-RF has no radio-utilisation data → the placeholder is shown.
    // Both duty_cycle and carrier_sense columns fall back to "—", and
    // BidCos-RF's carrier_sense is unknown too, so at least two appear.
    expect(screen.getAllByText("—").length).toBeGreaterThanOrEqual(2);
  });

  it("renders a legitimate 0% duty cycle rather than treating it as unknown", async () => {
    mockListInterfaces.mockResolvedValue([
      {
        id: "BidCos-RF",
        name: "BidCos-RF",
        connected: true,
        interface: "BidCos-RF",
        duty_cycle: 0,
      },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockListInterfaces).toHaveBeenCalled());
    await waitFor(() => {
      expect(screen.getByText("0%")).toBeInTheDocument();
    });
  });

  it("renders carrier_sense as its own percentage badge", async () => {
    mockListInterfaces.mockResolvedValue([
      {
        id: "BidCos-RF",
        name: "BidCos-RF",
        connected: true,
        interface: "BidCos-RF",
        carrier_sense: 33,
      },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockListInterfaces).toHaveBeenCalled());
    await waitFor(() => {
      expect(screen.getByText("33%")).toBeInTheDocument();
    });
  });

  it("colors the utilisation badge by threshold: green below 60, yellow 60-79, red at 80+", async () => {
    mockListInterfaces.mockResolvedValue([
      { id: "A", name: "A", connected: true, interface: "BidCos-RF", duty_cycle: 59 },
      { id: "B", name: "B", connected: true, interface: "BidCos-RF", duty_cycle: 60 },
      { id: "C", name: "C", connected: true, interface: "BidCos-RF", duty_cycle: 79 },
      { id: "D", name: "D", connected: true, interface: "BidCos-RF", duty_cycle: 80 },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockListInterfaces).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByText("59%")).toBeInTheDocument());

    // Below 60 → success (green).
    expect(screen.getByText("59%").className).toContain("ha-success-color");
    // 60..79 → warning (yellow), inclusive of both boundary values.
    expect(screen.getByText("60%").className).toContain("ha-warning-color");
    expect(screen.getByText("79%").className).toContain("ha-warning-color");
    // 80 and above → danger (red).
    expect(screen.getByText("80%").className).toContain("ha-error-color");
  });
});

describe("Diagnostics — values-cache panel", () => {
  it("renders the cache row count from getValuesCacheStats", async () => {
    mockGetValuesCacheStats.mockResolvedValue({
      rows: 4321,
      value_json_bytes: 99,
      restored_rows: 1,
      cast_failures: 0,
      gc_rows_deleted: 0,
      flush_batches: 2,
      flushed_entries: 3,
    });
    render(Diagnostics);

    await waitFor(() => expect(mockGetValuesCacheStats).toHaveBeenCalled());
    await waitFor(() => {
      expect(screen.getByText("4321")).toBeInTheDocument();
    });
  });

  it("resets the cache after confirmation and shows a success toast", async () => {
    render(Diagnostics);
    await waitFor(() => expect(mockGetValuesCacheStats).toHaveBeenCalled());

    const resetButton = await waitFor(() => {
      const btn = screen.getByText(
        "diagnostics.values_cache.reset",
      ) as HTMLButtonElement;
      expect(btn.disabled).toBe(false);
      return btn;
    });
    await fireEvent.click(resetButton);

    await waitFor(() => expect(mockConfirmAsk).toHaveBeenCalled());
    await waitFor(() => expect(mockResetValuesCache).toHaveBeenCalledWith());
    await waitFor(() => expect(mockToastSuccess).toHaveBeenCalledTimes(1));
    expect(mockToastError).not.toHaveBeenCalled();
    // Stats are reloaded after a successful reset.
    expect(mockGetValuesCacheStats).toHaveBeenCalledTimes(2);
  });

  it("does not reset when the confirm dialog is declined", async () => {
    mockConfirmAsk.mockResolvedValueOnce(false);
    render(Diagnostics);
    await waitFor(() => expect(mockGetValuesCacheStats).toHaveBeenCalled());

    const resetButton = await waitFor(() => {
      const btn = screen.getByText(
        "diagnostics.values_cache.reset",
      ) as HTMLButtonElement;
      expect(btn.disabled).toBe(false);
      return btn;
    });
    await fireEvent.click(resetButton);

    await waitFor(() => expect(mockConfirmAsk).toHaveBeenCalled());
    expect(mockResetValuesCache).not.toHaveBeenCalled();
  });
});

// ---------------------------------------------------------------------------
// Localized enum surfaces
// ---------------------------------------------------------------------------

describe("Diagnostics — daemon enums reach the operator localized", () => {
  it("localizes a debug-capture state in the unified recordings table", async () => {
    // The RPC rows in the same column were already localized, so a raw
    // capture token put two languages in one column.
    mockListCaptures.mockResolvedValue([
      {
        id: "cap-1",
        status: "stopped",
        started_at: "2026-07-28T10:40:24Z",
        buffer_bytes: 2048,
        archive_size: 4096,
      },
    ]);
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText("Stopped")).toBeInTheDocument();
    });
    expect(screen.queryByText("stopped")).not.toBeInTheDocument();
  });

  it("localizes the client-health status the same way as the health card", async () => {
    mockDiagnostics.mockResolvedValue({
      health: {
        clients: [
          {
            name: "central-01-HmIP-RF",
            status: "degraded",
            requests: 12,
            failures: 1,
          },
        ],
      },
    });
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText("Degraded")).toBeInTheDocument();
    });
    expect(screen.queryByText("degraded")).not.toBeInTheDocument();
  });

  it("localizes the incident severity badge", async () => {
    mockIncidents.mockResolvedValue([
      {
        id: 1,
        when: "2026-07-28T10:40:24Z",
        severity: "critical",
        component: "central-01-HmIP-RF",
        summary: "interface unreachable",
      },
    ]);
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText("Critical")).toBeInTheDocument();
    });
    expect(screen.queryByText("critical")).not.toBeInTheDocument();
  });
});

describe("Diagnostics — diagnosis timeline", () => {
  it("shows a diagnosis row's code and links its report", async () => {
    mockIncidents.mockResolvedValue([
      {
        id: 7,
        when: "2026-07-28T10:40:24Z",
        type: "diagnosis_opened",
        severity: "error",
        component: "ccu-test",
        summary: "CCU unreachable",
        code: "ccu-unreachable",
        report_id: "rep-42",
      },
    ]);
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText("ccu-unreachable")).toBeInTheDocument();
    });
    const link = screen.getByText("diagnostics.incident_open_report").closest("a");
    expect(link?.getAttribute("href")).toBe("#/reports/rep-42");
    expect(screen.queryByText("diagnostics.incident_cleared")).not.toBeInTheDocument();
  });

  it("marks a cleared diagnosis and omits the link when no report is attached", async () => {
    mockIncidents.mockResolvedValue([
      {
        id: 8,
        when: "2026-07-28T10:45:00Z",
        type: "diagnosis_cleared",
        severity: "info",
        component: "ccu-test",
        summary: "CCU reachable again",
        code: "ccu-unreachable",
      },
    ]);
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText("diagnostics.incident_cleared")).toBeInTheDocument();
    });
    expect(screen.queryByText("diagnostics.incident_open_report")).not.toBeInTheDocument();
  });
});

// The RPC-recording poll costs one request per interval for as long as the
// view is open, so a running recording is followed at 5 s while an idle list
// is only checked once a minute. The idle poll is not optional: a recording
// started from the CLI, the REST API or a second session must still become
// visible on an already-open page.
describe("Diagnostics — RPC recording poll", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  async function settle() {
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
  }

  it("does not poll at the fast rate while no recording is running", async () => {
    mockListRpcRecordings.mockResolvedValue([
      { central: "ccu1", active: false, entries: 0, randomize: false },
    ]);
    render(Diagnostics);
    await settle();
    const afterLoad = mockListRpcRecordings.mock.calls.length;

    await vi.advanceTimersByTimeAsync(20000);

    expect(mockListRpcRecordings.mock.calls.length).toBe(afterLoad);
  });

  it("keeps a slow background poll while idle", async () => {
    mockListRpcRecordings.mockResolvedValue([
      { central: "ccu1", active: false, entries: 0, randomize: false },
    ]);
    render(Diagnostics);
    await settle();
    const afterLoad = mockListRpcRecordings.mock.calls.length;

    await vi.advanceTimersByTimeAsync(61000);

    expect(mockListRpcRecordings.mock.calls.length).toBeGreaterThan(afterLoad);
  });

  it("notices a recording started elsewhere and follows it at the fast rate", async () => {
    mockListRpcRecordings.mockResolvedValue([
      { central: "ccu1", active: false, entries: 0, randomize: false },
    ]);
    render(Diagnostics);
    await settle();

    // Someone else starts a recording — this page never asked for it.
    mockListRpcRecordings.mockResolvedValue([
      { central: "ccu1", active: true, entries: 7, randomize: false },
    ]);
    await vi.advanceTimersByTimeAsync(61000);
    await settle();

    expect(screen.getByText("diagnostics.rpc_recording.active")).toBeInTheDocument();

    const afterDetect = mockListRpcRecordings.mock.calls.length;
    await vi.advanceTimersByTimeAsync(11000);
    expect(mockListRpcRecordings.mock.calls.length).toBeGreaterThan(afterDetect);
  });

  it("polls while a recording is running", async () => {
    mockListRpcRecordings.mockResolvedValue([
      { central: "ccu1", active: true, entries: 3, randomize: false },
    ]);
    render(Diagnostics);
    await settle();
    const afterLoad = mockListRpcRecordings.mock.calls.length;

    await vi.advanceTimersByTimeAsync(11000);

    expect(mockListRpcRecordings.mock.calls.length).toBeGreaterThan(afterLoad);
  });
});

describe("Diagnostics — pending lite move", () => {
  const pending = {
    id: "lite-move:ccu1",
    severity: "warning",
    central: "ccu1",
    message_key: "warnings.lite_move_pending.ambiguous",
    args: { central: "ccu1" },
    silenced: false,
  };

  it("offers an admin the guided move on the warning and opens the dialog", async () => {
    mockGetWarnings.mockResolvedValue([pending]);
    mockListCentralsV2.mockResolvedValue([
      { name: "ccu1", host: "192.0.2.10", enabled: true, interfaces: [{ name: "HmIP-RF" }] },
    ]);
    mockProbeCentral.mockResolvedValue({
      system_type: "openccu-lite",
      ready: true,
      lite: { pairing_available: true, interfaces: ["HmIP-RF"] },
    });
    render(Diagnostics);

    const action = await screen.findByText("diagnostics.warnings.lite_move_action");
    await fireEvent.click(action);

    await waitFor(() => expect(screen.getByTestId("lite-move-dialog")).toBeInTheDocument());
    await waitFor(() => expect(mockProbeCentral).toHaveBeenCalledWith({ host: "192.0.2.10" }));
    expect(await screen.findByText("lite_move.start")).toBeInTheDocument();
  });

  it("offers no move to a viewer", async () => {
    mockAuth.identity = { role: "viewer" };
    mockGetWarnings.mockResolvedValue([pending]);
    render(Diagnostics);

    await screen.findByText("warnings.lite_move_pending.ambiguous");
    expect(screen.queryByText("diagnostics.warnings.lite_move_action")).not.toBeInTheDocument();
  });

  it("offers no move on a warning without a central or of another kind", async () => {
    mockGetWarnings.mockResolvedValue([
      { ...pending, central: undefined },
      { ...pending, id: "health:mqtt", central: "ccu2", message_key: "warnings.health.unhealthy" },
    ]);
    render(Diagnostics);

    await screen.findByText("warnings.health.unhealthy");
    expect(screen.queryByText("diagnostics.warnings.lite_move_action")).not.toBeInTheDocument();
  });
});

describe("Diagnostics — warnings panel", () => {
  it("renders an unsilenced warning with its message and silence actions", async () => {
    mockGetWarnings.mockResolvedValue([
      {
        id: "health:mqtt",
        severity: "error",
        message_key: "warnings.health.unhealthy",
        args: { component: "mqtt" },
        silenced: false,
      },
    ]);
    render(Diagnostics);

    await waitFor(() => expect(mockGetWarnings).toHaveBeenCalled());
    await waitFor(() => {
      // t() is stubbed to echo the raw key for anything outside the
      // partial catalogue, so the unresolved message_key is what renders.
      expect(screen.getByText("warnings.health.unhealthy")).toBeInTheDocument();
    });
    expect(
      screen.getByText("diagnostics.warnings.silence_days_1"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("diagnostics.warnings.silence_days_7"),
    ).toBeInTheDocument();
    expect(
      screen.getByText("diagnostics.warnings.silence_days_90"),
    ).toBeInTheDocument();
    expect(
      screen.queryByText("diagnostics.warnings.unsilence"),
    ).not.toBeInTheDocument();
  });

  it("silences a warning for the chosen period, toasts and reloads the list", async () => {
    mockGetWarnings.mockResolvedValue([
      {
        id: "diagnosis:ccu-test/reachability",
        severity: "warning",
        message_key: "warnings.diagnosis",
        args: { central: "ccu-test", code: "ccu-unreachable" },
        silenced: false,
      },
    ]);
    render(Diagnostics);
    await waitFor(() => expect(mockGetWarnings).toHaveBeenCalled());

    const button = await waitFor(() => {
      const btn = screen.getByText(
        "diagnostics.warnings.silence_days_7",
      ) as HTMLButtonElement;
      expect(btn.disabled).toBe(false);
      return btn;
    });
    await fireEvent.click(button);

    await waitFor(() =>
      expect(mockSilenceWarning).toHaveBeenCalledWith("diagnosis:ccu-test/reachability", 7),
    );
    await waitFor(() => expect(mockToastSuccess).toHaveBeenCalledTimes(1));
    expect(mockToastError).not.toHaveBeenCalled();
    // The list is reloaded after a successful silence.
    expect(mockGetWarnings).toHaveBeenCalledTimes(2);
  });

  it("shows an already-silenced warning dimmed with an unsilence action", async () => {
    mockGetWarnings.mockResolvedValue([
      {
        id: "servicemsg:ccu-test",
        severity: "warning",
        central: "ccu-test",
        message_key: "warnings.service_messages",
        args: { central: "ccu-test", count: "2" },
        silenced: true,
        silenced_until: "2026-02-01T09:00:00Z",
      },
    ]);
    render(Diagnostics);
    await waitFor(() => expect(mockGetWarnings).toHaveBeenCalled());

    const unsilenceButton = await waitFor(() => {
      const btn = screen.getByText(
        "diagnostics.warnings.unsilence",
      ) as HTMLButtonElement;
      expect(btn.disabled).toBe(false);
      return btn;
    });
    expect(
      screen.queryByText("diagnostics.warnings.silence_days_1"),
    ).not.toBeInTheDocument();

    await fireEvent.click(unsilenceButton);

    await waitFor(() =>
      expect(mockUnsilenceWarning).toHaveBeenCalledWith("servicemsg:ccu-test"),
    );
    await waitFor(() => expect(mockToastSuccess).toHaveBeenCalledTimes(1));
    expect(mockGetWarnings).toHaveBeenCalledTimes(2);
  });

  it("shows an error with retry when the warnings read fails", async () => {
    mockGetWarnings.mockRejectedValueOnce(new Error("warnings read failed"));
    render(Diagnostics);

    await waitFor(() => {
      expect(screen.getByText(/warnings read failed/)).toBeInTheDocument();
    });

    mockGetWarnings.mockResolvedValueOnce([]);
    const retryButtons = screen.getAllByText("common.reload");
    retryButtons[retryButtons.length - 1].dispatchEvent(
      new MouseEvent("click", { bubbles: true }),
    );

    await waitFor(() => expect(mockGetWarnings).toHaveBeenCalledTimes(2));
  });
});

describe("Diagnostics — debug-log recording", () => {
  it("raises the daemon and its CCU transports to debug for the recording", async () => {
    // Without log levels the capture records at the configured level, so a
    // "debug log" of a daemon running at info was all but empty.
    mockStartCapture.mockResolvedValue({ id: "cap-1", status: "running" });
    render(Diagnostics);

    await fireEvent.click(await screen.findByText("diagnostics.recordings.start"));
    await waitFor(() => expect(mockStartCapture).toHaveBeenCalledTimes(1));
    expect(mockStartCapture.mock.calls[0]?.[0]).toMatchObject({
      log_levels: { "openccu-loom": "debug", "go-hmrpc": "debug" },
    });
  });
});

describe("Diagnostics warnings: newer device firmware", () => {
  it.each([
    ["admin", true],
    ["operator", false],
  ])("offers an %s the way to the firmware files: %s", async (role, offered) => {
    mockAuth.identity = { role };
    mockGetWarnings.mockResolvedValue([
      {
        id: "device-firmware:ccu",
        severity: "warning",
        central: "ccu",
        message_key: "warnings.device_firmware",
        args: { central: "ccu", count: "1", firmware: "HmIP-SAM 1.4.6" },
        silenced: false,
      },
    ]);
    render(Diagnostics);
    await screen.findByText("warnings.device_firmware");
    expect(screen.queryByText("diagnostics.warnings.device_firmware_action") !== null).toBe(offered);
  });
});

describe("Diagnostics — dump download", () => {
  // The file usually ends up in a public issue, so names and addresses leave
  // the page only when the operator picks the clear-text entry.
  function savedNames() {
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (
      this: HTMLAnchorElement,
    ) {
      names.push(this.download);
    });
    return names;
  }
  afterEach(() => vi.restoreAllMocks());

  it("asks for the anonymised dump on the button", async () => {
    const names = savedNames();
    render(Diagnostics);
    // The page reads the dump for its own panels when it loads.
    await waitFor(() => expect(mockDiagnostics).toHaveBeenCalled());
    mockDiagnostics.mockClear();
    await fireEvent.click(screen.getByText("diagnostics.download_dump"));

    await waitFor(() => expect(names).toHaveLength(1));
    expect(mockDiagnostics).toHaveBeenCalledExactlyOnceWith(true);
    expect(names[0]).toMatch(/^openccu-loom-diagnostics-anonymised-.*\.json$/);
  });

  it("asks for clear text only through its own menu entry", async () => {
    const names = savedNames();
    render(Diagnostics);
    // The page reads the dump for its own panels when it loads.
    await waitFor(() => expect(mockDiagnostics).toHaveBeenCalled());
    mockDiagnostics.mockClear();
    await fireEvent.click(screen.getByLabelText("diagnostics.download_more"));
    await fireEvent.click(screen.getByText("diagnostics.download_dump_raw"));

    await waitFor(() => expect(names).toHaveLength(1));
    expect(mockDiagnostics).toHaveBeenCalledExactlyOnceWith(false);
    expect(names[0]).toMatch(/^openccu-loom-diagnostics-raw-.*\.json$/);
  });
});
