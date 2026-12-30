import { afterEach, describe, expect, it, vi } from "vitest";
import { emptyLayout, parseWorkspace, presetLayout } from "./dashboardBuilder";
import { makeMyEntry } from "./dashboardCatalog";
import { GRID_VERSION } from "./dashboardGrid";
import { activateMonitor } from "./dashboardOptIn";
import { makeMyPreset } from "./dashboardPresets";
import { readWorkspace } from "./dashboardWorkspaceIO";
import { getUiPref } from "./uiPrefs";

vi.mock("./uiPrefs", () => ({ getUiPref: vi.fn() }));

function stored(layout: string | null, widgets: string | null = "") {
  vi.mocked(getUiPref).mockImplementation(async (key) => key === "dashboardWorkspace" ? layout : widgets);
}

afterEach(() => { vi.resetAllMocks(); });

describe("loading a dashboard before an automatic save", () => {
  it("accepts empty preferences from the server on first use", async () => {
    stored("", null);
    expect(await readWorkspace()).toEqual(parseWorkspace("", []));
    expect(getUiPref).toHaveBeenCalledTimes(1);
    expect(getUiPref).toHaveBeenCalledWith("dashboardWorkspace");
  });

  it("migrates a single v1 board using the user's enabled widgets", async () => {
    const raw = JSON.stringify({ version: 1, order: ["logs", "resources"], tiles: { logs: { title: "Events" } } });
    stored(raw, '["logs"]');
    const ws = await readWorkspace();
    expect(getUiPref).toHaveBeenCalledWith("dashboardWidgets");
    expect(ws).toEqual(parseWorkspace(raw, ["logs"]));
    expect(ws.boards[0].layout.panels.map((panel) => panel.widget)).toEqual(["logs", "telemt_dc"]);
  });

  it("migrates older boards with their own enabled list independently of shared widgets", async () => {
    const layout = { version: 1, order: ["logs", "resources"], panels: [] };
    const board = { id: "one", layout, enabled: ["logs"] };
    for (const raw of [
      { ...layout, enabled: ["logs"] },
      { version: 2, activeId: "one", boards: [board] },
      { version: 2, activeId: "one", boards: [{ ...board, enabled: [] }] },
    ]) {
      const saved = JSON.stringify(raw);
      stored(saved, null);
      expect(await readWorkspace()).toEqual(parseWorkspace(saved, []));
    }
    expect(getUiPref).not.toHaveBeenCalledWith("dashboardWidgets");
  });

  it.each([undefined, 1, 2, 3])("reads shared widgets only once for mixed boards on grid %s", async (gridVersion) => {
    const layout = { version: 1, gridVersion, order: ["logs", "resources"], panels: [] };
    const saved = JSON.stringify({
      version: 2, activeId: "one", telemtDc: true,
      boards: [
        { id: "one", layout: emptyLayout() },
        { id: "two", layout, enabled: [] },
        { id: "three", layout },
        { id: "four", layout },
      ],
    });
    stored(saved, '["logs"]');
    const ws = await readWorkspace();
    expect(ws).toEqual(parseWorkspace(saved, ["logs"]));
    expect(ws.boards.map(b => b.layout.panels.map(p => p.widget))).toEqual([[], [], ["logs"], ["logs"]]);
    expect(vi.mocked(getUiPref).mock.calls).toEqual([["dashboardWorkspace"], ["dashboardWidgets"]]);
    stored(saved, null);
    await expect(readWorkspace()).rejects.toThrow();
  });

  it.each([null, "{", "[1]"])("keeps a self-contained board when legacy widgets are unavailable (%s)", async (widgets) => {
    const layout = presetLayout("classic");
    for (const raw of [layout, { version: 2, boards: [{ id: "one", layout }] }]) {
      const saved = JSON.stringify(raw);
      stored(saved, widgets);
      expect(await readWorkspace()).toEqual(parseWorkspace(saved, []));
    }
    expect(getUiPref).not.toHaveBeenCalledWith("dashboardWidgets");
  });

  it("retains a v2 workspace and a deliberately empty board even with empty legacy preferences", async () => {
    const raw = JSON.stringify({
      version: 2,
      telemtDc: true,
      activeId: "empty",
      boards: [
        { id: "n", name: "Overview", layout: presetLayout("monitor"), enabled: [], preset: "monitor" },
        { id: "empty", name: "Notes", layout: emptyLayout(), enabled: [] },
      ],
      myStyles: [{ id: "s", name: "Saved style", style: { blur: 4 } }],
    });
    stored(raw);
    expect(await readWorkspace()).toEqual(JSON.parse(raw));
  });

  it.each([null, "{", "null", "[]", " ", '{"version":3}', '{"version":1,"order":null}', '{"version":2,"boards":[]}'])(
    "refuses failed reads, unknown formats and broken data (%s)",
    async (raw) => {
      stored(raw);
      await expect(readWorkspace()).rejects.toThrow();
    },
  );

  it.each([null, "{", "{}", "[1]"])("refuses failed or malformed widget preferences (%s)", async (widgets) => {
    stored('{"version":1,"order":["logs"]}', widgets);
    await expect(readWorkspace()).rejects.toThrow();
  });

  it("keeps existing boards, saved sets, presets and styles when enabling monitoring", async () => {
    const layout = presetLayout("classic");
    const from = { ...layout, grid: layout.grid! };
    const raw = JSON.stringify({
      version: 2, activeId: "one", telemtDc: true,
      boards: [{ id: "one", name: "Custom", layout, enabled: [], preset: "classic" }],
      mine: [makeMyEntry("set", "My tiles", from)],
      myPresets: [makeMyPreset("preset", "My board", "", from)],
      myStyles: [{ id: "style", name: "My style", style: { blur: 4 } }],
    });
    stored(raw, null);
    const before = await readWorkspace();
    expect(before).toEqual(parseWorkspace(raw, []));
    const updated = activateMonitor(before, "Network overview")!;
    stored(JSON.stringify(updated), null);
    const after = await readWorkspace();
    expect(after).toEqual(updated);
    expect(after.boards.slice(0, -1)).toEqual(before.boards);
    expect(after.mine).toEqual(before.mine);
    expect(after.myPresets).toEqual(before.myPresets);
    expect(after.myStyles).toEqual(before.myStyles);
    expect(getUiPref).not.toHaveBeenCalledWith("dashboardWidgets");
  });

  it.each(["mine", "myPresets"])("rejects partial loss within a saved %s entry", async (key) => {
    const layout = presetLayout("classic");
    const from = { ...layout, grid: layout.grid! };
    const set = makeMyEntry("set", "My tiles", from)!;
    const preset = makeMyPreset("preset", "My board", "", from)!;
    const bundle = key === "mine" ? set.bundle : preset.layout;
    bundle.panels[0] = { ...bundle.panels[0], kind: "widget", widget: "unknown" };
    const raw = JSON.stringify({
      version: 2, activeId: "one", boards: [{ id: "one", layout }],
      mine: [set], myPresets: [preset],
    });
    // The top-level entry survives the normal forgiving parser.
    expect(parseWorkspace(raw, [])[key as "mine" | "myPresets"]).toHaveLength(1);
    stored(raw);
    await expect(readWorkspace()).rejects.toThrow("Cannot safely load");
  });

  it("refuses broken nested boards, future grid versions and silent truncation", async () => {
    const board = { id: "one", name: "Personal", layout: emptyLayout(), enabled: [] };
    for (const boards of [
      [board, null],
      [board, board],
      [{ ...board, layout: { ...emptyLayout(), grid: "broken" } }],
      [{ ...board, layout: { ...emptyLayout(), panels: [null] } }],
      [{ ...board, layout: { ...emptyLayout(), panels: [{ id: "custom-test", kind: "widget", widget: "unknown" }] } }],
      [{ ...board, layout: { ...emptyLayout(), version: 2 } }],
      [{ ...board, layout: { ...emptyLayout(), gridVersion: GRID_VERSION + 1 } }],
      Array.from({ length: 13 }, (_, i) => ({ ...board, id: String(i) })),
    ]) {
      stored(JSON.stringify({ version: 2, activeId: "one", boards }));
      await expect(readWorkspace()).rejects.toThrow();
    }
  });
});
