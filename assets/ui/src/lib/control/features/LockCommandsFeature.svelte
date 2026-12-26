<!-- SPDX-License-Identifier: Apache-2.0 -->
<!-- Copyright (C) 2026 The openccu-loom Authors. -->
<!--
  Mirrors HA frontend's hui-lock-commands-card-feature +
  hui-lock-open-door-card-feature
  (frontend/src/panels/lovelace/card-features/hui-lock-*-card-feature.ts,
  Apache-2.0). Two-or-three button group: lock / unlock / open.
-->
<script lang="ts">
  import ControlButtonGroup from "../controls/ControlButtonGroup.svelte";
  import ControlButton from "../controls/ControlButton.svelte";
  import Icon from "$lib/components/ui/Icon.svelte";
  import { t } from "$lib/i18n";

  type Props = {
    color: string;
    /** Undefined while the state is not known: neither button is marked. */
    isLocked: boolean | undefined;
    canLock: boolean;
    canUnlock: boolean;
    canOpenDoor: boolean;
    onLock: () => void;
    onUnlock: () => void;
    onOpen: () => void;
  };

  let {
    color,
    isLocked,
    canLock,
    canUnlock,
    canOpenDoor,
    onLock,
    onUnlock,
    onOpen,
  }: Props = $props();
</script>

<ControlButtonGroup>
  <ControlButton
    active={isLocked === true}
    {color}
    disabled={!canLock || isLocked === true}
    label={t("lock.lock")}
    onClick={onLock}
  >
    <Icon name="mdi:lock" size={16} />
    {t("lock.locked")}
  </ControlButton>
  <ControlButton
    active={isLocked === false}
    {color}
    disabled={!canUnlock || isLocked === false}
    label={t("lock.unlock")}
    onClick={onUnlock}
  >
    <Icon name="mdi:lock-open" size={16} />
    {t("lock.unlocked")}
  </ControlButton>
  {#if canOpenDoor}
    <ControlButton {color} label={t("lock.open_door")} onClick={onOpen}>
      <Icon name="mdi:door-open" size={16} />
    </ControlButton>
  {/if}
</ControlButtonGroup>
