import { expect, it } from "vitest";
import { parseWorkspace } from "./dashboardBuilder";
import { planDashboard } from "./assistantDashboard";
const t = (key: string) => key;
it("creates a distinct native workspace board and preserves its template on reload", () => {
  const existing = parseWorkspace(null, []);
  const create = planDashboard(
    { action: "create", board: "Fleet", template: "monitoring" },
    existing,
    existing.boards[0].layout,
    {},
    t,
  );
  const loaded = parseWorkspace(JSON.stringify(create.next), []);
  const fleet = loaded.boards.find((b) => b.name === "Fleet")!;
  expect(fleet.id).toBe(loaded.activeId);
  expect(fleet.layout.panels.length).toBeGreaterThan(1);
  expect(loaded.boards[0].name).toBe(existing.boards[0].name);
  const tile = fleet.layout.grid![0];
  const resized = planDashboard(
    { action: "resize", tile: tile.id, w: 12, h: 6 },
    loaded,
    fleet.layout,
    {},
    t,
  );
  expect(
    resized.next?.boards[1].layout.grid?.find((i) => i.id === tile.id)?.w,
  ).toBe(12);
  expect(resized.next?.boards[0]).toEqual(loaded.boards[0]);
  expect(() =>
    planDashboard(
      { action: "arrange", board: "Unknown" },
      loaded,
      fleet.layout,
      {},
      t,
    ),
  ).toThrow();
  expect(() =>
    planDashboard(
      { action: "create", board: "fleet" },
      loaded,
      fleet.layout,
      {},
      t,
    ),
  ).toThrow();
});

it("copies and renames a board without editing the source tiles", () => {
  const saved = parseWorkspace(null, []);
  const original = saved.boards[0];
  const duplicate = planDashboard(
    { action: "duplicate", name: "Second" },
    saved,
    original.layout,
    {},
    t,
  ).next!;
  expect(duplicate.boards[1].layout).toEqual(original.layout);
  expect(duplicate.boards[1].id).not.toEqual(original.id);
  const rename = planDashboard(
    { action: "rename", name: "Operations" },
    duplicate,
    duplicate.boards[1].layout,
    {},
    t,
  ).next!;
  expect(rename.boards.map((b) => b.name)).toEqual([
    original.name,
    "Operations",
  ]);
  expect(rename.activeId).toBe(duplicate.activeId);
});

it("uses the name supplied for a new dashboard instead of the template caption", () => {
  const workspace = parseWorkspace(null, []);
  const plan = planDashboard({action:"create",name:"Shift",template:"monitoring"}, workspace, workspace.boards[0].layout, {}, t);
  expect(plan.next?.boards.at(-1)?.name).toBe("Shift");
});
