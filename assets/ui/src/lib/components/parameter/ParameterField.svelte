<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import type { UISchemaParameter } from "$lib/api/types";
  import Input from "$lib/components/ui/Input.svelte";
  import Switch from "$lib/components/ui/Switch.svelte";
  import Select from "$lib/components/ui/Select.svelte";
  import Button from "$lib/components/ui/Button.svelte";
  import Badge from "$lib/components/ui/Badge.svelte";
  import ParameterLevelField from "./ParameterLevelField.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import Spinner from "$lib/components/ui/Spinner.svelte";
  import { t } from "$lib/i18n";
  import { prefs } from "$lib/stores/preferences.svelte";
  import { formatDisplayValue } from "$lib/parameter/display-value";
  import { sliderStep, snapToStep } from "$lib/parameter/slider-step";
  import { DENSE_LABEL, DENSE_NOTE, DENSE_ROW } from "$lib/parameter/dense-row";

  type Props = {
    parameter: UISchemaParameter;
    /**
     * Effective working value. Comes from the caller's local pending-
     * changes map; falls back to `parameter.value` only when the user
     * has not touched the field yet. Reading this separately (instead
     * of `parameter.value`) is what keeps the Switch / Input in sync
     * after a toggle — the schema is stale by design, the working
     * value is not.
     */
    value: unknown;
    dirty: boolean;
    error: string | null;
    /**
     * The display value the device reported after the last write, when it
     * differed from what was sent. Shown as a chip on the row so a clamped
     * or rejected value is visible where the operator set it, not only in
     * the toast that has since gone. Null when the last write landed as
     * sent, or when there has been none.
     */
    readBack?: string | null;
    /**
     * When true the field is disabled on top of the parameter's own
     * writability. Used to lock values that a profile has fixed.
     */
    forceDisabled?: boolean;
    onChange: (value: unknown) => void;
    onAction?: () => void;
    /**
     * When true the machine name (rendered next to the label) is the
     * only thing distinguishing this field from another with an
     * identical label, so it is surfaced as a badge instead of the
     * usual muted inline suffix. Set by ParameterGrid's duplicate-label
     * disambiguation.
     */
    nameBadge?: boolean;
    /**
     * False hides the raw CCU name under the label. The link page's
     * profile view does so: the profile already says what each field is
     * for, and the raw names belong to the expert view.
     */
    showRawName?: boolean;
    /**
     * Present only for LINK condition-threshold fields whose sender
     * channel currently reports a brightness reading. Renders a
     * one-click "take current brightness" button that patches the field
     * with the sender's live value via `onChange` (so it respects the
     * editor's dirty tracking / undo stack). `display` is the
     * human-readable value shown in the tooltip. See
     * channel/brightness-helper.ts.
     */
    brightnessHelper?: { value: number; display: string } | null;
    /**
     * Present only when the parent wants a "Determine" button for
     * determine-capable parameters (OPERATIONS 0x08). Invoked on click;
     * the parent has the device determine it and stages the value through the
     * editor's dirty tracking, then this component clears its spinner.
     * The button is shown only when the parameter is determine-capable
     * and the field is interactive. Mirrors the CCU WebUI's "Determine"
     * link (config/ic_ifacecmd.cgi cmd_determineParameter).
     */
    onDetermine?: () => Promise<void>;
    /** One-line row for the link page's table, see parameter/dense-row.ts. */
    dense?: boolean;
  };

  let {
    parameter,
    value,
    dirty,
    error,
    readBack = null,
    forceDisabled = false,
    onChange,
    onAction,
    nameBadge = false,
    showRawName = true,
    brightnessHelper = null,
    onDetermine,
    dense = false,
  }: Props = $props();

  // Row height follows the operator's density preference: a MASTER paramset
  // can run to eighty parameters, where the comfortable spacing that suits a
  // six-field link editor turns into a page of scrolling.
  const rowPad = $derived(
    prefs.paramDensity === "comfortable"
      ? dense
        ? "py-2"
        : "py-3"
      : dense
        ? "py-0.5"
        : "py-1.5",
  );

  // Third column of the row: the constraints the operator would otherwise
  // have to discover by being refused. Empty when the parameter carries
  // neither a numeric range nor a default, so the column collapses rather
  // than rendering a lone separator.
  const rangeSummary = $derived.by(() => {
    const parts: string[] = [];
    if (
      displayMin !== null &&
      displayMax !== null &&
      Number.isFinite(displayMin) &&
      Number.isFinite(displayMax)
    ) {
      const unit = parameter.unit ? ` ${parameter.unit}` : "";
      parts.push(`${displayMin} … ${displayMax}${unit}`);
    }
    if (parameter.default !== undefined && parameter.default !== null) {
      parts.push(
        `${t("parameter.default")}: ${formatDisplayValue(parameter, parameter.default)}`,
      );
    }
    return parts.join(" · ");
  });

  // Spinner state for an in-flight determine round-trip. Local to the
  // field so each button shows its own progress independently.
  let determining = $state(false);

  async function runDetermine() {
    if (!onDetermine || determining) return;
    determining = true;
    try {
      await onDetermine();
    } finally {
      determining = false;
    }
  }

  // Writability model with two distinct axes so the UI can react
  // appropriately to each:
  //   • `isReadOnly` — OPERATIONS.WRITE is off. The parameter is
  //     intrinsically display-only (e.g. a sensor status). Disabled
  //     sliders / inputs are a poor UX here — they look interactive
  //     but do nothing. We render a compact read-only pill instead.
  //   • `isLocked` — OPERATIONS.WRITE is on but a profile apply has
  //     fixed the value. The user can still unlock it, so it makes
  //     sense to keep the real widget (dropdown, switch, …) visible
  //     but disabled with an explicit "profile" badge.
  const isReadOnly = $derived(!parameter.operations.write);
  const isLocked = $derived(!isReadOnly && forceDisabled);
  const interactionDisabled = $derived(isReadOnly || isLocked);
  // `writable` retained for child components that only look at a
  // single boolean; kept truthy only when the widget is fully open.
  const writable = $derived(!interactionDisabled);

  // The "Determine" button shows only for determine-capable parameters
  // (OPERATIONS 0x08) when the parent wired a handler and the field is
  // interactive — determining a value you cannot then edit is pointless.
  const canDetermine = $derived(
    !!onDetermine && parameter.operations.determine === true && !interactionDisabled,
  );

  // LEVEL parameters (display_as_percent) render as a 0–100 % slider
  // plus optional "last value" checkbox; routed to a dedicated
  // component so the generic renderer below stays simple.
  const renderAsLevel = $derived(
    parameter.display_as_percent === true &&
      (parameter.type === "FLOAT" || parameter.type === "INTEGER"),
  );

  // --- Read-only formatting helpers --------------------------------
  // Produce a human label without falling back to a disabled input.
  function boolDisplay(v: unknown): string {
    return Boolean(v) ? t("quick.on") : t("quick.off");
  }

  function enumDisplay(v: unknown): string {
    const list = parameter.value_list ?? [];
    if (v == null) return "—";
    const num = Number(v);
    const hit = Number.isFinite(num)
      ? list.find((e) => e.value === num)
      : undefined;
    return hit?.label || hit?.key || String(v);
  }

  function numericDisplay(v: unknown): string {
    if (v == null || v === "") return "—";
    const n = Number(v);
    if (!Number.isFinite(n)) return String(v);
    // INTEGER: show as integer. FLOAT: trim trailing zeros but keep
    // at least one decimal when the step-resolution warrants it. A
    // multiplier projection can turn an INTEGER field's displayed value
    // fractional (TIME_OF_OPERATION: seconds -> days), so only round to
    // integer when no projection is applied.
    if (parameter.type === "INTEGER" && multiplier === 1) return String(Math.round(n));
    const formatted = Number.isInteger(n) ? String(n) : n.toFixed(1);
    return formatted;
  }

  function stringDisplay(v: unknown): string {
    if (v == null || v === "") return "—";
    return String(v);
  }

  // Help-Text rendering. Short hints (≤ 80 chars, no newlines) sit
  // inline below the field — they are quick context. Longer help
  // collapses behind an inline `(i)` icon next to the label that
  // toggles a popover-styled card, so the row carries no
  // always-present toggle button below the widget.
  let helpExpanded = $state(false);
  const helpInline = $derived.by(() => {
    if (!parameter.help) return false;
    return parameter.help.length <= 80 && !parameter.help.includes("\n");
  });

  // Widget heuristic. The radio threshold is the one of
  // aiohomematic-config's determine_widget() (widgets.py); the slider
  // rule is wider: there it needs a range of at most 20 (INTEGER) or
  // 100 (FLOAT), here any finite range qualifies.
  //   • ENUMs with ≤4 options → radio group (faster to scan, no
  //     extra click to open a dropdown).
  //   • INTEGER/FLOAT with a finite numeric [min, max] → slider plus
  //     a number input so the user can pick coarsely or precisely.
  //
  // When neither heuristic applies we fall through to the existing
  // Select / Input widgets.
  // A dense row has no room for several options side by side; there the
  // dropdown keeps the row at one line.
  const renderAsRadio = $derived.by(() => {
    if (dense) return false;
    const list = parameter.value_list;
    return !!list && list.length > 0 && list.length <= 4;
  });

  const numericMin = $derived(
    typeof parameter.min === "number" ? parameter.min : null,
  );
  const numericMax = $derived(
    typeof parameter.max === "number" ? parameter.max : null,
  );

  // Multiplier converts the raw CCU wire value into the unit `parameter.unit`
  // names (LEVEL raw 0.42, unit "%", multiplier 100 -> 42). Absent/0 means no
  // projection. LINK-paramset parameters never carry one — they route through
  // `renderAsLevel` / ParameterLevelField (display_as_percent) instead, so
  // this only ever applies to VALUES/MASTER numeric fields. Mirrors
  // ParameterLevelField's *100 read / /100 write shape for the generic case.
  const multiplier = $derived(
    typeof parameter.multiplier === "number" && parameter.multiplier !== 0
      ? parameter.multiplier
      : 1,
  );

  // IEEE-754 multiplication/division leaves noise a human never asked for
  // (0.55 * 100 === 55.00000000000001), which then defeats Number.isInteger
  // checks and leaks as garbage digits into both the read-only display and
  // the editable number input. Round-tripping through 12 significant digits
  // discards that noise while keeping every decimal a real projection needs.
  function cleanFloat(n: number): number {
    return Number(n.toPrecision(12));
  }

  // Project a raw wire value into the displayed unit. Non-numeric values
  // pass through unchanged so existing null/blank handling keeps working.
  function toDisplay(v: unknown): unknown {
    if (multiplier === 1 || typeof v !== "number" || !Number.isFinite(v)) {
      return v;
    }
    return cleanFloat(v * multiplier);
  }

  // Inverse of toDisplay. Called only from onChange handlers, right before
  // handing the value to the caller — the working-values map the parent
  // owns always stays in raw wire units, exactly what the CCU write path
  // and the schema's own `value` expect.
  function fromDisplay(n: number): number {
    return multiplier === 1 ? n : cleanFloat(n / multiplier);
  }

  const displayMin = $derived(
    numericMin !== null ? (toDisplay(numericMin) as number) : null,
  );
  const displayMax = $derived(
    numericMax !== null ? (toDisplay(numericMax) as number) : null,
  );

  const renderAsSlider = $derived.by(() => {
    if (parameter.type !== "FLOAT" && parameter.type !== "INTEGER") return false;
    if (renderAsLevel) return false;
    if (!parameter.value_list || parameter.value_list.length === 0) {
      return (
        numericMin !== null &&
        numericMax !== null &&
        Number.isFinite(numericMin) &&
        Number.isFinite(numericMax) &&
        numericMax > numericMin
      );
    }
    return false;
  });

  // The slider moves on a grid in the displayed unit. The number field
  // takes any value, except that a plain INTEGER counts in ones; a
  // multiplier turns even an INTEGER fractional (TIME_OF_OPERATION:
  // seconds -> days).
  const rangeStep = $derived(cleanFloat(sliderStep(parameter) * multiplier));
  const inputStep = $derived(
    parameter.type === "FLOAT" || multiplier !== 1 ? "any" : "1",
  );

  // Coerce numbers out of input events before firing onChange. The
  // <input type="number"> emits strings, which we normalise to number
  // for comparison + server round-trip.
  function toNumber(raw: string): number | null {
    if (raw === "" || raw === null || raw === undefined) return null;
    const n = Number(raw);
    return Number.isFinite(n) ? n : null;
  }
