import { relayNodeId, type MeshView } from "../mesh/model";

export type Bytes = { up: number; down: number };
type Sample = { sampledAt?: number; intervalSec?: number };
type Counter = Partial<Bytes> & Sample;
type Entity = { id: number; name?: string; enable?: boolean; status?: string };
export type RouteChange = {
  at: number;
  from: string;
  to: string;
  before: string;
  after: string;
};
type Proxy = Entity & {
  remark?: string;
  protocol: string;
  tag: string;
  nodeIds?: number[];
  coreConfigProfileId?: number;
};
export type Matrix = {
  multiNode: boolean;
  nodes?: { id: number; fetch: string }[] | null;
  rows?:
    | { email: string; values: (Bytes & { ok: boolean; online: boolean })[] }[]
    | null;
};
export type Sources = {
  multi: boolean;
  nodes: (Entity &
    Counter & {
      responseTime?: number;
      ipCheck?: string;
      ifaceIpv4?: string;
      ifaceIpv6?: string;
      trafficResetDay?: number;
      inbounds?: Entity[];
      profiles?: Entity[];
    })[];
  inbounds: (Proxy &
    Counter & {
      port: number;
      nodeId?: number;
      nodeBindings?: { nodeId: number; traffic?: Bytes & Sample }[];
    })[];
  hosts: (Entity & {
    address: string;
    port: number;
    inboundIds?: number[];
    inboundId?: number;
    nodeId?: number;
    poolId?: number;
    kind?: string;
  })[];
  pools: (Entity & {
    ipCheck?: string;
    live?: {
      pools?: {
        id: number;
        members?: {
          host: string;
          port: number;
          up: boolean | null;
          rttMs?: number;
        }[];
      }[];
    };
    pools?: {
      id: number;
      inboundId: number;
      listenPort: number;
      inboundPort?: number;
      enable: boolean;
      members?: { nodeId: number; enable: boolean }[];
    }[];
  })[];
  outbounds: Proxy[];
  stats: (Bytes & { tag: string })[];
  mesh: MeshView & { route_changes?: RouteChange[] | null };
  matrix: Matrix;
};
export const initial: Sources = {
  multi: true,
  nodes: [],
  inbounds: [],
  hosts: [],
  pools: [],
  outbounds: [],
  stats: [],
  mesh: {},
  matrix: { multiNode: true },
};
export type Point = Bytes & { time: number; ttl?: number };
export const TTL = 30000;
export class Rates {
  constructor(private windowMs = 0) {}
  private history = new Map<string, Point[]>();
  private previous = new Map<string, Point & { receivedAt: number }>();
  readonly series = new Map<string, Point[]>();
  add(id: string, bytes: Counter, receivedAt: number) {
    const { up, down } = bytes;
    if (
      up == null ||
      down == null ||
      !Number.isFinite(up) ||
      !Number.isFinite(down) ||
      up < 0 ||
      down < 0
    )
      return;
    // Worker samples can span many WebSocket frames. Use the source clock
    // for byte deltas and the browser clock for freshness.
    const time = bytes.sampledAt ?? receivedAt;
    const ttl = Math.max(TTL, (bytes.intervalSec ?? 0) * 2000 + 5000);
    const prev = this.previous.get(id);
    if (prev && time >= prev.time && time - prev.time < 500) return;
    this.previous.set(id, { up, down, time, ttl, receivedAt });
    if (
      !prev ||
      time < prev.time ||
      time - prev.time > ttl ||
      up < prev.up ||
      down < prev.down
    ) {
      this.history.set(id, [{ time, up, down }]);
      this.series.delete(id);
      return;
    }
    // Repeated WS frames often carry the same sample until the next core poll.
    const history = this.history.get(id) ?? [prev];
    while (history.length > 1 && history[1].time <= time - this.windowMs)
      history.shift();
    const base = history[0];
    history.push({ time, up, down });
    this.history.set(id, history);
    const scale = 8 / 1000 / (time - base.time);
    const samples = (this.series.get(id) || []).filter(
      (p) => receivedAt - p.time <= 60000,
    );
    samples.push({
      time: receivedAt,
      ...(ttl > TTL ? { ttl } : {}),
      up: (up - base.up) * scale,
      down: (down - base.down) * scale,
    });
    this.series.set(id, samples);
  }
  forget(id: string) {
    this.history.delete(id);
    this.previous.delete(id);
    this.series.delete(id);
  }
  prune(now: number) {
    for (const [id, p] of this.previous)
      if (now - p.receivedAt > Math.max(60000, p.ttl ?? TTL)) {
        this.forget(id);
      }
  }
}
export function clientTotals(matrix: Matrix, email: string) {
  const rows = (matrix.rows ?? []).filter(
    (row) => !email || row.email === email,
  );
  const totals = new Map<number, Bytes>();
  let online = 0;
  const cols = matrix.nodes ?? [];
  for (const row of rows) {
    let active = false;
    cols.forEach((col, i) => {
      const v = row.values?.[i];
      if (!v?.ok || col.fetch !== "ok") return;
      const sum = totals.get(col.id) ?? { up: 0, down: 0 };
      sum.up += v.up;
      sum.down += v.down;
      totals.set(col.id, sum);
      active ||= v.online;
    });
    if (active) online++;
  }
  return { online, totals };
}
export type Kind =
  | "clients"
  | "hosts"
  | "inbounds"
  | "pools"
  | "nodes"
  | "outbounds"
  | "egress"
  | "relay";
