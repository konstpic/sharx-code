import { parseWorkspace, type DashboardLayout, type DashboardWorkspace } from "./dashboardBuilder";
import { GRID_VERSION } from "./dashboardGrid";
import { parseDashboardWidgets } from "./dashboardLayout";
import type { TileBundle } from "./dashboardModel";
import { getUiPref } from "./uiPrefs";

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function strings(value: unknown): value is string[] {
  return Array.isArray(value) && value.every((item) => typeof item === "string");
}

// parseWorkspace only needs the shared legacy widget list to migrate boards without
// their own enabled list. A missing or unreadable legacy preference must not block other users.
function needsLegacyWidgets(raw: unknown): boolean {
  if (!record(raw)) return false;
  function needsList(layout: unknown, enabled: unknown) {
    if (enabled !== undefined || !record(layout) || layout.version !== 1 || !Array.isArray(layout.order)) return false;
    const version = layout.gridVersion;
    return version === undefined || (typeof version === "number" && version >= 1 && version < GRID_VERSION);
  }
  if (raw.version === 1) return needsList(raw, raw.enabled);
  return raw.version === 2 && Array.isArray(raw.boards) &&
    raw.boards.some((board) => record(board) && needsList(board.layout, board.enabled));
}

function preservedItems(saved: unknown, restored: { id: string }[], allowAppended = false): boolean {
  return Array.isArray(saved) && (allowAppended || saved.length === restored.length) &&
    saved.every((item, index) => record(item) && typeof item.id === "string" && item.id === restored[index]?.id);
}

function preservedBundle(saved: unknown, restored?: TileBundle): boolean {
  return record(saved) && !!restored && preservedItems(saved.panels, restored.panels) && preservedItems(saved.rects, restored.rects);
}

function preservedLayout(raw: unknown, restored: DashboardLayout): boolean {
  if (!record(raw) || raw.version !== 1 || !strings(raw.order)) return false;
  const { gridVersion, grid, panels, tiles, enabled } = raw;
  if (gridVersion !== undefined) {
    if (typeof gridVersion !== "number" || !Number.isInteger(gridVersion)) return false;
    if (gridVersion < 1 || gridVersion > GRID_VERSION) return false;
  }
  if (grid !== undefined && !Array.isArray(grid)) return false;
  if (tiles !== undefined && !record(tiles)) return false;
  if (enabled !== undefined && !strings(enabled)) return false;
  // Migrating a pre-grid layout can append built-in panels after the saved custom panels.
  if (panels === undefined) return gridVersion !== GRID_VERSION;
  return preservedItems(panels, restored.panels, gridVersion !== GRID_VERSION);
}

// parseWorkspace intentionally repairs malformed input for display. Before an automatic
// save, reject a fallback board or dropped entries so the original can still be recovered.
function preserved(raw: unknown, workspace: DashboardWorkspace): boolean {
  if (!record(raw)) return false;
  if (raw.version === 1) {
    const [main] = workspace.boards;
    return main.preset === undefined && preservedLayout(raw, main.layout);
  }
  if (raw.version !== 2 || !Array.isArray(raw.boards) || raw.boards.length !== workspace.boards.length) return false;
  for (const key of ["mine", "myStyles", "myPresets"] as const) {
    const saved = raw[key];
    if (saved === undefined) continue;
    if (!Array.isArray(saved) || saved.length !== (workspace[key]?.length ?? 0)) return false;
    // A set can survive sanitization even when one of its tiles was dropped.
    for (const [i, entry] of saved.entries()) {
      if (!record(entry)) return false;
      if (key === "mine" && !preservedBundle(entry.bundle, workspace.mine?.[i]?.bundle)) return false;
      if (key === "myPresets" && !preservedBundle(entry.layout, workspace.myPresets?.[i]?.layout)) return false;
    }
  }
  return raw.boards.every((board, index) => {
    const restored = workspace.boards[index];
    return (
      record(board) &&
      board.id === restored.id &&
      board.preset === restored.preset &&
      (board.enabled === undefined || strings(board.enabled)) &&
      preservedLayout(board.layout, restored.layout)
    );
  });
}

export async function readWorkspace(): Promise<DashboardWorkspace> {
  const layout = await getUiPref("dashboardWorkspace");
  // The preference API returns an empty string on first use and null on a failed read.
  if (layout === null) throw new Error("Cannot read dashboard preferences");
  if (layout === "") return parseWorkspace(layout, []);
  const raw: unknown = JSON.parse(layout);
  let enabled: string[] = [];
  if (needsLegacyWidgets(raw)) {
    const widgets = await getUiPref("dashboardWidgets");
    if (widgets === null) throw new Error("Cannot read dashboard widgets");
    if (widgets !== "" && !strings(JSON.parse(widgets))) throw new Error("Invalid dashboard widgets");
    enabled = parseDashboardWidgets(widgets);
  }
  const workspace = parseWorkspace(layout, enabled);
  if (!preserved(raw, workspace)) throw new Error("Cannot safely load the saved dashboard layout");
  return workspace;
}
