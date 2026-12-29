import type {
  DashboardMetricsPayload,
  NodeRow,
  NodesAgg,
} from "@/lib/dashboardMetricsNodes";

export type Value = number | null;
export type MonitorNode = NodeRow & {
  ifaceIpv4?: string;
  ifaceIpv6?: string;
  workerVersion?: string;
  xrayVersion?: string;
  telemtVersion?: string;
  diskUsed?: Value;
  diskTotal?: Value;
  observedOnlineClients?: Value;
};
export type Snapshot = Omit<DashboardMetricsPayload, "nodes" | "nodesAgg"> & {
  nodes: MonitorNode[];
  nodesAgg?: (NodesAgg & { uniqueOnlineClients?: Value }) | null;
};
export const periods = [1, 6, 24, 168] as const;
export type Period = (typeof periods)[number];
export type HistoryPoint = {
  t: number;
  observed: number;
  expected: number;
  upload: Value;
  download: Value;
  cpu: Value;
  mem: Value;
  disk: Value;
  latencyMs: Value;
  onlineNodes: Value;
  onlineClients: Value;
};
export type History = {
  upRate: Value;
  downRate: Value;
  nodeRates: Record<string, { upRate: Value; downRate: Value }>;
  at: number;
  rangeStart: number;
  rangeEnd: number;
  bucketSeconds: number;
  points: HistoryPoint[];
  latencyP95Ms: Value;
  nodeTraffic: Record<string, Value[]>;
};
export function valid(n: unknown): n is number {
  return typeof n === "number" && Number.isFinite(n) && n >= 0;
}
export function warningMetric(n: MonitorNode): string | null {
  for (const [name, value] of [
    ["CPU", n.cpu],
    ["RAM", n.mem],
    ["Disk", n.disk],
    ["Link", n.linkLoadPct],
    ["Quota", n.trafficLimitPct],
  ] as const) {
    if (valid(value) && value >= 80) return name;
  }
  return null;
}
export function nodeState(n: MonitorNode) {
  if (!n.enable) return "disabled";
  if (n.status === "offline" || n.status === "error") return "offline";
  if (!n.online || !valid(n.lastCheckAge) || n.lastCheckAge > 120)
    return "unknown";
  return warningMetric(n) ? "warning" : "online";
}
export function fresh(n: MonitorNode) {
  const state = nodeState(n);
  return state === "online" || state === "warning";
}
export function totalRate(n: MonitorNode) {
  return valid(n.upRate) && valid(n.downRate) ? n.upRate + n.downRate : null;
}
export function aggregate(numbers: Value[]): Value {
  const measured = numbers.filter(valid);
  return measured.length ? measured.reduce((a, b) => a + b, 0) : null;
}
export function historyTraffic(history?: History) {
  const size = history?.bucketSeconds;
  const points = history?.points ?? [];
  const total = points.map((p) =>
    valid(p.upload) && valid(p.download) ? p.upload + p.download : null,
  );
  const rate = (v: Value) =>
    valid(v) && valid(size) && size > 0 ? v / size : null;
  return {
    bytes: aggregate(total),
    samples: total.filter(valid).length,
    total,
    up: points.map((p) => rate(p.upload)),
    down: points.map((p) => rate(p.download)),
  };
}
export function speedUnit(values: Value[], ru: boolean) {
  const peak = values.reduce<number>(
    (s, n) => (valid(n) ? Math.max(n * 8, s) : s),
    0,
  );
  const index = peak >= 1e9 ? 3 : peak >= 1e6 ? 2 : peak >= 1e3 ? 1 : 0;
  const name = (
    ru
      ? ["бит/с", "Кбит/с", "Мбит/с", "Гбит/с"]
      : ["bps", "Kbps", "Mbps", "Gbps"]
  )[index];
  return {
    name,
    scale: (n: Value) => (valid(n) ? (n * 8) / 1000 ** index : null),
  };
}
export function display(n: Value | undefined, ru: boolean, precision = 0) {
  return valid(n)
    ? n.toLocaleString(ru ? "ru-RU" : "en-US", {
        maximumFractionDigits: precision,
      })
    : "—";
}
export function byteLabel(bytes: Value | undefined, ru: boolean) {
  if (!valid(bytes)) return ["—", ""];
  const power = Math.min(
    5,
    Math.floor(Math.log(Math.max(1, bytes)) / Math.log(1024)),
  );
  return [
    display(bytes / 1024 ** power, ru, 2),
    (ru
      ? ["Б", "КБ", "МБ", "ГБ", "ТБ", "ПБ"]
      : ["B", "KB", "MB", "GB", "TB", "PB"])[power],
  ];
}
export function periodLabel(h: Period, ru: boolean) {
  return h === 168 ? (ru ? "7 д" : "7 d") : h + (ru ? " ч" : " h");
}
export function segments(values: Value[]) {
  const result: { index: number; value: number }[][] = [];
  let part: { index: number; value: number }[] = [];
  values.forEach((value, index) => {
    if (!valid(value)) {
      part = [];
      return;
    }
    if (!part.length) result.push(part);
    part.push({ index, value });
  });
  return result;
}
export type SortKey =
  | "name"
  | "observedOnlineClients"
  | "cpu"
  | "mem"
  | "rate"
  | "latencyMs";
export function sortedNodes(
  nodes: MonitorNode[],
  query: string,
  key: SortKey,
  desc: boolean,
) {
  const filter = query.trim().toLowerCase();
  const by = (n: MonitorNode) =>
    key === "rate"
      ? totalRate(n)
      : key === "name"
        ? n.name
        : fresh(n)
          ? (n[key] ?? null)
          : null;
  return nodes
    .filter(
      (n) =>
        !filter ||
        n.name.toLowerCase().includes(filter) ||
        String(n.id).includes(filter),
    )
    .sort((a, b) => {
      const av = by(a),
        bv = by(b);
      if (av == null || bv == null)
        return av == null ? (bv == null ? a.id - b.id : 1) : -1;
      const order =
        typeof av === "string"
          ? av.localeCompare(String(bv), undefined, { numeric: true })
          : av - Number(bv);
      return order === 0 ? a.id - b.id : order * (desc ? -1 : 1);
    });
}
