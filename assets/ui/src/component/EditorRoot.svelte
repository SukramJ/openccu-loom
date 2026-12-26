<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<script lang="ts">
  // The editor as the element mounts it: the SPA's own device page, link
  // profile page and link wizard, so the SPA routes and the component are
  // the same code. The host picks the page: a link, when set, wins over the
  // wizard, and the wizard over the device page. The host's surface set
  // leaves out everything that is not the configuration editor or the
  // change log; the shell's overlays (toasts, the confirm dialog) come
  // along because the element has no shell around it.
  import { BitsConfig } from "bits-ui";
  import DeviceDetail from "../routes/DeviceDetail.svelte";
  import LinkEditor from "../routes/LinkEditor.svelte";
  import LinkWizard from "../routes/LinkWizard.svelte";
  import Toaster from "$lib/components/ui/Toaster.svelte";
  import ConfirmDialog from "$lib/components/ui/ConfirmDialog.svelte";

  type Props = {
    address: string;
    channel?: number;
    sub?: string;
    /** The direct link whose profile page to show, by sender and receiver channel. */
    link?: { sender: string; receiver: string } | null;
    /** The link wizard's query (`sender=`, `receiver=` or `device=`), `""` for none. */
    linkWizard?: string | null;
    locale: string;
    /** The node inside the shadow root that selects, popovers and tooltips render into. */
    portal: HTMLElement;
  };

  let { address, channel, sub, link, linkWizard, locale, portal }: Props = $props();
</script>

<BitsConfig defaultPortalTo={portal}>
  {#if link}
    {#key `${link.sender}|${link.receiver}`}
      <LinkEditor sender={link.sender} receiver={link.receiver} {locale} />
    {/key}
  {:else if linkWizard != null}
    {#key linkWizard}
      <LinkWizard query={linkWizard} {locale} />
    {/key}
  {:else}
    {#key address}
      <DeviceDetail {address} {channel} {sub} {locale} />
    {/key}
  {/if}
  <Toaster />
  <ConfirmDialog />
</BitsConfig>
