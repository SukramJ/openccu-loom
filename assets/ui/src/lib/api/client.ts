// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import type { components } from "./types.generated";
import type {
  DeviceFirmwareFileChange,
  DeviceFirmwareFileEntry,
  DeviceFirmwareOffer,
  ScheduleDeviceSummary,
  Area,
  AreaRoomRef,
  AddonUpdateStatus,
  AlarmZone,
  AlarmArmAccepted,
  AlarmArmRequest,
  AlarmZoneStatus,
  AlarmCode,
  AlarmCodeRequest,
  AlarmJournalClass,
  AlarmJournalEntry,
  AlarmMessage,
  AlarmModeReadiness,
  AlarmMotionResetResult,
  AlarmTriggeredMotionSensor,
  AlarmOutput,
  AlarmOutputCandidate,
  AlarmOutputTestRequest,
  AlarmRemoteKeyCandidate,
  AlarmSensor,
  AlarmVerbRequest,
  AlarmWalkTestStatus,
  SecurityClassState,
  SecurityFault,
  SecuritySnapshot,
  SecuritySourceOverride,
  SecuritySourceView,
  AuditEntry,
  BackupEntry,
  BackupRun,
  BackupStorageInfo,
  CentralLinksReport,
  CentralLinksStatus,
  ConfigSnapshot,
  EditSessionResponse,
  FunctionEntry,
  GroupCentralEntry,
  GroupEntry,
  GroupTypeEntry,
  SuitableMembersResponse,
  CreateGroupRequest,
  UpdateGroupRequest,
  InboxDevice,
  ReplaceCandidate,
  InstallModeInterfaceEntry,
  RoomEntry,
  UserListEntry,
  ClimateSchedule,
  ChannelSummary,
  CustomDPSummary,
  DataPointSummary,
  DeviceDetail,
  DeviceProjection,
  CommunicationTestResult,
  TeamCandidate,
  DeviceSummary,
  CaptureSummary,
  DiagnosticsEnvelope,
  HealthSnapshot,
  Incident,
  InterfaceInfo,
  LogLevelsResponse,
  Link,
  LinkableChannel,
  Paginated,
  ProgramEntry,
  LogRecord,
  RSSIMatrix,
  RSSIMatrixCentral,
  ReceiverProposal,
  ParamsetWriteResult,
  ParamsetApplyTarget,
  ParamsetApplyOutcome,
  ConfigRepairOutcome,
  RpcRecordingStatus,
  ServiceMessage,
  HubDataPoints,
  SuppressedServiceMessage,
  SysvarEntry,
  SysvarUsage,
  SystemCCUEntry,
  FeatureCatalog,
  UISchema,
  Warning,
  PairingView,
} from "./types";
import type {
  UnIgnoreCandidateList,
  UnIgnoreListResponse,
  UnIgnoreUpdateRequest,
  UnIgnoreUpdateResponse,
} from "./visibility-types";
import type { SurfacesRequest, SurfacesResponse } from "./surface-types";
import { apiBase } from "./base";
import { host, type HostRequest } from "$lib/host/host";
import { CSRF_HEADER, SAFE_METHODS, csrfToken } from "$lib/host/page-host";

/** A CCU diagnostic report, schema `openccu-loom.report/v1` (ADR 0098). */
export type CCUReport = components["schemas"]["CCUReport"];
/** One kept report as the list names it. */
export type CCUReportHead = components["schemas"]["CCUReportHead"];
export type CCUReportCutRequest = components["schemas"]["CCUReportCutRequest"];
/** public replaces every identifier by a token; full is the report as recorded. */
export type CCUReportVariant = "public" | "full";

export type Identity = {
  subject: string;
  role: string;
  scheme?: string;
  /**
   * RFC3339 instant at which this credential stops being accepted, in UTC.
   * Absent when it has no server-side expiry — a Basic identity, the HA
   * Ingress passthrough, or an unbounded bearer token.
   *
   * A session is an absolute 12h window that activity does NOT extend, and
   * the daemon closes the WebSocket the moment it lapses. Without the
   * deadline the SPA learns of it only from the next failed request, which
   * lands as a bounce to the login screen mid-task.
   */
  expires_at?: string;
};

/**
 * Thin REST wrapper around `/api/v1/*`. Auth cookies travel via the
 * default `credentials: "same-origin"` — the SPA's login form POSTs to
 * `/auth/login`, the daemon sets the session cookie, and every
 * subsequent request reuses it.
 */
class ApiError extends Error {
  constructor(
    public readonly status: number,
    public readonly body: unknown,
    message: string,
  ) {
    super(message);
  }

  /**
   * The RFC 9457 problem-type identifier the daemon returned, or
   * empty string when the response body wasn't problem+json. Useful
   * for branching on known transient conditions like
   * `upstream_unavailable` (circuit-breaker open).
   */
  get problemCode(): string {
    const b = this.body;
    if (typeof b === "object" && b !== null && "code" in b) {
      const code = (b as { code: unknown }).code;
      return typeof code === "string" ? code : "";
    }
    return "";
  }

  /**
   * True when the daemon flagged this error as a transient south-bound
   * issue (CCU / interface in an unhealthy window). The SPA shows a
   * "retry in a few seconds" hint instead of a hard error.
   */
  get isUpstreamUnavailable(): boolean {
    return this.problemCode === "upstream_unavailable";
  }

  /**
   * The RFC 9457 `detail` field — the daemon's specific reason for
   * the error (e.g. `climate: IP mode AUTO: setvalue -5 invalid
   * value`). Surface this in the UI banner so the user / developer
   * sees what went wrong instead of a generic "Server-Fehler".
   */
  get problemDetail(): string {
    const b = this.body;
    if (typeof b === "object" && b !== null && "detail" in b) {
      const d = (b as { detail: unknown }).detail;
      return typeof d === "string" ? d : "";
    }
    return "";
  }

  /**
   * The RFC 9457 `title` field — the daemon's short summary of the
   * problem (e.g. `Edit lock required`, `Channel locked`). Used as a
   * `detail`-less fallback so a 423 without a `detail` body still
   * surfaces something more specific than the bare status code.
   */
  get problemTitle(): string {
    const b = this.body;
    if (typeof b === "object" && b !== null && "title" in b) {
      const ti = (b as { title: unknown }).title;
      return typeof ti === "string" ? ti : "";
    }
    return "";
  }
}

// onUnauthorized is invoked whenever a non-auth REST call returns 401 —
// i.e. the session cookie went stale (typically after a daemon restart,
// since auth sessions live in memory). The auth store registers a handler
// that flips the SPA back to the login view; without it the background
// pollers (install-mode every 5s, the event stream) would keep hammering
// 401s instead of recovering. Auth-flow endpoints opt out via the guard
// in request() so a bad-credentials /auth/login does not self-trigger.
let onUnauthorized: (() => void) | null = null;

export function setUnauthorizedHandler(fn: (() => void) | null): void {
  onUnauthorized = fn;
}

/**
 * A fetch with the SPA's session semantics, for clients that build their
 * own URLs (the @thingfabric/fabric-ui Matter pages): same-origin credentials,
 * the double-submit CSRF header on mutating methods and the stale-session
 * hand-off on a 401 — the same three things request() does. Status
 * handling and body parsing stay with the caller.
 */
export async function loomFetch(input: string, init: RequestInit = {}): Promise<Response> {
  const method = (init.method ?? "GET").toUpperCase();
  const headers: Record<string, string> = { ...((init.headers as Record<string, string>) ?? {}) };
  if (!SAFE_METHODS.has(method)) {
    const token = csrfToken();
    if (token) headers[CSRF_HEADER] = token;
  }
  const res = await fetch(input, { ...init, credentials: "same-origin", headers });
  if (res.status === 401) onUnauthorized?.();
  return res;
}

/**
 * `payloadStatuses` names the non-2xx statuses whose body the OpenAPI
 * contract documents as the normal payload rather than an error. Such a
 * response resolves like a 200 instead of throwing; every other non-2xx
 * still throws an ApiError.
 */
async function request<T>(
  path: string,
  init: RequestInit = {},
  payloadStatuses: readonly number[] = [],
): Promise<T> {
  const res = await host().request({
    method: (init.method ?? "GET").toUpperCase(),
    path,
    headers: {
      Accept: "application/json",
      ...((init.headers as Record<string, string>) ?? {}),
    },
    body: init.body as HostRequest["body"],
  });
  const ok = res.status >= 200 && res.status < 300;
  if (!ok && !payloadStatuses.includes(res.status)) {
    // A 401 on any non-login call means the session is no longer valid;
    // notify the auth store so the SPA returns to the login view (which
    // unmounts the app shell and stops its background pollers). /auth/login
    // is excluded — a 401 there is a bad-credentials response shown inline.
    if (res.status === 401 && path !== "/auth/login") {
      onUnauthorized?.();
    }
    const body = res.body;
    const detail =
      typeof body === "object" && body !== null && "detail" in body
        ? String((body as { detail: unknown }).detail)
        : typeof body === "string" && body
          ? body
          : res.statusText;
    throw new ApiError(
      res.status,
      body,
      `API ${res.status} ${path}: ${detail}`,
    );
  }
  // Many mutation endpoints reply 202 Accepted with an empty body
  // (PutSysvar, ExecuteProgram, SetValue, …); the host decodes that to
  // undefined, which is what callers typed as <void> expect.
  return res.body as T;
}

// fetchAllPages pages through an endpoint whose body is a bare JSON array
// (no `{items,total}` wrapper) and whose pagination is expressed purely via
// `page`/`per_page` query params — e.g. /programs, /sysvars. A page shorter
// than `perPage` signals the end; a safety cap prevents unbounded looping on
// unexpected server behaviour. Mirrors the `Paginated<T>` loop in
// devices.svelte.ts, adapted for endpoints that don't echo a `total`.
async function fetchAllPages<T>(
  fetchPage: (page: number, perPage: number) => Promise<T[]>,
  perPage = 200,
  maxPages = 100,
): Promise<T[]> {
  const all: T[] = [];
  for (let page = 1; page <= maxPages; page++) {
    const items = await fetchPage(page, perPage);
    all.push(...items);
    if (items.length < perPage) return all;
  }
  console.warn(
    `[api] paginated fetch capped at ${maxPages} pages (${maxPages * perPage} items).`,
  );
  return all;
}

// editLockHeaders builds the header set for a configuration paramset
// write: always JSON, plus the X-Edit-Token when the caller holds an
// edit-lock token. The daemon rejects a MASTER/LINK write without a
// valid token with 423 Locked.
function editLockHeaders(editToken?: string): Record<string, string> {
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
  };
  if (editToken) headers["X-Edit-Token"] = editToken;
  return headers;
}

// alarmVerbInit builds the POST init for a code-carrying alarm verb
// (disarm / silence). A supplied code rides in an AlarmVerbRequest body;
// a code-free call sends no body at all, which the daemon reads as
// "no code given".
function alarmVerbInit(code?: string): RequestInit {
  if (!code) return { method: "POST" };
  const body: AlarmVerbRequest = { code };
  return {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  };
}

