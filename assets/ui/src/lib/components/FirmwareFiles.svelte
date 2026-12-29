<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import { ApiError, api } from "$lib/api/client";
  import type { DeviceFirmwareFileChange, DeviceFirmwareFileEntry, DeviceFirmwareOffer } from "$lib/api/types";
  import type { DataColumn } from "$lib/components/ui/data-table";
  import Button from "$lib/components/ui/Button.svelte";
  import Card from "$lib/components/ui/Card.svelte";
  import DataTable from "$lib/components/ui/DataTable.svelte";
  import DialogFrame from "$lib/components/ui/DialogFrame.svelte";
  import ErrorState from "$lib/components/ui/ErrorState.svelte";
  import LoadingState from "$lib/components/ui/LoadingState.svelte";
  import Select from "$lib/components/ui/Select.svelte";
  import Switch from "$lib/components/ui/Switch.svelte";
  import { apiErrorMessage } from "$lib/features";
  import { t } from "$lib/i18n";
  import { authStore } from "$lib/stores/auth.svelte";
  import { centralStore } from "$lib/stores/centrals.svelte";
  import { confirmStore } from "$lib/stores/confirm.svelte";
  import { toastStore } from "$lib/stores/toast.svelte";

  // The device firmware files a CCU stores and offers its devices: list,
  // fetch from eQ-3, upload, changelog, delete — what the CCU's WebUI does on
  // its "Device firmware" page and with the download links of its start page. Admin only, and only for centrals that offer it.
  type Props = {
    /** Called after a stored or deleted file: devices may now report another available version. */
    onChanged?: () => void;
  };
  let { onChanged }: Props = $props();

  const FEATURE = "device.firmware_files";

  const offering = $derived(
    authStore.identity?.role === "admin"
      ? centralStore.items.filter((c) => c.features?.[FEATURE]?.available).map((c) => c.name)
      : [],
  );
  let chosen = $state("");
  const central = $derived(offering.includes(chosen) ? chosen : (offering[0] ?? ""));

  let files = $state<DeviceFirmwareFileEntry[] | null>(null);
  let error = $state("");
  let uploading = $state(false);
  let deleting = $state("");
  let fileInput = $state<HTMLInputElement | null>(null);
  // The open search at eQ-3; items is null while the answer is awaited.
  let offers = $state<{ central: string; items: DeviceFirmwareOffer[] | null; error: string } | null>(null);
  let fetching = $state("");
  let changelog = $state<{ file: DeviceFirmwareFileEntry; text: string | null; error: string } | null>(null);

  $effect(() => {
    if (!central) return;
    files = null;
    void load(central);
  });

  // The daily search, device_firmware.daily_check: one switch for every CCU,
  // read fresh by the daemon. Hidden until its value is known.
  let dailyCheck = $state<boolean | null>(null);
  let dailySaving = $state(false);

  $effect(() => {
    if (central) void loadDailyCheck();
  });

  async function loadDailyCheck() {
    try {
      const section = (await api.getEffectiveConfig()).config.device_firmware as { daily_check?: boolean } | undefined;
      dailyCheck = section?.daily_check === true;
    } catch {
      dailyCheck = null;
    }
  }

  async function setDailyCheck(next: boolean) {
    dailyCheck = next;
    dailySaving = true;
    try {
      await api.putConfigSection("device_firmware", { daily_check: next });
    } catch (err) {
      dailyCheck = !next;
      toastStore.error(t("firmware.files.daily_check_failed"), apiErrorMessage(err));
    } finally {
      dailySaving = false;
    }
  }

  async function load(name: string) {
    error = "";
    try {
      const got = await api.listDeviceFirmwareFiles(name);
      // The operator may have picked another CCU while this one answered.
      if (name === central) files = got;
    } catch (err) {
      if (name === central) error = apiErrorMessage(err);
    }
  }

  // The daemon names why it rejected a file; everything else is shown as
  // the daemon worded it.
  function uploadError(err: unknown): string {
    if (err instanceof ApiError) {
      const e = (err.body as { errors?: { reason?: string; min?: string }[] } | null)?.errors?.[0];
      const key = `firmware.files.rejected.${e?.reason}`;
      const text = t(key, { min: e?.min ?? "" });
      if (e?.reason && text !== key) return text;
    }
    return apiErrorMessage(err);
  }

  async function changed(name: string, key: string, out: DeviceFirmwareFileChange) {
    toastStore.success(t(key, { name: out.file.name, version: out.file.version, central: name }));
    if (out.refresh_failed.length > 0) {
      toastStore.error(t("firmware.files.refresh_failed", { interfaces: out.refresh_failed.join(", ") }));
    }
    if (name === central) await load(name);
    onChanged?.();
  }

  async function onFilePicked(ev: Event) {
    const input = ev.target as HTMLInputElement;
    const file = input.files?.[0];
    // Clear immediately so picking the same file twice still fires.
    input.value = "";
    if (!file) return;
    const name = central;
    uploading = true;
    try {
      await changed(name, "firmware.files.uploaded", await api.uploadDeviceFirmwareFile(name, file));
    } catch (err) {
      toastStore.error(uploadError(err));
    } finally {
      uploading = false;
    }
  }

  async function search(name: string) {
    offers = { central: name, items: null, error: "" };
    let items: DeviceFirmwareOffer[] | null = null;
    let failed = "";
    try {
      items = await api.listDeviceFirmwareOffers(name);
    } catch (err) {
      failed = uploadError(err);
    }
    // Closed, or opened again, while eQ-3 answered.
    if (offers?.central === name && offers.items === null) offers = { central: name, items, error: failed };
  }

  async function fetchOffer(offer: DeviceFirmwareOffer) {
    if (!offers) return;
    const name = offers.central;
    fetching = offer.name;
    try {
      await changed(name, "firmware.files.uploaded", await api.downloadDeviceFirmwareFile(name, offer.name));
      if (offers?.items) {
        offers = { ...offers, items: offers.items.map((o) => (o.name === offer.name ? { ...o, stored: true } : o)) };
      }
    } catch (err) {
      toastStore.error(uploadError(err));
    } finally {
      fetching = "";
    }
  }

  async function remove(file: DeviceFirmwareFileEntry) {
    const name = central;
    const ok = await confirmStore.ask({
      title: t("firmware.files.delete_title", { name: file.name, version: file.version }),
      body: t("firmware.files.delete_body", { central: name }),
      confirmLabel: t("firmware.files.delete"),
      destructive: true,
    });
    if (!ok) return;
    deleting = file.id;
    try {
      await changed(name, "firmware.files.deleted", await api.deleteDeviceFirmwareFile(name, file.id));
    } catch (err) {
      toastStore.error(apiErrorMessage(err));
    } finally {
      deleting = "";
    }
  }

  async function showChangelog(file: DeviceFirmwareFileEntry) {
    changelog = { file, text: null, error: "" };
    let text: string | null = null;
    let failed = "";
    try {
      text = await api.getDeviceFirmwareChangelog(central, file.id);
    } catch (err) {
      failed = apiErrorMessage(err);
    }
    if (changelog?.file.id === file.id) changelog = { file, text, error: failed };
  }

  const columns: DataColumn<DeviceFirmwareFileEntry>[] = $derived([
    { key: "name", label: t("firmware.col.model"), sortable: true, title: true, get: (f) => f.name },
    { key: "version", label: t("firmware.files.col.version"), sortable: true, get: (f) => f.version },
    { key: "min", label: t("firmware.files.col.min"), sortable: true, get: (f) => f.min_system_version ?? "" },
    { key: "action", label: t("firmware.col.action"), align: "right", cellClass: "reflow-actions" },
  ]);

  const offerColumns: DataColumn<DeviceFirmwareOffer>[] = $derived([
    { key: "name", label: t("firmware.col.model"), sortable: true, title: true, get: (o) => o.name },
    { key: "installed", label: t("firmware.files.col.installed"), get: (o) => o.installed_version },
    { key: "version", label: t("firmware.col.available"), get: (o) => o.version },
    { key: "devices", label: t("firmware.files.col.devices"), sortable: true, get: (o) => o.device_count },
    { key: "action", label: t("firmware.col.action"), align: "right", cellClass: "reflow-actions" },
  ]);
