export type MeshNode = {
  host: string;
  overlay: string;
  role: string;
  rw_node: string;
};
export type MeshLink = { ok: boolean; rtt?: number; loss?: number };
export type MeshView = {
  snapshot_at?: number;
  last_cycle?: number;
  enrolled?: Record<string, MeshNode>;
  quorum?: {
    healthy: number;
    size: number;
    quorum?: boolean;
    leader?: string;
    observed_at?: number;
    members: {
      name: string;
      healthy: boolean;
      leader?: boolean;
      endpoint?: string;
      version?: string;
      raft_term?: string;
      raft_index?: string;
      raft_applied_index?: string;
      db_size?: number;
    }[];
  };
  topology?: {
    nodes: {
      name: string;
      agent_age: number | null;
      role?: string;
      etcd?: boolean;
      leader?: boolean;
      relay?: boolean;
    }[];
  };
  overlay?: {
    obs: Record<string, Record<string, MeshLink>>;
    route: Record<string, Record<string, string>>;
  };
  probe_matrix?: Record<
    string,
    Record<string, Record<string, { ok: number; total: number; ms: number }>>
  >;
  /** Live result of every configured check, per exit node. */
  probe_targets?: {
    node: string;
    port: number;
    sni: string;
    direct?: { ok: number; total: number; ms: number };
    wg?: { ok: number; total: number; ms: number };
  }[];
  relays?: Record<
    string,
    {
      on: boolean;
      pending: boolean;
      hostIds?: number[];
      reason?: string;
      /** Inbound IDs relayed for this exit; null/empty means all. */
      scope?: number[] | null;
    }
  >;
  relay_modes?: Record<string, string>;
  exits?: Record<
    string,
    { direct_healthy: boolean | null; wg_healthy: boolean | null }
  >;
  pinned_disabled?: string[];
};
export type RelayInboundOption = {
  id: number;
  remark?: string;
  protocol: string;
  port: number;
  enable?: boolean;
  nodeBindings?: { nodeId: number }[];
};
/** Numeric node id from rw_node ("node-121") or its name fallback ("n121"); null for balancers. */
export function relayNodeId(name: string, rwNode?: string | null): number | null {
  const byRw = /^node-(\d+)$/.exec(rwNode ?? "");
  if (byRw) return Number(byRw[1]);
  const byName = /^n(\d+)$/.exec(name);
  return byName ? Number(byName[1]) : null;
}
/** Enabled inbounds bound to the exit node, sorted by id; no node id means every enabled inbound. */
export function availableRelayInbounds<T extends RelayInboundOption>(
  inbounds: T[],
  nodeId: number | null,
): T[] {
  return inbounds
    .filter(
      (ib) =>
        ib.enable !== false &&
        (nodeId == null ||
          (ib.nodeBindings ?? []).some((b) => b.nodeId === nodeId)),
    )
    .sort((a, b) => a.id - b.id);
}
/** Sorted unique positive inbound ids; empty means "All". */
export function normalizeScope(scope?: number[] | null): number[] {
  const unique = new Set<number>();
  for (const id of scope ?? [])
    if (Number.isInteger(id) && id > 0) unique.add(id);
  return [...unique].sort((a, b) => a - b);
}
/** Toggle one inbound in a multi-select scope, keeping it normalized. */
export function toggleScope(scope: number[] | null | undefined, id: number) {
  const current = normalizeScope(scope);
  return normalizeScope(
    current.includes(id) ? current.filter((v) => v !== id) : [...current, id],
  );
}
export function sameScope(a?: number[] | null, b?: number[] | null): boolean {
  const na = normalizeScope(a),
    nb = normalizeScope(b);
  return na.length === nb.length && na.every((id, i) => id === nb[i]);
}
/** Compact trigger summary: "All", "#42", "#42, #47" or "#42, #47 +1". */
export function scopeLabel(
  scope: number[] | null | undefined,
  allLabel: string,
): string {
  const ids = normalizeScope(scope);
  if (!ids.length) return allLabel;
  const head = ids.slice(0, 2).map((id) => `#${id}`);
  return ids.length > 2
    ? `${head.join(", ")} +${ids.length - 2}`
    : head.join(", ");
}
export function freshAgent(view: MeshView, name: string, now: number) {
  const age = view.topology?.nodes.find((n) => n.name === name)?.agent_age;
  return age != null && age + Math.max(0, now - (view.snapshot_at || now)) < 60;
}
export function meshEdges(view: MeshView, now: number) {
  const names = Object.keys(view.enrolled || {}).sort();
  return names.flatMap((a, i) =>
    names.slice(i + 1).map((b) => {
      const ab = view.overlay?.obs[a]?.[b],
        ba = view.overlay?.obs[b]?.[a];
      const fresh = freshAgent(view, a, now) && freshAgent(view, b, now);
      const state: "unknown" | "healthy" | "asymmetric" | "down" =
        !fresh || !ab || !ba
          ? "unknown"
          : ab.ok && ba.ok
            ? "healthy"
            : ab.ok || ba.ok
              ? "asymmetric"
              : "down";
      return { a, b, ab, ba, state, id: `${a}:${b}` };
    }),
  );
}
export function meshTransits(view: MeshView, now: number) {
  const nodes = view.enrolled || {};
  return Object.entries(view.overlay?.route || {}).flatMap(([from, routes]) =>
    Object.entries(routes || {}).flatMap(([to, via]) =>
      nodes[from] &&
      nodes[to] &&
      nodes[via] &&
      from !== to &&
      via !== from &&
      via !== to &&
      freshAgent(view, from, now)
        ? [{ from, to, via }]
        : [],
    ),
  );
}
export function linkMetric(link?: MeshLink, unit = "ms", locale = "en") {
  if (!link) return "—";
  return `${link.rtt == null ? "—" : `${link.rtt.toLocaleString(locale, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} ${unit}`} · ${link.loss == null ? "—" : `${Math.round(link.loss * 100)}%`}`;
}

/** Remna-style radial topology: entries at left, exits on an arc; one role uses a full ring. */
export function radialLayout(nodes: Record<string, MeshNode>, names: string[]) {
  const entries = names.filter((name) => nodes[name].role === "entry");
  const exits = names.filter((name) => nodes[name].role !== "entry");
  const ring =
    !entries.length || !exits.length || entries.length > 6 || exits.length > 10;
  const height = ring
    ? Math.max(480, names.length * 32 + 180)
    : Math.max(480, Math.max(entries.length * 96, exits.length * 70) + 100);
  const positions: Record<string, { x: number; y: number }> = {};
  const center = height / 2;
  const ry = center - 90;
  if (names.length === 1) positions[names[0]] = { x: 50, y: center };
  else if (ring) {
    names.forEach((name, i) => {
      const angle = -Math.PI / 2 + (i * Math.PI * 2) / names.length;
      positions[name] = {
        x: 50 + Math.cos(angle) * 34,
        y: center + Math.sin(angle) * ry,
      };
    });
  } else {
    entries.forEach((name, i) => {
      positions[name] = {
        x: 14,
        y: center + (i - (entries.length - 1) / 2) * 96,
      };
    });
    exits.forEach((name, i) => {
      const angle =
        exits.length === 1
          ? 0
          : -Math.PI / 2.3 + ((i / (exits.length - 1)) * Math.PI * 2) / 2.3;
      positions[name] = {
        x: 56 + Math.cos(angle) * 30,
        y: center + Math.sin(angle) * ry,
      };
    });
  }
  return { height, positions };
}
