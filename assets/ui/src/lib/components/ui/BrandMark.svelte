<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  // Renders the OpenCCU-Loom branding in two variants:
  //   mode="mark"     — the figurative mark alone, for favicon-sized places
  //   mode="wordmark" — the full word mark (figurative mark + lettering)
  // The SVGs are served under <ingress-prefix>/app/ (Vite copies
  // assets/ui/public/* there). The path must carry the ingress prefix
  // (ingressBase()): without it, it resolves against the HA origin behind
  // HA ingress and the image is missing.
  import { ingressBase } from "$lib/api/base";

  type Props = {
    mode?: "mark" | "wordmark";
    height?: number;
    /**
     * Link target of the image, e.g. "#/devices". Without one (null, the
     * default) only the image is rendered.
     */
    href?: string | null;
    ariaLabel?: string;
  };

  let {
    mode = "wordmark",
    height = 28,
    href = null,
    ariaLabel = "OpenCCU-Loom",
  }: Props = $props();

  const src = $derived(
    `${ingressBase()}${mode === "mark" ? "/app/mark-loom.svg" : "/app/wordmark.svg"}`,
  );
</script>

{#if href}
  <a {href} class="inline-flex items-center" aria-label={ariaLabel}>
    <img {src} alt={ariaLabel} style="height: {height}px; width: auto; display: block;" />
  </a>
{:else}
  <img {src} alt={ariaLabel} style="height: {height}px; width: auto; display: block;" />
{/if}