</script>

{#if renderAsLevel}
  <ParameterLevelField
    {parameter}
    {value}
    {dirty}
    {error}
    {writable}
    readOnly={isReadOnly}
    {dense}
    {onChange}
  />
{:else}
<!-- One parameter row. The three columns line up across a whole section:
     label (with the raw CCU name beneath it), the widget, and the range /
     default the CCU will hold the write to. The columns need about 34rem;
     in anything narrower — a phone, or a narrow panel — they stack, so the breakpoint is the
     row's own width, not the viewport's. The link page's short/long table
     uses the dense row instead. -->
<div class="@container">
<div
  class="{rowPad} {dense
    ? DENSE_ROW
    : 'grid grid-cols-1 gap-x-4 gap-y-1 @xl:grid-cols-[minmax(14rem,1fr)_minmax(12rem,2fr)_auto] @xl:items-start'}"
>
  <div
    class={dense
      ? `flex flex-wrap items-baseline gap-x-2 ${DENSE_LABEL}`
      : "flex flex-wrap items-baseline gap-x-2 gap-y-1 @xl:flex-col @xl:items-start @xl:gap-y-0.5"}
  >
    <span class="min-w-0 break-words text-sm font-medium text-slate-700 dark:text-slate-300">
      {parameter.label || parameter.name}
      {#if parameter.unit}
        <span class="ml-1 text-xs font-normal text-[var(--ha-secondary-text-color)]">
          {parameter.unit}
        </span>
      {/if}
    </span>
    <!-- The raw CCU name goes on its own line under the label: it is what the
         operator matches against the device documentation and against any
         other tool, and inline it competes with the label for the same row. -->
    {#if showRawName && parameter.label && parameter.name !== parameter.label}
      {#if nameBadge}
        <Badge variant="muted" class="align-middle font-mono">{parameter.name}</Badge>
      {:else}
        <span class="font-mono text-[10px] text-[var(--ha-secondary-text-color)]">
          {parameter.name}
        </span>
      {/if}
    {/if}
    {#if parameter.help && !helpInline}
      <button
        type="button"
        class="inline-flex items-center justify-center rounded-full p-0.5 text-slate-400 hover:bg-slate-100 hover:text-brand-700 dark:hover:bg-slate-800"
        aria-expanded={helpExpanded}
        aria-label={t("parameter.help")}
        title={t("parameter.help")}
        onclick={() => (helpExpanded = !helpExpanded)}
      >
        <Icon name="mdi:information-outline" size={14} />
      </button>
    {/if}
    <span class="flex flex-wrap items-center gap-1">
      {#if dirty}<Badge variant="warning">{t("parameter.modified")}</Badge>{/if}
      {#if isLocked}
        <Badge variant="muted">{t("parameter.profile_badge")}</Badge>
      {:else if isReadOnly}
        <Badge variant="muted">{t("parameter.read_only")}</Badge>
      {/if}
      {#if readBack}
        <!-- The device kept a different value than the one written. Shown
             here rather than only in the toast, which is gone by the time
             the operator looks at the row again. -->
        <Badge variant="warning">{t("channel.readback.chip", { value: readBack })}</Badge>
      {/if}
    </span>
  </div>

  <div class="flex min-w-0 flex-col gap-1">

  {#if parameter.help && !helpInline && helpExpanded}
    <!-- Popover-style help box: anchored under the label, looks like
         a small card so it stands out from the input row. Click the
         (i) icon again to close, or anywhere outside takes another
         click — kept intentionally simple, no portal positioning. -->
    <div
      class="mt-1 rounded-md border p-2 text-xs"
      style="background-color: var(--ha-secondary-background-color); border-color: var(--ha-divider-color); color: var(--ha-secondary-text-color);"
      role="note"
    >
      <p class="whitespace-pre-line">{parameter.help}</p>
    </div>
  {/if}

  {#if isReadOnly}
    <!-- Compact display widget: no disabled inputs, just the value.
         Slider / switch / select would all look interactive despite
         being dead, which is bad UX for pure status parameters. -->
    {#if parameter.type === "ACTION"}
      <span class="text-sm italic text-[var(--ha-secondary-text-color)]">
        {t("parameter.not_triggerable")}
      </span>
    {:else if parameter.type === "BOOL"}
      <div class="inline-flex items-center gap-2">
        <span
          aria-hidden="true"
          class="h-2 w-2 rounded-full {Boolean(value)
            ? 'bg-emerald-500'
            : 'bg-slate-400'}"
        ></span>
        <span class="text-sm font-medium text-slate-700 dark:text-slate-200">
          {boolDisplay(value)}
        </span>
      </div>
    {:else if parameter.value_list && parameter.value_list.length > 0}
      <span class="inline-flex w-fit items-center rounded-md bg-slate-100 px-2 py-1 text-sm text-slate-800 dark:bg-slate-800 dark:text-slate-100">
        {enumDisplay(value)}
      </span>
    {:else if parameter.type === "FLOAT" || parameter.type === "INTEGER"}
      <div class="flex items-baseline gap-2">
        <span class="font-mono text-lg font-semibold tabular-nums text-slate-800 dark:text-slate-100">
          {numericDisplay(toDisplay(value))}
        </span>
        {#if parameter.unit}
          <span class="text-xs text-[var(--ha-secondary-text-color)]">{parameter.unit}</span>
        {/if}
      </div>
    {:else if parameter.type === "STRING"}
      <span class="text-sm text-slate-700 dark:text-slate-200">
        {stringDisplay(value)}
      </span>
    {:else}
      <span class="font-mono text-xs text-[var(--ha-secondary-text-color)]">
        {value == null ? "—" : JSON.stringify(value)}
      </span>
    {/if}
  {:else if parameter.type === "ACTION"}
    <div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={interactionDisabled}
        onclick={() => onAction?.()}
      >
        {t("parameter.execute")}
      </Button>
    </div>
  {:else if parameter.type === "BOOL"}
    <Switch
      checked={Boolean(value)}
      disabled={interactionDisabled}
      onCheckedChange={(v) => onChange(v)}
    />
  {:else if renderAsRadio && parameter.value_list}
    <div class="flex flex-wrap gap-2" role="radiogroup">
      {#each parameter.value_list as entry (entry.value)}
        {@const selected = value != null && Number(value) === entry.value}
        <label
          class="inline-flex min-h-10 cursor-pointer items-center gap-2 rounded-md border px-3 py-1.5 text-sm transition {selected
            ? 'border-brand-500 bg-brand-50 dark:bg-[color-mix(in_srgb,var(--color-brand-950)_30%,transparent)]'
            : 'border-slate-200 hover:border-slate-300 dark:border-slate-800'}"
        >
          <input
            type="radio"
            class="h-4 w-4"
            name={parameter.name}
            value={entry.value}
            checked={selected}
            disabled={interactionDisabled}
            onchange={() => onChange(entry.value)}
          />
          <span>{entry.label || entry.key}</span>
        </label>
      {/each}
    </div>
  {:else if parameter.value_list && parameter.value_list.length > 0}
    <Select
      options={parameter.value_list.map((e) => ({
        value: String(e.value),
        label: e.label || e.key,
      }))}
      value={value != null ? String(value) : ""}
      disabled={interactionDisabled}
      onValueChange={(v) => onChange(Number(v))}
    />
  {:else if renderAsSlider}
    <div class="flex items-center gap-3">
      <input
        type="range"
        min={displayMin ?? undefined}
        max={displayMax ?? undefined}
        step={rangeStep}
        value={value != null ? String(toDisplay(value)) : displayMin ?? 0}
        disabled={interactionDisabled}
        class="h-3 flex-1 cursor-pointer appearance-none rounded-full bg-slate-200 accent-brand-500 dark:bg-slate-700"
        oninput={(e) => {
          const n = toNumber((e.target as HTMLInputElement).value);
          if (n !== null) onChange(snapToStep(parameter, fromDisplay(n)));
        }}
      />
      <div class="w-24">
        <Input
          type="number"
          step={inputStep}
          min={displayMin ?? undefined}
          max={displayMax ?? undefined}
          value={toDisplay(value) as number | null}
          disabled={interactionDisabled}
          oninput={(e) => {
            const n = toNumber((e.target as HTMLInputElement).value);
            if (n !== null) onChange(fromDisplay(n));
          }}
        />
      </div>
    </div>
  {:else if parameter.type === "FLOAT" || parameter.type === "INTEGER"}
    <Input
      type="number"
      step={inputStep}
      min={displayMin ?? undefined}
      max={displayMax ?? undefined}
      value={toDisplay(value) as number | null}
      disabled={interactionDisabled}
      oninput={(e) => {
        const n = toNumber((e.target as HTMLInputElement).value);
        if (n !== null) onChange(fromDisplay(n));
      }}
    />
  {:else if parameter.type === "STRING"}
    <Input
      type="text"
      value={value as string | null}
      disabled={interactionDisabled}
      oninput={(e) => onChange((e.target as HTMLInputElement).value)}
    />
  {:else}
    <div class="text-xs italic text-[var(--ha-secondary-text-color)]">
      {t("parameter.unknown_type", { type: parameter.type })}
    </div>
  {/if}

  {#if canDetermine}
    <!-- Determine helper: the device determines the parameter itself, which
         can be a calibration run, and the parent handler stages the value
         into the editor (dirty-tracked). Mirrors the CCU WebUI's "Determine"
         button (config/ic_ifacecmd.cgi cmd_determineParameter). -->
    <div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={determining}
        onclick={runDetermine}
        title={t("parameter.determine.tooltip")}
      >
        {#if determining}
          <Spinner size={14} />
        {:else}
          <Icon name="mdi:gauge" size={14} />
        {/if}
        {t("parameter.determine")}
      </Button>
    </div>
  {/if}

  {#if brightnessHelper && !interactionDisabled}
    {@const reading = brightnessHelper}
    <!-- Motion-detector brightness helper: fills this LINK condition
         threshold with the sender channel's current reading. Mirrors
         the CCU WebUI's "use current brightness" button
         (config/ic_md.cgi). Writes through onChange so the edit is
         tracked / undoable like any manual change. -->
    <div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        onclick={() => onChange(reading.value)}
        title={t("channel.brightness.apply_tooltip", { value: reading.display })}
      >
        <Icon name="mdi:sun" size={14} />
        {t("channel.brightness.apply", { value: reading.display })}
      </Button>
    </div>
  {/if}

  {#if !interactionDisabled && parameter.presets && parameter.presets.length > 0}
    <!-- EasyMode-Presets: clickable chips that patch the field to
         the preset value. The backend supplies them per parameter;
         useful for ENUM/INTEGER/FLOAT-shaped MASTER fields. -->
    <div class="flex flex-wrap gap-1.5">
      {#each parameter.presets as preset, i (`${preset.label}-${i}`)}
        {@const selected =
          JSON.stringify(value) === JSON.stringify(preset.value)}
        <button
          type="button"
          class="rounded-full border px-2 py-1.5 text-[11px] transition {selected
            ? 'border-brand-500 bg-brand-50 text-brand-900 dark:bg-[color-mix(in_srgb,var(--color-brand-950)_40%,transparent)] dark:text-brand-100'
            : 'border-slate-200 text-slate-700 hover:border-brand-400 dark:border-slate-700 dark:text-slate-200'}"
          onclick={() => onChange(preset.value)}
          aria-pressed={selected}
        >
          {preset.label}
        </button>
      {/each}
    </div>
  {/if}

  {#if parameter.help && helpInline}
    <p class="text-xs" style="color: var(--ha-secondary-text-color);">{parameter.help}</p>
  {/if}
  {#if error}
    <p class="text-xs text-red-600 dark:text-red-400">{error}</p>
  {/if}
  </div>

  {#if rangeSummary}
    <div
      class="text-xs tabular-nums text-[var(--ha-secondary-text-color)] {dense
        ? DENSE_NOTE
        : 'whitespace-nowrap @xl:pt-1.5 @xl:text-right'}"
    >
      {rangeSummary}
    </div>
  {/if}
</div>
</div>
{/if}
