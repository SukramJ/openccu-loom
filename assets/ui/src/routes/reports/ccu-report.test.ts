import { describe, it, expect } from "vitest";
import { ISSUE_URL_MAX, TRUNCATION_NOTE, enumLabel, findingVariant, issueTitle, issueUrl } from "./ccu-report";

describe("ccu-report", () => {
  it("titles an issue by kind and code only", () => {
    expect(issueTitle({ kind: "ccu-reachability", diagnosis: undefined })).toBe("ccu-reachability");
  });

  it("keeps a short body whole", () => {
    const url = new URL(issueUrl("k: c", "short body"));
    expect(url.searchParams.get("body")).toBe("short body");
  });

  it("caps a long body and marks the cut", () => {
    const long = "ü😀x".repeat(5000);
    const raw = issueUrl("k: c", long);
    expect(raw.length).toBeLessThanOrEqual(ISSUE_URL_MAX);
    const body = new URL(raw).searchParams.get("body")!;
    expect(body.endsWith(TRUNCATION_NOTE)).toBe(true);
    expect(long.startsWith(body.slice(0, -TRUNCATION_NOTE.length))).toBe(true);
  });

  it("never renders a probe that did not run as a pass", () => {
    expect(findingVariant("probe-not-run")).not.toBe(findingVariant("pass"));
  });

  it("shows an enum value the catalogue lacks as written", () => {
    expect(enumLabel((k) => k, "reports.outcome", "running")).toBe("running");
    expect(enumLabel(() => "Failed", "reports.outcome", "failed")).toBe("Failed");
  });
});
