<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!-- One CCU diagnostic report (ADR 0098), as the operator reads it: the
     diagnosis on top (summary, guided steps, who acts, evidence), then the
     probes' findings, the context, the timeline, and the calls and the log
     folded. The report shown is the full variant — the operator's own
     view; every action that lets text leave the page (copy, download,
     issue) takes the public variant, in which the daemon has replaced
     every identifier. The diagnosis texts are the catalogue's English as
     the report carries them: they are written for the issue. -->
<script lang="ts">
  import { api, friendlyError, type CCUReport } from "$lib/api/client";
  import { t } from "$lib/i18n";
  import { prefs } from "$lib/stores/preferences.svelte";
  import { toastStore } from "$lib/stores/toast.svelte";
  import { formatAbsoluteTime } from "$lib/relative-time";
  import Badge from "$lib/components/ui/Badge.svelte";
  import Button from "$lib/components/ui/Button.svelte";
  import Card from "$lib/components/ui/Card.svelte";
  import {
    durationText,
    enumLabel,
    findingVariant,
    issueBody,
    issueTitle,
    issueUrl,
    outcomeVariant,
    publicReportFile,
    saveText,
  } from "./ccu-report";

  let { report }: { report: CCUReport } = $props();

  // The public variant, fetched when a report is shown so a click copies
  // and opens without an await before it: a browser grants the clipboard
  // and a new tab only within the click's activation. A newer report wins.
  let publicMarkdown = $state<string | null>(null);
  let publicJSON = $state<string | null>(null);
  let publicError = $state<string | null>(null);
  let seq = 0;
  $effect(() => {
    const id = report.id;
    const mine = ++seq;
    publicMarkdown = null;
    publicJSON = null;
    publicError = null;
    Promise.all([api.getCCUReportMarkdown(id, "public"), api.getCCUReport(id, "public")]).then(
      ([md, json]) => {
        if (mine !== seq) return;
        publicMarkdown = md;
        publicJSON = JSON.stringify(json, null, 2);
      },
      (err: unknown) => {
        if (mine === seq) publicError = friendlyError(err, t);
      },
    );
  });

  const ready = $derived(publicMarkdown !== null && publicJSON !== null);
  const title = $derived(issueTitle(report));
  const when = (iso: string) => formatAbsoluteTime(iso, prefs.locale);

  function copy(text: string | null) {
    if (text === null) return;
    navigator.clipboard.writeText(text).then(
      () => toastStore.success(t("reports.copied")),
      () => toastStore.error(t("reports.copy_failed")),
    );
  }

  function download(text: string | null, ext: "md" | "json") {
    if (text === null) return;
    saveText(publicReportFile(report.id, ext), text, ext === "md" ? "text/markdown" : "application/json");
  }

  // The issue body asks for the public JSON report as an attachment, so
  // the click saves it too, after the tab is opened within the activation.
  function openIssue() {
    if (publicMarkdown === null || publicJSON === null) return;
    const file = publicReportFile(report.id, "json");
    window.open(issueUrl(title, issueBody(publicMarkdown, report, file), report.module.version), "_blank", "noopener,noreferrer");
    download(publicJSON, "json");
    toastStore.info(t("reports.attach_file", { file }));
  }
</script>

