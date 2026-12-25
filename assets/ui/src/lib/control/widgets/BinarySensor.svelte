<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  Generic read-only widget for state-reporting CONTROL families
  (DANGER, SMOKE_DETECTOR, DOOR_SENSOR, RHS, MOTIONDETECTOR_TRANSCEIVER,
  RAIN_DETECTION_TRANSMITTER, WATER_DETECTION_TRANSMITTER, BATTERIE, …).
  `binary-state.ts` names the slot that carries the state per family. The
  tile states it in words, flips its icon where the state is known to be
  the active one, and lists the channel's other readings below.
-->
<script lang="ts">
  import type { ResolvedChannel } from "../resolver";
  import ControlTile from "../tile/ControlTile.svelte";
  import ControlTileIcon from "../tile/ControlTileIcon.svelte";
  import ControlTileInfo from "../tile/ControlTileInfo.svelte";
  import StatReadoutFeature from "../features/StatReadoutFeature.svelte";
  import { resolveTileColor } from "../state-color";
  import { binaryReadouts, binaryState } from "./binary-state";
  import { dpLabel, enumValueToken, formatPrimaryValue } from "$lib/sensor-actor/classify";
  import { t } from "$lib/i18n";

  type Props = {
    resolved: ResolvedChannel;
    title: string;
    secondary?: string;
  };

  let { resolved, title, secondary }: Props = $props();

  const current = $derived(binaryState(resolved));
  const observed = $derived(current?.dp.observed ?? false);
  const isActive = $derived.by(() => {
    if (!current || !observed) return false;
    const token = enumValueToken(current.dp);
    if (token !== undefined) return current.activeTokens.includes(token);
    return current.dp.value === true;
  });
  const tileColor = $derived(resolveTileColor(resolved.family, isActive, observed));

  const stateText = $derived.by(() => {
    if (!current || !observed) return "—";
    const { dp, labels } = current;
    if (typeof dp.value === "boolean" && enumValueToken(dp) === undefined) {
      if (labels) return t(dp.value ? labels[0] : labels[1]);
      return `${dpLabel(dp)}: ${t(dp.value ? "common.yes" : "common.no")}`;
    }
    return formatPrimaryValue(dp);
  });
  // `secondary` is the channel type; it accompanies the state rather than
  // replacing it, because the tile has no other place that shows it.
  const infoText = $derived([secondary, stateText].filter(Boolean).join(" · "));

  const readouts = $derived(binaryReadouts(resolved, current?.dp));
</script>

{#snippet readoutGrid()}
  <div class="grid grid-cols-2 gap-2">
    {#each readouts as dp (dp.parameter)}
      <StatReadoutFeature
        label={dpLabel(dp)}
        value={dp.observed ? formatPrimaryValue(dp) : null}
      />
    {/each}
  </div>
{/snippet}

<ControlTile
  {tileColor}
  focused={isActive}
  features={readouts.length > 0 ? readoutGrid : undefined}
>
  {#snippet icon()}
    <ControlTileIcon active={isActive} label={title}>
      <span aria-hidden="true">{isActive ? "●" : "○"}</span>
    </ControlTileIcon>
  {/snippet}
  {#snippet info()}
    <ControlTileInfo primary={title} secondary={infoText} />
  {/snippet}
</ControlTile>
