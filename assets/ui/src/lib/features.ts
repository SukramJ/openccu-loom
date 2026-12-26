// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

import { ApiError } from "$lib/api/client";
import type { CentralFeatureState, FeatureRequirement, SystemCCUEntry } from "$lib/api/types";
import { t } from "$lib/i18n";
import { centralStore } from "$lib/stores/centrals.svelte";
import { prefs } from "$lib/stores/preferences.svelte";

/**
 * Per-central features, in the words an operator reads. The daemon names
 * what a central cannot do (`GET /system/ccu` `features`, the
 * `feature_unavailable` problem); these helpers turn that into the
 * localized sentence the views show next to a hidden action.
 */

/**
 * The display name of a feature key. A key the SPA has no name for falls
 * back to the name the feature catalog ships (`catalogName`, per
 * language), then to the key itself.
 */
export function featureName(key: string, catalogName?: Record<string, string>): string {
  const k = `feature.name.${key}`;
  const name = t(k);
  if (name !== k) return name;
  return catalogText(catalogName) ?? key;
}

/** A catalog text in the operator's language, English as the fallback. */
export function catalogText(text: Record<string, string> | undefined): string | undefined {
  if (!text) return undefined;
  return text[prefs.locale] ?? text.en;
}

/**
 * How a feature's data arrives: "pushed", "polled every 5 min", … The
 * interval is shown only for a polled or hybrid feature whose job runs.
 */
export function featureDelivery(state: Pick<CentralFeatureState, "delivery" | "poll_interval_s"> | undefined): string {
  const d = state?.delivery;
  if (!d) return "";
  const label = t(`feature.delivery.${d}`);
  const s = state?.poll_interval_s;
  if ((d === "poll" || d === "hybrid") && s) {
    return t("feature.delivery.every", { delivery: label, interval: formatInterval(s) });
  }
  return label;
}

function formatInterval(seconds: number): string {
  if (seconds % 3600 === 0) return t("feature.interval.hours", { n: seconds / 3600 });
  if (seconds % 60 === 0) return t("feature.interval.minutes", { n: seconds / 60 });
  return t("feature.interval.seconds", { n: seconds });
}

/**
 * One unlock hint in the operator's words: what the catalog says a
 * missing feature needs on this variant. The catalog's own note wins
 * where it carries one.
 */
export function featureUnlock(req: FeatureRequirement): string {
  const note = catalogText(req.note);
  switch (req.kind) {
    case "scope":
      return t("feature.unlock.scope", { value: req.value });
    case "addon":
      return t("feature.unlock.addon", { value: req.value });
    case "config":
      return t("feature.unlock.config", { value: req.value });
    case "capability":
      return note
        ? t("feature.unlock.capability_note", { value: req.value, note })
        : t("feature.unlock.capability", { value: req.value });
    default:
      return note ?? req.value;
  }
}

function systemName(systemType: string | undefined): string {
  const k = `feature.system.${systemType ?? "unknown"}`;
  const name = t(k);
  return name === k ? t("feature.system.unknown") : name;
}

/** Why a feature is unavailable: "openccu-lite does not offer it", … */
export function featureReason(
  state: Pick<CentralFeatureState, "reason" | "scope" | "addon"> | undefined,
  systemType?: string,
): string {
  switch (state?.reason) {
    case "missing_scope":
      return t("feature.reason.missing_scope", { scope: state.scope ?? "" });
    case "not_ready":
      return t("feature.reason.not_ready");
    case "addon_not_running":
      return t("feature.reason.addon_not_running", { addon: state.addon ?? "" });
    case "not_configured":
      return t("feature.reason.not_configured");
    case "probe_failed":
      return t("feature.reason.probe_failed");
    default:
      return t("feature.reason.not_supported_by_system", { system: systemName(systemType) });
  }
}

/** The reason one central lacks a feature. */
export function centralFeatureReason(central: SystemCCUEntry, key: string): string {
  return featureReason(central.features?.[key], central.system_type);
}

/** The `feature` member of a `feature_unavailable` problem. */
export type FeatureProblem = {
  central: string;
  key: string;
  reason: CentralFeatureState["reason"];
  scope?: string;
};

/** The feature a refused request names, or null for any other error. */
export function featureProblem(err: unknown): FeatureProblem | null {
  if (!(err instanceof ApiError) || err.problemCode !== "feature_unavailable") return null;
  const b = err.body as { feature?: FeatureProblem } | null;
  return b && typeof b === "object" && b.feature ? b.feature : null;
}

/**
 * The message for a failed request: a refused feature in the operator's
 * language, anything else as the daemon worded it.
 */
export function apiErrorMessage(err: unknown): string {
  const f = featureProblem(err);
  if (f) {
    return t("feature.unavailable", {
      feature: featureName(f.key),
      central: f.central,
      reason: featureReason(f, centralStore.byName(f.central)?.system_type),
    });
  }
  return err instanceof Error ? err.message : String(err);
}
