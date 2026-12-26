<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  CONTROL widget for the DUAL_WHITE_COLOR / COLORTEMP families.
  Tile + kelvin slider on the COLOR_TEMPERATURE slot, over the range the
  data point describes. DUAL_WHITE_COLOR on HM-LC-DW-WM has no kelvin
  slot: its white tone is a LEVEL from 0 (warm) to 1 (cool), shown as a
  percentage the way the CCU does.
-->
<script lang="ts">
  import type { ResolvedChannel } from "../resolver";
  import ControlTile from "../tile/ControlTile.svelte";
  import ControlTileIcon from "../tile/ControlTileIcon.svelte";
  import ControlTileInfo from "../tile/ControlTileInfo.svelte";
  import ControlColorTempSlider from "../controls/ControlColorTempSlider.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import NumericInputFeature from "../features/NumericInputFeature.svelte";
  import { resolveTileColor } from "../state-color";
  import { t } from "$lib/i18n";

  type Props = {
    resolved: ResolvedChannel;
    title: string;
    secondary?: string;
    onSetSlot: (slot: string, value: unknown) => void;
  };

  let { resolved, title, secondary, onSetSlot }: Props = $props();

  const ctDP = $derived(
    resolved.slots.COLOR_TEMPERATURE ?? resolved.slots.COLORTEMPERATURE,
  );
  const kelvin = $derived(typeof ctDP?.value === "number" ? ctDP.value : 3000);
  const toneDP = $derived(ctDP ? undefined : resolved.slots.LEVEL);
  const tone = $derived(typeof toneDP?.value === "number" ? toneDP.value : 0);
  const observed = $derived((ctDP ?? toneDP)?.observed ?? false);
  const writable = $derived((ctDP ?? toneDP)?.operations.write ?? false);

  const tileColor = $derived(resolveTileColor(resolved.family, ctDP ? kelvin : tone, observed));

  const stateText = $derived.by(() => {
    if (!observed) return "—";
    return ctDP ? `${Math.round(kelvin)} K` : `${Math.round(tone * 100)} %`;
  });
  const computedSecondary = $derived(secondary ?? stateText);
</script>

<ControlTile {tileColor}>
  {#snippet icon()}
    <ControlTileIcon active={observed} label={title}>
      <Icon name="mdi:sun" size={22} />
    </ControlTileIcon>
  {/snippet}
  {#snippet info()}
    <ControlTileInfo primary={title} secondary={computedSecondary} />
  {/snippet}
  {#snippet features()}
    {#if ctDP}
      <ControlColorTempSlider
        value={kelvin}
        min={typeof ctDP.min === "number" ? ctDP.min : undefined}
        max={typeof ctDP.max === "number" ? ctDP.max : undefined}
        disabled={!writable}
        label={t("control.color_temp")}
        onChange={(v) => onSetSlot(ctDP === resolved.slots.COLOR_TEMPERATURE ? "COLOR_TEMPERATURE" : "COLORTEMPERATURE", v)}
      />
    {:else if toneDP}
      <NumericInputFeature
        value={tone}
        min={typeof toneDP.min === "number" ? toneDP.min : undefined}
        max={typeof toneDP.max === "number" ? toneDP.max : undefined}
        color={tileColor}
        disabled={!writable}
        label={t("control.color_temp")}
        onChange={(v) => onSetSlot("LEVEL", v)}
      />
    {/if}
  {/snippet}
</ControlTile>