<div class="space-y-4" data-testid="ccu-report-view">
  <Card class="p-4">
    <div class="flex flex-wrap items-center gap-2">
      <h3 class="text-base font-semibold text-slate-900 dark:text-slate-100">{report.kind}</h3>
      <Badge variant={outcomeVariant(report.outcome)}>{enumLabel(t, "reports.outcome", report.outcome)}</Badge>
      <Badge variant="muted">{enumLabel(t, "reports.trigger", report.trigger)}</Badge>
      {#if report.compact}
        <Badge variant="muted" title={t("reports.compact_hint")}>{t("reports.compact")}</Badge>
      {/if}
    </div>
    <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
      {report.scope.central}{report.scope.interface_id ? ` · ${report.scope.interface_id}` : ""} ·
      {when(report.start)} – {when(report.end)}
    </p>

    <div class="mt-3 flex flex-wrap items-center gap-2" data-testid="ccu-report-actions">
      <Button size="sm" variant="outline" disabled={!ready} onclick={() => copy(publicMarkdown)}>
        {t("reports.copy_markdown")}
      </Button>
      <Button size="sm" variant="outline" disabled={!ready} onclick={() => copy(publicJSON)}>
        {t("reports.copy_json")}
      </Button>
      <Button size="sm" variant="outline" disabled={!ready} onclick={() => download(publicMarkdown, "md")}>
        {t("reports.download_markdown")}
      </Button>
      <Button size="sm" variant="outline" disabled={!ready} onclick={() => download(publicJSON, "json")}>
        {t("reports.download_json")}
      </Button>
      <Button
        size="sm"
        disabled={!ready}
        onclick={openIssue}
        title={t("reports.open_issue_hint")}
        data-testid="ccu-report-open-issue"
      >
        {t("reports.open_issue")}
      </Button>
      {#if publicError}
        <span class="text-xs text-red-600 dark:text-red-400">{publicError}</span>
      {/if}
    </div>
    <p class="mt-2 text-xs text-slate-500 dark:text-slate-400">{t("reports.public_hint")}</p>
  </Card>

  <Card class="p-4" data-testid="ccu-report-diagnosis">
    <h4 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{t("reports.section.diagnosis")}</h4>
    {#if report.diagnosis}
      {@const d = report.diagnosis}
      <div class="mt-2 flex flex-wrap items-center gap-2">
        <code class="text-xs text-slate-700 dark:text-slate-300">{d.code}</code>
        <Badge variant={d.severity === "warning" ? "warning" : "danger"}>{enumLabel(t, "reports.severity", d.severity)}</Badge>
        {#if d.likely}
          <Badge variant="warning" title={t("reports.likely_hint")}>{t("reports.likely")}</Badge>
        {/if}
      </div>
      <p class="mt-2 text-sm text-slate-800 dark:text-slate-200">{d.summary}</p>
      {#if d.steps.length > 0}
        <ol class="mt-3 list-decimal space-y-1 pl-5 text-sm text-slate-800 dark:text-slate-200">
          {#each d.steps as step (step.id)}
            <li>{step.text}</li>
          {/each}
        </ol>
      {/if}
      <dl class="kv-grid mt-3 text-sm">
        <dt class="text-slate-500 dark:text-slate-400">{t("reports.responsibility")}</dt>
        <dd class="text-slate-800 dark:text-slate-200">{enumLabel(t, "reports.responsibility", d.responsibility)}</dd>
      </dl>
      {#if d.evidence.length > 0}
        <h5 class="mt-3 text-xs font-semibold uppercase text-slate-500 dark:text-slate-400">{t("reports.evidence")}</h5>
        <ul class="mt-1 list-disc space-y-0.5 pl-5 text-sm text-slate-800 dark:text-slate-200">
          {#each d.evidence as e, i (i)}
            <li>{e}</li>
          {/each}
        </ul>
      {/if}
    {:else}
      <p class="mt-2 text-sm text-slate-500 dark:text-slate-400">{t("reports.no_diagnosis")}</p>
    {/if}
  </Card>

  <Card class="p-4" data-testid="ccu-report-findings">
    <h4 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{t("reports.section.findings")}</h4>
    {#if report.findings.length === 0}
      <p class="mt-2 text-sm text-slate-500 dark:text-slate-400">{t("reports.no_findings")}</p>
    {:else}
      <ul class="mt-2 space-y-2">
        {#each report.findings as f, i (i)}
          <li class="flex flex-wrap items-start gap-2 text-sm" data-testid="ccu-finding" data-result={f.result}>
            <Badge variant={findingVariant(f.result)}>{enumLabel(t, "reports.result", f.result)}</Badge>
            <span class="font-mono text-xs text-slate-800 dark:text-slate-200">{f.probe}</span>
            {#if f.detail}
              <span class="text-slate-600 dark:text-slate-400">{f.detail}</span>
            {/if}
          </li>
        {/each}
      </ul>
    {/if}
  </Card>

  <Card class="p-4">
    <h4 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{t("reports.section.context")}</h4>
    <dl class="kv-grid mt-2 text-sm">
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.system_type")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">{report.backend.system_type}</dd>
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.host")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">{report.backend.host}</dd>
      {#if report.backend.product}
        <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.product")}</dt>
        <dd class="text-slate-800 dark:text-slate-200">{report.backend.product}</dd>
      {/if}
      {#if report.backend.firmware}
        <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.firmware")}</dt>
        <dd class="text-slate-800 dark:text-slate-200">{report.backend.firmware}</dd>
      {/if}
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.interfaces")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">
        {report.backend.interfaces.map((i) => `${i.id} (${i.type}, ${i.transport}${i.tls ? ", TLS" : ""})`).join(", ") || "—"}
      </dd>
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.listeners")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">
        {report.topology.listeners
          .map((l) => `${l.protocol}${l.port ? `:${l.port}` : ""} ${l.bound ? t("reports.ctx.bound") : t("reports.ctx.unbound")}${l.error ? ` (${l.error})` : ""}`)
          .join(", ") || "—"}
      </dd>
      {#if report.topology.listeners.some((l) => l.refused?.length)}
        <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.refused")}</dt>
        <dd class="text-slate-800 dark:text-slate-200">
          {report.topology.listeners
            .flatMap((l) => (l.refused ?? []).map((p) => `${l.protocol}: ${p.peer || "?"} ×${p.count}`))
            .join(", ")}
        </dd>
      {/if}
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.advertised_host")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">
        {report.topology.advertised_host || "—"} ({report.topology.advertised_host_source})
      </dd>
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.deployment")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">{report.topology.deployment}</dd>
      <dt class="text-slate-500 dark:text-slate-400">{t("reports.ctx.module")}</dt>
      <dd class="text-slate-800 dark:text-slate-200">
        {report.module.version} ({report.module.go_version}, {report.module.os}/{report.module.arch})
      </dd>
    </dl>
  </Card>

  <Card class="p-4">
    <h4 class="text-sm font-semibold text-slate-900 dark:text-slate-100">{t("reports.section.timeline")}</h4>
    {#if report.steps.length === 0}
      <p class="mt-2 text-sm text-slate-500 dark:text-slate-400">{t("reports.no_steps")}</p>
    {:else}
      <ol class="mt-2 space-y-1 text-sm">
        {#each report.steps as s (s.number)}
          <li class="flex flex-wrap items-center gap-2">
            <span class="tabular-nums text-slate-500 dark:text-slate-400">{s.number}.</span>
            <span class="text-slate-800 dark:text-slate-200">{s.name}</span>
            <Badge variant={s.result === "ok" ? "success" : "danger"}>{enumLabel(t, "reports.step", s.result)}</Badge>
            <span class="tabular-nums text-xs text-slate-500 dark:text-slate-400">{durationText(s.duration_ms)}</span>
            {#if s.error}
              <span class="text-xs text-red-600 dark:text-red-400">{s.error}</span>
            {/if}
          </li>
        {/each}
      </ol>
    {/if}
  </Card>

  <Card class="p-4">
    <details>
      <summary class="cursor-pointer text-sm font-semibold text-slate-900 dark:text-slate-100">
        {t("reports.section.calls", { count: report.calls.length })}
      </summary>
      <ul class="mt-2 space-y-0.5 font-mono text-xs text-slate-700 dark:text-slate-300">
        {#each report.calls as c, i (i)}
          <li>
            {c.at} {c.method}{c.interface ? ` [${c.interface}]` : ""} {c.outcome} {durationText(c.duration_ms)}{c.fault_code !== undefined ? ` fault=${c.fault_code}` : ""}{c.error ? ` ${c.error}` : ""}
          </li>
        {/each}
      </ul>
    </details>
  </Card>

  <Card class="p-4">
    <details>
      <summary class="cursor-pointer text-sm font-semibold text-slate-900 dark:text-slate-100">
        {t("reports.section.log", { count: report.log.length })}
      </summary>
      <ul class="mt-2 space-y-0.5 font-mono text-xs text-slate-700 dark:text-slate-300">
        {#each report.log as l, i (i)}
          <li>{l.at} {l.level} {l.message}</li>
        {/each}
      </ul>
    </details>
    {#if report.truncated && report.truncated.length > 0}
      <p class="mt-2 text-xs text-amber-700 dark:text-amber-400">
        {t("reports.truncated", { sections: report.truncated.map((x) => `${x.section} (${x.dropped})`).join(", ") })}
      </p>
    {/if}
  </Card>
</div>
