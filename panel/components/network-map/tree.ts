import { route, type Vertex, type Edge } from "./model";

type Graph = { nodes: Vertex[]; edges: Edge[] };

// Collapse only after tracing real routes. A shared inbound must never
// turn two separate placements into a route between sibling hosts.
export function tree(raw: Graph, branch: string[], txt: (k: string) => string) {
  const ids = new Set(raw.nodes.map((n) => n.id));
  const roots = branch.filter((id) => ids.has(id));
  const visible = new Set<string>();
  const links = raw.edges.map((e) => ({ ...e, disabled: false }));
  for (const id of roots) for (const key of route(links, id)) visible.add(key);
  const nodes = roots.length
    ? raw.nodes.filter((n) => visible.has(n.id))
    : raw.nodes;
  const edges = roots.length
    ? raw.edges.filter((e) => visible.has(e.from) && visible.has(e.to))
    : raw.edges;
  const byId = new Map(nodes.map((n) => [n.id, n]));
  const next = new Map<string, string[]>(),
    prev = new Map<string, string[]>();
  for (const e of edges) {
    if (!next.has(e.from)) next.set(e.from, []);
    if (!prev.has(e.to)) prev.set(e.to, []);
    next.get(e.from)!.push(e.to);
    prev.get(e.to)!.push(e.from);
  }
  const targets = (id: string) =>
    [
      ...new Set(
        (next.get(id) ?? []).flatMap((k) =>
          byId.get(k)?.kind === "hosts" ? (next.get(k) ?? []) : [k],
        ),
      ),
    ].sort();
  const groups = new Map<string, Vertex[]>(),
    owner = new Map<string, string>();
  function collect(n: Vertex, key: string) {
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key)!.push(n);
    owner.set(n.id, key);
  }
  const compact = !roots.length;
  const inbounds = nodes.filter((n) => n.kind === "inbounds");
  for (const n of inbounds) {
    const dest = targets(n.id);
    const name = dest.join(",") || (next.has(n.id) ? "endpoints" : "unbound");
    collect(n, compact && inbounds.length > 6 ? "ib:" + name : n.id);
  }
  const hosts = nodes.filter((n) => n.kind === "hosts");
  for (const n of hosts) {
    const parents = (prev.get(n.id) ?? []).map((k) => owner.get(k)).sort();
    collect(
      n,
      compact && hosts.length > 6 ? "hosts:" + parents.join(",") : n.id,
    );
  }
  for (const n of nodes) if (!owner.has(n.id)) collect(n, n.id);
  const aliases = new Map<string, string>();
  const result: Vertex[] = [];
  for (const [key, list] of groups) {
    const n = list[0];
    const id = list.length === 1 ? n.id : key;
    for (const v of list) aliases.set(v.id, id);
    if (list.length === 1) {
      result.push(n);
      continue;
    }
    const labels = [...new Set(list.map((v) => v.desc.split(" · ")[0]))];
    result.push({
      id,
      kind: n.kind,
      col: n.col,
      members: list,
      disabled: list.every((v) => v.disabled),
      name:
        (n.kind === "inbounds" && labels.length === 1
          ? labels[0].toUpperCase()
          : txt(n.kind)) +
        " ×" +
        list.length,
      desc:
        n.kind === "inbounds"
          ? labels.join(" / ")
          : list.filter((v) => !v.disabled).length +
            "/" +
            list.length +
            " " +
            txt("enabled"),
    });
  }
  const merged = new Map<string, Edge>();
  for (const e of edges) {
    const from = aliases.get(e.from)!,
      to = aliases.get(e.to)!;
    const key = JSON.stringify([from, to]);
    const old = merged.get(key);
    const metrics = old?.metrics ?? [];
    if (!e.disabled)
      metrics.push(...(e.metrics ?? (e.metric ? [e.metric] : [])));
    merged.set(key, {
      metrics,
      from,
      to,
      disabled: old ? old.disabled && e.disabled : e.disabled,
      metric: old ? undefined : e.metric,
    });
  }
  const drawn = [...merged.values()];
  const cols = [...new Set(result.map((n) => n.col))].sort((a, b) => a - b);
  const rows = cols.map((c) => result.filter((n) => n.col === c));
  // Order each layer by the centre of its neighbours in the previous
  // layers, then sweep back. Counter updates never affect this ordering.
  const ranks = new Map<string, number>();
  const rank = (row: Vertex[]) =>
    row.forEach((v, i) => ranks.set(v.id, (i + 0.5) / row.length));
  rows.forEach(rank);
  for (const forward of [false, true, false, true]) {
    const scores = new Map<string, number[]>();
    for (const e of drawn) {
      const [a, b] = forward ? [e.from, e.to] : [e.to, e.from];
      if (!scores.has(b)) scores.set(b, []);
      scores.get(b)!.push(ranks.get(a)!);
    }
    for (const row of forward ? rows : [...rows].reverse()) {
      const score = (n: Vertex) => {
        const values = scores.get(n.id);
        return values
          ? values.reduce((a, b) => a + b, 0) / values.length
          : ranks.get(n.id)!;
      };
      row.sort((a, b) => score(a) - score(b));
      rank(row);
    }
  }
  return { nodes: result, edges: drawn, rows };
}

export type XY = { x: number; y: number };
export function wire(
  a: XY,
  b: XY,
  columns: XY[][],
  card: number,
  height: number,
) {
  const dir = Math.sign(b.x - a.x);
  const start = { x: a.x + (dir * card) / 2, y: a.y },
    end = { x: b.x - (dir * card) / 2, y: b.y };
  let path = "M" + start.x + " " + start.y;
  let last = start;
  function curve(to: XY) {
    const mid = (last.x + to.x) / 2;
    path +=
      " C" +
      mid +
      " " +
      last.y +
      " " +
      mid +
      " " +
      to.y +
      " " +
      to.x +
      " " +
      to.y;
    last = to;
  }
  // Bypass intermediate cards via the nearest clear horizontal lane.
  for (const column of dir > 0 ? columns : [...columns].reverse()) {
    const x = column[0].x;
    if ((x - start.x) * dir < card / 2 || (end.x - x) * dir < card / 2)
      continue;
    const ys = column.map((p) => p.y).sort((a, b) => a - b);
    const ideal = a.y + ((b.y - a.y) * (x - a.x)) / (b.x - a.x);
    // Keep an unobstructed span as one smooth curve.
    if (
      ys.every(
        (y) => y < Math.min(last.y, b.y) - 36 || y > Math.max(last.y, b.y) + 36,
      )
    )
      continue;
    if (ys.every((y) => Math.abs(y - ideal) >= 36)) {
      curve({ x: x - (dir * card) / 2, y: ideal });
      curve({ x: x + (dir * card) / 2, y: ideal });
      continue;
    }
    const lanes = ys
      .flatMap((y) => [y - 36, y + 36])
      .filter(
        (y) =>
          y >= 38 && y <= height - 4 && ys.every((v) => Math.abs(v - y) >= 34),
      );
    const y =
      lanes.sort((p, q) => Math.abs(p - ideal) - Math.abs(q - ideal))[0] ?? 38;
    curve({ x: x - (dir * card) / 2, y });
    curve({ x: x + (dir * card) / 2, y });
  }
  curve(end);
  return path;
}
