<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  CONTROL widget for the LOCK / DOOROPENER family.

  LOCK (KEYMATIC channel): lock / unlock / open-door buttons. STATE is
  true while the lock is open; the CCU WebUI writes 0 to close and 1 to
  open (OpenCCU-Base/src/webui/www_source/ise/js/iseButtonsKeyMatic.js:43-49,
  60-73).

  DOOROPENER: STATE is an action that opens the door (DoorOpener.js:46)
  and reports no lock state, so the tile has the open button alone.
-->
<script lang="ts">
  import type { ResolvedChannel } from "../resolver";
  import ControlTile from "../tile/ControlTile.svelte";
  import ControlTileIcon from "../tile/ControlTileIcon.svelte";
  import ControlTileInfo from "../tile/ControlTileInfo.svelte";
  import ControlButton from "../controls/ControlButton.svelte";
  import ControlButtonGroup from "../controls/ControlButtonGroup.svelte";
  import LockCommandsFeature from "../features/LockCommandsFeature.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import { resolveTileColor } from "../state-color";
  import { t } from "$lib/i18n";

  type Props = {
    resolved: ResolvedChannel;
    title: string;
    secondary?: string;
    onSetSlot: (slot: string, value: unknown) => void;
  };

  let { resolved, title, secondary, onSetSlot }: Props = $props();

  const stateDP = $derived(resolved.slots.STATE);
  const openDP = $derived(resolved.slots.OPEN);
  const uncertainDP = $derived(resolved.slots.UNCERTAIN);

  const isOpener = $derived(resolved.family === "DOOROPENER");
  const observed = $derived(!isOpener && (stateDP?.observed ?? false));
  // Undefined while the state is not known: neither command is then
  // presented as the current state, and both can be sent.
  const isLocked = $derived(observed ? stateDP?.value !== true : undefined);
  const writable = $derived(stateDP?.operations.write ?? false);

  // unlocked = active (HA convention — red when open/unlocked).
  const tileColor = $derived(
    resolveTileColor(resolved.family, isLocked === false, observed),
  );

  const computedSecondary = $derived.by(() => {
    if (secondary) return secondary;
    if (uncertainDP?.value) return t("control.status_unknown");
    if (!observed) return "—";
    return isLocked ? t("control.locked") : t("control.unlocked");
  });
</script>

<ControlTile {tileColor}>
  {#snippet icon()}
    <ControlTileIcon active={isLocked === false} label={title}>
      <Icon
        name={isOpener
          ? "mdi:door-open"
          : isLocked === false
            ? "mdi:lock-open"
            : "mdi:lock"}
        size={22}
      />
    </ControlTileIcon>
  {/snippet}
  {#snippet info()}
    <ControlTileInfo primary={title} secondary={computedSecondary} />
  {/snippet}
  {#snippet features()}
    {#if stateDP && isOpener}
      <ControlButtonGroup>
        <ControlButton
          color={tileColor}
          disabled={!writable}
          label={t("lock.open_door")}
          onClick={() => onSetSlot("STATE", true)}
        >
          <Icon name="mdi:door-open" size={16} />
          {t("lock.open_door")}
        </ControlButton>
      </ControlButtonGroup>
    {:else if stateDP}
      <LockCommandsFeature
        color={tileColor}
        {isLocked}
        canLock={writable}
        canUnlock={writable}
        canOpenDoor={openDP?.operations.write ?? false}
        onLock={() => onSetSlot("STATE", false)}
        onUnlock={() => onSetSlot("STATE", true)}
        onOpen={() => onSetSlot("OPEN", true)}
      />
    {/if}
  {/snippet}
</ControlTile>
