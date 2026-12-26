<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  Features (#/features). What the selected central can do, how each
  feature's data arrives, and what another system variant would add:

    - GET /api/v1/system/ccu (via centralStore) — the central's own state
      per feature key, with the delivery, the poll interval and, for a
      missing feature, the unlock hints from its own catalog cell; kept
      live by the `central.features_changed` push.
    - GET /api/v1/system/feature-catalog — the shipped catalog: every
      variant's support cell on the path through this daemon, which fills
      the comparison columns.

  The central's own variant column is highlighted, so the operator reads
  the row across: "mine", then what the others offer.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { api } from "$lib/api/client";
  import type { CentralFeatureState, FeatureCatalog, FeatureCatalogEntry } from "$lib/api/types";
  import type { DataColumn } from "$lib/components/ui/data-table";
  import { centralStore } from "$lib/stores/centrals.svelte";
  import {
    catalogText,
    featureDelivery,
    featureName,
    featureReason,
    featureUnlock,
  } from "$lib/features";
  import Badge from "$lib/components/ui/Badge.svelte";
  import Card from "$lib/components/ui/Card.svelte";
  import DataTable from "$lib/components/ui/DataTable.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import PageHeader from "$lib/components/ui/PageHeader.svelte";
  import PageShell from "$lib/components/ui/PageShell.svelte";
  import Select from "$lib/components/ui/Select.svelte";
  import { t } from "$lib/i18n";

  // The access path whose cells this page compares: a system reached
  // through this daemon.
  const PATH = "loom";

  let catalog = $state<FeatureCatalog | null>(null);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let selected = $state("");

  async function load() {
    loading = true;
    error = null;
    try {
      const [cat] = await Promise.all([api.getFeatureCatalog(), centralStore.refresh()]);
      catalog = cat;
      if (centralStore.error) error = centralStore.error;
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    centralStore.ensureStream();
    void load();
  });

  const centrals = $derived(centralStore.items);
  const central = $derived(centrals.find((c) => c.name === selected) ?? centrals[0]);
  const ownVariant = $derived(central?.variant ?? "");

  // Variants reachable through this daemon, in the catalog's order.
  const variants = $derived(
    catalog
      ? Object.entries(catalog.variants)
          .filter(([, v]) => v.paths.includes(PATH))
          .map(([key, v]) => ({ key, name: catalogText(v.name) ?? key, note: catalogText(v.note) }))
      : [],
  );

  // Every catalog feature that has a cell on this path.
  const rows = $derived(
    catalog
      ? catalog.features.filter((f) => variants.some((v) => f.support[`${v.key}/${PATH}`]))
      : [],
  );

  function own(row: FeatureCatalogEntry): CentralFeatureState | undefined {
    return central?.features?.[row.key];
  }

  function cellOf(row: FeatureCatalogEntry, variant: string) {
    return row.support[`${variant}/${PATH}`];
  }

  function statusLabel(status: string | undefined): string {
    return status ? t(`feature.cell.${status}`) : "—";
  }

  function statusVariant(status: string | undefined): "success" | "warning" | "muted" {
    if (status === "supported") return "success";
    if (status === "conditional") return "warning";
    return "muted";
  }

  function groupLabel(group: string): string {
    const k = `feature.group.${group}`;
    const label = t(k);
    return label === k ? group : label;
  }

  const ownHighlight = "bg-[color-mix(in_srgb,var(--ha-primary-color)_8%,transparent)]";

  const columns: DataColumn<FeatureCatalogEntry>[] = $derived([
    {
      key: "name",
      label: t("features.col.feature"),
      sortable: true,
      title: true,
      get: (r) => featureName(r.key, r.name),
    },
    {
      key: "state",
      label: t("features.col.state"),
      sortable: true,
      get: (r) => {
        const s = own(r);
        if (!s) return "";
        return s.available ? t("features.state.available") : featureReason(s, central?.system_type);
      },
    },
    {
      key: "delivery",
      label: t("features.col.delivery"),
      sortable: true,
      filter: "select",
      filterOptions: ["push", "poll", "hybrid", "on_demand"].map((d) => ({
        value: t(`feature.delivery.${d}`),
        label: t(`feature.delivery.${d}`),
      })),
      get: (r) => t(`feature.delivery.${own(r)?.delivery ?? r.delivery}`),
    },
    ...variants.map(
      (v): DataColumn<FeatureCatalogEntry> => ({
        key: `variant:${v.key}`,
        label: v.key === ownVariant ? t("features.col.own_variant", { variant: v.name }) : v.name,
        sortable: true,
        get: (r) => statusLabel(cellOf(r, v.key)?.status),
        cellClass: v.key === ownVariant ? ownHighlight : undefined,
        headClass: v.key === ownVariant ? ownHighlight : undefined,
      }),
    ),
  ]);

  const centralOptions = $derived(centrals.map((c) => ({ value: c.name, label: c.name })));
</script>

<svelte:head>
  <title>{t("page.title.features")}</title>
</svelte:head>

<PageShell>
  <PageHeader title={t("features.title")} subtitle={t("features.subtitle")}>
    {#snippet actions()}
      {#if centrals.length > 1}
        <Select
          options={centralOptions}
          value={central?.name ?? ""}
          onValueChange={(v) => (selected = v)}
          ariaLabel={t("features.central")}
        />
      {/if}
    {/snippet}
  </PageHeader>

  {#if loading}
    <LoadingState />
  {:else if error}
    <ErrorState message={error} onRetry={() => void load()} />
  {:else if catalog}
    <div class="flex flex-col gap-4">
      {#if central}
        <Card class="p-4">
          <p class="text-sm text-slate-700 dark:text-slate-300">
            {#if ownVariant}
              {t("features.own", {
                central: central.name,
                variant: catalogText(catalog.variants[ownVariant]?.name) ?? ownVariant,
              })}
            {:else}
              {t("features.own_unknown", { central: central.name })}
            {/if}
          </p>
          {#if ownVariant && catalogText(catalog.variants[ownVariant]?.note)}
            <p class="mt-1 text-xs text-slate-500 dark:text-slate-400">
              {catalogText(catalog.variants[ownVariant]?.note)}
            </p>
          {/if}
        </Card>
      {/if}

      <Card class="p-4">
        <DataTable
          {rows}
          {columns}
          rowKey={(r) => r.key}
          search
          searchPlaceholder={t("features.search_placeholder")}
          persistKey="features"
          columnFilters
          groupBy={(r) => groupLabel(r.group)}
          emptyMessage={t("features.empty")}
          emptyIcon="mdi:list-checks"
        >
          {#snippet cell(row, col)}
            {#if col.key === "state"}
              {@const s = own(row)}
              {#if !s}
                <span class="text-slate-400 dark:text-slate-500" title={t("features.state.not_reported.title")}>—</span>
              {:else if s.available}
                <Badge variant="success">{t("features.state.available")}</Badge>
              {:else}
                <div class="flex flex-col gap-0.5">
                  <Badge variant={s.reason === "not_ready" ? "muted" : "warning"}>{t("features.state.unavailable")}</Badge>
                  <span class="text-xs text-slate-600 dark:text-slate-400">{featureReason(s, central?.system_type)}</span>
                  {#each s.unlock ?? [] as req (req.kind + req.value)}
                    <span class="text-xs text-slate-600 dark:text-slate-400">
                      {t("features.unlock", { hint: featureUnlock(req) })}
                    </span>
                  {/each}
                </div>
              {/if}
            {:else if col.key === "delivery"}
              {@const s = own(row)}
              <Badge
                variant={(s?.delivery ?? row.delivery) === "push" || (s?.delivery ?? row.delivery) === "hybrid" ? "default" : "muted"}
              >
                {s?.delivery ? featureDelivery(s) : t(`feature.delivery.${row.delivery}`)}
              </Badge>
            {:else if col.key.startsWith("variant:")}
              {@const c = cellOf(row, col.key.slice("variant:".length))}
              <div class="flex flex-col gap-0.5">
                <Badge variant={statusVariant(c?.status)}>{statusLabel(c?.status)}</Badge>
                {#each c?.requires ?? [] as req (req.kind + req.value)}
                  <span class="text-xs text-slate-600 dark:text-slate-400">{featureUnlock(req)}</span>
                {/each}
              </div>
            {:else}
              {col.get?.(row) ?? "—"}
            {/if}
          {/snippet}
        </DataTable>
      </Card>
    </div>
  {/if}
</PageShell>
