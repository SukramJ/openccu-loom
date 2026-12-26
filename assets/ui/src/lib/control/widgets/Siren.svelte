<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  CONTROL widget for the ACOUSTIC_SIGNAL_* / OPTICAL_SIGNAL_* /
  ALARM_SWITCH_VIRTUAL_RECEIVER families. Tile with a pulsing
  alarm-coloured icon + a Test/Off button-group on the dominant
  write slot. The buttons write the values 0 (silent) and 1 (test
  alarm) to the first writable slot of ACOUSTIC_ALARM_SELECTION,
  OPTICAL_ALARM_SELECTION and LEVEL; the data point's `value_list`,
  which names further signals, is not offered here.
-->
<script lang="ts">
  import type { DataPointSummary } from "$lib/api/types";
  import type { ResolvedChannel } from "../resolver";
  import ControlTile from "../tile/ControlTile.svelte";
  import ControlTileIcon from "../tile/ControlTileIcon.svelte";
  import ControlTileInfo from "../tile/ControlTileInfo.svelte";
  import ControlButtonGroup from "../controls/ControlButtonGroup.svelte";
  import ControlButton from "../controls/ControlButton.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import { resolveTileColor } from "../state-color";
  import { t } from "$lib/i18n";

  type Props = {
    resolved: ResolvedChannel;
    title: string;
    secondary?: string;
    onSetSlot: (slot: string, value: unknown) => void;
  };

  let { resolved, title, secondary, onSetSlot }: Props = $props();

  const dominantSlot = $derived.by(() => {
    const candidates = [
      "ACOUSTIC_ALARM_SELECTION",
      "OPTICAL_ALARM_SELECTION",
      "LEVEL",
    ];
    for (const k of candidates) {
      const dp: DataPointSummary | undefined = resolved.slots[k];
      if (dp && dp.operations.write) return { key: k, dp };
    }
    return null;
  });

  const isActive = $derived(
    dominantSlot ? Boolean(Number(dominantSlot.dp.value)) : false,
  );
  const observed = $derived(dominantSlot?.dp.observed ?? false);
  const tileColor = $derived(
    resolveTileColor("DANGER", isActive, observed),
  );

  const computedSecondary = $derived(
    secondary ?? (isActive ? t("control.alarm_active") : t("control.idle")),
  );
</script>

<ControlTile {tileColor} focused={isActive}>
  {#snippet icon()}
    <ControlTileIcon active={isActive} label={title}>
      <span class:pulse={isActive}>
        <Icon name="mdi:alert-triangle" size={22} />
      </span>
    </ControlTileIcon>
  {/snippet}
  {#snippet info()}
    <ControlTileInfo primary={title} secondary={computedSecondary} />
  {/snippet}
  {#snippet features()}
    {#if dominantSlot}
      <ControlButtonGroup>
        <ControlButton
          active={!isActive}
          color={tileColor}
          label="{title} — {t('quick.off')}"
          onClick={() => onSetSlot(dominantSlot.key, 0)}
        >
          {t("quick.off")}
        </ControlButton>
        <ControlButton
          active={isActive}
          color={tileColor}
          label="{title} — {t('control.test')}"
          onClick={() => onSetSlot(dominantSlot.key, 1)}
        >
          {t("control.test")}
        </ControlButton>
      </ControlButtonGroup>
    {/if}
  {/snippet}
</ControlTile>

<style>
  .pulse {
    display: inline-block;
    animation: pulse 1s ease-in-out infinite;
  }
  @keyframes pulse {
    0%, 100% { transform: scale(1); }
    50% { transform: scale(1.2); }
  }
</style>
