<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  Read-only cross-CCU overview.
  Additive lens over data the SPA already fetches elsewhere:

    - GET /api/v1/system/ccu (`api.getSystemCCUs()`) — per-central
      name/host/availability/model/version/config-URL/configured
      interfaces. Already reflects runtime-added CCUs live.
    - `deviceStore` (the same store DeviceList uses) — device
      counts are derived client-side by filtering `DeviceSummary.central`
      against each CCU's name; no new endpoint needed.

  Rooms and functions stay per CCU — this
  route only surfaces fleet-level identity + reachability + device
  counts, never mutates anything.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { api } from "$lib/api/client";
  import type { SystemCCUEntry } from "$lib/api/types";
  import { deviceStore } from "$lib/stores/devices.svelte";
  import Card from "$lib/components/ui/Card.svelte";
  import Badge from "$lib/components/ui/Badge.svelte";
  import CentralStatusBadge from "$lib/components/ui/CentralStatusBadge.svelte";
  import PageHeader from "$lib/components/ui/PageHeader.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import EmptyState from "$lib/components/ui/EmptyState.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";
  import PageShell from "$lib/components/ui/PageShell.svelte";
  import { t } from "$lib/i18n";

  let ccus = $state<SystemCCUEntry[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);

  async function load() {
    loading = true;
    error = null;
    try {
      const [entries] = await Promise.all([
        api.getSystemCCUs(),
        deviceStore.refresh(),
      ]);
      ccus = entries;
      // deviceStore.refresh() never throws — it swallows its own
      // fetch errors into deviceStore.error (see devices.svelte.ts) so
      // other deviceStore consumers can keep rendering stale data.
      // Fleet has no stale data of its own to fall back to: every
      // card's device count reads straight off deviceStore.items, so a
      // failed device fetch must not be allowed to render silently as
      // "0 devices" on every CCU.
      if (deviceStore.error) {
        error = deviceStore.error;
      }
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    void load();
    deviceStore.ensureStream();
  });

  // Deterministic ordering — a fleet's card grid should not reshuffle
  // between renders just because the REST response happened to change
  // entry order.
  const sortedCcus = $derived(
    [...ccus].sort((a, b) => a.name.localeCompare(b.name)),
  );

  function deviceCount(central: string): number {
    return deviceStore.items.filter((d) => d.central === central).length;
  }

  // True for an interface the CCU reports but the daemon is not configured
  // for; the reverse is not flagged. Matched on the reported `address`
  // against the configured interface names. On openccu-lite the daemon fills
  // `address` with the name; that a CCU reports the name there is unverified.
  function unmanaged(ccu: SystemCCUEntry, address: string): boolean {
    return !ccu.configured_interfaces.includes(address);
  }
</script>

<svelte:head>
  <title>{t("page.title.fleet")}</title>
</svelte:head>

