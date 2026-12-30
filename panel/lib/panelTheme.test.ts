import { runInNewContext } from "node:vm";
import { afterEach, expect, it, vi } from "vitest";
import {
  applyPanelTheme,
  PANEL_THEME_IDS,
  parsePanelTheme,
  readAppliedPanelTheme,
  restorePanelTheme,
} from "./panelTheme";
import { PANEL_THEME_COLORS, THEME_CACHE_KEY, themeInitScript } from "./theme-provider";
import { THEME_PALETTES } from "./themePalettes.generated";

function page() {
  const values = new Map<string, string>();
  const cache = new Map<string, string>();
  const document = {
    documentElement: {
      getAttribute: (key: string) => values.get(key) ?? null,
      setAttribute: (key: string, value: string) => values.set(key, value),
      removeAttribute: (key: string) => values.delete(key),
    },
    querySelector: () => ({ setAttribute: (_: string, hex: string) => values.set("meta", hex) }),
  };
  const events = new EventTarget();
  const window = {
    addEventListener: events.addEventListener.bind(events),
    removeEventListener: events.removeEventListener.bind(events),
    sessionStorage: {
      getItem: (key: string) => cache.get(key) ?? null,
      setItem: (key: string, value: string) => cache.set(key, value),
    },
    dispatchEvent: vi.fn(events.dispatchEvent.bind(events)),
  };
  vi.stubGlobal("document", document);
  vi.stubGlobal("window", window);
  return { values, cache, window, boot: () => runInNewContext(themeInitScript, { document, window }) };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

it("offers Mandarin as a separate palette while keeping Ember", () => {
  expect(parsePanelTheme("mandarin")).toBe("mandarin");
  expect(THEME_PALETTES.mandarin).toMatchObject({
    bg: "#0c0d0f",
    "surface-strong": "#151619",
    border: "#2a2b30",
    accent: "#ff5936",
    "accent-ambient": "#ffaf58",
  });
  expect(THEME_PALETTES.ember.accent).not.toBe(THEME_PALETTES.mandarin.accent);
});

it.each(PANEL_THEME_IDS)("uses the same colors on reload and live switch for %s", (id) => {
  const { values, cache, boot } = page();
  expect(THEME_PALETTES[id]).toBeDefined();
  applyPanelTheme(id);
  expect(readAppliedPanelTheme()).toBe(id);
  expect(cache.get(THEME_CACHE_KEY)).toBe(id);
  expect(values.get("meta")).toBe(PANEL_THEME_COLORS[id]);
  const applied = new Map(values);
  values.clear();
  values.set("data-panel-theme", "web");
  boot();
  expect(values).toEqual(applied);
});

it("ignores an unknown cached palette and still applies the server theme if storage is blocked", () => {
  const { cache, boot, window } = page();
  cache.set(THEME_CACHE_KEY, "__proto__");
  boot();
  expect(readAppliedPanelTheme()).toBe("web");
  Object.defineProperty(window, "sessionStorage", { get() { throw new Error("blocked"); } });
  boot();
  applyPanelTheme("mandarin");
  expect(readAppliedPanelTheme()).toBe("mandarin");
  expect(window.dispatchEvent).toHaveBeenCalledWith(expect.objectContaining({ type: "sharx-panel-theme" }));
});

it("leaves a newer choice intact when an old read finishes, fails or outlives the page", async () => {
  page();
  restorePanelTheme(Promise.resolve("ember"));
  applyPanelTheme("mandarin");
  await Promise.resolve();
  expect(readAppliedPanelTheme()).toBe("mandarin");

  restorePanelTheme(Promise.resolve(null));
  const cancel = restorePanelTheme(Promise.resolve("vision"));
  cancel();
  await Promise.resolve();
  expect(readAppliedPanelTheme()).toBe("mandarin");

  restorePanelTheme(Promise.resolve("vision"));
  await Promise.resolve();
  expect(readAppliedPanelTheme()).toBe("vision");
});
