<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  ActionButton — write-only action that reports its outcome on itself:
    success: ⏳ while the request runs, then ✔ for 0.8 s; no toast.
    failure: ✕ on red for 0.6 s, and a toast with the error.

  A write-only DP has no value to read back, so the outcome shown is that
  of the HTTP request.
-->
<script lang="ts">
  import { api, friendlyError } from "$lib/api/client";
  import { t } from "$lib/i18n";
  import { toastStore } from "$lib/stores/toast.svelte";

  type Props = {
    address: string;
    channel: number;
    parameter: string;
    label: string;
    /** Value to write. Defaults to `true` for typeless / ACTION DPs. */
    value?: unknown;
    icon?: string;
    disabled?: boolean;
  };

  let {
    address,
    channel,
    parameter,
    label,
    value = true,
    icon = "▸",
    disabled = false,
  }: Props = $props();

  type Phase = "idle" | "pending" | "ok" | "err";
  let phase = $state<Phase>("idle");

  async function fire() {
    if (phase !== "idle" || disabled) return;
    phase = "pending";
    try {
      await api.setValue(address, channel, parameter, value);
      phase = "ok";
      setTimeout(() => {
        phase = "idle";
      }, 800);
    } catch (err) {
      phase = "err";
      toastStore.error(t("sensor_actor.action_failed", { name: label }), friendlyError(err, t));
      setTimeout(() => {
        phase = "idle";
      }, 600);
    }
  }

  const visibleIcon = $derived(
    phase === "pending" ? "⏳" : phase === "ok" ? "✔" : phase === "err" ? "✕" : icon,
  );
</script>

<button
  type="button"
  class="inline-flex min-h-10 items-center gap-1 rounded-full border px-3 py-2 text-sm font-medium transition-colors disabled:cursor-not-allowed disabled:opacity-50"
  class:phase-pending={phase === "pending"}
  class:phase-ok={phase === "ok"}
  class:phase-err={phase === "err"}
  disabled={disabled || phase !== "idle"}
  onclick={fire}
  aria-label={label}
  style:border-color="var(--ha-divider-color)"
  style:color="var(--ha-primary-text-color)"
>
  <span aria-hidden="true">{visibleIcon}</span>
  <span>{label}</span>
</button>

<style>
  button:not(:disabled):hover {
    background-color: var(--ha-secondary-background-color);
  }
  .phase-ok {
    background-color: var(--ha-success-color);
    color: white !important;
    border-color: var(--ha-success-color) !important;
  }
  .phase-err {
    background-color: var(--ha-error-color);
    color: white !important;
    border-color: var(--ha-error-color) !important;
  }
  .phase-pending {
    opacity: 0.7;
  }
</style>