export const api = {
  login(username: string, password: string) {
    return request<Identity>(`/auth/login`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ username, password }),
    });
  },
  logout() {
    return request<void>(`/auth/logout`, { method: "POST" });
  },
  me() {
    return request<Identity>(`/auth/me`);
  },
  // Self-service password change for the logged-in local user. Requires
  // the current password; the role is preserved server-side.
  changeOwnPassword(currentPassword: string, newPassword: string) {
    return request<void>(`/auth/me/password`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        current_password: currentPassword,
        new_password: newPassword,
      }),
    });
  },
  info() {
    return request<DaemonInfo>(`/info`);
  },
  // First-run onboarding. setupStatus is probed on boot to decide between
  // the wizard and the login screen; submitSetup atomically persists the
  // wizard's accumulated state. Both are unauthenticated — no admin exists
  // yet when the wizard runs — and submitSetup hard-gates server-side.
  setupStatus() {
    return request<{ required: boolean }>(`/setup/status`);
  },
  submitSetup(payload: SetupPayload) {
    return request<void>(`/setup`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
  },
  listDevices(page = 1, perPage = 50) {
    return request<Paginated<DeviceSummary>>(
      `/devices?page=${page}&per_page=${perPage}`,
    );
  },
  getDevice(address: string) {
    return request<DeviceDetail>(`/devices/${encodeURIComponent(address)}`);
  },
  listChannels(address: string) {
    return request<ChannelSummary[]>(
      `/devices/${encodeURIComponent(address)}/channels`,
    );
  },
  listDataPoints(address: string, channel: number) {
    return request<DataPointSummary[]>(
      `/devices/${encodeURIComponent(address)}/channels/${channel}/data-points`,
    );
  },
  listCustomDataPoints(address: string) {
    return request<CustomDPSummary[]>(
      `/devices/${encodeURIComponent(address)}/cdps`,
    );
  },
  invokeCustomDataPoint(
    address: string,
    name: string,
    operation: string,
    params: Record<string, unknown> = {},
    priority?: "critical" | "high" | "default" | "low",
  ) {
    const body: Record<string, unknown> = { params };
    if (priority) body.priority = priority;
    return request<void>(
      `/devices/${encodeURIComponent(address)}/cdps/${encodeURIComponent(name)}/${encodeURIComponent(operation)}`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
  },
  uiSchema(
    address: string,
    channel: number,
    paramset: "VALUES" | "MASTER" | "LINK",
    locale: string,
    peer?: string,
    expert?: boolean,
  ) {
    const qs = new URLSearchParams({ locale, paramset });
    if (peer) qs.set("peer", peer);
    if (expert) qs.set("expert", "true");
    return request<UISchema>(
      `/devices/${encodeURIComponent(address)}/channels/${channel}/ui-schema?${qs.toString()}`,
    );
  },
  // Direct links (Direktverknüpfungen)
  listLinks(address: string, locale: string) {
    const qs = new URLSearchParams({ locale });
    return request<Link[]>(
      `/devices/${encodeURIComponent(address)}/links?${qs.toString()}`,
    );
  },
  // Global direct-link overview across every central. Each link
  // carries its owning central_name + interface_id.
  async listAllLinks(central?: string, locale = "en"): Promise<Link[]> {
    const qs = new URLSearchParams({ locale });
    if (central) qs.set("central", central);
    const r = await request<{ links: Link[] }>(`/links?${qs.toString()}`);
    return r.links;
  },
  addLink(
    address: string,
    body: {
      sender_address: string;
      receiver_address: string;
      name?: string;
      description?: string;
    },
  ) {
    return request<void>(`/devices/${encodeURIComponent(address)}/links`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  updateLink(
    address: string,
    body: {
      sender_address: string;
      receiver_address: string;
      name?: string;
      description?: string;
    },
  ) {
    return request<void>(`/devices/${encodeURIComponent(address)}/links`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  removeLink(address: string, sender: string, receiver: string) {
    const qs = new URLSearchParams({ sender, receiver });
    return request<void>(
      `/devices/${encodeURIComponent(address)}/links?${qs.toString()}`,
      { method: "DELETE" },
    );
  },
  linkableChannels(
    deviceAddress: string,
    channelNo: number,
    role: "sender" | "receiver",
    interfaceId: string,
    locale: string,
  ) {
    const qs = new URLSearchParams({ role, interface: interfaceId, locale });
    return request<LinkableChannel[]>(
      `/devices/${encodeURIComponent(deviceAddress)}/channels/${channelNo}/linkable-channels?${qs.toString()}`,
    );
  },
  putLinkParamset(
    channelAddress: string,
    peer: string,
    values: Record<string, unknown>,
    // Edit-lock token. LINK writes are configuration changes the daemon
    // gates behind the per-resource edit lock; pass the held token so
    // the write carries the X-Edit-Token header. Omitting it yields 423.
    editToken?: string,
  ) {
    // 200 carries the post-write read-back report. A daemon without the
    // report answers with an empty body, which resolves to undefined.
    return request<ParamsetWriteResult | undefined>(
      `/devices/${encodeURIComponent(channelAddress)}/link-ps/${encodeURIComponent(peer)}`,
      {
        method: "PUT",
        headers: editLockHeaders(editToken),
        body: JSON.stringify(values),
      },
    );
  },
  // Test a direct link at the device: trigger the receiver's LINK
  // paramset for the sender (short/long keypress). Physically actuates the
  // receiver. The path device is the receiver's device.
  testLinkAtDevice(receiver: string, sender: string, longPress: boolean) {
    const deviceAddr = receiver.includes(":") ? receiver.slice(0, receiver.lastIndexOf(":")) : receiver;
    return request<void>(`/devices/${encodeURIComponent(deviceAddr)}/links/test`, {
      method: "POST",
      body: JSON.stringify({
        receiver_address: receiver,
        sender_address: sender,
        long_press: longPress,
      }),
    });
  },
  putParamset(
    channelAddress: string,
    paramset: "VALUES" | "MASTER",
    values: Record<string, unknown>,
    // Edit-lock token. MASTER writes are gated behind the edit lock;
    // pass the held token so the write carries X-Edit-Token. VALUES
    // writes ignore it. Omitting it on MASTER yields 423 Locked.
    editToken?: string,
  ) {
    // A MASTER write answers 200 with the post-write read-back report; a
    // VALUES write answers 202 with no body, which resolves to undefined.
    return request<ParamsetWriteResult | undefined>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/${paramset}`,
      {
        method: "PUT",
        headers: editLockHeaders(editToken),
        body: JSON.stringify(values),
      },
    );
  },
  // Channels whose MASTER description is identical to this channel's —
  // the only channels a MASTER multi-apply may target.
  async getParamsetApplyTargets(
    channelAddress: string,
  ): Promise<ParamsetApplyTarget[]> {
    const r = await request<{ items: ParamsetApplyTarget[] }>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/MASTER/apply-targets`,
    );
    return r.items;
  },
  // Apply MASTER values to several description-identical channels. The
  // edit token is the SOURCE channel's; `dryRun` reports what each target
  // would do without writing. Outcomes come back in request order.
  async applyParamsetToChannels(
    channelAddress: string,
    values: Record<string, unknown>,
    targets: string[],
    dryRun: boolean,
    editToken?: string,
  ): Promise<ParamsetApplyOutcome[]> {
    const r = await request<{ items: ParamsetApplyOutcome[] }>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/MASTER/apply-to`,
      {
        method: "POST",
        headers: editLockHeaders(editToken),
        body: JSON.stringify({ values, targets, dry_run: dryRun }),
      },
    );
    return r.items;
  },
  // Raw paramset read (unfiltered by the visibility store). Used to
  // surface configuration parameters the UISchema builder hides by
  // default — e.g. AES_ACTIVE (secured transmission), which carries the
  // `internal` ui-flag but is a legitimate operator-facing toggle.
  getParamset(channelAddress: string, paramset: "VALUES" | "MASTER") {
    return request<Record<string, unknown>>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/${paramset}`,
    );
  },
  // Have the device determine one parameter itself (the MASTER editor's
  // "Determine" button). It may start a calibration run, so it needs the
  // operator role; it sends no value, so it takes no edit-lock token.
  // Returns the value the CCU answered with; the caller stages it into the editor's working copy so dirty
  // tracking / undo keep working. Mirrors the WS `paramset.determine`
  // command, which the SPA cannot call (its WS channel is event-only).
  determineParameter(
    address: string,
    channel: number,
    paramset: "VALUES" | "MASTER" | "LINK",
    parameter: string,
  ) {
    return request<{ value: unknown }>(
      `/devices/${encodeURIComponent(address)}/channels/${channel}/paramsets/${paramset}/determine`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ parameter }),
      },
    );
  },
  setValue(address: string, channel: number, parameter: string, value: unknown) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channel}/data-points/${parameter}/value`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ value }),
      },
    );
  },
  // --- Device lifecycle -----------------------------------------
  renameDevice(address: string, name: string, includeChannels = false) {
    return request<void>(`/devices/${encodeURIComponent(address)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, include_channels: includeChannels }),
    });
  },
  renameChannel(address: string, channelNo: number, name: string) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}`,
      {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      },
    );
  },
  // setChannelRooms / setChannelFunctions replace a single channel's
  // room / function assignment sets; an empty array clears the set
  // (PATCH /devices/{addr}/channels/{no}).
  setChannelRooms(address: string, channelNo: number, rooms: string[]) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}`,
      {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ rooms }),
      },
    );
  },
  setChannelFunctions(
    address: string,
    channelNo: number,
    functions: string[],
  ) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}`,
      {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ functions }),
      },
    );
  },
  // setChannelFlags sets the operator per-channel overrides: hidden
  // (drop the channel from the operation surfaces) and/or locked (block
  // control writes). An omitted field keeps its current value.
  setChannelFlags(
    address: string,
    channelNo: number,
    flags: { hidden?: boolean; locked?: boolean },
  ) {
    return request<{ hidden: boolean; locked: boolean }>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/flags`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(flags),
      },
    );
  },
  // deleteDevice unpairs a device. reset additionally factory-resets the
  // device during removal; force removes an unreachable device even when the
  // CCU cannot complete the handshake. Both map onto the CCU delete bitmask
  // via the `reset` / `force` query flags.
  deleteDevice(
    address: string,
    opts: { reset?: boolean; force?: boolean } = {},
  ) {
    const qs = new URLSearchParams();
    if (opts.reset) qs.set("reset", "true");
    if (opts.force) qs.set("force", "true");
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<void>(
      `/devices/${encodeURIComponent(address)}${suffix}`,
      { method: "DELETE" },
    );
  },
  // List the already-paired devices the new (inbox) device may replace
  // (BidCos-RF / BidCos-Wired only). Read-only.
  async listReplaceCandidates(address: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    const r = await request<{ candidates: ReplaceCandidate[] }>(
      `/devices/${encodeURIComponent(address)}/replace-candidates${qs}`,
    );
    return r.candidates;
  },
  // Swap a paired device (oldAddress) for the new device at address
  // (admin-only). The CCU migrates links / teams / ReGa references.
  replaceDevice(address: string, oldAddress: string, central?: string) {
    return request<{
      status: string;
      old_address: string;
      new_address: string;
      central?: string;
    }>(`/devices/${encodeURIComponent(address)}/replace`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ old_address: oldAddress, ...(central ? { central } : {}) }),
    });
  },
  /**
   * Finish onboarding: the device stops being withheld from the
   * ecosystems (MQTT / Home Assistant, Matter, outbound webhooks) and is
   * published to them.
   *
   * Deliberately separate from the accept. Between the two the operator
   * names the device and places it in a room — an ecosystem that sees a
   * device first and is corrected afterwards keeps the identity it saw,
   * so releasing last is what makes that naming stick.
   */
  releaseDevice(address: string, central: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/devices/${encodeURIComponent(address)}/release${qs}`, {
      method: "POST",
    });
  },
  acceptInboxDevice(
    address: string,
    central: string,
    config?: {
      name?: string;
      include_channels?: boolean;
      rooms?: string[];
      functions?: string[];
    },
  ) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    // Only send a body when first-time configuration was supplied; an
    // empty body keeps the accept-only behaviour (backward compatible).
    const hasConfig =
      config !== undefined &&
      (config.name !== undefined ||
        config.include_channels !== undefined ||
        config.rooms !== undefined ||
        config.functions !== undefined);
    return request<void>(
      `/devices/${encodeURIComponent(address)}/accept${qs}`,
      hasConfig
        ? {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(config),
          }
        : { method: "POST" },
    );
  },
  // --- Backups --------------------------------------------------
  // centralName selects the target explicitly (multi-CCU-correct); omit
  // to back up the first registered central for backward compatibility.
  triggerBackup(centralName?: string) {
    return request<{ id: string }>(`/backups`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(centralName ? { central_name: centralName } : {}),
    });
  },
  // How the backup a trigger returned the id of is going.
  backupRun(id: string) {
    return request<BackupRun>(`/backups/${encodeURIComponent(id)}`);
  },
  listBackups() {
    return request<BackupEntry[]>(`/backups`);
  },
  // Where the daemon keeps the archives. Not derivable from the config:
  // `backup.dir` is empty in the common case, and the CCU add-on's service
  // script sets it from the CCU's own backup target at every start.
  backupStorageInfo() {
    return request<BackupStorageInfo>(`/backups/storage`);
  },
  // Deleting is unrecoverable and the daemon answers 204 with no body.
  deleteBackup(id: string) {
    return request<void>(`/backups/${encodeURIComponent(id)}`, { method: "DELETE" });
  },
  backupDownloadUrl(id: string): string {
    return `${apiBase()}/backups/${encodeURIComponent(id)}/download`;
  },
  // --- Sysvars / programs / messages ----------------------------
  // Force a re-pull of the CCU sysvar catalogue (SysVar.getAll) into the
  // hub model before reading it — without this a reload only serves the
  // daemon's periodic-poll state (up to one poll interval stale).
  fetchSysvars(central?: string) {
    const q = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/sysvars/fetch${q}`, { method: "POST" });
  },
  listSysvars() {
    return fetchAllPages<SysvarEntry>((page, perPage) =>
      request<SysvarEntry[]>(`/sysvars?page=${page}&per_page=${perPage}`),
    );
  },
  getSysvar(name: string) {
    return request<SysvarEntry>(`/sysvars/${encodeURIComponent(name)}`);
  },
  // Programs that reference a sysvar — consumed as a delete warning.
  getSysvarUsage(name: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<SysvarUsage>(`/sysvars/${encodeURIComponent(name)}/usage${qs}`);
  },
  setSysvar(name: string, value: unknown, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/sysvars/${encodeURIComponent(name)}${qs}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ value }),
    });
  },
  createSysvar(
    body: {
      name: string;
      value_type: string;
      unit?: string;
      min?: string;
      max?: string;
      description?: string;
      value_list?: string[];
      value_name_0?: string;
      value_name_1?: string;
      channel_address?: string;
    },
    central: string,
  ) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/sysvars${qs}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  patchSysvar(
    name: string,
    body: {
      name?: string;
      unit?: string;
      min?: string;
      max?: string;
      value_list?: string[];
      description?: string;
      value_name_0?: string;
      value_name_1?: string;
      is_visible?: boolean;
      is_logged?: boolean;
      channel_address?: string;
    },
    central?: string,
  ) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/sysvars/${encodeURIComponent(name)}${qs}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  deleteSysvar(name: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/sysvars/${encodeURIComponent(name)}${qs}`, {
      method: "DELETE",
    });
  },
  setDeviceRooms(address: string, rooms: string[]) {
    return request<void>(`/devices/${encodeURIComponent(address)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ rooms }),
    });
  },
  listPrograms(includeInternal = false) {
    return fetchAllPages<ProgramEntry>((page, perPage) =>
      request<ProgramEntry[]>(
        `/programs?page=${page}&per_page=${perPage}&include_internal=${includeInternal}`,
      ),
    );
  },
  executeProgram(id: string, central?: string, checkConditions = false) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<{ executed: boolean }>(
      `/programs/${encodeURIComponent(id)}/execute${qs}`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ check_conditions: checkConditions }),
      },
    );
  },
  setProgramEnabled(id: string, active: boolean, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(
      `/programs/${encodeURIComponent(id)}${qs}`,
      {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ active }),
      },
    );
  },
  deleteProgram(id: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/programs/${encodeURIComponent(id)}${qs}`, {
      method: "DELETE",
    });
  },
  listAlarmMessages() {
    return request<AlarmMessage[]>(`/alarm-messages`);
  },
  listServiceMessages() {
    return request<ServiceMessage[]>(`/service-messages`);
  },
  // Per-central hub snapshot (alarm/service message counts, inbox,
  // update). Seeds the sidebar message badge, which the hub broadcasts
  // then keep live.
  getHubDataPoints() {
    return request<HubDataPoints[]>(`/hub/data-points`);
  },
  // --- Interfaces -----------------------------------------------
  listInterfaces() {
    return request<InterfaceInfo[]>(`/interfaces`);
  },
  reconnectInterface(id: string) {
    return request<void>(
      `/interfaces/${encodeURIComponent(id)}/reconnect`,
      { method: "POST" },
    );
  },
  // --- Audit log -----------------------------------------------
  listAudit(
    p: {
      limit?: number;
      offset?: number;
      device?: string;
      since?: string;
      until?: string;
    } = {},
  ) {
    const qs = new URLSearchParams({ limit: String(p.limit ?? 200) });
    if (p.offset) qs.set("offset", String(p.offset));
    if (p.device) qs.set("device", p.device);
    if (p.since) qs.set("since", p.since);
    if (p.until) qs.set("until", p.until);
    return request<AuditEntry[]>(`/audit?${qs.toString()}`);
  },
  /**
   * The change log of one device: the device and its channels, matched
   * exactly. Open to an operator, where the whole log (`listAudit`) is
   * admin-only, so a device page shows its own history to everyone who may
   * change the device.
   */
  listDeviceAudit(
    address: string,
    p: { limit?: number; offset?: number; since?: string; until?: string } = {},
  ) {
    const qs = new URLSearchParams({ limit: String(p.limit ?? 200) });
    if (p.offset) qs.set("offset", String(p.offset));
    if (p.since) qs.set("since", p.since);
    if (p.until) qs.set("until", p.until);
    return request<AuditEntry[]>(`/devices/${encodeURIComponent(address)}/audit?${qs.toString()}`);
  },
  deviceAuditDownloadUrl(
    address: string,
    p: { limit?: number; since?: string; until?: string },
  ): string | null {
    const qs = new URLSearchParams({ format: "csv", limit: String(p.limit ?? 10000) });
    if (p.since) qs.set("since", p.since);
    if (p.until) qs.set("until", p.until);
    return host().resourceUrl(`/devices/${encodeURIComponent(address)}/audit?${qs.toString()}`);
  },
  auditDownloadUrl(p: {
    limit?: number;
    device?: string;
    since?: string;
    until?: string;
  }): string | null {
    const qs = new URLSearchParams({
      format: "csv",
      limit: String(p.limit ?? 10000),
    });
    if (p.device) qs.set("device", p.device);
    if (p.since) qs.set("since", p.since);
    if (p.until) qs.set("until", p.until);
    // null where the host cannot hand the browser a daemon URL (the web
    // component inside Home Assistant): the export is then not offered.
    return host().resourceUrl(`/audit?${qs.toString()}`);
  },
  // --- Software bill of materials (Licenses page) ----------------
  // A dev build carries no SBOM and answers 404 — a property of the
  // build, not an error the Licenses page should surface as a failure.
  // Resolves to null in that case; re-throws ApiError for anything else.
  async getSBOM(): Promise<unknown | null> {
    try {
      return await request<unknown>(`/sbom`);
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) return null;
      throw err;
    }
  },
  sbomDownloadUrl(): string {
    return `${apiBase()}/sbom?download=1`;
  },
  // --- Per-user preferences ----------------------------------
  // Values are opaque JSON owned by the SPA. getPreference resolves to
  // null when the key is unset: the daemon answers 200 with a null
  // value. The 404 branch below covers daemons older than API 5.15.0,
  // which reported an unset key as not-found.
  async getPreference<T = unknown>(key: string): Promise<T | null> {
    try {
      const r = await request<{ key: string; value: T }>(
        `/me/preferences/${encodeURIComponent(key)}`,
      );
      return r.value;
    } catch (err) {
      if (err instanceof ApiError && err.status === 404) return null;
      throw err;
    }
  },
  async putPreference(key: string, value: unknown): Promise<void> {
    await request<void>(`/me/preferences/${encodeURIComponent(key)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(value),
    });
  },
  async deletePreference(key: string): Promise<void> {
    await request<void>(`/me/preferences/${encodeURIComponent(key)}`, {
      method: "DELETE",
    });
  },
  // Replace the daemon's TLS certificate at runtime (admin). The PEM
  // cert + key are sent as multipart/form-data; the certificate
  // hot-reloads so the API and SPA are re-secured without a restart.
  async uploadTLSCertificate(certPEM: File | Blob, keyPEM: File | Blob) {
    const form = new FormData();
    form.append("cert", certPEM);
    form.append("key", keyPEM);
    await request<void>(`/admin/tls/certificate`, {
      method: "POST",
      body: form,
    });
  },
  // Imports an externally-supplied .sbk. The daemon inspects the archive
  // before storing it and answers 422 when it is not a CCU backup, so the
  // caller can surface a precise reason rather than a generic failure.
  async uploadBackup(file: File | Blob) {
    const form = new FormData();
    form.append("file", file);
    return request<BackupEntry & { firmware_version?: string; product?: string }>(
      `/backups/upload`,
      { method: "POST", body: form },
    );
  },
  // --- Device firmware files a CCU stores (admin) ---------------
  async listDeviceFirmwareFiles(central: string) {
    const r = await request<{ items: DeviceFirmwareFileEntry[] }>(
      `/device-firmware/${encodeURIComponent(central)}`,
    );
    return r.items;
  },
  uploadDeviceFirmwareFile(central: string, file: File) {
    const form = new FormData();
    form.append("file", file);
    return request<DeviceFirmwareFileChange>(`/device-firmware/${encodeURIComponent(central)}`, {
      method: "POST",
      body: form,
    });
  },
  deleteDeviceFirmwareFile(central: string, id: string) {
    return request<DeviceFirmwareFileChange>(
      `/device-firmware/${encodeURIComponent(central)}/${encodeURIComponent(id)}`,
      { method: "DELETE" },
    );
  },
  /** Firmware eQ-3 publishes that is newer than what devices of the central run. */
  async listDeviceFirmwareOffers(central: string) {
    const r = await request<{ items: DeviceFirmwareOffer[] }>(
      `/device-firmware/${encodeURIComponent(central)}/downloads`,
    );
    return r.items;
  },
  downloadDeviceFirmwareFile(central: string, name: string) {
    return request<DeviceFirmwareFileChange>(
      `/device-firmware/${encodeURIComponent(central)}/downloads`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name }),
      },
    );
  },
  async getDeviceFirmwareChangelog(central: string, id: string) {
    const r = await request<{ text: string }>(
      `/device-firmware/${encodeURIComponent(central)}/${encodeURIComponent(id)}/changelog`,
    );
    return r.text;
  },
  // --- Refresh devices (CCU re-pull) ---------------------------
  refreshDevices() {
    return request<void>(`/devices/refresh`, { method: "POST" });
  },
  // --- Users (admin) -------------------------------------------
  listUsers() {
    return request<UserListEntry[]>(`/auth/users`);
  },
  // --- Edit-session locking ------------------------------------
  openEditSession(key: string, subject?: string) {
    return request<EditSessionResponse>(`/sessions/edit`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ key, subject }),
    });
  },
  heartbeatEditSession(s: EditSessionResponse) {
    return request<EditSessionResponse>(`/sessions/edit/heartbeat`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(s),
    });
  },
  closeEditSession(s: EditSessionResponse) {
    return request<void>(`/sessions/edit`, {
      method: "DELETE",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(s),
    });
  },
  takeOverEditSession(key: string) {
    return request<void>(`/sessions/edit/take-over`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ key }),
    });
  },
  // --- Rooms / Functions (read-only) ---------------------------
  listRooms() {
    return request<RoomEntry[]>(`/rooms`);
  },
  listFunctions() {
    return request<FunctionEntry[]>(`/functions`);
  },
  // Room / function entity CRUD (CCU-side). `central` is required when
  // more than one CCU is configured.
  createRoom(name: string, central?: string) {
    return request<{ id: number; name: string }>(`/rooms`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, ...(central ? { central } : {}) }),
    });
  },
  renameRoom(name: string, newName: string, central?: string) {
    return request<void>(`/rooms/${encodeURIComponent(name)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ new_name: newName, ...(central ? { central } : {}) }),
    });
  },
  deleteRoom(name: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/rooms/${encodeURIComponent(name)}${qs}`, {
      method: "DELETE",
    });
  },
  createFunction(name: string, central?: string) {
    return request<{ id: number; name: string }>(`/functions`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ name, ...(central ? { central } : {}) }),
    });
  },
  renameFunction(name: string, newName: string, central?: string) {
    return request<void>(`/functions/${encodeURIComponent(name)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ new_name: newName, ...(central ? { central } : {}) }),
    });
  },
  deleteFunction(name: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/functions/${encodeURIComponent(name)}${qs}`, {
      method: "DELETE",
    });
  },
  setDeviceFunctions(address: string, functions: string[]) {
    return request<void>(`/devices/${encodeURIComponent(address)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ functions }),
    });
  },
  // --- Areas (operator-defined room groupings above CCU rooms) --
  // A floor, a shed, a terrace roof — distinct from alarm zones. One
  // area per room; assigning a room moves it off any prior area.
  listAreas() {
    return request<Area[]>(`/areas`);
  },
  createArea(area: Area) {
    return request<Area>(`/areas`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(area),
    });
  },
  putArea(id: string, area: Area) {
    return request<void>(`/areas/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(area),
    });
  },
  deleteArea(id: string) {
    return request<void>(`/areas/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },
  // Full-set replace: rooms omitted from `refs` are unassigned from the
  // area, and a room already on ANOTHER area moves to this one.
  putAreaRooms(id: string, refs: AreaRoomRef[]) {
    return request<void>(`/areas/${encodeURIComponent(id)}/rooms`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(refs),
    });
  },
  // --- Inbox (pending pairings) --------------------------------
  listInbox() {
    return request<InboxDevice[]>(`/inbox`);
  },
  // --- Daemon configuration ------------------------------------
  config() {
    return request<ConfigSnapshot>(`/config`);
  },
  // --- Diagnostics ----------------------------------------------
  health() {
    // The daemon answers 503 with a complete snapshot once every
    // interface component is unhealthy — one CCU offline or rebooting is
    // enough. That is the outage Diagnostics and the connectivity lights
    // exist to explain, so the body is the payload, not an error.
    return request<HealthSnapshot>(`/health`, {}, [503]);
  },
  incidents() {
    return request<Incident[] | null>(`/incidents`).then((v) => v ?? []);
  },
  getWarnings() {
    return request<{ items: Warning[] }>(`/warnings`).then(
      (v) => v.items ?? [],
    );
  },
  silenceWarning(id: string, days: 1 | 7 | 90) {
    return request<void>(`/warnings/${encodeURIComponent(id)}/silence`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ days }),
    });
  },
  unsilenceWarning(id: string) {
    return request<void>(`/warnings/${encodeURIComponent(id)}/silence`, {
      method: "DELETE",
    });
  },
  // --- Diagnostics --------------------------------------------
  diagnostics(anonymize: boolean = true) {
    const q = anonymize ? "?anonymize=1" : "?anonymize=0";
    return request<DiagnosticsEnvelope>(`/diagnostics${q}`);
  },
  rssiInfo() {
    return request<RSSIMatrix>(`/diagnostics/rssi`);
  },
  // BidCos-RF pairwise reception matrix, one entry per central. A central
  // whose read failed is still listed, with `error` set.
  async rssiMatrix(): Promise<RSSIMatrixCentral[]> {
    const r = await request<{ items: RSSIMatrixCentral[] }>(
      `/diagnostics/rssi/matrix`,
    );
    return r.items;
  },
  // One verdict per BidCos-RF device on the interface it is assigned to.
  // `marginDb` is how much stronger another one has to receive the device
  // before the verdict is to move it. Reads only.
  async receiverProposal(marginDb: number): Promise<ReceiverProposal[]> {
    const qs = new URLSearchParams({ margin_db: String(marginDb) });
    const r = await request<{ items: ReceiverProposal[] }>(
      `/diagnostics/rssi/receiver-proposal?${qs.toString()}`,
    );
    return r.items;
  },
  listLogLevels() {
    return request<LogLevelsResponse>(`/diagnostics/log-levels`);
  },
  setLogLevel(path: string, level: string, ttl_seconds: number = 0) {
    return request<void>(
      `/diagnostics/log-levels/${encodeURIComponent(path)}`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ level, ttl_seconds }),
      },
    );
  },
  resetLogLevel(path: string) {
    return request<void>(
      `/diagnostics/log-levels/${encodeURIComponent(path)}`,
      { method: "DELETE" },
    );
  },
  listCaptures() {
    return request<CaptureSummary[] | null>(`/diagnostics/capture`).then(
      (v) => v ?? [],
    );
  },
  startCapture(opts: {
    duration_seconds?: number;
    log_levels?: Record<string, string>;
    anonymise?: boolean;
  }) {
    return request<CaptureSummary>(`/diagnostics/capture`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(opts),
    });
  },
  stopCapture(id: string) {
    return request<CaptureSummary>(
      `/diagnostics/capture/${encodeURIComponent(id)}/stop`,
      { method: "POST" },
    );
  },
  captureDownloadURL(id: string): string {
    return `${apiBase()}/diagnostics/capture/${encodeURIComponent(id)}/download`;
  },
  // --- RPC traffic recording -----------------------------------
  listRpcRecordings() {
    return request<RpcRecordingStatus[]>(`/diagnostics/rpc-recording`).then(
      (v) => v ?? [],
    );
  },
  startRpcRecording(
    centrals?: string[],
    durationSeconds?: number,
    randomize?: boolean,
  ) {
    const body: Record<string, unknown> = {};
    if (centrals !== undefined) body.centrals = centrals;
    if (durationSeconds !== undefined) body.duration_seconds = durationSeconds;
    if (randomize !== undefined) body.randomize = randomize;
    return request<RpcRecordingStatus[]>(`/diagnostics/rpc-recording`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }).then((v) => v ?? []);
  },
  stopRpcRecording(centrals?: string[]) {
    return request<RpcRecordingStatus[]>(`/diagnostics/rpc-recording/stop`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ centrals }),
    }).then((v) => v ?? []);
  },
  rpcRecordingDownloadUrl(central: string, format?: "map" | "golden"): string {
    const base = `${apiBase()}/diagnostics/rpc-recording/${encodeURIComponent(central)}/download`;
    return format ? `${base}?format=${encodeURIComponent(format)}` : base;
  },
  // --- Diagnostic log viewer ----------------------------------
  async getLogs(p: { limit?: number; minLevel?: string } = {}): Promise<{ last_seq: number; records: LogRecord[] }> {
    const qs = new URLSearchParams();
    if (p.limit !== undefined) qs.set("limit", String(p.limit));
    if (p.minLevel) qs.set("min_level", p.minLevel);
    const q = qs.toString() ? `?${qs.toString()}` : "";
    return request<{ last_seq: number; records: LogRecord[] }>(`/diagnostics/logs${q}`);
  },
  async getDefaultLogLevel(): Promise<string> {
    const r = await request<{ default: string }>(`/diagnostics/log-level`);
    return r.default;
  },
  async setDefaultLogLevel(level: string): Promise<string> {
    const r = await request<{ default: string }>(`/diagnostics/log-level`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ level }),
    });
    return r.default;
  },
  logsDownloadUrl(p: { limit: number; minLevel?: string }): string {
    const qs = new URLSearchParams({ download: "1", format: "ndjson", limit: String(p.limit) });
    if (p.minLevel) qs.set("min_level", p.minLevel);
    return `${apiBase()}/diagnostics/logs?${qs.toString()}`;
  },
  logsStreamUrl(p: { since?: number; minLevel?: string }): string {
    const qs = new URLSearchParams();
    if (p.since !== undefined) qs.set("since", String(p.since));
    if (p.minLevel) qs.set("min_level", p.minLevel);
    const q = qs.toString() ? `?${qs.toString()}` : "";
    return `${apiBase()}/diagnostics/logs/stream${q}`;
  },
  // --- CCU diagnostic reports (ADR 0098) ---------------------
  async listCCUReports(f: { central?: string; kind?: string; code?: string } = {}): Promise<CCUReportHead[]> {
    const qs = new URLSearchParams();
    if (f.central) qs.set("central", f.central);
    if (f.kind) qs.set("kind", f.kind);
    if (f.code) qs.set("code", f.code);
    const q = qs.toString() ? `?${qs.toString()}` : "";
    const r = await request<{ items?: CCUReportHead[] }>(`/diagnostic-reports${q}`);
    return r?.items ?? [];
  },
  getCCUReport(id: string, variant: CCUReportVariant = "public"): Promise<CCUReport> {
    return request<CCUReport>(`/diagnostic-reports/${encodeURIComponent(id)}?variant=${variant}&format=json`);
  },
  /** The report's Markdown rendering: the issue text for the public variant. */
  async getCCUReportMarkdown(id: string, variant: CCUReportVariant = "public"): Promise<string> {
    const body = await request<unknown>(
      `/diagnostic-reports/${encodeURIComponent(id)}?variant=${variant}&format=markdown`,
      { headers: { Accept: "text/markdown" } },
    );
    return typeof body === "string" ? body : "";
  },
  /** Cuts a report of the central's rolling record now; answers its full variant. */
  cutCCUReport(req: CCUReportCutRequest): Promise<CCUReport> {
    return request<CCUReport>(`/diagnostic-reports`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  // --- System admin -------------------------------------------
  getStartupCapture() {
    return request<{
      enabled: boolean;
      duration_seconds: number;
      anonymise: boolean;
    }>(`/system/startup-capture`);
  },
  putStartupCapture(cfg: {
    enabled: boolean;
    duration_seconds: number;
    anonymise: boolean;
  }) {
    return request<typeof cfg>(`/system/startup-capture`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(cfg),
    });
  },
  restartDaemon() {
    return request<{ status: string; at: string }>(`/system/restart`, {
      method: "POST",
    });
  },
  getRestartPending() {
    return request<{ pending: boolean; fields: string[] }>(`/system/restart-pending`);
  },
  // Config field paths changed since the daemon started (boot diff).
  getConfigChanges() {
    return request<{ fields: string[] }>(`/system/config-changes`);
  },
  // Per-central fleet metadata (name/host/availability/model/version/
  // config-URL/configured interfaces) for the read-only cross-CCU
  // overview (Fleet.svelte). Reflects runtime-added CCUs live.
  async getSystemCCUs(): Promise<SystemCCUEntry[]> {
    const r = await request<{ entries: SystemCCUEntry[] }>(`/system/ccu`);
    return r.entries;
  },
  // The shipped feature catalog: what every system variant offers, per
  // access path. Static data, read by the Features page.
  getFeatureCatalog(): Promise<FeatureCatalog> {
    return request<FeatureCatalog>(`/system/feature-catalog`);
  },
  // Read-only heating-group roster, grouped by central. Groups
  // themselves are read from the CCU's groups.gson; create/edit/delete
  // runs through the CCU jpages proxy, not this surface (ADR 0055).
  async getGroups(central?: string): Promise<GroupCentralEntry[]> {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    const r = await request<{ entries: GroupCentralEntry[] }>(`/groups${qs}`);
    return r.entries;
  },
  // Heating-group administration via the CCU jpages proxy. `central`
  // selects the target CCU (optional when only one is configured).
  groupTypes(central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<{ types: GroupTypeEntry[] }>(`/groups/types${qs}`).then(
      (r) => r.types,
    );
  },
  groupSuitableMembers(typeId: string, central?: string) {
    const qs =
      `?type_id=${encodeURIComponent(typeId)}` +
      (central ? `&central=${encodeURIComponent(central)}` : "");
    return request<SuitableMembersResponse>(`/groups/suitable-members${qs}`);
  },
  createGroup(req: CreateGroupRequest, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<GroupEntry>(`/groups${qs}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  updateGroup(id: number, req: UpdateGroupRequest, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/groups/${id}${qs}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  deleteGroup(id: number, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/groups/${id}${qs}`, { method: "DELETE" });
  },
  // --- CCU system (firmware) update ----------------------------
  getSystemUpdate() {
    return request<SystemUpdateEntry[]>(`/system/update`);
  },
  // backupFirst takes a full CCU backup before the update and aborts the
  // update if it fails, so the call can block for minutes.
  installSystemUpdate(central?: string, backupFirst = false) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/system/update/install${qs}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ backup_first: backupFirst }),
    });
  },
  // --- Add-on self-update (ADR 0057) ----------------------------
  // Capability-gated: `getAddonUpdateStatus` always answers (supported:
  // false everywhere on platforms without the firmware installer), but
  // check/install answer 404 there — the SPA only calls them once the
  // `addon_self_update` info capability is present.
  getAddonUpdateStatus() {
    return request<AddonUpdateStatus>(`/system/addon-update`);
  },
  checkAddonUpdate() {
    return request<void>(`/system/addon-update/check`, { method: "POST" });
  },
  installAddonUpdate() {
    return request<void>(`/system/addon-update/install`, { method: "POST" });
  },
  // --- CCU maintenance -----------------------------------------
  // Reboot one CCU host (admin-only). This reboots the CCU hardware, not
  // the OpenCCU-Loom daemon; the southbound connection drops for the reboot
  // and recovers automatically.
  rebootCCU(central: string) {
    return request<void>(
      `/system/ccu/${encodeURIComponent(central)}/reboot`,
      { method: "POST" },
    );
  },
  // Writes a CCU's astro reference position. 204 on success; the daemon
  // only returns success after the CCU read the values back unchanged.
  setCCUPosition(central: string, longitude: number, latitude: number) {
    return request<void>(`/system/ccu/${encodeURIComponent(central)}/position`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ longitude, latitude }),
    });
  },
  // Host power and boot mode. Each answers 202 once the CCU accepted the
  // request; the box goes down a moment later, so a client must not wait
  // for the central to stay reachable.
  poweroffCCU(central: string) {
    return request<void>(`/system/ccu/${encodeURIComponent(central)}/poweroff`, { method: "POST" });
  },
  ccuSafeMode(central: string) {
    return request<void>(`/system/ccu/${encodeURIComponent(central)}/safe-mode`, { method: "POST" });
  },
  ccuRecoveryMode(central: string) {
    return request<void>(`/system/ccu/${encodeURIComponent(central)}/recovery-mode`, { method: "POST" });
  },
  // --- Messages: ack / clear -----------------------------------
  ackAlarm(id: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(
      `/alarm-messages/${encodeURIComponent(id)}/ack${qs}`,
      { method: "POST" },
    );
  },
  ackService(id: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(
      `/service-messages/${encodeURIComponent(id)}/ack${qs}`,
      { method: "POST" },
    );
  },
  ackAllAlarms(central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<{ acknowledged: number }>(`/alarm-messages/ack-all${qs}`, {
      method: "POST",
    });
  },
  ackAllServices(central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<{ acknowledged: number }>(`/service-messages/ack-all${qs}`, {
      method: "POST",
    });
  },
  // --- Service messages: permanent suppression ------------------
  disableService(id: string, central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(
      `/service-messages/${encodeURIComponent(id)}/disable${qs}`,
      { method: "POST" },
    );
  },
  listSuppressedServices() {
    return request<SuppressedServiceMessage[]>(`/service-messages/suppressed`);
  },
  unsuppressService(
    body: { interface?: string; channel: string; parameter?: string },
    central?: string,
  ) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<void>(`/service-messages/unsuppress${qs}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  // --- Backup restore ------------------------------------------
  restoreBackup(id: string) {
    return request<{ id: string }>(
      `/backups/${encodeURIComponent(id)}/restore`,
      { method: "POST" },
    );
  },
  // --- Central links (key events reported to the CCU) ---------
  centralLinksStatus(address: string) {
    return request<CentralLinksStatus>(
      `/devices/${encodeURIComponent(address)}/central-links`,
    );
  },
  createCentralLinks(address: string, channel?: string) {
    const qs = channel ? `?channel=${encodeURIComponent(channel)}` : "";
    return request<CentralLinksReport>(
      `/devices/${encodeURIComponent(address)}/central-links${qs}`,
      { method: "POST" },
    );
  },
  removeCentralLinks(address: string, channel?: string) {
    const qs = channel ? `?channel=${encodeURIComponent(channel)}` : "";
    return request<CentralLinksReport>(
      `/devices/${encodeURIComponent(address)}/central-links${qs}`,
      { method: "DELETE" },
    );
  },
  // --- Firmware update -----------------------------------------
  // The 202 body carries `duty_cycle_warning` (interface duty cycle in
  // percent) only when the device's radio interface is saturated — the
  // update is scheduled regardless; the field is advisory.
  updateFirmware(address: string) {
    return request<{ status: string; duty_cycle_warning?: number }>(
      `/devices/${encodeURIComponent(address)}/firmware/update`,
      { method: "POST" },
    );
  },
  // Re-transmit the centrally stored configuration to a device after a
  // factory reset (admin-only; HmIP-RF / BidCos-RF only). The CCU runs
  // the transfer asynchronously — watch CONFIG_PENDING for progress.
  restoreDeviceConfig(address: string) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/config/restore`,
      { method: "POST" },
    );
  },
  // Rebuild a device's stored MASTER configuration from its descriptions
  // (admin-only). `dryRun` reads and reports without writing.
  async repairDeviceConfig(
    address: string,
    dryRun: boolean,
    channels?: string[],
  ): Promise<ConfigRepairOutcome[]> {
    const body: { dry_run: boolean; channels?: string[] } = { dry_run: dryRun };
    if (channels && channels.length > 0) body.channels = channels;
    const r = await request<{ items: ConfigRepairOutcome[] }>(
      `/devices/${encodeURIComponent(address)}/config/repair`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
      },
    );
    return r.items;
  },
  // Drop the BidCos interface process's cached configuration for the
  // device (admin-only; gate on DeviceSummary.config_cache_clear_supported).
  clearDeviceConfigCache(address: string) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/config/cache-clear`,
      { method: "POST" },
    );
  },
  // Pin a BidCos-RF device to one RF interface (admin-only). `roaming`
  // lets the daemon re-assign it by signal strength on its own.
  assignRFInterface(address: string, interfaceAddress: string, roaming: boolean) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/rf-interface`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ interface_address: interfaceAddress, roaming }),
      },
    );
  },
  // Run the CCU's per-device communication / function test (radio test
  // frame + ACK); blocks until complete or the poll window elapses.
  testDeviceCommunication(address: string) {
    return request<CommunicationTestResult>(
      `/devices/${encodeURIComponent(address)}/test`,
      { method: "POST" },
    );
  },
  // List the team channels a channel may be assigned to (same team tag).
  async teamCandidates(address: string, channelNo: number) {
    const r = await request<{ candidates: TeamCandidate[] }>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/team-candidates`,
    );
    return r.candidates;
  },
  // Assign a channel to a team; null/empty team resets to default.
  setChannelTeam(address: string, channelNo: number, team: string | null) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/team`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ team }),
      },
    );
  },
  // Ask a CCU to fetch a firmware image onto the central (admin-only).
  // central is optional for single-CCU deployments.
  downloadSystemFirmware(url: string, central?: string) {
    return request<void>(`/system/firmware/download`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(central ? { url, central } : { url }),
    });
  },
  // Force a re-read of per-device firmware data from every CCU so the
  // firmware overview reflects updates the CCU performed, without
  // waiting for the next scheduled poll. Synchronous 204.
  refreshFirmwareData() {
    return request<void>(`/devices/firmware/refresh`, { method: "POST" });
  },
  // --- Paramset export / import --------------------------------
  exportParamset(
    channelAddress: string,
    paramset: "VALUES" | "MASTER",
  ) {
    return request<Record<string, unknown>>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/${paramset}`,
    );
  },
  importParamset(
    channelAddress: string,
    paramset: "VALUES" | "MASTER",
    values: Record<string, unknown>,
  ) {
    return request<void>(
      `/devices/${encodeURIComponent(channelAddress)}/paramsets/${paramset}`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(values),
      },
    );
  },
  // --- Schedules -----------------------------------------------
  // Device-level: resolves the schedule channel automatically. Use
  // these from the device-detail tab unless a specific channel is
  // already known (legacy callers / scripts).
  getDeviceSchedule(address: string) {
    return request<ClimateSchedule>(
      `/devices/${encodeURIComponent(address)}/schedule`,
    );
  },
  putDeviceSchedule(address: string, schedule: ClimateSchedule) {
    return request<void>(`/devices/${encodeURIComponent(address)}/schedule`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(schedule),
    });
  },
  setDeviceActiveProfile(address: string, profile: string) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/schedule/active-profile`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ profile }),
      },
    );
  },
  // Channel-level (kept for back-compat).
  getSchedule(address: string, channelNo: number) {
    return request<ClimateSchedule>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/schedule`,
    );
  },
  putSchedule(address: string, channelNo: number, schedule: ClimateSchedule) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/schedule`,
      {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(schedule),
      },
    );
  },
  setActiveProfile(address: string, channelNo: number, profile: string) {
    return request<void>(
      `/devices/${encodeURIComponent(address)}/channels/${channelNo}/schedule/active-profile`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ profile }),
      },
    );
  },
  // --- Install mode --------------------------------------------
  // Install mode on the CCU is per-interface only (there is no CCU-wide
  // toggle). The operator opens teach-in on a single radio (BidCos-RF /
  // HmIP-RF, etc.), mirroring the CCU WebUI's interface-selective pairing.
  // `deviceAddress` requests targeted pairing (e.g. by serial).
  async listInstallModeInterfaces() {
    return request<InstallModeInterfaceEntry[]>(`/install-mode/interfaces`);
  },
  // Scan the wired bus (BidCos-Wired) for new devices; the found
  // devices join the inbox for acceptance.
  async searchWiredDevices(iface: string, central?: string) {
    return request<{ central: string; interface: string; found: number }>(
      `/install-mode/search`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          interface: iface,
          ...(central ? { central } : {}),
        }),
      },
    );
  },
  // The optional values travel as one options object: `central` joined
  // them, and a positional parameter would have silently shifted every
  // trailing argument of an existing caller. `central` disambiguates two
  // centrals that expose the same interface name; without it the daemon
  // picks the first matching entry across all centrals.
  async setInstallModeInterface(
    iface: string,
    active: boolean,
    opts: {
      seconds?: number;
      deviceAddress?: string;
      central?: string;
      local?: { sgtin: string; key: string };
    } = {},
  ) {
    const { seconds, deviceAddress, central, local } = opts;
    await request<void>(`/install-mode/interfaces`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        interface: iface,
        active,
        ...(central ? { central } : {}),
        ...(seconds ? { seconds } : {}),
        ...(deviceAddress ? { device_address: deviceAddress } : {}),
        ...(local ? { sgtin: local.sgtin, key: local.key } : {}),
      }),
    });
    return api.listInstallModeInterfaces();
  },
  // Open a targeted pairing window for a single device address (serial),
  // mirroring the CCU WebUI's serial-targeted teach-in.
  async pairDeviceInstallMode(address: string, seconds?: number) {
    await request<void>(`/devices/${encodeURIComponent(address)}/install-mode`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(seconds ? { seconds } : {}),
    });
  },
  // --- Visibility / un_ignore ---------------------------------
  listVisibilityUnIgnore() {
    return request<UnIgnoreListResponse>(`/visibility/unignore`);
  },
  listVisibilityUnIgnoreCandidates(includeMaster = false) {
    return request<UnIgnoreCandidateList>(
      `/visibility/unignore/candidates?include_master=${includeMaster}`,
    );
  },
  putVisibilityUnIgnore(req: UnIgnoreUpdateRequest) {
    return request<UnIgnoreUpdateResponse>(`/visibility/unignore`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  // --- Schedules ----------------------------------------------
  // Fleet-wide overview of devices that carry a week schedule. The
  // counterpart to listAllLinks; type-derived server-side, so it costs
  // no CCU traffic.
  // One entry per week schedule; `device` narrows the list to one device,
  // which can carry two (HmIP-WGT: heating and switching).
  listSchedules(device?: string) {
    const query = device ? `?device=${encodeURIComponent(device)}` : "";
    return request<{ items: ScheduleDeviceSummary[] }>(`/schedules${query}`);
  },
  // --- Surface profiles ---------------------------------------
  // The registry plus the resolved visibility of the live profile.
  // Read by the navigation on boot and by the profile editor.
  getUISurfaces() {
    return request<SurfacesResponse>(`/ui/surfaces`);
  },
  // Admin-only. Returns the new state, so the caller never has to
  // re-read to learn what the daemon actually stored (it drops
  // redundant entries and unknown ids on the way in).
  putUISurfaces(req: SurfacesRequest) {
    return request<SurfacesResponse>(`/ui/surfaces`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  // --- Live config edit ---------------------------------------
  // GET /config/schema returns the typed field schema + the
  // section list the SPA renders as tabs.
  getConfigSchema() {
    return request<ConfigSchemaResponse>(`/config/schema`);
  },
  getEffectiveConfig() {
    return request<EffectiveConfigResponse>(`/config/effective`);
  },
  // Per-section CRUD. Section payload is free-form JSON shaped
  // like the matching Go struct (see assets/openapi.yaml).
  getConfigSection<T = unknown>(section: string) {
    return request<T>(`/config/sections/${encodeURIComponent(section)}`);
  },
  putConfigSection<T = unknown>(section: string, value: T) {
    return request<{
      section: string;
      version: number;
      updated_at: string;
      restart_required: boolean;
      // Whether the running daemon took the change without a restart.
      // False on its own is not a failure — most sections have no
      // subsystem that can rebuild itself. It is false with an
      // apply_error when one that could have refused.
      applied: boolean;
      apply_error?: string;
    }>(`/config/sections/${encodeURIComponent(section)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(value),
    });
  },
  deleteConfigSection(section: string) {
    return request<void>(`/config/sections/${encodeURIComponent(section)}`, {
      method: "DELETE",
    });
  },
  resetConfigField(path: string) {
    return request<void>(`/config/fields/${encodeURIComponent(path)}`, {
      method: "DELETE",
    });
  },
  // Trigger an atomic MQTT-stack rebuild from the live config. The
  // new broker connection is established before the previous one is
  // torn down; on failure the previous stack continues to serve.
  reloadMQTT() {
    return request<{ reloaded: boolean; took_ms: number }>(`/admin/mqtt/reload`, {
      method: "POST",
    });
  },
  // Clear CCU-derived in-memory and on-disk caches. Does NOT touch
  // config, visibility, auth, or Matter state. 200 = full success,
  // 502 = partial (report still in body), 503 = feature unavailable.
  clearCache(body: {
    kind: "global" | "central" | "interface" | "device";
    central?: string;
    interface?: string;
    device?: string;
  }) {
    return request<CacheClearReport>(`/admin/cache/clear`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  // Per-(central,interface) circuit-breaker + connection-state snapshot.
  // Optionally scoped to one central.
  getReliability(central?: string) {
    const qs = central ? `?central=${encodeURIComponent(central)}` : "";
    return request<ReliabilityRow[]>(`/diagnostics/reliability${qs}`);
  },
  // Persistent VALUES-cache statistics (row count, byte size, cumulative
  // restore/cast/gc/flush counters since process start). See ADR 0019.
  getValuesCacheStats() {
    return request<ValuesCacheStats>(`/admin/values-cache/stats`);
  },
  // Drop every row from the persistent VALUES cache, or — when `address`
  // is given — only the rows for that one device.
  resetValuesCache(address?: string) {
    if (address) {
      return request<void>(
        `/devices/${encodeURIComponent(address)}/values-cache/reset`,
        { method: "POST" },
      );
    }
    return request<void>(`/admin/values-cache/reset`, { method: "POST" });
  },
  // User CRUD ----------------------------------------------------
  listUsersV2() {
    return request<UserSummaryV2[]>(`/users`);
  },
  createUser(body: { username: string; password: string; role: string }) {
    return request<{ subject: string; role: string }>(`/users`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  updateUser(subject: string, body: { password?: string; role?: string }) {
    return request<void>(`/users/${encodeURIComponent(subject)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  deleteUser(subject: string) {
    return request<void>(`/users/${encodeURIComponent(subject)}`, {
      method: "DELETE",
    });
  },
  listSessions() {
    return request<SessionPrincipal[]>(`/auth/sessions`);
  },
  endSessions(scheme: string, subject: string) {
    const q = new URLSearchParams({ scheme, subject });
    return request<{ ended: number }>(`/auth/sessions?${q}`, { method: "DELETE" });
  },
  // Token CRUD ---------------------------------------------------
  listTokensV2() {
    return request<TokenSummaryV2[]>(`/auth/tokens/v2`);
  },
  createTokenV2(body: { subject: string; role: string }) {
    return request<{ token: string; fingerprint: string }>(`/auth/tokens/v2`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  deleteTokenV2(fingerprint: string) {
    return request<void>(
      `/auth/tokens/v2/${encodeURIComponent(fingerprint)}`,
      { method: "DELETE" },
    );
  },
  // Client token pairing (ADR 0076) -------------------------------
  async listPairingRequests(): Promise<PairingView[]> {
    const r = await request<{ items: PairingView[] }>(`/pairing-requests`);
    return r.items;
  },
  // The typed code IS the authentication of the approval; a wrong code
  // rejects the request server-side (409) rather than merely failing the
  // call, so the caller must tell the operator the request is now gone.
  approvePairing(id: string, code: string) {
    return request<void>(`/pairing-requests/${encodeURIComponent(id)}/approve`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ code }),
    });
  },
  rejectPairing(id: string) {
    return request<void>(`/pairing-requests/${encodeURIComponent(id)}/reject`, {
      method: "POST",
    });
  },
  // How one device stands on the north-bound planes (capability
  // projection.v1).
  deviceProjection(address: string) {
    return request<DeviceProjection>(`/devices/${encodeURIComponent(address)}/projection`);
  },
  // Centrals CRUD ------------------------------------------------
  listCentralsV2() {
    return request<CentralRow[]>(`/centrals`);
  },
  getCentralV2(name: string) {
    return request<CentralRow>(`/centrals/${encodeURIComponent(name)}`);
  },
  createCentralV2(row: CentralRow) {
    return request<{ name: string }>(`/centrals`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(row),
    });
  },
  updateCentralV2(name: string, row: CentralRow) {
    return request<void>(`/centrals/${encodeURIComponent(name)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(row),
    });
  },
  deleteCentralV2(name: string) {
    return request<void>(`/centrals/${encodeURIComponent(name)}`, {
      method: "DELETE",
    });
  },
  // Taxonomies: every central's trees of rooms, functions and other enums.
  getTaxonomy() {
    return request<TaxonomyResponse>(`/taxonomy`);
  },
  createTaxonomyNode(central: string, enumId: string, name: string, parentPath = "") {
    return request<{ path: string }>(
      `/taxonomy/${encodeURIComponent(central)}/${encodeURIComponent(enumId)}/nodes`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(parentPath ? { name, parent_path: parentPath } : { name }),
      },
    );
  },
  // `parent_path` "" moves the node to the root; absent leaves it where it is.
  updateTaxonomyNode(
    central: string,
    enumId: string,
    path: string,
    change: { name?: string; parent_path?: string; position?: number },
  ) {
    return request<void>(
      `/taxonomy/${encodeURIComponent(central)}/${encodeURIComponent(enumId)}/nodes?path=${encodeURIComponent(path)}`,
      {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(change),
      },
    );
  },
  deleteTaxonomyNode(central: string, enumId: string, path: string) {
    return request<void>(
      `/taxonomy/${encodeURIComponent(central)}/${encodeURIComponent(enumId)}/nodes?path=${encodeURIComponent(path)}`,
      { method: "DELETE" },
    );
  },
  // Assign by node reference (`room/eg/kueche`), which names one of two
  // nodes that share a display name.
  setDeviceTaxonomyPaths(address: string, change: { room_paths?: string[]; function_paths?: string[] }) {
    return request<void>(`/devices/${encodeURIComponent(address)}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(change),
    });
  },
  setChannelTaxonomyPaths(
    address: string,
    channelNo: number,
    change: { room_paths?: string[]; function_paths?: string[] },
  ) {
    return request<void>(`/devices/${encodeURIComponent(address)}/channels/${channelNo}`, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(change),
    });
  },
  // Onboarding: probe an address, pair with an openccu-lite box -----
  // `setup` addresses the session-less first-run variants.
  probeCentral(req: CentralProbeRequest, setup = false) {
    return request<CentralProbeResult>(`${setup ? "/setup" : "/centrals"}/probe`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  startCentralPairing(req: CentralPairingRequest, setup = false) {
    return request<CentralPairingStarted>(`${setup ? "/setup" : "/centrals"}/pairing`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },
  getCentralPairing(id: string, waitSeconds = 0, setup = false) {
    const q = waitSeconds > 0 ? `?wait=${waitSeconds}` : "";
    return request<CentralPairingStatus>(
      `${setup ? "/setup" : "/centrals"}/pairing/${encodeURIComponent(id)}${q}`,
    );
  },
  cancelCentralPairing(id: string, setup = false) {
    return request<void>(`${setup ? "/setup" : "/centrals"}/pairing/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },
  // CCU discovery (SSDP/UPnP) ------------------------------------
  listDiscoveredCentrals() {
    return request<DiscoveredCCU[]>(`/centrals/discovered`);
  },
  listIgnoredCentrals() {
    return request<IgnoredCCU[]>(`/centrals/discovered/ignored`);
  },
  ignoreDiscoveredCentral(serial: string) {
    return request<void>(
      `/centrals/discovered/${encodeURIComponent(serial)}/ignore`,
      { method: "POST" },
    );
  },
  unignoreDiscoveredCentral(serial: string) {
    return request<void>(
      `/centrals/discovered/${encodeURIComponent(serial)}/ignore`,
      { method: "DELETE" },
    );
  },
  // --- Alarm panel (native intrusion-alarm engine) --------------
  // notes/concepts/alarm-concept.md §13. Zones are daemon-level (no central
  // scoping in the path); sensors/outputs reference (central,
  // channel_address) inside their bodies. Control verbs
  // (arm/disarm/silence/…) are the safety surface — the alarm store
  // wraps them so a failure toasts but never blocks the UI: silencing and
  // disarming must stay reachable (§2, S3 and S6).
  getAlarmState() {
    return request<{ zones: AlarmZoneStatus[] }>(`/alarm/state`);
  },
  listAlarmZones() {
    return request<AlarmZone[]>(`/alarm/zones`);
  },
  createAlarmZone(zone: AlarmZone) {
    return request<AlarmZone>(`/alarm/zones`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(zone),
    });
  },
  getAlarmZone(id: string) {
    return request<AlarmZone>(`/alarm/zones/${encodeURIComponent(id)}`);
  },
  putAlarmZone(id: string, zone: AlarmZone) {
    return request<void>(`/alarm/zones/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(zone),
    });
  },
  deleteAlarmZone(id: string) {
    return request<void>(`/alarm/zones/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },
  listAlarmZoneSensors(id: string) {
    return request<AlarmSensor[]>(
      `/alarm/zones/${encodeURIComponent(id)}/sensors`,
    );
  },
  putAlarmZoneSensors(id: string, sensors: AlarmSensor[]) {
    return request<void>(`/alarm/zones/${encodeURIComponent(id)}/sensors`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(sensors),
    });
  },
  listAlarmZoneOutputs(id: string) {
    return request<AlarmOutput[]>(
      `/alarm/zones/${encodeURIComponent(id)}/outputs`,
    );
  },
  putAlarmZoneOutputs(id: string, outputs: AlarmOutput[]) {
    return request<void>(`/alarm/zones/${encodeURIComponent(id)}/outputs`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(outputs),
    });
  },
  listAlarmOutputCandidates(cls?: string) {
    const q = cls ? `?class=${encodeURIComponent(cls)}` : "";
    return request<AlarmOutputCandidate[]>(`/alarm/output-candidates${q}`);
  },
  listAlarmRemoteKeyCandidates() {
    return request<AlarmRemoteKeyCandidate[]>(`/alarm/remote-key-candidates`);
  },
  armAlarmZone(id: string, req: AlarmArmRequest) {
    return request<AlarmArmAccepted>(
      `/alarm/zones/${encodeURIComponent(id)}/arm`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(req),
      },
    );
  },
  disarmAlarmZone(id: string, code?: string) {
    return request<void>(
      `/alarm/zones/${encodeURIComponent(id)}/disarm`,
      alarmVerbInit(code),
    );
  },
  silenceAlarmZone(id: string, code?: string) {
    return request<void>(
      `/alarm/zones/${encodeURIComponent(id)}/silence`,
      alarmVerbInit(code),
    );
  },
  acknowledgeAlarmZone(id: string) {
    return request<void>(
      `/alarm/zones/${encodeURIComponent(id)}/acknowledge`,
      { method: "POST" },
    );
  },
  silenceAllAlarmZones() {
    return request<void>(`/alarm/silence-all`, { method: "POST" });
  },
  resetAlarmZoneMotion(id: string) {
    return request<AlarmMotionResetResult>(
      `/alarm/zones/${encodeURIComponent(id)}/reset-motion`,
      { method: "POST" },
    );
  },
  resetAllAlarmMotion() {
    return request<AlarmMotionResetResult>(`/alarm/reset-motion`, {
      method: "POST",
    });
  },
  listAlarmTriggeredMotion(zoneID?: string) {
    const q = zoneID ? `?zone_id=${encodeURIComponent(zoneID)}` : "";
    return request<AlarmTriggeredMotionSensor[]>(
      `/alarm/triggered-motion${q}`,
    );
  },
  getAlarmZoneReadiness(id: string) {
    return request<Record<string, AlarmModeReadiness>>(
      `/alarm/zones/${encodeURIComponent(id)}/readiness`,
    );
  },
  // Alarm codes (operator-gated; hash + cleartext PIN never returned —
  // notes/concepts/alarm-concept.md §11/§16). The write body's `pin` is
  // write-only: omit it on update to keep the stored hash.
  listAlarmCodes() {
    return request<AlarmCode[]>(`/alarm/codes`);
  },
  createAlarmCode(body: AlarmCodeRequest) {
    return request<AlarmCode>(`/alarm/codes`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  getAlarmCode(id: string) {
    return request<AlarmCode>(`/alarm/codes/${encodeURIComponent(id)}`);
  },
  putAlarmCode(id: string, body: AlarmCodeRequest) {
    return request<void>(`/alarm/codes/${encodeURIComponent(id)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  deleteAlarmCode(id: string) {
    return request<void>(`/alarm/codes/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
  },
  listAlarmJournal(
    p: {
      zone?: string;
      class?: AlarmJournalClass;
      from?: string;
      to?: string;
      limit?: number;
    } = {},
  ) {
    const qs = new URLSearchParams();
    if (p.zone) qs.set("zone", p.zone);
    if (p.class) qs.set("class", p.class);
    if (p.from) qs.set("from", p.from);
    if (p.to) qs.set("to", p.to);
    if (p.limit !== undefined) qs.set("limit", String(p.limit));
    const q = qs.toString() ? `?${qs.toString()}` : "";
    return request<AlarmJournalEntry[]>(`/alarm/journal${q}`);
  },
  startAlarmWalkTest(id: string) {
    return request<void>(
      `/alarm/zones/${encodeURIComponent(id)}/walktest/start`,
      { method: "POST" },
    );
  },
  stopAlarmWalkTest(id: string) {
    return request<void>(
      `/alarm/zones/${encodeURIComponent(id)}/walktest/stop`,
      { method: "POST" },
    );
  },
  getAlarmWalkTestStatus(id: string) {
    return request<AlarmWalkTestStatus>(
      `/alarm/zones/${encodeURIComponent(id)}/walktest`,
    );
  },
  testAlarmOutput(id: string, req: AlarmOutputTestRequest = {}) {
    return request<void>(`/alarm/outputs/${encodeURIComponent(id)}/test`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(req),
    });
  },

  // --- Security & Safety domain (classifier-driven, independent of the
  // alarm engine above) -------------------------------------------
  getSecuritySnapshot() {
    return request<SecuritySnapshot>(`/security`);
  },
  getSecurityClass(cls: string) {
    return request<SecurityClassState>(
      `/security/classes/${encodeURIComponent(cls)}`,
    );
  },
  // Filters are applied server-side when supplied, but the views in this
  // SPA currently fetch the unfiltered inventory and filter client-side
  // (matching Inbox/SignalQualityList) so the central/class/zone option
  // lists never shrink as another filter narrows the visible rows.
  listSecuritySources(
    filters: {
      class?: string;
      central?: string;
      zone_id?: string;
      relevant?: boolean;
      active?: boolean;
    } = {},
  ) {
    const params = new URLSearchParams();
    if (filters.class) params.set("class", filters.class);
    if (filters.central) params.set("central", filters.central);
    if (filters.zone_id) params.set("zone_id", filters.zone_id);
    if (filters.relevant) params.set("relevant", "true");
    if (filters.active) params.set("active", "true");
    const q = params.toString() ? `?${params.toString()}` : "";
    return request<SecuritySourceView[]>(`/security/sources${q}`);
  },
  // An empty `class` + `included: true` + no `note` removes the override,
  // returning the source to the classifier's own verdict.
  putSecuritySourceOverride(ref: string, body: SecuritySourceOverride) {
    return request<void>(`/security/sources/${encodeURIComponent(ref)}`, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    });
  },
  listSecurityFaults() {
    return request<SecurityFault[]>(`/security/faults`);
  },
  // Never clears the fault — only records that an operator has seen it.
  acknowledgeSecurityFault(id: string) {
    return request<void>(
      `/security/faults/${encodeURIComponent(id)}/acknowledge`,
      { method: "POST" },
    );
  },
};

// DiscoveredCCU mirrors one entry of GET /api/v1/centrals/discovered: a central
// found on the LAN via SSDP/UPnP, flagged whether it is already configured.
export type DiscoveredCCU = {
  serial: string;
  name: string;
  host: string;
  // Address to pre-fill on adoption — "localhost" for a CCU on the daemon's own
  // host, a reverse-resolved docker hostname for a co-located HA add-on, else
  // equal to host.
  suggested_host: string;
  manufacturer?: string;
  model?: string;
  system_type?: "ccu" | "openccu-lite";
  last_seen: string;
  already_configured: boolean;
};

// IgnoredCCU mirrors one entry of GET /api/v1/centrals/discovered/ignored.
export type IgnoredCCU = {
  serial: string;
  name?: string;
  host?: string;
  ignored_at: string;
  ignored_by?: string;
};

// SystemUpdateEntry mirrors the Go SystemUpdateEntry (GET /system/update):
// the CCU's firmware-update state, one entry per central.
export type SystemUpdateEntry = {
  central?: string;
  current_firmware?: string;
  available_firmware?: string;
  update_available: boolean;
  in_progress: boolean;
  observed: boolean;
};

// SetupPayload mirrors the POST /api/v1/setup request body. `ccu` and
// `mqtt` are optional — omit them to skip that wizard step.
export type SetupPayload = {
  admin: { username: string; password: string };
  locale: { locale: "de" | "en"; theme: "light" | "dark" | "system" };
  ccu?: {
    name: string;
    host: string;
    port?: number;
    system_type?: "ccu" | "openccu-lite" | "auto";
    username?: string;
    password?: string;
    api_token?: string;
    tls?: boolean;
    tls_fingerprint?: string;
    pairing_id?: string;
    interfaces: string[];
  };
  mqtt?: {
    broker_url: string;
    username?: string;
    password?: string;
  };
};

export type DaemonInfo = {
  version: string;
  commit: string;
  build_date: string;
  // True when the daemon binary was built as the CCU/OpenCCU
  // add-on (i.e. it runs on the CCU itself).
  addon_build: boolean;
  // Where this daemon runs, resolved once at start (ADR 0081).
  // `ingress_path` is present only when the hosting system's own web
  // server fronts the daemon (`lite-addon`), with a trailing slash.
  deployment: {
    kind: "lite-addon" | "ccu-addon" | "ha-addon" | "standalone";
    ingress_path?: string;
  };
  uptime: string;
  started_at: string;
  /**
   * Externally-reachable address of this daemon's Config UI, from
   * `north.rest.public_url`. Empty when unconfigured. Present for
   * clients that link a person here from elsewhere; the SPA is already
   * running at it and has no use for it.
   */
  config_ui_url?: string;
  api_version: string;
  capabilities: string[];
};

// --- Type definitions for the live-edit config surface ---------

export type ConfigSchemaField = {
  path: string;
  class: "basic" | "expert" | "secret" | "";
  go_type: string;
  restart_required?: boolean;
  /**
   * Effective default value the daemon falls back to when neither
   * YAML nor SQLite nor an env-override supplies a value. Carries
   * the curated "consumer-resolved" defaults (e.g. ValuesCache
   * enabled = true, FlushInterval = 60s) in addition to the
   * Go zero value where it actually matters. Undefined when the
   * default is just the Go zero (0 / false / "").
   */
  default?: unknown;
};

export type ConfigSchemaResponse = {
  sections: string[];
  fields: ConfigSchemaField[];
};

export type ConfigFieldSource = "bootstrap" | "db" | "env" | "default";

export type EffectiveConfigResponse = {
  config: Record<string, unknown>;
  sources: Record<string, ConfigFieldSource>;
};

export type UserSummaryV2 = {
  subject: string;
  role: string;
  created_at?: string;
  last_seen_at?: string | null;
};

export type SessionPrincipal = {
  scheme: "session" | "oidc";
  subject: string;
  role: string;
  sessions: number;
  since: string;
  until: string;
};

export type TokenSummaryV2 = {
  fingerprint: string;
  subject: string;
  role: string;
  created_at?: string;
  last_seen_at?: string | null;
};

export type InterfaceSpec = {
  name: string;
  port?: number;
  remote_path?: string;
  rpc_type?: string;
};

export type VisibilityConfig = {
  un_ignore?: string[];
};

export type TaxonomyResponse = components["schemas"]["TaxonomyResponse"];
export type TaxonomyCentral = components["schemas"]["TaxonomyCentral"];
export type TaxonomyEnum = components["schemas"]["TaxonomyEnum"];
export type TaxonomyNode = components["schemas"]["TaxonomyNode"];
export type TaxonomyAssignment = components["schemas"]["TaxonomyAssignment"];
export type CentralProbeRequest = components["schemas"]["CentralProbeRequest"];
export type CentralProbeResult = components["schemas"]["CentralProbeResult"];
export type CentralPairingRequest = components["schemas"]["CentralPairingRequest"];
export type CentralPairingStarted = components["schemas"]["CentralPairingStarted"];
export type CentralPairingStatus = components["schemas"]["CentralPairingStatus"];

export type CentralRow = {
  name: string;
  host: string;
  // Hardware serial captured at adoption; lets discovery match this central by
  // serial regardless of host. Empty/omitted for manual entries.
  serial?: string;
  // Key anchor (ADR 0096): the serial every hub key is built from, pinned at
  // the first connect and kept across a move to new hardware. Omitted on a
  // write keeps the stored value; empty clears the pin.
  key_serial?: string;
  port?: number;
  json_rpc_port?: number;
  username?: string;
  password_env?: string;
  password_plain?: string;
  tls?: boolean;
  tls_insecure_skip_verify?: boolean;
  // Kind of system; absent means "ccu". An openccu-lite central carries an
  // API token instead of username and password.
  system_type?: "ccu" | "openccu-lite" | "auto";
  // Secret: GET masks a stored token to "***", which must never be sent
  // back — omit the field to keep the stored token.
  api_token_plain?: string;
  api_token_env?: string;
  // A path, not a secret: the daemon reads the token from this file on
  // every request (add-on auto-onboarding, container secrets). Editing
  // it is a config/REST concern; the form only passes it through.
  api_token_file?: string;
  tls_fingerprint?: string;
  // Write-only: an approved pairing whose token the daemon takes.
  pairing_id?: string;
  primary_interface?: string;
  interfaces: InterfaceSpec[];
  ports?: Record<string, number>;
  visibility?: VisibilityConfig;
  behavior?: CentralBehavior;
  enabled: boolean;
  created_at?: string;
  updated_at?: string;
};

/**
 * Per-central behaviour toggles (CentralConfig.Behavior). All fields
 * optional; an omitted field means "daemon default". `sysvar_scan_interval`
 * is a Go time.Duration on the wire — i.e. **nanoseconds** as a number.
 */
export type DescriptionMarker = "HAHM" | "HX" | "INTERNAL" | "MQTT";

export type CentralBehavior = {
  light_last_brightness?: boolean;
  use_group_channel_for_cover_state?: boolean;
  enable_sysvar_scan?: boolean;
  enable_program_scan?: boolean;
  include_internal_sysvars?: boolean;
  include_internal_programs?: boolean;
  sysvar_markers?: DescriptionMarker[];
  program_markers?: DescriptionMarker[];
  sysvar_scan_interval?: number; // nanoseconds (Go time.Duration)
  sysvar_value_change?: boolean;
  enable_device_firmware_check?: boolean;
  delay_new_device_creation?: boolean;
};

/**
 * Thrown by the recording calls when measurement capture is disabled on
 * the daemon (the route returns 404). Callers distinguish this from a
 * generic 404 so the recording switch can hide itself.
 */
export class MeasurementsDisabledError extends Error {
  constructor() {
    super("measurement forwarding is not enabled");
    this.name = "MeasurementsDisabledError";
  }
}

/** Effective per-datapoint recording state. */
export type RecordingState = { record: boolean; source: "override" | "policy" };

/**
 * Read whether a data point's live values are currently forwarded, and
 * whether that decision is an explicit override or the glob policy
 * (GET /api/v1/measurements/recording). Throws MeasurementsDisabledError
 * while measurement forwarding is off (404).
 */
export async function getRecordingOverride(params: {
  central: string;
  interfaceId: string;
  channel: string;
  parameter: string;
}): Promise<RecordingState> {
  const qs = new URLSearchParams({
    central: params.central,
    interface_id: params.interfaceId,
    channel: params.channel,
    parameter: params.parameter,
  });
  try {
    return await request<RecordingState>(`/measurements/recording?${qs.toString()}`);
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      throw new MeasurementsDisabledError();
    }
    throw err;
  }
}

