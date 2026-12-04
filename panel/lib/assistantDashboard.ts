import {
  dashboardTemplate,
  layoutConstraints,
  saveActiveBoard,
  type DashboardWorkspace,
  type DashboardLayout,
} from "./dashboardBuilder";
import {
  autoArrange,
  moveItem,
  resizeItem,
  GRID_COLS,
  GRID_VERSION,
} from "./dashboardGrid";
import type { EntityTemplateContext } from "./dashboardMetricsTemplates";
import { atomDef } from "./dashboardLayout";

import type { DashboardCommand } from "./assistantDashboardEvents";

type Translate = (key: string) => string;

export function planDashboard(
  command: DashboardCommand,
  workspace: DashboardWorkspace,
  layout: DashboardLayout,
  entities: EntityTemplateContext,
  t: Translate,
) {
  const snapshot = saveActiveBoard(workspace, layout);
  const same = (left: string, right: string) =>
    left.trim().toLocaleLowerCase() === right.trim().toLocaleLowerCase();
  const fail = (key: string): never => {
    throw new Error(t("assistant.dashboard." + key));
  };
  const names = snapshot.boards.map((b) => b.name).join(", ");
  const target = (command.action === "create" ? command.name || command.board : command.board)?.trim();
  const matches = snapshot.boards.filter((b) =>
    target ? same(b.name, target) : b.id === snapshot.activeId,
  );
  const panelTitle = (p: DashboardLayout["panels"][number]) => {
    const def = atomDef(p.widget ?? p.preset ?? "");
    return p.title || (def ? t(def.title) : p.id);
  };
  if (command.action === "create") {
    if (snapshot.boards.length >= 12) fail("limit");
    if (target && (target.length > 60 || matches.length)) fail("duplicate");
    const kind = command.template || "monitoring";
    if (
      ![
        "monitoring",
        "network",
        "minimal",
        "nodes",
        "balancers",
        "classic",
        "v271",
      ].includes(kind)
    )
      fail("templateError");
    const board = dashboardTemplate(kind, t, entities);
    if (target) board.name = target;
    if (snapshot.boards.some((b) => same(b.name, board.name)))
      fail("duplicate");
    return {
      text: [
        t("pages.builder.newDashboard"),
        board.name,
        t("pages.builder.template"),
        kind,
      ].join(" · "),
      next: {
        ...snapshot,
        activeId: board.id,
        boards: [...snapshot.boards, board],
      },
    };
  }
  if (matches.length !== 1)
    throw new Error(t("assistant.dashboard.chooseBoard") + " · " + names);
  const board = matches[0];
  const tiles = board.layout.panels;
  const labelOf = (p: (typeof tiles)[number]) =>
    board.layout.tiles[p.id]?.title || panelTitle(p);
  const labels = tiles.map(labelOf);
  const title = board.name;
  if (command.action === "list")
    return { text: names + "\n" + title + " · " + labels.join(", ") };
  if (command.action === "rename" || command.action === "duplicate") {
    const name = command.name?.trim();
    if (
      !name ||
      name.length > 60 ||
      snapshot.boards.some((b) => same(b.name, name))
    )
      return fail("duplicate");
    if (command.action === "duplicate" && snapshot.boards.length >= 12)
      return fail("limit");
    const result =
      command.action === "rename"
        ? { ...board, name }
        : {
            ...structuredClone(board),
            name,
            id: "board-" + crypto.randomUUID(),
          };
    const boards =
      command.action === "rename"
        ? snapshot.boards.map((b) => (b.id === board.id ? result : b))
        : [...snapshot.boards, result];
    return {
      text:
        t(
          command.action === "rename"
            ? "pages.builder.dashboardName"
            : "pages.builder.duplicate",
        ) +
        " · " +
        board.name +
        " → " +
        name,
      next: { ...snapshot, activeId: result.id, boards },
    };
  }
  let nextLayout = board.layout;
  let info = title;
  const grid = nextLayout.grid ?? [];
  const constraints = layoutConstraints(nextLayout);
  if (command.action === "arrange")
    nextLayout = {
      ...nextLayout,
      gridVersion: GRID_VERSION,
      grid: autoArrange(grid, constraints),
    };
  else if (command.action === "move" || command.action === "resize") {
    const matches = tiles.filter(
      (p) => same(labelOf(p), command.tile || "") || p.id === command.tile,
    );
    if (matches.length !== 1)
      throw new Error(
        t("assistant.dashboard.chooseTile") + " · " + labels.join(", "),
      );
    const item = grid.find((i) => i.id === matches[0].id);
    if (!item) return fail("chooseTile");
    const integer = (value: number | undefined, min: number, max: number) => {
      if (
        value === undefined ||
        !Number.isInteger(value) ||
        value < min ||
        value > max
      )
        return fail("geometry");
      return value;
    };
    const next =
      command.action === "move"
        ? moveItem(
            grid,
            item.id,
            integer(command.x, 0, GRID_COLS - 1),
            integer(command.y, 0, 1000),
            constraints,
          )
        : resizeItem(
            grid,
            item.id,
            {
              ...item,
              w: integer(command.w, 1, GRID_COLS),
              h: integer(command.h, 1, 100),
            },
            constraints,
          );
    const rect = next.find((i) => i.id === item.id)!;
    info +=
      " · " +
      labelOf(matches[0]) +
      " · x=" +
      rect.x +
      " y=" +
      rect.y +
      " · " +
      rect.w +
      "×" +
      rect.h;
    nextLayout = { ...nextLayout, gridVersion: GRID_VERSION, grid: next };
  } else if (command.action !== "switch") return fail("geometry");
  return {
    text: t("assistant.dashboard." + command.action) + " · " + info,
    next: {
      ...snapshot,
      activeId: board.id,
      boards: snapshot.boards.map((b) =>
        b.id === board.id ? { ...b, layout: nextLayout } : b,
      ),
    },
  };
}