export type Vertex = {
  id: string;
  kind: Kind;
  name: string;
  desc: string;
  col: number;
  disabled?: boolean;
  metric?: string;
  members?: Vertex[];
};
export type Edge = {
  from: string;
  to: string;
  metrics?: string[];
  metric?: string;
  disabled?: boolean;
};
export const bindingKey = (ib: number, node: number) => "p" + ib + "-" + node;
export function edgeRate(
  edge: Edge,
  current: (id: string) => Point | undefined,
) {
  if (edge.disabled) return;
  const ids = edge.metrics ?? (edge.metric ? [edge.metric] : []);
  let result: Point | undefined;
  for (const id of new Set(ids)) {
    const p = current(id);
    if (!p) continue;
    result = result
      ? {
          time: Math.min(p.time, result.time),
          up: result.up + p.up,
          down: result.down + p.down,
        }
      : p;
  }
  return result;
}
export function graph(
  data: Sources,
  clients: boolean,
  email: string,
  txt: (k: string) => string,
) {
  const nodes: Vertex[] = [],
    edges: Edge[] = [];
  const add = (
    id: string,
    kind: Kind,
    name: string,
    desc: string,
    col: number,
    disabled = false,
    metric?: string,
  ) => nodes.push({ id, kind, name, desc, col, disabled, metric });
  const link = (from: string, to: string, metric?: string, disabled = false) =>
    edges.push({ from, to, metric, disabled });
  const workers = data.multi
    ? data.nodes
    : [{ id: 0, name: txt("local") } as Sources["nodes"][number]];
  const bindings = new Map<number, Set<number>>();
  function bind(i: number, n: number) {
    if (!bindings.has(i)) bindings.set(i, new Set());
    bindings.get(i)!.add(n);
  }
  for (const n of workers) {
    const id = "n" + n.id;
    add(
      id,
      "nodes",
      n.name || "#" + n.id,
      [n.status, n.responseTime ? n.responseTime + " ms" : ""]
        .filter(Boolean)
        .join(" · "),
      4,
      n.enable === false || n.status === "offline" || n.status === "error",
      clients ? "c" + n.id : data.multi ? id : undefined,
    );
    for (const ib of n.inbounds ?? []) bind(ib.id, n.id);
  }
  if (clients) {
    const { online, totals } = clientTotals(data.matrix, email);
    add(
      "clients",
      "clients",
      email || txt("clients"),
      online + " " + txt("online"),
      0,
      false,
      "clients",
    );
    for (const [id] of totals) link("clients", "n" + id, "c" + id);
  } else {
    if (data.inbounds.length)
      add(
        "ingress",
        "clients",
        txt("clients"),
        txt("ingress"),
        0,
        false,
        "ingress",
      );
    // An inbound owns its published endpoints. Only a placement or pool
    // identifies the next hop. An address override alone doesn't prove one.
    const placements = new Set<string>(),
      poolHosts = new Set<string>();
    const pools = new Map(
      data.pools.flatMap((b) =>
        (b.pools ?? []).map(
          (p) =>
            [p.id, { id: "b" + b.id + "-" + p.id, ib: p.inboundId }] as const,
        ),
      ),
    );
    for (const ib of data.inbounds) {
      const id = "i" + ib.id;
      add(
        id,
        "inbounds",
        ib.remark || ib.tag || "#" + ib.id,
        ib.protocol + (ib.port ? " · " + ib.port : ""),
        1,
        ib.enable === false,
        id,
      );
      link("ingress", id, id);
      if (!data.multi) bind(ib.id, 0);
      for (const n of ib.nodeIds ?? []) bind(ib.id, n);
      for (const b of ib.nodeBindings ?? []) bind(ib.id, b.nodeId);
      if (ib.nodeId) bind(ib.id, ib.nodeId);
    }
    const measured = new Set(
      data.inbounds.flatMap((ib) =>
        (ib.nodeBindings ?? [])
          .filter((b) => b.traffic)
          .map((b) => bindingKey(ib.id, b.nodeId)),
      ),
    );
    function placement(ib: number, n: number) {
      const key = bindingKey(ib, n);
      if (measured.has(key)) return key;
      const assigned = bindings.get(ib);
      return assigned?.size === 1 && assigned.has(n) ? "i" + ib : undefined;
    }
    // A settled relay lists the placement hosts it actually rewrote.
    // Older controllers only expose an inbound scope and remain separate.
    const via = new Map<
      number,
      { node: number; id: string; scope?: number[] | null }
    >();
    for (const [name, r] of Object.entries(data.mesh.relays ?? {})) {
      const node = relayNodeId(name, data.mesh.enrolled?.[name]?.rw_node);
      if (node === null || !r.on || r.pending) continue;
      for (const h of r.hostIds ?? [])
        via.set(h, { node, id: "r" + name, scope: r.scope });
    }
    for (const h of data.hosts) {
      const id = "h" + h.id;
      const pool = h.poolId ? pools.get(h.poolId) : undefined;
      const targets = new Set(h.inboundIds ?? []);
      if (h.inboundId) targets.add(h.inboundId);
      if (pool) targets.add(pool.ib);
      const addr = h.address + (h.port ? ":" + h.port : "");
      add(
        id,
        "hosts",
        h.name || h.address || "#" + h.id,
        h.kind === "local" ? txt("panelAddress") : addr || "#" + h.id,
        2,
        h.enable === false,
      );
      const relay = via.get(h.id);
      const hop =
        relay &&
        relay.node === h.nodeId &&
        h.inboundId &&
        (!relay.scope?.length || relay.scope.includes(h.inboundId))
          ? relay.id
          : undefined;
      const outgoing: string[] = [];
      for (const ib of targets) {
        const metric =
          pool?.ib === ib
            ? pool.id
            : h.nodeId
              ? placement(ib, h.nodeId)
              : (h.kind === "local" && !data.multi) || !bindings.get(ib)?.size
                ? "i" + ib
                : undefined;
        link("i" + ib, id, metric);
        if (metric) outgoing.push(metric);
        if (h.nodeId && h.enable !== false) placements.add(ib + ":" + h.nodeId);
      }
      if (h.nodeId) {
        const to = hop ?? "n" + h.nodeId;
        edges.push({ from: id, to, metrics: outgoing });
      }
      if (pool) {
        link(id, pool.id, pool.id);
        if (h.enable !== false) poolHosts.add(pool.id);
      }
    }
    for (const ib of data.inbounds) {
      for (const n of bindings.get(ib.id) ?? [])
        if (!placements.has(ib.id + ":" + n))
          link("i" + ib.id, "n" + n, placement(ib.id, n));
    }
    for (const bal of data.pools) {
      for (const p of bal.pools ?? []) {
        const id = "b" + bal.id + "-" + p.id;
        const port =
          p.listenPort ||
          p.inboundPort ||
          data.inbounds.find((i) => i.id === p.inboundId)?.port;
        add(
          id,
          "pools",
          bal.name || "#" + bal.id,
          "Pool #" + p.id + (port ? " · " + port : ""),
          3,
          bal.enable === false || !p.enable,
          id,
        );
        if (!poolHosts.has(id)) link("i" + p.inboundId, id, id);
        const single = p.members?.filter((m) => m.enable).length === 1;
        for (const m of p.members ?? [])
          link(id, "n" + m.nodeId, single ? id : undefined, !m.enable);
      }
    }
    for (const [name, r] of Object.entries(data.mesh.relays ?? {})) {
      if (!r.on && !r.pending) continue;
      const n = relayNodeId(name, data.mesh.enrolled?.[name]?.rw_node);
      if (n === null) continue;
      const id = "r" + name;
      add(id, "relay", "Mesh · " + name, r.pending ? "…" : "Relay", 3);
      const incoming = edges.filter((e) => e.to === id);
      if (!r.hostIds || r.pending) {
        for (const [ib, assigned] of bindings)
          if (assigned.has(n) && (!r.scope?.length || r.scope.includes(ib)))
            link("i" + ib, id);
      }
      const enabled = new Set(
        data.hosts.filter((h) => h.enable !== false).map((h) => "h" + h.id),
      );
      edges.push({
        from: id,
        to: "n" + n,
        metrics: incoming
          .filter((e) => enabled.has(e.from))
          .flatMap((e) => e.metrics ?? []),
      });
    }
  }
  if (!clients && data.outbounds.length)
    add("egress", "egress", txt("egress"), "Xray", 6);
  for (const ob of clients ? [] : data.outbounds) {
    const id = "o" + ob.id;
    add(
      id,
      "outbounds",
      ob.remark || ob.tag,
      ob.protocol,
      5,
      ob.enable === false,
      "t" + ob.tag,
    );
    const assignments = new Set(ob.nodeIds ?? []);
    if (!data.multi) assignments.add(0);
    if (ob.coreConfigProfileId)
      for (const n of workers)
        if (n.profiles?.some((p) => p.id === ob.coreConfigProfileId))
          assignments.add(n.id);
    for (const n of assignments)
      link("n" + n, id, assignments.size === 1 ? "t" + ob.tag : undefined);
    link(id, "egress", "t" + ob.tag);
  }
  const ids = new Map(nodes.map((n) => [n.id, n]));
  return {
    nodes,
    edges: edges
      .filter((e) => ids.has(e.from) && ids.has(e.to))
      .map((e) => ({
        ...e,
        disabled:
          e.disabled || ids.get(e.from)?.disabled || ids.get(e.to)?.disabled,
      })),
  };
}
// Follow ancestors and descendants independently so sibling branches stay dim.
export function route(edges: Edge[], id: string) {
  const visible = new Set([id]);
  for (const forward of [true, false]) {
    const next = new Map<string, string[]>();
    for (const e of edges) {
      if (e.disabled) continue;
      const [a, b] = forward ? [e.from, e.to] : [e.to, e.from];
      if (!next.has(a)) next.set(a, []);
      next.get(a)!.push(b);
    }
    const seen = new Set([id]);
    for (const x of seen)
      for (const y of next.get(x) ?? []) {
        seen.add(y);
        visible.add(y);
      }
  }
  return visible;
}
