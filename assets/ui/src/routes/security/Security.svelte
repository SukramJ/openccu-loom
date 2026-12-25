<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import { t } from "$lib/i18n";
  import PageHeader from "$lib/components/ui/PageHeader.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";

  import PageShell from "$lib/components/ui/PageShell.svelte";
  import Tabs from "$lib/components/ui/Tabs.svelte";
  // Section shell for the Security & Safety domain
  // (notes/concepts/security-safety-concept.md §7.8). Runs independently of the
  // alarm engine — a smoke/water/gas-only installation still gets the
  // hazard classes and the fault ledger, it just never has zones. Owns
  // the tab sub-router only; each tab fetches its own data (there is no
  // shared store like alarmPanelStore). Overview fetches again on every
  // `security.*` broadcast, Faults on `security.fault_changed`.

  type Tab = "overview" | "sources" | "faults";

  type Props = {
    subpath?: string;
  };

  let { subpath = "" }: Props = $props();

  const activeTab = $derived.by<Tab>(() => {
    if (subpath === "/sources") return "sources";
    if (subpath === "/faults") return "faults";
    return "overview";
  });

  // Code-split each view so installs that never open this domain don't
  // pay for its JS, mirroring the alarm subtree.
  const loadOverview = () => import("./SecurityOverview.svelte");
  const loadSources = () => import("./SecuritySources.svelte");
  const loadFaults = () => import("./SecurityFaults.svelte");

  const tabs: { tab: Tab; href: string }[] = [
    { tab: "overview", href: "#/security" },
    { tab: "sources", href: "#/security/sources" },
    { tab: "faults", href: "#/security/faults" },
  ];
</script>

<!--
  A code-split chunk can fail to load — a stale hashed filename after a
  daemon update, a dropped connection mid-navigation. Without this the
  rejected import leaves the tab body empty and the operator sees a page
  that renders its own chrome around nothing.
-->
{#snippet tabLoadFailed()}
  <ErrorState message={t("app.route_load_failed")} onRetry={() => location.reload()} />
{/snippet}

<PageShell>
  <PageHeader title={t("security.title")} subtitle={t("security.subtitle")} />

  <Tabs
    class="mt-2"
    active={activeTab}
    items={tabs.map((x) => ({ key: x.tab, label: t(`security.tab.${x.tab}`), href: x.href }))}
    fill
  />

  <!-- Per-tab orientation line. -->
  <p class="mt-4 text-sm text-[var(--ha-secondary-text-color)]">
    {t(`security.intro.${activeTab}`)}
  </p>

  <!-- Tab content -->
  <div class="mt-4">
    {#if activeTab === "overview"}
      {#await loadOverview()}
        <LoadingState />
      {:then { default: SecurityOverview }}
        <SecurityOverview />
      {:catch}
        {@render tabLoadFailed()}
      {/await}
    {:else if activeTab === "sources"}
      {#await loadSources()}
        <LoadingState />
      {:then { default: SecuritySources }}
        <SecuritySources />
      {:catch}
        {@render tabLoadFailed()}
      {/await}
    {:else if activeTab === "faults"}
      {#await loadFaults()}
        <LoadingState />
      {:then { default: SecurityFaults }}
        <SecurityFaults />
      {:catch}
        {@render tabLoadFailed()}
      {/await}
    {/if}
  </div>
</PageShell>
