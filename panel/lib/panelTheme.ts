"use client";

import { useCallback, useEffect, useState } from "react";
import { PANEL_THEME_COLORS, THEME_CACHE_KEY } from "./theme-provider";

const THEME_ATTR = "data-panel-theme";

/** SharX Web first — matches `PANEL_THEME_DEFAULT` and default SSR on `<html>`. */
export const PANEL_THEME_IDS = [
  "web",
  "default",
  "midnight",
  "ember",
  "mandarin",
  "boreal",
  /** SharX dark “Classic” palette (`--color-primary-100`, `--dark-color-*` in custom.min.css) */
  "xuiClassic",
  /** Deep space + gold / lightsaber accents */
  "starWars",
  /** Light frosted glass — Apple Vision / Liquid Glass */
  "vision",
  /** Light pastel pink/blue, bow motifs */
  "helloKitty",
  /** Dark glam pink/gold, sparkle FX */
  "barbie",
] as const;

export type PanelThemeId = (typeof PANEL_THEME_IDS)[number];

/** Fallback when DB value is missing/invalid. */
export const PANEL_THEME_DEFAULT: PanelThemeId = "web";

export function isPanelThemeId(s: string | null | undefined): s is PanelThemeId {
  return !!s && (PANEL_THEME_IDS as readonly string[]).includes(s);
}

export function parsePanelTheme(v: string | null | undefined): PanelThemeId {
  if (isPanelThemeId(v)) return v;
  return PANEL_THEME_DEFAULT;
}

export function readAppliedPanelTheme(): PanelThemeId {
  if (typeof document === "undefined") return PANEL_THEME_DEFAULT;
  return parsePanelTheme(document.documentElement.getAttribute(THEME_ATTR) ?? "default");
}

/** Ignore failed reads and responses overtaken by a theme switch or unmount. */
export function restorePanelTheme(saved: Promise<string | null>): () => void {
  let active = true;
  const cancel = () => {
    active = false;
    window.removeEventListener("sharx-panel-theme", cancel);
  };
  window.addEventListener("sharx-panel-theme", cancel);
  void saved.then((value) => {
    if (!active) return;
    cancel();
    if (value !== null) applyPanelTheme(parsePanelTheme(value));
  }, cancel);
  return cancel;
}

function setMetaThemeColor(hex: string) {
  if (typeof document === "undefined") return;
  const m = document.querySelector('meta[name="theme-color"]');
  if (m) m.setAttribute("content", hex);
}

/**
 * Apply panel palette to `<html>`. `default` clears `data-panel-theme`
 * so :root base tokens from globals apply; `web` and others set the attribute.
 */
export function applyPanelTheme(id: PanelThemeId): void {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  root.setAttribute("data-theme", id === "vision" || id === "helloKitty" ? "light" : "dark");
  if (id === "default") {
    root.removeAttribute(THEME_ATTR);
  } else {
    root.setAttribute(THEME_ATTR, id);
  }
  setMetaThemeColor(PANEL_THEME_COLORS[id]);
  try {
    window.sessionStorage.setItem(THEME_CACHE_KEY, id);
  } catch {
    // The preference API remains authoritative if storage is blocked.
  }
  window.dispatchEvent(new CustomEvent("sharx-panel-theme"));
}

export function usePanelAccentColor(fallback: string = "#22d3ee"): string {
  const [accent, setAccent] = useState(fallback);

  const read = useCallback(() => {
    if (typeof document === "undefined") return;
    const v = getComputedStyle(document.documentElement)
      .getPropertyValue("--accent")
      .trim();
    if (v) setAccent(v);
  }, []);

  useEffect(() => {
    read();
    const el = document.documentElement;
    const obs = new MutationObserver(read);
    obs.observe(el, { attributes: true, attributeFilter: [THEME_ATTR] });
    const onCustom = () => read();
    window.addEventListener("sharx-panel-theme", onCustom);
    return () => {
      obs.disconnect();
      window.removeEventListener("sharx-panel-theme", onCustom);
    };
  }, [read]);

  return accent;
}
