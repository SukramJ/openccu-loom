import { describe, it, expect } from "vitest";
import { ISSUE_URL_MAX, TRUNCATION_NOTE, attachLine, enumLabel, findingVariant, issueTitle, issueUrl } from "./ccu-report";

const FILE = "r1.public.json";

describe("ccu-report", () => {
  it("titles an issue by kind and code only", () => {
    expect(issueTitle({ kind: "ccu-reachability", diagnosis: undefined })).toBe("ccu-reachability");
  });

  it("keeps a short body whole, under the request to attach the JSON report", () => {
    const url = new URL(issueUrl("k: c", "short body", FILE));
    const body = url.searchParams.get("body")!;
    expect(body).toBe(`${attachLine(FILE)}\n\nshort body\n`);
    expect(body).toContain("`r1.public.json`");
    expect(body).not.toContain(TRUNCATION_NOTE);
  });

  it("caps a long body and marks the cut, keeping the attach request", () => {
    const long = "ü😀x".repeat(5000);
    const raw = issueUrl("k: c", long, FILE);
    expect(raw.length).toBeLessThanOrEqual(ISSUE_URL_MAX);
    const body = new URL(raw).searchParams.get("body")!;
    expect(body.startsWith(`${attachLine(FILE)}\n\n`)).toBe(true);
    expect(body.endsWith(TRUNCATION_NOTE)).toBe(true);
    const kept = body.slice(attachLine(FILE).length + 2, -TRUNCATION_NOTE.length);
    expect(kept.length).toBeGreaterThan(0);
    expect(long.startsWith(kept)).toBe(true);
    expect(body.split("Attach the downloaded").length).toBe(2);
  });

  it("never renders a probe that did not run as a pass", () => {
    expect(findingVariant("probe-not-run")).not.toBe(findingVariant("pass"));
  });

  it("shows an enum value the catalogue lacks as written", () => {
    expect(enumLabel((k) => k, "reports.outcome", "running")).toBe("running");
    expect(enumLabel(() => "Failed", "reports.outcome", "failed")).toBe("Failed");
  });
});
