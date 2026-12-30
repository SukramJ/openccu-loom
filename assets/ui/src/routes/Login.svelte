<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { authStore } from "$lib/stores/auth.svelte";
  import { api } from "$lib/api/client";
  import { apiBase } from "$lib/api/base";
  import BrandMark from "$lib/components/ui/BrandMark.svelte";
  import WeavePattern from "$lib/components/ui/WeavePattern.svelte";
  import { t } from "$lib/i18n";

  let username = $state("");
  let password = $state("");
  let submitting = $state(false);
  // Whether the daemon delegates login to the CCU user database
  // (ADR 0043). Drives an optional hint — the credential fields are the
  // same either way.
  let ccuAuth = $state(false);
  // Whether an OIDC identity provider is configured (`auth.oidc.v1`).
  // Stays false until /info answers, and when it fails, so the SSO link
  // never leads into an unconfigured flow.
  let oidcAuth = $state(false);
  // The daemon sends the browser back with `?error=` when a single sign-on
  // did not work out. The value picks a text and is never shown itself.
  const ssoError = new URLSearchParams(window.location.search).get("error");

  onMount(() => {
    api
      .info()
      .then((i) => {
        ccuAuth = i.capabilities.includes("auth.ccu.v1");
        oidcAuth = i.capabilities.includes("auth.oidc.v1");
      })
      .catch(() => {});
  });

  async function onSubmit(e: SubmitEvent) {
    e.preventDefault();
    submitting = true;
    try {
      await authStore.login(username, password);
      // No navigation here. An empty hash already renders the device
      // list, a hash the operator arrived with is their deep link, and
      // App applies the configured start page once the identity exists -
      // which forcing "#/devices" here used to make impossible, because
      // the start route only applies to an empty hash.
    } catch {
      // Error message is surfaced through authStore.error.
    } finally {
      submitting = false;
    }
  }
</script>

<section class="relative flex min-h-screen items-center justify-center overflow-hidden px-4">
  <!-- Signature loom backdrop woven behind the card (decorative, aria-hidden). -->
  <div class="relative w-full max-w-sm">
    <WeavePattern class="-inset-8 rounded-3xl" />
    <form
      onsubmit={onSubmit}
      class="relative z-10 w-full rounded-xl border border-slate-200 bg-white p-8 shadow-md dark:border-slate-800 dark:bg-slate-900"
    >
      <div class="mb-8 flex items-center justify-center">
        <BrandMark mode="wordmark" height={48} />
      </div>

    <label class="mb-3 block">
      <span class="mb-1 block text-sm font-medium text-slate-700 dark:text-slate-300">
        {t("login.username")}
      </span>
      <input
        type="text"
        autocomplete="username"
        required
        bind:value={username}
        class="h-11 w-full rounded-md border border-slate-300 bg-white px-3 text-base focus:border-brand-500 focus:outline-none focus:ring-1 focus:ring-brand-500 sm:text-sm dark:border-slate-700 dark:bg-slate-900"
      />
    </label>

    <label class="mb-4 block">
      <span class="mb-1 block text-sm font-medium text-slate-700 dark:text-slate-300">
        {t("login.password")}
      </span>
      <input
        type="password"
        autocomplete="current-password"
        required
        bind:value={password}
        class="h-11 w-full rounded-md border border-slate-300 bg-white px-3 text-base focus:border-brand-500 focus:outline-none focus:ring-1 focus:ring-brand-500 sm:text-sm dark:border-slate-700 dark:bg-slate-900"
      />
    </label>

    {#if authStore.logoutFailed}
      <div role="alert" class="mb-3 rounded border border-amber-300 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-800 dark:bg-amber-950 dark:text-amber-100">
        <p>{t("auth.logout_failed")}</p>
        <button
          type="button"
          class="mt-1 min-h-9 font-medium underline disabled:opacity-50"
          disabled={authStore.loggingOut}
          onclick={() => void authStore.logout()}
        >
          {t("auth.logout_retry")}
        </button>
      </div>
    {/if}

    {#if ssoError && !authStore.error}
      <div role="alert" class="mb-3 rounded border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-800 dark:border-red-900 dark:bg-red-950 dark:text-red-200">
        {ssoError === "no_role" ? t("login.sso_no_role") : t("login.sso_failed")}
      </div>
    {/if}

    {#if authStore.error}
      <div class="mb-3 rounded border border-red-300 bg-red-50 px-3 py-2 text-sm text-red-800 dark:border-red-900 dark:bg-red-950 dark:text-red-200">
        {authStore.error}
      </div>
    {/if}

    <button
      type="submit"
      class="flex h-11 w-full items-center justify-center rounded-md bg-brand-500 px-3 text-base font-medium text-white transition hover:bg-brand-700 disabled:opacity-50 sm:text-sm"
      disabled={submitting}
    >
      {submitting ? t("login.submitting") : t("login.submit")}
    </button>

    <!-- Single Sign-On button: bounces the browser to the REST OIDC
         start endpoint, which redirects to the IdP and on callback
         drops the same session cookie the password form would. It is
         rendered only once /info reports `auth.oidc.v1`; without a
         configured IdP the start endpoint answers 503, so offering the
         button there would only lead to an error page. The URL MUST
         carry the ingress prefix (apiBase) — a hard-coded /api/v1
         bypasses the Home Assistant Ingress proxy and hits the HA
         origin (404) as an HA add-on. See lib/api/base.ts. -->
    {#if oidcAuth}
      <div class="mt-3">
        <a
          href={`${apiBase()}/auth/oidc/start`}
          class="flex min-h-11 w-full items-center justify-center rounded-md border border-slate-300 px-3 text-center text-sm font-medium text-slate-700 transition hover:border-brand-500 hover:text-brand-700 dark:border-slate-700 dark:text-slate-200"
        >
          {t("login.sso")}
        </a>
      </div>
    {/if}

    {#if ccuAuth}
      <p class="mt-3 text-center text-xs text-slate-500 dark:text-slate-400">
        {t("login.ccu_hint")}
      </p>
    {/if}
    </form>
  </div>
</section>
