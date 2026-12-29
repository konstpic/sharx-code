import { describe, expect, it } from "vitest";
import {
  emptyLayout,
  parseWorkspace,
  presetLayout,
  saveActiveBoard,
  type DashboardWorkspace,
} from "./dashboardBuilder";
import { makeMyEntry } from "./dashboardCatalog";
import { activateMonitor, switchFromMonitor } from "./dashboardOptIn";
import { makeMyPreset } from "./dashboardPresets";

const roundTrip = (workspace: DashboardWorkspace) => parseWorkspace(JSON.stringify(workspace), []);

function boards(count: number): DashboardWorkspace {
  return {
    version: 2,
    telemtDc: true,
    activeId: "board-monitor",
    boards: Array.from({ length: count }, (_, i) => ({
      id: i === 0 ? "board-monitor" : `board-monitor-${i + 1}`,
      name: "Обзор сети",
      layout: emptyLayout(),
      enabled: [],
    })),
  };
}

describe("network overview in the dashboard builder", () => {
  it("adds a separate board even if the name and candidate IDs are already in use", () => {
    const original = boards(11);
    const snapshot = structuredClone(original);
    const next = activateMonitor(original, "Обзор сети")!;
    expect(original).toEqual(snapshot);
    expect(next.boards).toHaveLength(12);
    expect(next.boards.slice(0, 11)).toEqual(original.boards);
    expect(new Set(next.boards.map((board) => board.id)).size).toBe(12);
    expect(next.boards[11]).toEqual({
      id: next.activeId,
      name: "Обзор сети",
      preset: "monitor",
      layout: presetLayout("monitor"),
      enabled: [],
    });
    expect(roundTrip(next)).toEqual(next);
  });

  it("preserves migrated layouts and saved tiles, styles and presets across saves", () => {
    const legacy = parseWorkspace(
      JSON.stringify({ version: 1, order: ["cpu_gauge"], tiles: { cpu_gauge: { title: "Berlin" } } }),
      ["cpu_gauge"],
    );
    const layout = legacy.boards[0].layout;
    const source = { ...layout, grid: layout.grid! };
    const custom = roundTrip({
      ...legacy,
      mine: [makeMyEntry("my-tile", "CPU", source, [layout.order[0]])!],
      myStyles: [{ id: "night", name: "Night", style: { blur: 5 } }],
      myPresets: [makeMyPreset("my-cpu", "CPU board", "Berlin", source, {}, 1)!],
    });
    expect(custom.mine).toHaveLength(1);
    expect(custom.myStyles).toHaveLength(1);
    expect(custom.myPresets).toHaveLength(1);
    const before = structuredClone(custom);
    const active = activateMonitor(custom, "Network overview")!;
    const restored = switchFromMonitor(roundTrip(active));
    expect(custom).toEqual(before);
    expect(restored.activeId).toBe(before.activeId);
    expect({ ...restored, boards: restored.boards.slice(0, 1) }).toEqual(before);
  });

  it("reactivates a renamed, edited monitor at the board limit without resetting its tiles", () => {
    const next = activateMonitor(boards(11), "Network overview")!;
    next.boards[11].name = "My monitoring";
    const edited = roundTrip(saveActiveBoard(next, emptyLayout()));
    const away = switchFromMonitor(edited);
    expect(away.activeId).toBe(edited.boards[0].id);
    const before = structuredClone(away);
    expect(activateMonitor(away, "Обзор сети")).toEqual(edited);
    expect(away).toEqual(before);
    expect(activateMonitor(edited, "Other locale")).toBe(edited);
  });

  it("refuses to truncate a full workspace without a monitor", () => {
    const full = boards(12);
    const before = structuredClone(full);
    expect(activateMonitor(full, "Network overview")).toBeNull();
    expect(full).toEqual(before);
  });

  it("switches past multiple monitors to the first ordinary board", () => {
    const mixed = boards(4);
    mixed.boards[0].preset = "monitor";
    mixed.boards[1].preset = "monitor";
    const next = switchFromMonitor(mixed);
    expect(next.activeId).toBe(mixed.boards[2].id);
    expect(next.boards).toBe(mixed.boards);
    expect(activateMonitor(next, "Overview")).toEqual(mixed);
  });

  it("keeps the active monitor when all boards are monitors", () => {
    const all = boards(2);
    all.boards.forEach((board) => { board.preset = "monitor"; });
    all.activeId = all.boards[1].id;
    expect(activateMonitor(all, "Network overview")).toBe(all);
    expect(switchFromMonitor(all)).toBe(all);
  });
});
