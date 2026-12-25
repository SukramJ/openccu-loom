// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 The openccu-loom Authors.

// User preferences persisted in the host's storage (localStorage in the SPA). Pre-populated from
// navigator.language / prefers-color-scheme on first load so users
// immediately see something sensible. The store is a Svelte 5 rune
// object so callers can read e.g. `prefs.locale` / `prefs.theme` and
// the UI re-renders on change.
//
// `prefs.locale` / `prefs.theme` are the EFFECTIVE values. Embedded in the
// openccu-lite shell (lite-shell.svelte.ts) they follow the shell's look;
// the operator's own choice is kept apart in `own` and is the only thing
// ever persisted, so a direct tab keeps the own setting.

import { host } from "$lib/host/host";
import { isEmbedded, resolveSkin } from "$lib/theme/ha-bridge";
import {
  adoptShellLook,
  detectInitialLook,
  liteShell,
  listenForShellLook,
  type ShellLook,
} from "$lib/theme/lite-shell.svelte";

const KEY = "openccu-loom.prefs.v1";
// LEGACY_KEY removed: clean break on rebrand to OpenCCU-Loom

export type Theme = "light" | "dark" | "system";
export type Skin = "loom" | "ha";

type Prefs = {
  locale: "de" | "en";
  theme: Theme;
  // skin selects the visual style: "loom" (default) keeps the Loom
  // teal/slate look; "ha" applies the Home-Assistant skin. When embedded
  // in HA (Ingress iframe) resolveSkin forces "ha" regardless of this.
  skin: Skin;
  navCollapsed: boolean;
  // expertMode is the one expert switch: it reveals expert-tier fields
  // in Settings, untranslated MASTER parameters and the raw CCU parameter
  // names in the device and link parameter editors. Persisted alongside the other
  // preferences so the choice survives navigation and reloads.
  expertMode: boolean;
  // writePreview shows what a MASTER or LINK save will write, and to which
  // request, before it goes out. On by default: those paramsets are device
  // configuration an operator cannot inspect from the device itself, and the
  // CCU's two backends disagree on what a refused value does. VALUES writes
  // never take this path — they are immediate control actions whose effect is
  // the point.
  writePreview: boolean;
  // paramDensity picks the parameter editor's row height.
  paramDensity: "compact" | "comfortable";
};

function detectLocale(): "de" | "en" {
  return (navigator.language ?? "en").toLowerCase().startsWith("de") ? "de" : "en";
}

function load(): Prefs {
  try {
    const raw = host().storage.getItem(KEY);
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<Prefs>;
      const locale =
        parsed.locale === "de" || parsed.locale === "en"
          ? parsed.locale
          : detectLocale();
      const theme: Theme =
        parsed.theme === "light" || parsed.theme === "dark" || parsed.theme === "system"
          ? parsed.theme
          : "system";
      const skin: Skin = parsed.skin === "ha" ? "ha" : "loom";
      const navCollapsed = parsed.navCollapsed === true;
      const expertMode = parsed.expertMode === true;
      // Default-on: an absent key must mean "preview", not "write silently".
      const writePreview = parsed.writePreview !== false;
      const paramDensity: "compact" | "comfortable" =
        parsed.paramDensity === "comfortable" ? "comfortable" : "compact";
      return {
        locale,
        theme,
        skin,
        navCollapsed,
        expertMode,
        writePreview,
        paramDensity,
      };
    }
  } catch {
    // ignore
  }
  return {
    locale: detectLocale(),
    theme: "system",
    skin: "loom",
    navCollapsed: false,
    expertMode: false,
    writePreview: true,
    paramDensity: "compact",
  };
}

// The operator's own locale/theme — what persist() writes, whatever the
// shell currently shows.
const own: Pick<Prefs, "locale" | "theme"> = { locale: "en", theme: "system" };

function persist(p: Prefs): void {
  try {
    host().storage.setItem(
      KEY,
      JSON.stringify({ ...p, locale: own.locale, theme: own.theme }),
    );
  } catch {
    // ignore (private mode, quota)
  }
}

