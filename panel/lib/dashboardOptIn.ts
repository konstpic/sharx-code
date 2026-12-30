import { presetLayout, type DashboardBoard, type DashboardWorkspace } from "./dashboardBuilder";

function activate(workspace: DashboardWorkspace, board: DashboardBoard | undefined): DashboardWorkspace {
  if (!board || board.id === workspace.activeId) return workspace;
  return { ...workspace, activeId: board.id };
}

/** Keep all existing boards intact, including a monitor that the user has edited or renamed. */
export function activateMonitor(workspace: DashboardWorkspace, name: string): DashboardWorkspace | null {
  const { boards, activeId } = workspace;
  const monitors = boards.filter((board) => board.preset === "monitor");
  if (monitors.length) return activate(workspace, monitors.find((board) => board.id === activeId) ?? monitors[0]);

  // parseWorkspace retains the first twelve boards. Never create a thirteenth that would disappear on reload.
  if (boards.length >= 12) return null;
  const ids = new Set(boards.map((board) => board.id));
  let id = "board-monitor";
  for (let suffix = 2; ids.has(id); suffix++) id = `board-monitor-${suffix}`;

  const board: DashboardBoard = { id, name, preset: "monitor", layout: presetLayout("monitor"), enabled: [] };
  return { ...workspace, activeId: id, boards: [...boards, board] };
}

export function switchFromMonitor(workspace: DashboardWorkspace): DashboardWorkspace {
  return activate(workspace, workspace.boards.find((board) => board.preset !== "monitor"));
}
