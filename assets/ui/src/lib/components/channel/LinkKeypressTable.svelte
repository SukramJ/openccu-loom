<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import type { UISchemaParameter } from "$lib/api/types";
  import ParameterGrid from "./ParameterGrid.svelte";
  import { keypressRows } from "$lib/links/keypress-rows";
  import type { ParamValues } from "$lib/channel/validate";
  import { t } from "$lib/i18n";

  // LINK parameters as one block per keypress, short before long, each
  // with its own accent colour. With room for both, the blocks are the
  // two columns of a comparison table: they share their row tracks
  // (subgrid), so a setting for a short press lines up with the same
  // setting for a long press. Without that room the blocks stack whole —
  // never short and long in turn, which loses the overview.
  // Parameters outside either keypress come first, outside the blocks.
  // Each cell is its own ParameterGrid, which keeps time pairs, the
  // brightness helper and the dirty / read-back badges exactly as the
  // stacked layout renders them.
  type Props = {
    parameters: UISchemaParameter[];
    values: ParamValues;
    dirty: Set<string>;
    errors: Record<string, string>;
    readBack?: Map<string, string>;
    locale: string;
    locked?: Set<string>;
    brightnessSource?: { value: number; unit: string | null } | null;
    onParamChange: (name: string, value: unknown) => void;
    onAction?: (name: string) => void;
    /** False hides the raw CCU names — the profile view does. */
    showRawName?: boolean;
  };

  let {
    parameters,
    values,
    dirty,
    errors,
    readBack,
    locale,
    locked,
    brightnessSource = null,
    onParamChange,
    onAction,
    showRawName = true,
  }: Props = $props();

  const layout = $derived(keypressRows(parameters));

  // The link page mounts one table per side, so heading ids need a scope.
  const uid = $props.id();

  const accents = {
    short: {
      border: "border-sky-500 dark:border-sky-400",
      heading: "bg-sky-50 text-sky-800 dark:bg-sky-950 dark:text-sky-200",
    },
    long: {
      border: "border-violet-500 dark:border-violet-400",
      heading: "bg-violet-50 text-violet-800 dark:bg-violet-950 dark:text-violet-200",
    },
  };
</script>

{#snippet block(side: "short" | "long", title: string)}
  <section
    class="border-l-4 pl-3 @2xl:grid @2xl:grid-rows-subgrid @2xl:[grid-row:span_var(--keypress-rows)] {accents[
      side
    ].border}"
    aria-labelledby={`${uid}-${side}`}
    data-keypress={side}
  >
    <h3
      id={`${uid}-${side}`}
      class="mb-1 rounded px-2 py-1 text-xs font-semibold uppercase tracking-wide {accents[side]
        .heading}"
    >
      {title}
    </h3>
    {#each layout.rows as row (row.stem)}
      {@const params = row[side]}
      <!-- A setting without a twin keeps its place in the table, but
           leaves no gap in the stacked block. -->
      <div
        class="min-w-0 border-b border-[var(--ha-divider-color)] py-1 last:border-b-0 {params.length ===
        0
          ? 'hidden @2xl:block'
          : ''}"
        data-row={row.stem}
      >
        {#if params.length > 0}
          <ParameterGrid
            parameters={params}
            {values}
            {dirty}
            {errors}
            {readBack}
            {locale}
            {locked}
            {brightnessSource}
            {onParamChange}
            {onAction}
            {showRawName}
            dense
          />
        {:else}
          <p class="py-2 text-sm text-[var(--ha-disabled-text-color)]">—</p>
        {/if}
      </div>
    {/each}
  </section>
{/snippet}

{#if layout.common.length > 0}
  <section class="mb-4">
    <ParameterGrid
      parameters={layout.common}
      {values}
      {dirty}
      {errors}
      {readBack}
      {locale}
      {locked}
      {brightnessSource}
      {onParamChange}
      {onAction}
      {showRawName}
      dense
    />
  </section>
{/if}

{#if layout.rows.length > 0}
  <div class="@container" data-testid="keypress-table">
    <div
      class="grid grid-cols-1 gap-x-4 gap-y-6 @2xl:grid-cols-2 @2xl:gap-y-0"
      style:--keypress-rows={layout.rows.length + 1}
    >
      {@render block("short", t("channel.tab.short"))}
      {@render block("long", t("channel.tab.long"))}
    </div>
  </div>
{/if}
