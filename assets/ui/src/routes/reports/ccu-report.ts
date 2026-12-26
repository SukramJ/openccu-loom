// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// The CCU diagnostic reports (ADR 0098): the issue title, the issue URL and
// the file a report is saved as. Everything that leaves the page for a
// public tracker is the public variant, in which the daemon has replaced
// every identifier by a token. Title and text follow the one issue schema
// of every diagnostic report, built by go-fabric-ui's issue builders, so an
// issue from a CCU report reads as one from a Matter report does.
import { attachLine, issueTextOf, issueTitleOf } from "@thingfabric/fabric-ui/issue";
import type { CCUReport, CCUReportHead } from "$lib/api/client";

export { attachLine };

/** Where an operator files a report. */
export const ISSUE_NEW_URL =
  "https://github.com/SukramJ/openccu-loom/issues/new";

/**
 * The issue form a report opens, with the text in its `report` field
 * (`.github/ISSUE_TEMPLATE/bug_report.yml`). The repository's issue guard
 * closes an issue composed outside the form; a generated report in that
 * field, recognised by its schema marker, stands in for the raw uploads,
 * while the reporter still ticks the checklist and describes what they saw.
 */
export const ISSUE_FORM = "bug_report.yml";

/**
 * The longest issue URL the page opens. Browsers and GitHub cut longer
 * URLs, so a body that does not fit is shortened and marked instead.
 */
export const ISSUE_URL_MAX = 7000;

/** The file the public JSON report is saved as, and the issue asks to attach. */
export function publicReportFile(id: string, ext: "md" | "json"): string {
  return `${id}.public.${ext}`;
}

/**
 * Appended to a shortened issue body; it is part of the issue, so English.
 * The attach line near the top already asks for the file, which carries the
 * whole report, so the marker does not ask again.
 */
export const TRUNCATION_NOTE =
  "\n\n_The report was shortened to fit the issue link; the attached file carries all of it._\n";

/**
 * The issue's title, from the public variant only, so nothing in it
 * identifies the installation: the shared schema's head (kind, and the
 * diagnosis code or the outcome when there is none), then the context — the
 * system type with the interface type of the report's scope, and the device
 * model of a command report —, the first failed step, the start date and
 * the report id; the daemon version last, as the Matter issue title carries
 * it. Equal problems read alike, and two reporters' issues still differ.
 * The scope's interface is matched by its token: the public variant
 * replaces the scope's and the backend's interface ids with one redactor,
 * so equal ids give equal tokens.
 */
export function issueTitle(
  r: Pick<
    CCUReport,
    | "id"
    | "kind"
    | "diagnosis"
    | "outcome"
    | "scope"
    | "backend"
    | "target"
    | "steps"
    | "start"
    | "module"
  >,
): string {
  const iface = r.scope.interface_id
    ? r.backend.interfaces.find((it) => it.id === r.scope.interface_id)?.type
    : undefined;
  const title = issueTitleOf({
    kind: r.kind,
    code: r.diagnosis?.code,
    outcome: r.outcome,
    context: [
      iface ? `${r.backend.system_type}/${iface}` : r.backend.system_type,
      r.target?.model,
    ],
    failedStep: r.steps.find((s) => s.result === "fail")?.name,
    start: r.start,
    id: r.id,
  });
  return `${title} · loom ${r.module.version}`;
}

/**
 * The issue text: the shared schema's head (the report's schema marker,
 * kind, code and id), the request to attach the public JSON report by its
 * file name, then the public Markdown.
 */
export function issueBody(
  markdown: string,
  r: Pick<CCUReport, "schema" | "id" | "kind" | "diagnosis">,
  file: string,
): string {
  return issueTextOf(
    markdown,
    { schema: r.schema, kind: r.kind, code: r.diagnosis?.code, id: r.id },
    file,
  );
}

/**
 * The prefilled new-issue URL: the issue form (ISSUE_FORM) with the title,
 * the daemon version in the form's version field, and the issue text
 * (issueBody) in its report field. The head and the attach line come first
 * so a cut never reaches them; a text that does not fit is cut at a
 * code-point boundary and marked until the URL fits ISSUE_URL_MAX.
 */
export function issueUrl(title: string, body: string, version: string): string {
  const base =
    `${ISSUE_NEW_URL}?template=${ISSUE_FORM}` +
    `&title=${encodeURIComponent(title)}` +
    `&version=${encodeURIComponent(version)}&report=`;
  const whole = base + encodeURIComponent(body);
  if (whole.length <= ISSUE_URL_MAX) return whole;
  // Code points, not UTF-16 units: a cut through a surrogate pair would
  // make encodeURIComponent throw.
  const points = Array.from(body);
  const fits = (n: number) =>
    (base + encodeURIComponent(points.slice(0, n).join("") + TRUNCATION_NOTE))
      .length <= ISSUE_URL_MAX;
  let lo = 0;
  let hi = points.length;
  while (lo < hi) {
    const mid = Math.ceil((lo + hi) / 2);
    if (fits(mid)) lo = mid;
    else hi = mid - 1;
  }
  return (
    base + encodeURIComponent(points.slice(0, lo).join("") + TRUNCATION_NOTE)
  );
}

/** The badge variant of a report outcome. */
export function outcomeVariant(
  outcome: CCUReportHead["outcome"],
): "success" | "danger" | "warning" | "muted" {
  if (outcome === "succeeded" || outcome === "recovered") return "success";
  if (outcome === "failed") return "danger";
  return "muted";
}

/**
 * The badge variant of a probe's result. A probe that did not run is a
 * warning, never a pass: it proves nothing about the cause.
 */
export function findingVariant(
  result: CCUReport["findings"][number]["result"],
): "success" | "danger" | "warning" {
  if (result === "pass") return "success";
  if (result === "fail") return "danger";
  return "warning";
}

/** A duration, compact: ms below a second, else seconds with one decimal. */
export function durationText(ms: number): string {
  return ms < 1000 ? `${ms} ms` : `${(ms / 1000).toFixed(1)} s`;
}

/** Saves text through the browser's download. */
export function saveText(filename: string, text: string, type: string): void {
  const blob = new Blob([text], { type });
  const href = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = href;
  a.download = filename;
  a.rel = "noopener";
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(href), 0);
}

/**
 * The label of an enum value under a catalogue prefix; a value the
 * catalogue does not name (one a later daemon or go-fabric adds) shows as
 * written rather than as its key.
 */
export function enumLabel(
  t: (key: string) => string,
  prefix: string,
  value: string,
): string {
  const key = `${prefix}.${value}`;
  const s = t(key);
  return s === key ? value : s;
}