const initial = load();
// The parameter editors used to keep their own expert flag under this
// key. An operator who had switched it on keeps expert mode; the key is
// then dropped so the two can never disagree again.
const LEGACY_PANEL_EXPERT_KEY = "openccu-loom.expert_mode";
try {
  if (host().storage.getItem(LEGACY_PANEL_EXPERT_KEY) === "1") {
    initial.expertMode = true;
    persist(initial);
  }
  host().storage.removeItem(LEGACY_PANEL_EXPERT_KEY);
} catch {
  // storage may be disabled; the in-memory value stands.
}
own.locale = initial.locale;
own.theme = initial.theme;

// The shell's first-paint look (URL, else cookies), read before the first
// render so the app never flashes the own preference first.
const initialShellLook = detectInitialLook();
if (initialShellLook) adoptShellLook(initialShellLook);

export const prefs = $state<Prefs>({
  locale: liteShell.lang ?? initial.locale,
  theme: liteShell.theme ?? initial.theme,
  skin: initial.skin,
  navCollapsed: initial.navCollapsed,
  expertMode: initial.expertMode,
  writePreview: initial.writePreview,
  paramDensity: initial.paramDensity,
});

// True while the openccu-lite shell decides the theme / the language. The
// Settings controls and the sidebar toggle are disabled then.
export function themeFollowsShell(): boolean {
  return liteShell.theme !== null;
}

export function localeFollowsShell(): boolean {
  return liteShell.lang !== null;
}

// Apply a look the shell sent: display only, never persisted.
export function applyShellLook(look: ShellLook): void {
  adoptShellLook(look);
  if (liteShell.theme) prefs.theme = liteShell.theme;
  if (liteShell.lang) prefs.locale = liteShell.lang;
  applyTheme();
}

// Follow the shell's theme message (on load and on every change). Safe to
// call once at app start; returns the cleanup.
export function bindShellLook(): () => void {
  return listenForShellLook(applyShellLook);
}

// Keep <html> in sync with the resolved theme. Listens to
// system-preference changes so "system" mode tracks the OS toggle.
export function applyTheme(): void {
  const root = document.documentElement;
  // Axis 1: the resolved skin. Embedded in HA, resolveSkin forces "ha".
  const skin = resolveSkin(prefs.skin);
  root.dataset.skin = skin;
  // Axis 2: light/dark. Embedded in HA, startHaBridge owns .dark (it tracks
  // HA's own light/dark), so applyTheme must NOT fight it here.
  if (isEmbedded()) return;
  const dark =
    prefs.theme === "dark" ||
    (prefs.theme === "system" &&
      window.matchMedia?.("(prefers-color-scheme: dark)").matches);
  root.classList.toggle("dark", dark);
  root.style.colorScheme = dark ? "dark" : "light";
}

// Set the operator's own language / theme. While the shell decides it,
// the choice is stored but the display keeps following the shell.
export function setLocale(loc: "de" | "en"): void {
  own.locale = loc;
  if (!localeFollowsShell()) prefs.locale = loc;
  persist({ ...prefs });
}

export function setTheme(theme: Theme): void {
  own.theme = theme;
  if (!themeFollowsShell()) prefs.theme = theme;
  persist({ ...prefs });
  applyTheme();
}

export function setSkin(skin: Skin): void {
  prefs.skin = skin;
  persist({ ...prefs });
  applyTheme();
}

export function setWritePreview(enabled: boolean): void {
  prefs.writePreview = enabled;
  persist({ ...prefs });
}

export function setParamDensity(density: "compact" | "comfortable"): void {
  prefs.paramDensity = density;
  persist({ ...prefs });
}

export function setNavCollapsed(collapsed: boolean): void {
  prefs.navCollapsed = collapsed;
  persist({ ...prefs });
}

export function setExpertMode(on: boolean): void {
  prefs.expertMode = on;
  persist({ ...prefs });
}

// Wire system-preference change → applyTheme. Safe to call once at
// app start; idempotent.
export function bindSystemTheme(): () => void {
  if (typeof window === "undefined" || !window.matchMedia) return () => {};
  const m = window.matchMedia("(prefers-color-scheme: dark)");
  const handler = () => {
    if (prefs.theme === "system") applyTheme();
  };
  m.addEventListener("change", handler);
  return () => m.removeEventListener("change", handler);
}
