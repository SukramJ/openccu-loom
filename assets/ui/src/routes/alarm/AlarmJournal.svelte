<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { api, friendlyError } from "$lib/api/client";
  import { alarmPanelStore } from "$lib/stores/alarmPanel.svelte";
  import { prefs } from "$lib/stores/preferences.svelte";
  import { t } from "$lib/i18n";
  import type { AlarmJournalClass, AlarmJournalEntry } from "$lib/api/types";

  import Card from "$lib/components/ui/Card.svelte";
  import DataTable from "$lib/components/ui/DataTable.svelte";
  import type { DataColumn } from "$lib/components/ui/data-table";
  import Badge from "$lib/components/ui/Badge.svelte";
  import Button from "$lib/components/ui/Button.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import Select from "$lib/components/ui/Select.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import EmptyState from "$lib/components/ui/EmptyState.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";

  // Journal & health, table half (notes/concepts/alarm-concept.md §12.5). The base
  // table is an authoritative server-side query — zone/class/time-range
  // filters all apply there, so results are correct beyond whatever the
  // shared live buffer happens to hold. New entries then live-prepend from
  // alarmPanelStore.journal (see that store's doc comment: "the Journal
  // view re-fetches for the full, filterable history") so an arm/disarm/
  // trigger/silence shows up immediately without a poll. CSV export is a
  // client-side Blob of the currently loaded rows — there is no dedicated
  // journal-download REST endpoint (unlike the audit log's).

  const store = alarmPanelStore;

  const CLASS_ORDER: AlarmJournalClass[] = [
    "arm",
    "disarm",
    "trigger",
    "silence",
    "bypass",
    "fault",
    "test",
    "config",
    "maintenance",
  ];

  const CLASS_VARIANT: Record<
    AlarmJournalClass,
    "default" | "success" | "warning" | "danger" | "muted"
  > = {
    arm: "success",
    disarm: "muted",
    trigger: "danger",
    silence: "warning",
    bypass: "warning",
    fault: "danger",
    test: "default",
    config: "default",
    maintenance: "muted",
  };

  // The `event` token is an open vocabulary: the contract documents it as a
  // stable machine token and the engine gains new ones with every feature,
  // so a plain t() would render the dotted key for anything not yet in the
  // catalogue — strictly worse than the token itself. Fall back to the raw
  // token instead, which stays legible while the catalogue catches up.
  function eventLabel(event: string): string {
    const key = `alarm.journal_event.${event}`;
    const label = t(key);
    return label === key ? event : label;
  }

  let zoneFilter = $state("");
  let classFilter = $state<AlarmJournalClass | "">("");
  let fromLocal = $state("");
  let toLocal = $state("");

  let entries = $state<AlarmJournalEntry[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  // Highest journal id already reflected in `entries`. WS-delivered heads
  // above this are spliced in live instead of triggering a refetch.
  let watermark = $state(0);

  // datetime-local has no timezone; interpret it as local time and emit
  // an RFC3339 instant, mirroring AuditLog.svelte's toRFC3339.
  function toRFC3339(local: string): string | undefined {
    if (!local) return undefined;
    const d = new Date(local);
    return Number.isNaN(d.getTime()) ? undefined : d.toISOString();
  }

  // Monotonic generation guarding the filtered query. Every filter change
  // starts another request, and a broad one can answer after a narrow one
  // started later — without this the table would paint rows the filter
  // controls no longer describe.
  let loadGeneration = 0;

  async function load() {
    const generation = ++loadGeneration;
    loading = true;
    error = null;
    try {
      const rows = await api.listAlarmJournal({
        zone: zoneFilter || undefined,
        class: classFilter || undefined,
        from: toRFC3339(fromLocal),
        to: toRFC3339(toLocal),
        limit: 200,
      });
      if (generation !== loadGeneration) return;
      entries = rows;
      watermark = entries.reduce((m, e) => Math.max(m, e.id), 0);
    } catch (err) {
      if (generation !== loadGeneration) return;
      error = friendlyError(err, t);
    } finally {
      if (generation === loadGeneration) loading = false;
    }
  }
  onMount(load);

  // Reload whenever a filter changes; the initial run is already covered
  // by onMount(load), so the first pass through this effect is skipped.
  let firstRun = true;
  $effect(() => {
    void [zoneFilter, classFilter, fromLocal, toLocal];
    if (firstRun) {
      firstRun = false;
      return;
    }
    void load();
  });

  function matchesFilters(e: AlarmJournalEntry): boolean {
    if (zoneFilter && e.zone_id !== zoneFilter) return false;
    if (classFilter && e.class !== classFilter) return false;
    const whenMs = new Date(e.when).getTime();
    if (fromLocal) {
      const fromMs = new Date(fromLocal).getTime();
      if (!Number.isNaN(fromMs) && whenMs < fromMs) return false;
    }
    if (toLocal) {
      const toMs = new Date(toLocal).getTime();
      if (!Number.isNaN(toMs) && whenMs > toMs) return false;
    }
    return true;
  }

  // Live prepend: whenever the shared buffer's head advances past the
  // table's watermark, splice the new, filter-matching entries in at the
  // top. The buffer carries no per-filter awareness, so filtering happens
  // here.
  $effect(() => {
    const head = store.journal;
    if (head.length === 0) return;
    const fresh = head.filter((e) => e.id > watermark);
    if (fresh.length === 0) return;
    watermark = Math.max(watermark, ...fresh.map((e) => e.id));
    const matching = fresh.filter(matchesFilters);
    if (matching.length > 0) entries = [...matching, ...entries];
  });

  const columns: DataColumn<AlarmJournalEntry>[] = $derived([
    {
      key: "when",
      label: t("alarm.journal.col.when"),
      sortable: true,
      // Sort on the raw instant, not on the locale-formatted text: a German
      // "08.09.2026, 14:03" sorts by day-of-month as a string.
      get: (e) => e.when,
      cellClass: "whitespace-nowrap tabular-nums text-[var(--ha-secondary-text-color)]",
    },
    { key: "zone", label: t("alarm.journal.col.zone"), sortable: true, title: true, get: (e) => zoneName(e.zone_id) },
    { key: "class", label: t("alarm.journal.col.class"), sortable: true, get: (e) => t(`alarm.journal_class.${e.class}`) },
    { key: "event", label: t("alarm.journal.col.event"), sortable: true, get: (e) => eventLabel(e.event), cellClass: "text-xs" },
    { key: "actor", label: t("alarm.journal.col.actor"), sortable: true, get: (e) => e.actor || "—" },
    {
      key: "source",
      label: t("alarm.journal.col.source"),
      sortable: true,
      get: (e) => e.source ?? "—",
      cellClass: "text-xs text-[var(--ha-secondary-text-color)]",
    },
  ]);

  function zoneName(id: string): string {
    return store.zonesConfig.find((a) => a.id === id)?.name ?? id;
  }

  function fmtTime(iso: string): string {
    try {
      return new Date(iso).toLocaleString(
        prefs.locale === "de" ? "de-DE" : "en-US",
      );
    } catch {
      return iso;
    }
  }

  function csvField(v: string): string {
    return /[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
  }

  // Client-side export of the currently loaded/filtered rows — the
  // journal has no server-side CSV endpoint, so the table itself is the
  // source of truth for what gets downloaded.
  function exportCsv() {
    const header = [
      t("alarm.journal.col.when"),
      t("alarm.journal.col.zone"),
      t("alarm.journal.col.class"),
      t("alarm.journal.col.event"),
      t("alarm.journal.col.actor"),
      t("alarm.journal.col.source"),
    ];
    const rows = entries.map((e) => [
      fmtTime(e.when),
      zoneName(e.zone_id),
      t(`alarm.journal_class.${e.class}`),
      eventLabel(e.event),
      e.actor ?? "",
      e.source ?? "",
    ]);
    const csv = [header, ...rows]
      .map((r) => r.map(csvField).join(","))
      .join("\r\n");
    const blob = new Blob([csv], { type: "text/csv;charset=utf-8;" });
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `alarm-journal-${new Date().toISOString().slice(0, 10)}.csv`;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  }
</script>

{#snippet journalCell(e: AlarmJournalEntry, col: DataColumn<AlarmJournalEntry>)}
  {#if col.key === "when"}
    {fmtTime(e.when)}
  {:else if col.key === "zone"}
    {zoneName(e.zone_id)}
  {:else if col.key === "class"}
    <Badge variant={CLASS_VARIANT[e.class]}>{t(`alarm.journal_class.${e.class}`)}</Badge>
  {:else if col.key === "event"}
    <span title={e.event}>{eventLabel(e.event)}</span>
  {:else if col.key === "actor"}
    {e.actor || "—"}
  {:else if col.key === "source"}
    {e.source ?? "—"}
  {/if}
{/snippet}

<div>
  <div class="mb-4 flex flex-wrap items-end gap-3">
    <div class="flex flex-col gap-1.5">
      <span class="text-xs font-medium text-[var(--ha-secondary-text-color)]">
        {t("alarm.journal.filter.zone")}
      </span>
      <Select
        class="w-40"
        bind:value={zoneFilter}
        options={[
          { value: "", label: t("alarm.journal.filter.all") },
          ...store.zonesConfig.map((a) => ({ value: a.id, label: a.name })),
        ]}
      />
    </div>

    <div class="flex flex-col gap-1.5">
      <span class="text-xs font-medium text-[var(--ha-secondary-text-color)]">
        {t("alarm.journal.filter.class")}
      </span>
      <Select
        class="w-40"
        value={classFilter}
        onValueChange={(v) => (classFilter = v as typeof classFilter)}
        options={[
          { value: "", label: t("alarm.journal.filter.all") },
          ...CLASS_ORDER.map((c) => ({
            value: c,
            label: t(`alarm.journal_class.${c}`),
          })),
        ]}
      />
    </div>

    <div class="flex flex-col gap-1.5">
      <span class="text-xs font-medium text-[var(--ha-secondary-text-color)]">
        {t("alarm.journal.filter.from")}
      </span>
      <input
        type="datetime-local"
        bind:value={fromLocal}
        class="h-10 rounded-md border border-[var(--ha-divider-color)] bg-[var(--ha-card-background-color)] px-2 text-sm text-[var(--ha-primary-text-color)] shadow-sm focus-visible:border-[var(--ha-primary-color)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--ha-primary-color)]"
      />
    </div>

    <div class="flex flex-col gap-1.5">
      <span class="text-xs font-medium text-[var(--ha-secondary-text-color)]">
        {t("alarm.journal.filter.to")}
      </span>
      <input
        type="datetime-local"
        bind:value={toLocal}
        class="h-10 rounded-md border border-[var(--ha-divider-color)] bg-[var(--ha-card-background-color)] px-2 text-sm text-[var(--ha-primary-text-color)] shadow-sm focus-visible:border-[var(--ha-primary-color)] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--ha-primary-color)]"
      />
    </div>

    <Button
      variant="outline"
      size="sm"
      class="ml-auto"
      onclick={exportCsv}
      disabled={entries.length === 0}
    >
      <Icon name="mdi:download" size={16} />
      {t("alarm.journal.export_csv")}
    </Button>
  </div>

  {#if error}
    <ErrorState message={error} onRetry={load} class="mb-4" />
  {/if}

  {#if loading}
    <LoadingState />
  {:else if entries.length === 0}
    <EmptyState icon="mdi:history" message={t("alarm.journal.empty")} />
  {:else}
    <Card class="p-4">
      <DataTable
        rows={entries}
        {columns}
        rowKey={(e) => String(e.id)}
        cell={journalCell}
        persistKey="alarm-journal"
        initialSort={{ key: "when", asc: false }}
        emptyMessage={t("alarm.journal.empty")}
      />
    </Card>
  {/if}
</div>
