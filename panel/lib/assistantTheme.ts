import {
  applyPanelTheme,
  isPanelThemeId,
  parsePanelTheme,
  readAppliedPanelTheme,
  type PanelThemeId,
} from "./panelTheme";
import { getUiPref } from "./uiPrefs";
import { postJson } from "./api";
import { panel } from "./paths";

export type ThemeProposal = { before: PanelThemeId; target?: PanelThemeId };
export type ThemeRequest =
  | { kind: "current" | "list" | "choose" }
  | { kind: "set"; target: PanelThemeId };

export function assistantThemeRequest(value: string): ThemeRequest | null {
  if (value === "current" || value === "list" || value === "choose")
    return { kind: value };
  if (value === "light") return { kind: "set", target: "vision" };
  if (value === "dark") return { kind: "set", target: "midnight" };
  return isPanelThemeId(value) ? { kind: "set", target: value } : null;
}

export async function savedAssistantTheme(): Promise<PanelThemeId | null> {
  const saved = await getUiPref("panelTheme");
  return saved === null ? null : parsePanelTheme(saved);
}

export async function applyAssistantTheme(
  before: PanelThemeId,
  target: PanelThemeId,
) {
  const current = await savedAssistantTheme();
  if (current === null) return "unavailable";
  if (current !== before && current !== target) return "stale";
  const response = await postJson<{ value: string }>(
    panel("api/assistant/theme"),
    { before: current, value: target },
    true,
  );
  if (!response.success || response.obj?.value !== target) return "unverified";
  if ((await getUiPref("panelTheme")) !== target) return "unverified";
  applyPanelTheme(target);
  return readAppliedPanelTheme() === target ? "saved" : "unverified";
}
