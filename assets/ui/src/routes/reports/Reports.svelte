<!-- The diagnostic reports of both report families, each read from its own
     source: the CCU reports the daemon keeps (GET /diagnostic-reports, ADR
     0098) and, while the Matter bridge is enabled, the Matter node's
     reports (GET /node/diagnostic-reports through the fabric-ui client).
     A CCU report opens below its list; a Matter report opens on the Matter
     area's diagnostics tab, which owns that family's report view. -->
<script lang="ts">
  import { onMount, untrack } from "svelte";
  import { ApiError as FabricApiError, type DiagnosticReportSummary } from "@thingfabric/fabric-ui";
  import { api, friendlyError, type CCUReport, type CCUReportHead } from "$lib/api/client";
  import type { SystemCCUEntry } from "$lib/api/types";
  import { t } from "$lib/i18n";
  import { prefs } from "$lib/stores/preferences.svelte";
  import { toastStore } from "$lib/stores/toast.svelte";
  import { fabricUI, matterRoutes } from "$lib/stores/fabric-node.svelte";
  import { formatAbsoluteTime } from "$lib/relative-time";
  import PageShell from "$lib/components/ui/PageShell.svelte";
  import PageHeader from "$lib/components/ui/PageHeader.svelte";
  import Card from "$lib/components/ui/Card.svelte";
  import DataTable from "$lib/components/ui/DataTable.svelte";
  import type { DataColumn } from "$lib/components/ui/data-table";
  import Badge from "$lib/components/ui/Badge.svelte";
  import Button from "$lib/components/ui/Button.svelte";
  import Select from "$lib/components/ui/Select.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";
  import EmptyState from "$lib/components/ui/EmptyState.svelte";
  import CCUReportView from "./CCUReportView.svelte";
  import { enumLabel, outcomeVariant } from "./ccu-report";

  // The report a deep link (#/reports/<id>) names; it opens below the
  // list through the same path a row click takes.
  let { report }: { report?: string } = $props();

  const when = (iso: string) => formatAbsoluteTime(iso, prefs.locale);

  // --- CCU reports ---------------------------------------------------
  let heads = $state<CCUReportHead[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let centrals = $state<SystemCCUEntry[]>([]);
  let cutCentral = $state("");
  let cutting = $state(false);

  let selected = $state<CCUReport | null>(null);
  let selectedId = $state<string | null>(null);
  let opening = $state(false);
  let openSeq = 0;

  async function load(quiet = false) {
    if (!quiet) loading = true;
    error = null;
    try {
      heads = await api.listCCUReports();
    } catch (err) {
      error = friendlyError(err, t);
    } finally {
      loading = false;
    }
  }

  async function loadCentrals() {
    try {
      centrals = await api.getSystemCCUs();
      if (!cutCentral && centrals.length > 0) cutCentral = centrals[0].name;
    } catch (err) {
      toastStore.error(friendlyError(err, t));
    }
  }

  async function open(id: string) {
    const mine = ++openSeq;
    selectedId = id;
    opening = true;
    try {
      const r = await api.getCCUReport(id, "full");
      if (mine === openSeq) selected = r;
    } catch (err) {
      if (mine === openSeq) toastStore.error(friendlyError(err, t));
    } finally {
      if (mine === openSeq) opening = false;
    }
  }

  async function cut() {
    if (!cutCentral) return;
    cutting = true;
    try {
      const r = await api.cutCCUReport({ central: cutCentral });
      toastStore.success(t("reports.cut_done"));
      openSeq++;
      selected = r;
      selectedId = r.id;
      opening = false;
      await load(true);
    } catch (err) {
      toastStore.error(friendlyError(err, t));
    } finally {
      cutting = false;
    }
  }

  const ccuColumns = $derived<DataColumn<CCUReportHead>[]>([
    { key: "start", label: t("reports.col.start"), sortable: true, get: (r) => r.start },
    { key: "central", label: t("reports.col.central"), sortable: true, get: (r) => r.scope.central, filter: "text" },
    { key: "kind", label: t("reports.col.kind"), sortable: true, get: (r) => r.kind, title: true, filter: "text" },
    { key: "trigger", label: t("reports.col.trigger"), get: (r) => r.trigger },
    { key: "outcome", label: t("reports.col.outcome"), sortable: true, get: (r) => r.outcome },
    { key: "code", label: t("reports.col.code"), get: (r) => r.code ?? "", filter: "text" },
  ]);

  // --- Matter reports ------------------------------------------------
  const matterEnabled = $derived(fabricUI.node.status?.enabled === true);
  let matter = $state<DiagnosticReportSummary[]>([]);
  let matterLoading = $state(false);
  let matterError = $state<string | null>(null);
  let matterNotServed = $state(false);
  // A bridge whose node did not start is pending, with go-fabric's
  // diagnosis as the reason; the node's report routes answer 503 then.
  let matterPending = $state<string | null>(null);
  let matterLoaded = false;

  async function loadMatter() {
    matterLoading = true;
    matterError = null;
    try {
      const l = await fabricUI.client.diagnosticReports({});
      matter = l.reports ?? [];
      matterNotServed = false;
      matterPending = null;
    } catch (err) {
      const status = fabricUI.node.status;
      if (err instanceof FabricApiError && err.status === 501) matterNotServed = true;
      else if (err instanceof FabricApiError && err.status === 503 && status?.state === "pending")
        matterPending = status.pending_reason ?? t("reports.matter.pending");
      else matterError = friendlyError(err, t);
    } finally {
      matterLoading = false;
    }
  }

  // The bridge's status arrives on its own (the sidebar loads it); the
  // Matter list is read once it says the bridge is enabled.
  $effect(() => {
    if (matterEnabled && !matterLoaded) {
      matterLoaded = true;
      void loadMatter();
    }
  });

  const matterColumns = $derived<DataColumn<DiagnosticReportSummary>[]>([
    { key: "start", label: t("reports.col.start"), sortable: true, get: (r) => r.start },
    { key: "kind", label: t("reports.col.kind"), sortable: true, get: (r) => r.kind, title: true },
    { key: "outcome", label: t("reports.col.outcome"), sortable: true, get: (r) => r.outcome },
    { key: "code", label: t("reports.col.code"), get: (r) => r.code ?? "" },
  ]);

  onMount(() => {
    void load();
    void loadCentrals();
  });

  // Runs only when the link changes: a row clicked afterwards moves the
  // selection without the link pulling it back.
  $effect(() => {
    const id = report;
    if (id) untrack(() => { if (id !== selectedId) void open(id); });
  });
</script>

<PageShell>
  <PageHeader title={t("reports.title")} subtitle={t("reports.subtitle")} />

  <section class="mt-4 space-y-4" aria-labelledby="reports-ccu-heading">
    <Card class="p-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <h2 id="reports-ccu-heading" class="text-base font-semibold text-slate-900 dark:text-slate-100">
          {t("reports.ccu.heading")}
        </h2>
        <div class="flex flex-wrap items-center gap-2">
          {#if centrals.length > 1}
            <Select
              options={centrals.map((c) => ({ value: c.name, label: c.name }))}
              value={cutCentral}
              onValueChange={(v) => (cutCentral = v)}
              ariaLabel={t("reports.cut_central")}
            />
          {/if}
          <Button size="sm" disabled={!cutCentral || cutting} onclick={() => void cut()} data-testid="reports-cut">
            {centrals.length === 1 ? t("reports.cut_for", { central: cutCentral }) : t("reports.cut")}
          </Button>
        </div>
      </div>
      <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{t("reports.ccu.hint")}</p>

      <div class="mt-3">
        {#if loading}
          <LoadingState message={t("common.loading")} />
        {:else if error}
          <ErrorState message={error} onRetry={() => void load()} />
        {:else}
          <DataTable
            rows={heads}
            columns={ccuColumns}
            rowKey={(r) => r.id}
            columnFilters
            initialSort={{ key: "start", asc: false }}
            emptyMessage={t("reports.ccu.empty")}
            emptyDescription={t("reports.ccu.empty_hint")}
            onRowClick={(r) => void open(r.id)}
            selectedKey={selectedId}
          >
            {#snippet cell(r, col)}
              {#if col.key === "start"}
                <span class="tabular-nums">{when(r.start)}</span>
              {:else if col.key === "central"}
                {r.scope.central}{r.scope.interface_id ? ` · ${r.scope.interface_id}` : ""}
              {:else if col.key === "kind"}
                <span class="flex flex-wrap items-center gap-1">
                  {r.kind}
                  {#if r.pinned}
                    <Badge variant="warning" title={t("reports.pinned_hint")}>{t("reports.pinned")}</Badge>
                  {/if}
                </span>
              {:else if col.key === "trigger"}
                {enumLabel(t, "reports.trigger", r.trigger)}
              {:else if col.key === "outcome"}
                <Badge variant={outcomeVariant(r.outcome)}>{enumLabel(t, "reports.outcome", r.outcome)}</Badge>
              {:else if col.key === "code"}
                <code class="text-xs">{r.code ?? "—"}</code>
              {/if}
            {/snippet}
          </DataTable>
        {/if}
      </div>
    </Card>

    {#if opening && !selected}
      <LoadingState message={t("common.loading")} />
    {:else if selected}
      <CCUReportView report={selected} />
    {/if}
  </section>

  {#if matterEnabled}
    <section class="mt-6" aria-labelledby="reports-matter-heading" data-testid="reports-matter">
      <Card class="p-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <h2 id="reports-matter-heading" class="text-base font-semibold text-slate-900 dark:text-slate-100">
            {t("reports.matter.heading")}
          </h2>
          <a
            href={matterRoutes.diagnostics}
            class="text-sm font-medium text-brand-600 hover:underline dark:text-brand-400"
          >
            {t("reports.matter.open")}
          </a>
        </div>
        <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">{t("reports.matter.hint")}</p>
        <div class="mt-3">
          {#if matterLoading}
            <LoadingState message={t("common.loading")} />
          {:else if matterError}
            <ErrorState message={matterError} onRetry={() => void loadMatter()} />
          {:else if matterNotServed}
            <EmptyState message={t("reports.matter.not_served")} />
          {:else if matterPending}
            <EmptyState message={matterPending} />
          {:else}
            <DataTable
              rows={matter}
              columns={matterColumns}
              rowKey={(r) => r.id}
              initialSort={{ key: "start", asc: false }}
              emptyMessage={t("reports.matter.empty")}
              onRowClick={() => (window.location.hash = matterRoutes.diagnostics)}
            >
              {#snippet cell(r, col)}
                {#if col.key === "start"}
                  <span class="tabular-nums">{when(r.start)}</span>
                {:else if col.key === "kind"}
                  {r.kind}
                {:else if col.key === "outcome"}
                  <Badge variant={r.outcome === "succeeded" ? "success" : r.outcome === "failed" ? "danger" : "muted"}>
                    {enumLabel(t, "reports.outcome", r.outcome)}
                  </Badge>
                {:else if col.key === "code"}
                  <code class="text-xs">{r.code ?? "—"}</code>
                {/if}
              {/snippet}
            </DataTable>
          {/if}
        </div>
      </Card>
    </section>
  {/if}
</PageShell>
