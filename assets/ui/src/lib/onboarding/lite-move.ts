// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import type { CentralProbeResult, CentralRow } from "$lib/api/client";

/**
 * The pure half of moving a stored CCU central to the openccu-lite box that
 * now runs on the same machine: which warnings offer the move, the update
 * body that switches the central over, and what the switch leaves behind.
 * The dialog that drives the pairing renders these.
 */

/** Why the automatic move did not happen, as the warning names it. */
export type LiteMoveReason = "no_token" | "ambiguous" | "by_name" | "failed";

const WARNING_PREFIX = "lite-move:";
const MESSAGE_PREFIX = "warnings.lite_move_pending.";
const REASONS: readonly LiteMoveReason[] = ["no_token", "ambiguous", "by_name", "failed"];

/** Whether a warning id is a pending lite move. */
export function isLiteMoveWarning(id: string): boolean {
  return id.startsWith(WARNING_PREFIX);
}

/**
 * The reason a pending-move warning carries in its message key; null for any
 * other key, and for a reason this client does not know, so an unknown one
 * is never offered a dialog written for another.
 */
export function liteMoveReason(messageKey: string): LiteMoveReason | null {
  if (!messageKey.startsWith(MESSAGE_PREFIX)) return null;
  const reason = messageKey.slice(MESSAGE_PREFIX.length);
  return (REASONS as readonly string[]).includes(reason) ? (reason as LiteMoveReason) : null;
}

/**
 * The box's own web UI, where its administrator approves the pairing. The
 * onboarder only records centrals whose host is this machine, so the page
 * the operator is on already names the box's address.
 */
export function boxLink(loc: { protocol: string; hostname: string }): string {
  return `${loc.protocol}//${loc.hostname}/`;
}

/** Whether a probe found a box that is up and can be paired with. */
export function probeAllowsMove(probe: CentralProbeResult): boolean {
  return probe.system_type === "openccu-lite" && probe.ready && probe.lite?.pairing_available === true;
}

/**
 * The interfaces the box offers, as the probe names them; [] when it names
 * none.
 */
export function offeredInterfaces(probe: CentralProbeResult): string[] {
  return probe.lite?.interfaces ?? [];
}

/**
 * The interfaces a stored openccu-lite central may name. An add-on's
 * interface is not one of them: the daemon attaches it by itself and refuses
 * it in the list.
 */
const LITE_RADIO_INTERFACES: readonly string[] = ["HmIP-RF", "BidCos-RF", "BidCos-Wired", "VirtualDevices"];

/** Whether a stored openccu-lite central may name the interface. */
export function isLiteRadioInterface(name: string): boolean {
  return LITE_RADIO_INTERFACES.includes(name);
}

/**
 * The stored interfaces the box does not offer — typically CUxD, which an
 * openccu-lite box does not run. Their devices leave with the move.
 */
export function lostInterfaces(row: CentralRow, offered: string[]): string[] {
  const keep = new Set(offered);
  return row.interfaces.map((i) => i.name).filter((name) => !keep.has(name));
}

/**
 * How the move reaches the box: over HTTPS pinned to the certificate the
 * probe saw, or over plain HTTP when the box does not answer over HTTPS.
 */
export type LiteMoveTransport = { tls: boolean; fingerprint: string };

/** The transport of a box that answers over plain HTTP only. */
export const PLAIN_HTTP: LiteMoveTransport = { tls: false, fingerprint: "" };

/**
 * The transport a pair of probes selects, as the regular onboarding selects
 * it: the HTTPS answer when the box gave one as openccu-lite, so the pairing
 * token never travels in the clear, otherwise the plain one.
 */
export function liteMoveTransport(secure: CentralProbeResult | null): LiteMoveTransport {
  if (secure?.system_type !== "openccu-lite") return PLAIN_HTTP;
  return { tls: true, fingerprint: secure.tls_fingerprint ?? "" };
}

/**
 * The update body that switches a stored central to openccu-lite with an
 * approved pairing. Every field the move changes is named explicitly: the
 * update keeps the stored value of an omitted key, and leaving the system
 * type clears only the account and the RPC ports — the JSON-RPC port, the
 * TLS settings and the primary interface would otherwise survive the move.
 * The TLS settings are the transport the pairing ran on, its certificate
 * pinned; certificate verification is never skipped. Visibility and
 * behaviour are omitted on purpose, so they carry over.
 */
export function liteMoveBody(
  row: CentralRow,
  probe: CentralProbeResult,
  pairingId: string,
  transport: LiteMoveTransport = PLAIN_HTTP,
): CentralRow {
  const offered = offeredInterfaces(probe);
  const primary = row.primary_interface ?? "";
  const body: CentralRow = {
    name: row.name,
    host: row.host,
    enabled: row.enabled,
    system_type: "openccu-lite",
    pairing_id: pairingId,
    json_rpc_port: 0,
    tls: transport.tls,
    tls_insecure_skip_verify: false,
    primary_interface: offered.includes(primary) ? primary : "",
    interfaces: offered.filter(isLiteRadioInterface).map((name) => ({ name })),
  };
  if (transport.tls && transport.fingerprint !== "") body.tls_fingerprint = transport.fingerprint;
  return body;
}
