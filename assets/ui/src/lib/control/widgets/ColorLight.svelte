<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  CONTROL widget for the RGBW_COLOR / RGB_COLOR families. Tile +
  hue slider and a white button on the COLOR slot. RGBW_COLOR.COLOR
  (HM-LC-RGBW-WM) is an integer the device describes as 0–255, but only
  0–199 is the hue circle: 200 selects white, and the CCU's own colour
  dialog treats every value above 199 as that white. The slider therefore
  covers the hue part of the data point's range and never offers the rest.
-->
<script lang="ts">
  import type { ResolvedChannel } from "../resolver";
  import ControlTile from "../tile/ControlTile.svelte";
  import ControlTileIcon from "../tile/ControlTileIcon.svelte";
  import ControlTileInfo from "../tile/ControlTileInfo.svelte";
  import ControlHueSlider from "../controls/ControlHueSlider.svelte";
  import ControlButtonGroup from "../controls/ControlButtonGroup.svelte";
  import ControlButton from "../controls/ControlButton.svelte";
  import { resolveTileColor } from "../state-color";
  import { t } from "$lib/i18n";

  /** Last index of the hue circle. */
  const HUE_MAX = 199;
  /** Index that selects white. */
  const WHITE = 200;

  type Props = {
    resolved: ResolvedChannel;
    title: string;
    secondary?: string;
    onSetSlot: (slot: string, value: unknown) => void;
  };

  let { resolved, title, secondary, onSetSlot }: Props = $props();

  const colorDP = $derived(resolved.slots.COLOR);
  const hue = $derived(typeof colorDP?.value === "number" ? colorDP.value : 0);
  const observed = $derived(colorDP?.observed ?? false);
  const writable = $derived(colorDP?.operations.write ?? false);

  const tileColor = $derived(resolveTileColor(resolved.family, hue, observed));

  const min = $derived(typeof colorDP?.min === "number" ? colorDP.min : 0);
  const max = $derived(typeof colorDP?.max === "number" ? colorDP.max : HUE_MAX);
  const hueMax = $derived(Math.min(max, HUE_MAX));
  const isWhite = $derived(observed && hue > HUE_MAX);

  // Hue index → CSS hsl preview. The CCU's exact mapping is
  // device-dependent; for the tile-icon preview a uniform mapping
  // is good enough.
  const hueDeg = $derived(observed ? Math.round((hue / HUE_MAX) * 360) : 0);

  const stateText = $derived.by(() => {
    if (!observed) return "—";
    return isWhite ? t("light.mode.white") : `${t("control.hue")} ${hue}`;
  });

  const computedSecondary = $derived(secondary ?? stateText);
</script>

<ControlTile {tileColor}>
  {#snippet icon()}
    <ControlTileIcon active={observed} label={title}>
      {#if isWhite}
        <!-- An outline: a white dot vanishes on the light theme's tile. -->
        <span aria-hidden="true">○</span>
      {:else}
        <span aria-hidden="true" style="color: hsl({hueDeg} 100% 50%);">●</span>
      {/if}
    </ControlTileIcon>
  {/snippet}
  {#snippet info()}
    <ControlTileInfo primary={title} secondary={computedSecondary} />
  {/snippet}
  {#snippet features()}
    {#if colorDP}
      <ControlHueSlider
        value={Math.min(hue, hueMax)}
        {min}
        max={hueMax}
        disabled={!writable}
        label={t("control.hue")}
        onChange={(v) => onSetSlot("COLOR", v)}
      />
      {#if max >= WHITE}
        <ControlButtonGroup>
          <ControlButton
            active={isWhite}
            color={tileColor}
            disabled={!writable}
            label={t("light.mode.white")}
            onClick={() => onSetSlot("COLOR", WHITE)}
          >{t("light.mode.white")}</ControlButton>
        </ControlButtonGroup>
      {/if}
    {/if}
  {/snippet}
</ControlTile>
