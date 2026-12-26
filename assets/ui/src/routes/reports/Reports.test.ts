// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// @vitest-environment happy-dom
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render, cleanup, waitFor, screen, fireEvent } from "@testing-library/svelte";

const { mockList, mockGet, mockMarkdown, mockCut, mockCCUs, mockMatterList, matterState, mockToastSuccess, mockToastError } =
  vi.hoisted(() => ({
    mockList: vi.fn(),
    mockGet: vi.fn(),
    mockMarkdown: vi.fn(),
    mockCut: vi.fn(),
    mockCCUs: vi.fn(),
    mockMatterList: vi.fn(),
    matterState: { enabled: false, state: "running", pending_reason: undefined as string | undefined },
    mockToastSuccess: vi.fn(),
    mockToastError: vi.fn(),
  }));

vi.mock("$lib/api/client", () => ({
  api: {
    listCCUReports: (...a: unknown[]) => mockList(...a),
    getCCUReport: (...a: unknown[]) => mockGet(...a),
    getCCUReportMarkdown: (...a: unknown[]) => mockMarkdown(...a),
    cutCCUReport: (...a: unknown[]) => mockCut(...a),
    getSystemCCUs: (...a: unknown[]) => mockCCUs(...a),
  },
  friendlyError: (err: unknown) => (err instanceof Error ? err.message : String(err)),
}));

vi.mock("@thingfabric/fabric-ui", () => ({
  ApiError: class ApiError extends Error {
    constructor(public readonly status: number) {
      super(`status ${status}`);
    }
  },
}));

vi.mock("$lib/stores/fabric-node.svelte", () => ({
  fabricUI: {
    node: {
      get status() {
        return { enabled: matterState.enabled, state: matterState.state, pending_reason: matterState.pending_reason };
      },
    },
    client: { diagnosticReports: (...a: unknown[]) => mockMatterList(...a) },
  },
  matterRoutes: { diagnostics: "#/matter/diagnostics" },
}));

vi.mock("$lib/stores/toast.svelte", () => ({
  toastStore: { success: mockToastSuccess, error: mockToastError, info: vi.fn() },
}));

vi.mock("$lib/stores/preferences.svelte", () => ({
  prefs: { locale: "en" },
}));

vi.mock("$lib/host/host", () => ({
  host: () => ({ storage: { get: () => null, set: () => {} } }),
}));

vi.mock("$lib/i18n", () => ({
  t: (key: string) => key,
}));

import Reports from "./Reports.svelte";

const CENTRAL = "wohnzimmer-ccu";

const HEAD = {
  id: "r1",
  kind: "ccu-reachability",
  scope: { central: CENTRAL },
  trigger: "offline",
  start: "2026-12-17T10:00:00Z",
  end: "2026-12-17T10:05:00Z",
  outcome: "failed",
  code: "ccu-callback-unreachable",
  pinned: true,
};

const REPORT = {
  schema: "openccu-loom.report/v1",
  id: "r1",
  kind: "ccu-reachability",
  variant: "full",
  scope: { central: CENTRAL },
  trigger: "offline",
  start: HEAD.start,
  end: HEAD.end,
  outcome: "failed",
  module: { version: "0.120.0", go_version: "go1.27", os: "linux", arch: "amd64" },
  backend: { system_type: "ccu", host: "192.0.2.5", interfaces: [{ id: "HmIP-RF", type: "HmIP-RF", transport: "xmlrpc", tls: false }] },
  topology: { listeners: [{ protocol: "xmlrpc", port: 8120, bound: true }], advertised_host_source: "egress", allow_list: false, deployment: "standalone" },
  steps: [{ number: 1, name: "init", start: HEAD.start, duration_ms: 12, result: "fail", error: "timeout" }],
  calls: [],
  log: [],
  diagnosis: {
    code: "ccu-callback-unreachable",
    parent: [],
    responsibility: "environment",
    shared: [],
    likely: true,
    severity: "error",
    summary: "The CCU cannot reach the callback.",
    steps: [{ id: "check-firewall", text: "Open port 8120 in the firewall." }],
    evidence: ["init timed out"],
    placeholders: {},
  },
  findings: [
    { probe: "tcp-connect", result: "pass" },
    { probe: "callback-reach", result: "probe-not-run", detail: "no CCU shell" },
  ],
};

