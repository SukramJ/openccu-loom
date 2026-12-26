// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { describe, it, expect } from "vitest";
import { issueTitleOf } from "@thingfabric/fabric-ui/issue";
import type { CCUReport } from "$lib/api/client";
import {
  ISSUE_URL_MAX,
  TRUNCATION_NOTE,
  attachLine,
  enumLabel,
  findingVariant,
  issueBody,
  issueTitle,
  issueUrl,
} from "./ccu-report";

const FILE = "r1.public.json";

describe("ccu-report", () => {
  const titled = {
    schema: "openccu-loom.report/v1",
    id: "r-20261219-2",
    kind: "ccu-reachability",
    start: "2026-12-19T23:59:00Z",
    steps: [
      { number: 1, name: "readiness", start: "2026-12-19T23:59:00Z", duration_ms: 3, result: "ok" },
      { number: 2, name: "init", start: "2026-12-19T23:59:01Z", duration_ms: 9, result: "fail" },
      { number: 3, name: "ping", start: "2026-12-19T23:59:02Z", duration_ms: 9, result: "fail" },
    ],
    diagnosis: undefined,
    outcome: "failed",
    scope: { central: "central-1a2b", interface_id: "iface-3c4d" },
    backend: {
      system_type: "ccu",
      host: "host-5e6f",
      interfaces: [
        {
          id: "iface-0000",
          type: "BidCos-RF",
          transport: "xmlrpc",
          tls: false,
        },
        { id: "iface-3c4d", type: "HmIP-RF", transport: "xmlrpc", tls: false },
      ],
    },
    target: undefined,
    module: {
      version: "0.121.0",
      go_version: "go1.27.4",
      os: "linux",
      arch: "arm64",
    },
  } as unknown as CCUReport;

  it("titles an issue by the shared schema: kind, outcome, system/interface, failed step, date, id, then the version", () => {
    expect(issueTitle(titled)).toBe(
      "Diagnostic report: ccu-reachability (failed) · ccu/HmIP-RF · init · 2026-12-19 · r-20261219-2 · loom 0.121.0",
    );
  });

  it("builds the title with go-fabric-ui's builder, as a Matter report's issue", () => {
    const shared = issueTitleOf({
      kind: "ccu-reachability",
      outcome: "failed",
      context: ["ccu/HmIP-RF"],
      failedStep: "init",
      start: "2026-12-19T23:59:00Z",
      id: "r-20261219-2",
    });
    expect(issueTitle(titled)).toBe(`${shared} · loom 0.121.0`);
  });

  it("leaves the failed step out when every step passed", () => {
    const passed = {
      ...titled,
      steps: [{ number: 1, name: "init", start: "2026-12-19T23:59:00Z", duration_ms: 3, result: "ok" }],
    } as unknown as Parameters<typeof issueTitle>[0];
    expect(issueTitle(passed)).toBe(
      "Diagnostic report: ccu-reachability (failed) · ccu/HmIP-RF · 2026-12-19 · r-20261219-2 · loom 0.121.0",
    );
  });

  it("titles a diagnosed command report with its code and the device model", () => {
    const command = {
      ...titled,
      kind: "command",
      diagnosis: { code: "command-device-not-answering" },
      target: {
        address: "addr-7a8b",
        model: "HMIP-PSM",
        known: true,
        rx_mode: "always",
        unreach: false,
        config_pending: false,
      },
    } as unknown as Parameters<typeof issueTitle>[0];
    expect(issueTitle(command)).toBe(
      "Diagnostic report: command (command-device-not-answering) · ccu/HmIP-RF · HMIP-PSM · init · 2026-12-19 · r-20261219-2 · loom 0.121.0",
    );
  });

  it("leaves the interface out when the scope names none or an unknown one", () => {
    const central = {
      ...titled,
      scope: { central: "central-1a2b" },
    } as unknown as Parameters<typeof issueTitle>[0];
    const unknown = {
      ...titled,
      scope: { central: "c", interface_id: "iface-ffff" },
    } as unknown as Parameters<typeof issueTitle>[0];
    expect(issueTitle(central)).toBe(
      "Diagnostic report: ccu-reachability (failed) · ccu · init · 2026-12-19 · r-20261219-2 · loom 0.121.0",
    );
    expect(issueTitle(unknown)).toBe(
      "Diagnostic report: ccu-reachability (failed) · ccu · init · 2026-12-19 · r-20261219-2 · loom 0.121.0",
    );
  });

  it("opens the issue form with the version and the report in its field", () => {
    const url = new URL(issueUrl("k: c", "short body\n", "0.121.0"));
    expect(url.searchParams.get("template")).toBe("bug_report.yml");
    expect(url.searchParams.get("title")).toBe("k: c");
    expect(url.searchParams.get("version")).toBe("0.121.0");
    expect(url.searchParams.has("body")).toBe(false);
  });

  it("heads the issue text with the schema marker, kind, code and id, then the attach request", () => {
    expect(issueBody("short body", titled, FILE)).toBe(
      "Schema: `openccu-loom.report/v1`  \nKind: `ccu-reachability`  \nCode: `none`  \nReport: `r-20261219-2`" +
        `\n\n${attachLine(FILE)}\n\nshort body\n`,
    );
  });

  it("keeps a short body whole in the report field", () => {
    const text = issueBody("short body", titled, FILE);
    const body = new URL(issueUrl("k: c", text, "0.121.0")).searchParams.get("report")!;
    expect(body).toBe(text);
    expect(body).toContain("`r1.public.json`");
    expect(body).not.toContain(TRUNCATION_NOTE);
  });

  it("caps a long body and marks the cut, keeping the attach request", () => {
    const long = "ü😀x".repeat(5000);
    const head = issueBody("", titled, FILE);
    const raw = issueUrl("k: c", issueBody(long, titled, FILE), "0.121.0");
    expect(raw.length).toBeLessThanOrEqual(ISSUE_URL_MAX);
    const body = new URL(raw).searchParams.get("report")!;
    expect(body.startsWith(head.trimEnd())).toBe(true);
    expect(body.endsWith(TRUNCATION_NOTE)).toBe(true);
    const kept = body.slice(
      head.trimEnd().length + 2,
      -TRUNCATION_NOTE.length,
    );
    expect(kept.length).toBeGreaterThan(0);
    expect(long.startsWith(kept)).toBe(true);
    expect(body.split("Attach the downloaded").length).toBe(2);
  });

  it("never renders a probe that did not run as a pass", () => {
    expect(findingVariant("probe-not-run")).not.toBe(findingVariant("pass"));
  });

  it("shows an enum value the catalogue lacks as written", () => {
    expect(enumLabel((k) => k, "reports.outcome", "running")).toBe("running");
    expect(enumLabel(() => "Failed", "reports.outcome", "failed")).toBe(
      "Failed",
    );
  });
});
