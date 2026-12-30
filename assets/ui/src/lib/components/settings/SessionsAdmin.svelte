<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { api, ApiError } from "$lib/api/client";
  import type { SessionPrincipal } from "$lib/api/client";
  import type { DataColumn } from "$lib/components/ui/data-table";
  import Button from "$lib/components/ui/Button.svelte";
  import Badge from "$lib/components/ui/Badge.svelte";
  import DataTable from "$lib/components/ui/DataTable.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";
  import { t } from "$lib/i18n";
  import { prefs } from "$lib/stores/preferences.svelte";
  import { toastStore } from "$lib/stores/toast.svelte";
  import { confirmStore } from "$lib/stores/confirm.svelte";
  import { roleBadgeVariant, roleLabel } from "./roles";

  let principals = $state<SessionPrincipal[]>([]);
  let loading = $state(true);
  let loadError = $state<string | null>(null);

  function errMsg(err: unknown): string {
    return err instanceof ApiError || err instanceof Error ? err.message : String(err);
  }

  async function load() {
    loading = true;
    loadError = null;
    try {
      principals = await api.listSessions();
    } catch (err) {
      loadError = errMsg(err);
    } finally {
      loading = false;
    }
  }

  onMount(load);

  async function end(p: SessionPrincipal) {
    const ok = await confirmStore.ask({
      title: t("sessions.confirm_title"),
      body: t("sessions.confirm_body", { subject: p.subject }),
      confirmLabel: t("sessions.end"),
      destructive: true,
    });
    if (!ok) return;
    try {
      await api.endSessions(p.scheme, p.subject);
      toastStore.success(t("sessions.ended"));
      await load();
    } catch (err) {
      toastStore.error(errMsg(err));
    }
  }

  const columns: DataColumn<SessionPrincipal>[] = $derived([
    { key: "subject", label: t("users.col.subject"), sortable: true, title: true, get: (p) => p.subject },
    { key: "login", label: t("sessions.col.login"), sortable: true, get: (p) => t(`sessions.scheme.${p.scheme}`) },
    { key: "role", label: t("users.col.role"), sortable: true, get: (p) => p.role },
    { key: "sessions", label: t("sessions.col.sessions"), sortable: true, get: (p) => p.sessions },
    { key: "since", label: t("sessions.col.since"), sortable: true, get: (p) => p.since },
    { key: "actions", label: t("users.col.actions"), align: "right", cellClass: "reflow-actions" },
  ]);
</script>

<div class="space-y-4">
  <div class="flex items-center justify-between gap-2">
    <h3 class="text-sm font-semibold tracking-wide text-[var(--ha-secondary-text-color)] uppercase">
      {t("sessions.title")}
    </h3>
    <Button type="button" variant="outline" size="sm" onclick={() => void load()} disabled={loading}>
      {t("common.reload")}
    </Button>
  </div>
  <p class="text-sm text-[var(--ha-secondary-text-color)]">{t("sessions.note")}</p>

  {#if loadError}
    <ErrorState message={loadError} onRetry={load} />
  {:else if loading}
    <LoadingState />
  {:else}
    <DataTable
      rows={principals}
      {columns}
      rowKey={(p) => `${p.scheme}:${p.subject}`}
      persistKey="sessions-admin"
      initialSort={{ key: "subject", asc: true }}
      emptyMessage={t("sessions.empty")}
      emptyIcon="mdi:shield"
    >
      {#snippet cell(p, col)}
        {#if col.key === "subject"}
          <span class="font-mono text-sm font-semibold">{p.subject}</span>
        {:else if col.key === "login"}
          {t(`sessions.scheme.${p.scheme}`)}
        {:else if col.key === "role"}
          <Badge variant={roleBadgeVariant(p.role)}>{roleLabel(p.role)}</Badge>
        {:else if col.key === "sessions"}
          {p.sessions}
        {:else if col.key === "since"}
          <span class="text-xs text-[var(--ha-secondary-text-color)]">
            {new Date(p.since).toLocaleString(prefs.locale === "de" ? "de-DE" : "en-US")}
          </span>
        {:else if col.key === "actions"}
          <Button type="button" size="sm" variant="destructive" onclick={() => void end(p)}>
            {t("sessions.end")}
          </Button>
        {/if}
      {/snippet}
    </DataTable>
  {/if}
</div>