beforeEach(() => {
  matterState.enabled = false;
  matterState.state = "running";
  matterState.pending_reason = undefined;
  mockList.mockResolvedValue([HEAD]);
  mockGet.mockImplementation((_id: string, variant: string) =>
    Promise.resolve(
      variant === "public" ? { ...REPORT, variant: "public", scope: { central: "central#1a2b3c4d" } } : REPORT,
    ),
  );
  mockMarkdown.mockResolvedValue("# Report\n\ncentral#1a2b3c4d is unreachable\n");
  mockCCUs.mockResolvedValue([{ name: CENTRAL }]);
  mockMatterList.mockResolvedValue({ reports: [] });
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.restoreAllMocks();
});

describe("Reports", () => {
  it("lists the CCU reports", async () => {
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    expect(screen.getByText("ccu-callback-unreachable")).toBeTruthy();
    expect(mockList).toHaveBeenCalled();
  });

  it("opens the report a deep link names without a row click", async () => {
    render(Reports, { props: { report: "r1" } });
    await waitFor(() => expect(screen.getByTestId("ccu-report-view")).toBeTruthy());
    expect(mockGet).toHaveBeenCalledWith("r1", "full");
    // The view reads the public variant itself; the page opens the full one once.
    expect(mockGet.mock.calls.filter((c) => c[1] === "full")).toHaveLength(1);
  });

  it("opens a report with its diagnosis on top and marks a probe that did not run apart from a pass", async () => {
    const { container } = render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    await fireEvent.click(screen.getByText("ccu-reachability"));
    await waitFor(() => expect(screen.getByTestId("ccu-report-view")).toBeTruthy());

    expect(mockGet).toHaveBeenCalledWith("r1", "full");
    expect(screen.getByText("The CCU cannot reach the callback.")).toBeTruthy();
    expect(screen.getByText("Open port 8120 in the firewall.")).toBeTruthy();
    expect(screen.getByText("reports.likely")).toBeTruthy();

    const findings = container.querySelectorAll<HTMLElement>('[data-testid="ccu-finding"]');
    expect(findings).toHaveLength(2);
    const pass = findings[0].querySelector("span")!;
    const notRun = findings[1].querySelector("span")!;
    expect(findings[1].dataset.result).toBe("probe-not-run");
    // The label is the result, not a pass label, and its colour differs.
    expect(notRun.textContent).toContain("probe-not-run");
    expect(notRun.className).toContain("--ha-warning-color");
    expect(pass.className).toContain("--ha-success-color");
    expect(notRun.className).not.toContain("--ha-success-color");
  });

  it("lists the refused callback peers only when a listener carries some", async () => {
    mockGet.mockResolvedValue({
      ...REPORT,
      topology: {
        ...REPORT.topology,
        allow_list: true,
        listeners: [{ protocol: "xmlrpc", port: 8120, bound: true, refused: [{ peer: "192.0.2.77", count: 3, last: HEAD.end }] }],
      },
    });
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    await fireEvent.click(screen.getByText("ccu-reachability"));
    await waitFor(() => expect(screen.getByTestId("ccu-report-view")).toBeTruthy());
    expect(screen.getByText("reports.ctx.refused")).toBeTruthy();
    expect(screen.getByText("xmlrpc: 192.0.2.77 ×3")).toBeTruthy();
  });

  it("shows no refused row when no peer was refused", async () => {
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    await fireEvent.click(screen.getByText("ccu-reachability"));
    await waitFor(() => expect(screen.getByTestId("ccu-report-view")).toBeTruthy());
    expect(screen.queryByText("reports.ctx.refused")).toBeNull();
  });

  it("opens the issue form titled by the shared schema, with the head and the public Markdown in its report field", async () => {
    const open = vi.spyOn(window, "open").mockImplementation(() => null);
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    await fireEvent.click(screen.getByText("ccu-reachability"));
    const button = await screen.findByTestId("ccu-report-open-issue");
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));
    expect(mockMarkdown).toHaveBeenCalledWith("r1", "public");

    await fireEvent.click(button);
    expect(open).toHaveBeenCalledTimes(1);
    const url = new URL(open.mock.calls[0][0] as string);
    expect(url.origin + url.pathname).toBe("https://github.com/SukramJ/openccu-loom/issues/new");
    const title = url.searchParams.get("title")!;
    expect(title).toBe("Diagnostic report: ccu-reachability (ccu-callback-unreachable) · ccu · init · 2026-12-17 · r1 · loom 0.120.0");
    expect(title).not.toContain(CENTRAL);
    expect(url.searchParams.get("template")).toBe("bug_report.yml");
    expect(url.searchParams.get("report")).toContain("central#1a2b3c4d");
    expect(url.searchParams.get("report")).toMatch(/^Schema: `openccu-loom\.report\/v1`/);
    expect(url.toString()).not.toContain(CENTRAL);
  });

  it("saves the public JSON report the issue asks to attach, in the same click", async () => {
    const calls: string[] = [];
    const open = vi.spyOn(window, "open").mockImplementation(() => {
      calls.push("open");
      return null;
    });
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      calls.push(`save:${this.download}`);
    });
    URL.createObjectURL = vi.fn(() => "blob:report");
    URL.revokeObjectURL = vi.fn();
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    await fireEvent.click(screen.getByText("ccu-reachability"));
    const button = await screen.findByTestId("ccu-report-open-issue");
    await waitFor(() => expect((button as HTMLButtonElement).disabled).toBe(false));

    await fireEvent.click(button);
    expect(calls).toEqual(["open", "save:r1.public.json"]);
    expect(new URL(open.mock.calls[0][0] as string).searchParams.get("report")).toContain("`r1.public.json`");
    click.mockRestore();
  });

  it("cuts a report for the central and shows it", async () => {
    mockCut.mockResolvedValue(REPORT);
    render(Reports);
    const cut = await screen.findByTestId("reports-cut");
    await waitFor(() => expect((cut as HTMLButtonElement).disabled).toBe(false));
    await fireEvent.click(cut);
    await waitFor(() => expect(screen.getByTestId("ccu-report-view")).toBeTruthy());
    expect(mockCut).toHaveBeenCalledWith({ central: CENTRAL });
    expect(mockToastSuccess).toHaveBeenCalled();
  });

  it("reads the Matter reports only while the bridge is enabled", async () => {
    render(Reports);
    await waitFor(() => expect(screen.getByText("ccu-reachability")).toBeTruthy());
    expect(screen.queryByTestId("reports-matter")).toBeNull();
    expect(mockMatterList).not.toHaveBeenCalled();
    cleanup();

    matterState.enabled = true;
    render(Reports);
    await waitFor(() => expect(screen.getByTestId("reports-matter")).toBeTruthy());
    expect(mockMatterList).toHaveBeenCalled();
  });

  it("lists the failed start of a pending bridge", async () => {
    // A bridge whose node did not start is pending; the node's report
    // routes serve the daemon's kept startup report then (go-fabric-ui
    // v0.27.0), so the list shows it like any other Matter report.
    matterState.enabled = true;
    matterState.state = "pending";
    matterState.pending_reason = "The Matter bridge did not start: port 5540 is in use";
    mockMatterList.mockResolvedValue({
      reports: [{ id: "startup-1", kind: "startup", start: "2026-12-19T08:00:00Z", outcome: "failed", code: "port-in-use" }],
    });
    render(Reports);
    await waitFor(() => expect(screen.getByText("port-in-use")).toBeTruthy());
  });
});
