export type DashboardCommand = {
  action:
    | "list"
    | "create"
    | "rename"
    | "duplicate"
    | "switch"
    | "arrange"
    | "move"
    | "resize";
  board?: string;
  name?: string;
  template?: string;
  tile?: string;
  x?: number;
  y?: number;
  w?: number;
  h?: number;
};

export type DashboardPreview = { text: string; apply?: () => Promise<void> };
export type DashboardRequest = {
  command: DashboardCommand;
  accept: (preview: DashboardPreview) => void;
};
export const dashboardRequestEvent = "sharx:assistant-dashboard";
