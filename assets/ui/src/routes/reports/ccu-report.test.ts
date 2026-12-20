import { describe, it, expect } from "vitest";
import {
  ISSUE_URL_MAX,
  TRUNCATION_NOTE,
  attachLine,
  enumLabel,
  findingVariant,
  issueTitle,
  issueUrl,
} from "./ccu-report";

const FILE = "r1.public.json";

describe("ccu-report", () => {
  const titled = {
    id: "r-20261219-2",
    kind: "ccu-reachability",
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
  } as unknown as Parameters<typeof issueTitle>[0];

  it("titles an issue by kind, outcome, system, interface, version and report id", () => {
    expect(issueTitle(titled)).toBe(
      "ccu-reachability: failed · ccu/HmIP-RF · loom 0.121.0 · r-20261219-2",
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
      "command: command-device-not-answering · ccu/HmIP-RF · HMIP-PSM · loom 0.121.0 · r-20261219-2",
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
      "ccu-reachability: failed · ccu · loom 0.121.0 · r-20261219-2",
    );
    expect(issueTitle(unknown)).toBe(
      "ccu-reachability: failed · ccu · loom 0.121.0 · r-20261219-2",
    );
  });

  it("opens the issue form with the version and the report in its field", () => {
    const url = new URL(issueUrl("k: c", "short body", FILE, "0.121.0"));
    expect(url.searchParams.get("template")).toBe("bug_report.yml");
    expect(url.searchParams.get("title")).toBe("k: c");
    expect(url.searchParams.get("version")).toBe("0.121.0");
    expect(url.searchParams.has("body")).toBe(false);
  });

  it("keeps a short body whole, under the request to attach the JSON report", () => {
    const url = new URL(issueUrl("k: c", "short body", FILE, "0.121.0"));
    const body = url.searchParams.get("report")!;
    expect(body).toBe(`${attachLine(FILE)}\n\nshort body\n`);
    expect(body).toContain("`r1.public.json`");
    expect(body).not.toContain(TRUNCATION_NOTE);
  });

  it("caps a long body and marks the cut, keeping the attach request", () => {
    const long = "ü😀x".repeat(5000);
    const raw = issueUrl("k: c", long, FILE, "0.121.0");
    expect(raw.length).toBeLessThanOrEqual(ISSUE_URL_MAX);
    const body = new URL(raw).searchParams.get("report")!;
    expect(body.startsWith(`${attachLine(FILE)}\n\n`)).toBe(true);
    expect(body.endsWith(TRUNCATION_NOTE)).toBe(true);
    const kept = body.slice(
      attachLine(FILE).length + 2,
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