</script>

{#if central}
  <section class="mt-8" aria-labelledby="firmware-files-title">
    <div class="mb-3 flex flex-wrap items-end justify-between gap-3">
      <div>
        <h2 id="firmware-files-title" class="text-lg font-semibold">{t("firmware.files.title")}</h2>
        <p class="text-sm text-slate-500 dark:text-slate-400">{t("firmware.files.subtitle")}</p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        {#if offering.length > 1}
          <Select
            class="h-8 w-auto"
            ariaLabel={t("firmware.files.central")}
            value={central}
            onValueChange={(v: string) => (chosen = v)}
            options={offering.map((c) => ({ value: c, label: c }))}
          />
        {/if}
        <input
          bind:this={fileInput}
          type="file"
          accept=".tgz,.tar.gz,application/gzip"
          class="hidden"
          aria-label={t("firmware.files.upload")}
          onchange={(ev) => void onFilePicked(ev)}
        />
        <Button type="button" size="sm" onclick={() => void search(central)}>
          {t("firmware.files.search")}
        </Button>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={uploading}
          aria-describedby="firmware-files-upload-help"
          onclick={() => fileInput?.click()}
        >
          {uploading ? t("firmware.files.uploading") : t("firmware.files.upload")}
        </Button>
      </div>
    </div>

    {#if error}
      <ErrorState message={error} onRetry={() => void load(central)} />
    {:else if files === null}
      <LoadingState />
    {:else}
      <Card class="p-4">
        <DataTable
          rows={files}
          {columns}
          rowKey={(f) => f.id}
          persistKey="firmware-files"
          initialSort={{ key: "name", asc: true }}
          emptyMessage={t("firmware.files.empty")}
          emptyIcon="mdi:upload"
        >
          {#snippet cell(file, col)}
            {#if col.key === "name"}
              <span class="font-medium">{file.name}</span>
            {:else if col.key === "version"}
              <span class="font-mono text-xs">{file.version}</span>
            {:else if col.key === "min"}
              <span class="font-mono text-xs">{file.min_system_version || "—"}</span>
            {:else if col.key === "action"}
              <div class="flex justify-end gap-2">
                <Button type="button" variant="outline" size="sm" onclick={() => void showChangelog(file)}>
                  {t("firmware.files.changelog")}
                </Button>
                <Button
                  type="button"
                  variant="destructive"
                  size="sm"
                  disabled={deleting !== ""}
                  onclick={() => void remove(file)}
                >
                  {t("firmware.files.delete")}
                </Button>
              </div>
            {/if}
          {/snippet}
        </DataTable>
      </Card>
    {/if}
    <p id="firmware-files-upload-help" class="mt-3 text-xs text-slate-500 dark:text-slate-400">
      {t("firmware.files.upload_help")}
    </p>
    {#if dailyCheck !== null}
      <label class="mt-3 flex items-start gap-2 text-sm">
        <Switch
          id="firmware-files-daily-check"
          checked={dailyCheck}
          disabled={dailySaving}
          onCheckedChange={(v) => void setDailyCheck(v)}
          ariaDescribedby="firmware-files-daily-check-help"
        />
        <span>
          <span class="block">{t("firmware.files.daily_check")}</span>
          <span id="firmware-files-daily-check-help" class="block text-xs text-slate-500 dark:text-slate-400">
            {t("firmware.files.daily_check_help")}
          </span>
        </span>
      </label>
    {/if}
  </section>

  <DialogFrame
    open={offers !== null}
    title={t("firmware.files.offers_title")}
    size="xl"
    closeDisabled={fetching !== ""}
    onClose={() => (offers = null)}
  >
    {#if offers?.error}
      <ErrorState message={offers.error} onRetry={() => offers && void search(offers.central)} />
    {:else if offers?.items === null}
      <LoadingState />
    {:else if offers}
      <p class="mb-3 text-sm text-slate-500 dark:text-slate-400">{t("firmware.files.offers_intro", { central: offers.central })}</p>
      <div class="max-h-[60vh] overflow-y-auto">
        <DataTable
          rows={offers.items ?? []}
          columns={offerColumns}
          rowKey={(o) => o.name}
          persistKey="firmware-offers"
          initialSort={{ key: "name", asc: true }}
          emptyMessage={t("firmware.files.offers_empty")}
          emptyIcon="mdi:check"
        >
          {#snippet cell(offer, col)}
            {#if col.key === "name"}
              <span class="font-medium">{offer.name}</span>
            {:else if col.key === "installed"}
              <span class="font-mono text-xs">{offer.installed_version}</span>
            {:else if col.key === "version"}
              <span class="font-mono text-xs">{offer.version}</span>
            {:else if col.key === "devices"}
              {offer.device_count}
            {:else if offer.stored}
              <span class="text-xs text-slate-500 dark:text-slate-400">{t("firmware.files.stored")}</span>
            {:else}
              <Button
                type="button"
                size="sm"
                disabled={fetching !== ""}
                onclick={() => void fetchOffer(offer)}
              >
                {fetching === offer.name ? t("firmware.files.fetching") : t("firmware.files.fetch")}
              </Button>
            {/if}
          {/snippet}
        </DataTable>
      </div>
    {/if}
    {#snippet footer()}
      <Button type="button" variant="outline" size="sm" disabled={fetching !== ""} onclick={() => (offers = null)}>
        {t("common.close")}
      </Button>
    {/snippet}
  </DialogFrame>

  <DialogFrame
    open={changelog !== null}
    title={changelog
      ? t("firmware.files.changelog_title", { name: changelog.file.name, version: changelog.file.version })
      : ""}
    onClose={() => (changelog = null)}
  >
    {#if changelog?.error}
      <ErrorState message={changelog.error} />
    {:else if changelog?.text === null}
      <LoadingState />
    {:else if changelog}
      <pre class="max-h-[60vh] overflow-auto whitespace-pre-wrap text-sm">{changelog.text || t("firmware.files.changelog_empty")}</pre>
    {/if}
    {#snippet footer()}
      <Button type="button" variant="outline" size="sm" onclick={() => (changelog = null)}>{t("common.close")}</Button>
    {/snippet}
  </DialogFrame>
{/if}
