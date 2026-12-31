<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  CDP-aware lock tile. The CDP service surface exposes lock /
  unlock / open (the third action triggers the door-opener relay
  when the device has one — flagged by capabilities.open). Whether
  the lock is engaged comes from the CDP's own state (`is_locked`).
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { api, friendlyError } from "$lib/api/client";
  import type {
    CustomDataPointStateEvent,
    CustomDPSummary,
    DataPointSummary,
  } from "$lib/api/types";
  import { onResync, subscribe } from "$lib/stores/events.svelte";
  import { t } from "$lib/i18n";
  import ControlTile from "$lib/control/tile/ControlTile.svelte";
  import ControlTileIcon from "$lib/control/tile/ControlTileIcon.svelte";
  import ControlTileInfo from "$lib/control/tile/ControlTileInfo.svelte";
  import EmptyTile from "$lib/control/tile/EmptyTile.svelte";
  import LockCommandsFeature from "$lib/control/features/LockCommandsFeature.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";

  type Props = {
    address: string;
    cdp: CustomDPSummary;
    title?: string;
  };

  let { address, cdp, title }: Props = $props();
  const displayTitle = $derived(title ?? cdp.name);

  let dataPoints = $state<DataPointSummary[]>([]);
  let error = $state<string | null>(null);

  const channelAddress = $derived(`${address}:${cdp.channel_no}`);
  const caps = $derived(cdp.capabilities ?? {});

  function dp(name: string): DataPointSummary | undefined {
    return dataPoints.find((d) => d.parameter === name);
  }
  const uncertainDP = $derived(dp("STATE_UNCERTAIN"));

  // The daemon says whether the lock is locked. The wire does not say it the
  // same way for every lock: STATE is true while an RF lock is open, and an
  // HmIP lock has LOCK_STATE instead.
  let pushedState = $state<Record<string, unknown> | undefined>();
  const lockState = $derived(pushedState ?? cdp.state ?? {});
  // Undefined while the state is not known: neither command is then
  // presented as the current state, and both can be sent.
  const isLocked = $derived(
    typeof lockState.is_locked === "boolean" ? lockState.is_locked : undefined,
  );
  const observed = $derived(isLocked !== undefined);

  // Lock/unlock stay operable regardless of the observed state — the
  // commands feature always renders one enabled button (canLock and
  // canUnlock below are hardcoded true) — so this tile never falls
  // back to the compact EmptyTile. Kept explicit for parity with the
  // other widgets' `hasControls` / `showEmpty` pattern.
  const hasControls = true;
  const showEmpty = $derived(!observed && !hasControls);

  const tileColor = $derived(
    isLocked === false
      ? "var(--state-lock-active-color, var(--ha-error-color))"
      : "var(--ha-secondary-text-color)",
  );

  const secondary = $derived.by(() => {
    if (uncertainDP?.value || !observed) return t("control.status_unknown");
    return isLocked ? t("control.locked") : t("control.unlocked");
  });

  async function load() {
    error = null;
    try {
      const [dps, cdps] = await Promise.all([
        api.listDataPoints(address, cdp.channel_no),
        api.listCustomDataPoints(address),
      ]);
      dataPoints = dps;
      pushedState = cdps.find((c) => c.name === cdp.name)?.state;
    } catch (err) {
      error = friendlyError(err, t);
    }
  }

  async function invoke(op: string) {
    try {
      await api.invokeCustomDataPoint(address, cdp.name, op);
    } catch (err) {
      error = friendlyError(err, t);
    }
  }

  onMount(() => {
    load();
    const unsub = subscribe((ev) => {
      if (ev.type === "custom_data_point") {
        const e = ev.payload as CustomDataPointStateEvent;
        if (e.device_address === address && e.name === cdp.name) pushedState = e.state;
        return;
      }
      if (ev.type !== "data_point") return;
      const e = ev.payload as { channel_address: string; parameter: string; value: unknown };
      if (e.channel_address !== channelAddress) return;
      const idx = dataPoints.findIndex((d) => d.parameter === e.parameter);
      if (idx < 0) return;
      dataPoints[idx] = { ...dataPoints[idx], value: e.value, observed: true };
    });
    // The boot snapshot no longer replays values into the stream; it
    // signals a resync and the tile reloads its own state.
    const unsubResync = onResync(() => void load());
    return () => {
      unsub();
      unsubResync();
    };
  });
</script>

{#if error}
  <div class="mb-2 rounded-md border border-[var(--ha-error-color)] bg-[var(--ha-card-background-color)] p-2 text-xs text-[var(--ha-error-color)]">
    {error}
  </div>
{/if}
{#if showEmpty}
  <EmptyTile icon="mdi:lock" title={displayTitle} />
{:else}
  <ControlTile {tileColor} focused={isLocked === false}>
    {#snippet icon()}
      <ControlTileIcon active={isLocked === false} label={displayTitle}>
        <Icon name={isLocked === false ? "mdi:lock-open" : "mdi:lock"} size={22} />
      </ControlTileIcon>
    {/snippet}
    {#snippet info()}
      <ControlTileInfo primary={displayTitle} {secondary} />
    {/snippet}
    {#snippet features()}
      <LockCommandsFeature
        color={tileColor}
        {isLocked}
        canLock={true}
        canUnlock={true}
        canOpenDoor={caps.open === true}
        onLock={() => invoke("lock")}
        onUnlock={() => invoke("unlock")}
        onOpen={() => invoke("open")}
      />
    {/snippet}
  </ControlTile>
{/if}