<PageShell width="wide">
  <PageHeader title={t("fleet.title")} subtitle={t("fleet.subtitle")} />

  {#if loading}
    <LoadingState />
  {:else if error}
    <ErrorState message={t("fleet.load_error", { error })} onRetry={() => void load()} />
  {:else if sortedCcus.length === 0}
    <EmptyState
      message={t("fleet.empty")}
      description={t("fleet.empty.description")}
      icon="mdi:server-network"
    />
  {:else}
    <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
      {#each sortedCcus as ccu (ccu.name)}
        <Card class="flex flex-col gap-3 p-4">
          <div class="flex items-start justify-between gap-2">
            <h2 class="min-w-0 truncate text-base font-semibold text-[var(--ha-primary-text-color)]">
              {ccu.name}
            </h2>
            <CentralStatusBadge available={ccu.available} readiness={ccu.readiness} />
          </div>

          <dl class="kv-grid gap-x-3 gap-y-1 text-sm" style="--kv-label: 8rem">
            <dt class="text-[var(--ha-secondary-text-color)]">{t("fleet.field.host")}</dt>
            <dd class="min-w-0 truncate font-mono text-xs text-[var(--ha-primary-text-color)]">
              {ccu.host}{ccu.hostname && ccu.hostname !== ccu.host ? ` (${ccu.hostname})` : ""}
            </dd>

            {#if ccu.model}
              <dt class="text-[var(--ha-secondary-text-color)]">{t("fleet.field.model")}</dt>
              <dd class="min-w-0 truncate text-[var(--ha-primary-text-color)]">
                {ccu.model}{ccu.version ? ` (${ccu.version})` : ""}
              </dd>
            {:else if ccu.version}
              <dt class="text-[var(--ha-secondary-text-color)]">{t("fleet.field.version")}</dt>
              <dd class="text-[var(--ha-primary-text-color)]">{ccu.version}</dd>
            {/if}

            {#if ccu.serial}
              <dt class="text-[var(--ha-secondary-text-color)]">{t("fleet.field.serial")}</dt>
              <dd class="min-w-0 truncate font-mono text-xs text-[var(--ha-primary-text-color)]">
                {ccu.serial}
              </dd>
            {/if}

            <dt class="text-[var(--ha-secondary-text-color)]">{t("fleet.field.devices")}</dt>
            <dd class="tabular-nums text-[var(--ha-primary-text-color)]">
              {deviceCount(ccu.name)}
            </dd>
          </dl>

          {#if ccu.configured_interfaces.length > 0}
            <div class="flex flex-col gap-1">
              <span class="text-xs text-[var(--ha-secondary-text-color)]">
                {t("fleet.field.interfaces")}
              </span>
              <div class="flex flex-wrap gap-1">
                {#each ccu.configured_interfaces as iface (iface)}
                  <Badge variant="muted">{iface}</Badge>
                {/each}
              </div>
            </div>
          {/if}

          {#if ccu.ccu_interfaces && ccu.ccu_interfaces.length > 0}
            <div class="flex flex-col gap-1">
              <span class="text-xs text-[var(--ha-secondary-text-color)]">
                {t("fleet.field.ccu_interfaces")}
              </span>
              <div class="flex flex-wrap gap-1">
                <!-- Keyed by index, not by address: a firmware that
                     reports interfaces without a distinguishing address
                     would otherwise hand Svelte duplicate keys, and a
                     duplicate key throws and takes the whole page down.
                     A display list that is replaced wholesale on every
                     load gains nothing from identity-keyed diffing, and
                     must never be able to break the route. -->
                {#each ccu.ccu_interfaces as iface, i (i)}
                  <Badge
                    variant={unmanaged(ccu, iface.address) ? "warning" : "muted"}
                    class="font-mono"
                  >
                    <span
                      title={unmanaged(ccu, iface.address)
                        ? t("fleet.field.ccu_interfaces.unmanaged")
                        : iface.url || iface.address}
                    >
                      {iface.address}{iface.port ? `:${iface.port}` : ""}
                    </span>
                  </Badge>
                {/each}
              </div>
            </div>
          {/if}

          <div class="flex flex-col gap-1">
            <span class="text-xs text-[var(--ha-secondary-text-color)]">
              {t("fleet.field.ccu_security")}
            </span>
            <div class="flex flex-wrap gap-1">
              <Badge variant={ccu.auth_enabled ? "success" : "muted"}>
                <span title={t("fleet.field.auth_enabled.hint")}>
                  {ccu.auth_enabled
                    ? t("fleet.field.auth_enabled.on")
                    : t("fleet.field.auth_enabled.off")}
                </span>
              </Badge>
              <Badge variant={ccu.https_redirect_enabled ? "success" : "muted"}>
                <span title={t("fleet.field.https_redirect.hint")}>
                  {ccu.https_redirect_enabled
                    ? t("fleet.field.https_redirect.on")
                    : t("fleet.field.https_redirect.off")}
                </span>
              </Badge>
            </div>
          </div>

          {#if ccu.url}
            <a
              href={ccu.url}
              target="_blank"
              rel="noopener"
              class="text-xs font-medium underline"
              style="color: var(--ha-primary-color);"
            >
              {t("fleet.open_webui")}
            </a>
          {/if}
        </Card>
      {/each}
    </div>
  {/if}
</PageShell>