/**
 * Force recording on/off for a data point, or clear the override
 * (record: null → revert to the glob policy) via
 * PUT /api/v1/measurements/recording. Throws MeasurementsDisabledError while
 * measurement forwarding is off (404).
 */
export async function setRecordingOverride(params: {
  central: string;
  interfaceId: string;
  channel: string;
  parameter: string;
  record: boolean | null;
}): Promise<RecordingState> {
  try {
    return await request<RecordingState>(`/measurements/recording`, {
      method: "PUT",
      body: JSON.stringify({
        central: params.central,
        interface_id: params.interfaceId,
        channel: params.channel,
        parameter: params.parameter,
        record: params.record,
      }),
    });
  } catch (err) {
    if (err instanceof ApiError && err.status === 404) {
      throw new MeasurementsDisabledError();
    }
    throw err;
  }
}

export { ApiError };

/**
 * Translate any thrown error into a short, locale-friendly user
 * message — recognises the daemon's problem-types so transient
 * upstream issues (circuit-breaker open, auth retry) read as a
 * normal "try again in a moment" instead of a raw stack-trace
 * paste. Falls back to the raw error text.
 */
export function friendlyError(
  err: unknown,
  t: (key: string, vars?: Record<string, string | number>) => string,
): string {
  if (err instanceof ApiError) {
    if (err.isUpstreamUnavailable) {
      return t("api.error.upstream_unavailable");
    }
    if (err.status === 401) {
      return t("api.error.unauthorized");
    }
    if (err.status === 403) {
      return t("api.error.forbidden");
    }
    if (err.status === 404) {
      return t("api.error.not_found");
    }
    if (err.status === 429) {
      return t("api.error.rate_limited");
    }
    if (err.status === 423) {
      // 423 is not always a channel lock — the same status also covers
      // a lapsed/missing MASTER edit-lock token (enforceEditLock in
      // internal/north/rest/handlers/paramsets.go) and a resource
      // already held by another edit session (session.go), each a
      // different situation with a different localized message.
      // Discriminate on the daemon's problem.title, which is a fixed,
      // known set (writeChannelLocked / enforceEditLock / session.go),
      // rather than on "is any text present" — every 423 the daemon
      // sends carries a detail, so that test never distinguished them
      // and always won with the raw, untranslated English sentence.
      // Surfaces that need the lock *holder* (the edit-session banner)
      // branch on 423 before reaching here.
      if (err.problemTitle === "Channel locked") {
        return t("api.error.locked");
      }
      if (err.problemTitle === "Edit lock required") {
        return t("api.error.edit_lock_lapsed");
      }
      const reason = err.problemDetail || err.problemTitle;
      if (reason) {
        return `${t("api.error.locked_reason", { status: String(err.status) })} — ${reason}`;
      }
      return t("api.error.locked");
    }
    if (err.status >= 500) {
      // Surface the daemon's problem.detail when available — it
      // carries the actual failure reason (e.g.
      // "climate: IP mode AUTO: setvalue -5 invalid value")
      // far more useful than the generic "Server-Fehler" label.
      const detail = err.problemDetail;
      if (detail) {
        return `${t("api.error.server", { status: String(err.status) })} — ${detail}`;
      }
      return t("api.error.server", { status: String(err.status) });
    }
    // A text the CCU's ISO-8859-1 storage cannot hold; the title is the
    // daemon's fixed marker for it (writeServerError in
    // internal/north/rest/handlers/write.go and the paramset handlers).
    if (err.problemTitle === "Unencodable string") {
      return t("api.error.unencodable_string");
    }
    // The daemon's fixed title for a write a newer one overtook, from the
    // same place.
    if (err.problemTitle === "Superseded by a newer write") {
      return t("api.error.superseded");
    }
    // Everything else (400 / 409 / 422 / 423 …): `err.message` is the
    // machine string `API <status> <path>: <detail>`, which leaks the REST
    // path into an operator-facing surface and is never localized. Keep the
    // daemon's problem detail — it names the actual rejection — behind a
    // localized frame, same shape as the 5xx branch above.
    const detail = err.problemDetail;
    const frame = t("api.error.request", { status: String(err.status) });
    return detail ? `${frame} — ${detail}` : frame;
  }
  if (err instanceof Error) return err.message;
  return String(err);
}

export type CacheClearReport = {
  scope: string;
  devices: number;
  paramsets: number;
  values: number;
  master: number;
  centrals_reinit: number;
  errors: number;
};

// Live InterfaceClient state embedded in a ReliabilityRow, when the client
// exposes one. Mirrors GET /diagnostics/reliability's `state` object.
export type ReliabilityClientState = {
  state?: string;
  closed?: boolean;
  total_requests?: number;
  executed_requests?: number;
  pending_requests?: number;
  last_failure_at?: string;
  last_callback_at?: string;
};

// One row of GET /diagnostics/reliability: circuit-breaker + connection
// state for a single (central, interface) pair.
export type ReliabilityRow = {
  central: string;
  interface: string;
  circuit_state: number;
  state?: ReliabilityClientState;
};

export type ValuesCacheStats = {
  rows: number;
  value_json_bytes: number;
  restored_rows: number;
  cast_failures: number;
  gc_rows_deleted: number;
  flush_batches: number;
  flushed_entries: number;
};
