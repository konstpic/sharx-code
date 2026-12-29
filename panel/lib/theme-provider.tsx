/** Default panel accent (CSS :root; static fallbacks). */
export const DEFAULT_PANEL_ACCENT = "#22d3ee";
export const DEFAULT_PANEL_SECONDARY = "#9775fa";

export const THEME_CACHE_KEY = "sharx.panelTheme";

export const PANEL_THEME_COLORS = {
  default: "#0d1117",
  midnight: "#0a1628",
  ember: "#140f0c",
  mandarin: "#0c0d0f",
  boreal: "#0a1412",
  web: "#05060a",
  xuiClassic: "#0a1222",
  starWars: "#030508",
  vision: "#f5f5f7",
  helloKitty: "#fff5f8",
  barbie: "#1a0a14",
};

/**
 * Use the last known palette for this tab until panel preferences arrive.
 * A new tab with no cached palette uses the server-rendered SharX Web theme.
 */
export const themeInitScript = `
(function() {
  try {
    var root = document.documentElement;
    var meta = ${JSON.stringify(PANEL_THEME_COLORS)};
    var cached = window.sessionStorage.getItem(${JSON.stringify(THEME_CACHE_KEY)});
    var panelThemeId = Object.prototype.hasOwnProperty.call(meta, cached) ? cached : "web";
    root.setAttribute("data-theme", panelThemeId === "vision" || panelThemeId === "helloKitty" ? "light" : "dark");
    if (panelThemeId !== "default") {
      root.setAttribute("data-panel-theme", panelThemeId);
    } else {
      root.removeAttribute("data-panel-theme");
    }
    var m = document.querySelector('meta[name="theme-color"]');
    if (m) {
      m.setAttribute("content", meta[panelThemeId]);
    }
  } catch (e) {}
})();
`;
