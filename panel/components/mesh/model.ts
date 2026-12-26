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
      /** Live WireGuard MTU of this node's links: the smallest and the largest among its peers. */
      mtu_min?: number | null;
      mtu_max?: number | null;
      /** false: the agent image predates the MTU settings; null: no report. */
      mtu_reported?: boolean | null;
      mtu_error?: Record<string, string> | null;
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
      /** Smallest MTU on the way from this exit to every entry. */
      mtu?: number;
      mtu_known?: boolean;
      mtu_low?: boolean;
      /** mtu_low and a relayed inbound carried over UDP/QUIC. */
      mtu_quic?: boolean;
      /** Set when the QUIC warning is due: mtu_quic, or a low path whose inbounds could not be looked up. */
      mtu_warning?: string;
      /** Agents of the path that are not heard of at all: the assumed 1280 is stale data, not an old image. */
      mtu_stale?: string[];
    }
  >;
  /** Per exit: the path MTU and the links nobody reported (counted as 1280). */
  relay_mtu?: Record<
    string,
    {
      mtu: number;
      known: boolean;
      unknown?: string[];
      low: boolean;
      /** null: the inbounds could not be looked up, so the transport is unknown. */
      udp: boolean | null;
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

/** WireGuard MTU that still carries the first QUIC packet (Hysteria2) a server sends. */
export const QUIC_MIN_MESH_MTU = 1308;

/** Range of the WireGuard MTU the mesh settings accept. */
export const MESH_MTU_MIN = 1280;
export const MESH_MTU_MAX = 1420;

/** A manual MTU the mesh API accepts as it is. */
export function validMeshMTU(value: number): boolean {
  return (
    Number.isInteger(value) && value >= MESH_MTU_MIN && value <= MESH_MTU_MAX
  );
}

/**
 * The MTU field of a mesh settings request. In auto mode the manual value
 * never reaches the agents, so one left out of range must not get the save
 * refused behind a disabled input: it is left out, and the stored value is kept.
 */
export function meshSettingsMTU<T extends { mtu?: number; mtu_auto?: boolean }>(
  settings: T,
): Omit<T, "mtu"> & { mtu?: number } {
  const { mtu, ...rest } = settings;
  return settings.mtu_auto && !validMeshMTU(mtu ?? 0)
    ? rest
    : { ...rest, mtu };
}

type NodeMTU = { mtu_min?: number | null; mtu_max?: number | null } | null;

/** Smallest and largest MTU among the links a node reports; null when it reports none. */
export function nodeMTURange(node?: NodeMTU): [number, number] | null {
  const lo = node?.mtu_min,
    hi = node?.mtu_max;
  if (
    typeof lo !== "number" ||
    typeof hi !== "number" ||
    !Number.isInteger(lo) ||
    !Number.isInteger(hi) ||
    lo <= 0 ||
    hi <= 0
  )
    return null;
  return [lo, hi];
}

/** One MTU per link of a node, or "min–max" when auto mode gave them different values. */
export function nodeMTULabel(node?: NodeMTU): string | null {
  const range = nodeMTURange(node);
  if (!range) return null;
  return range[0] === range[1] ? String(range[0]) : `${range[0]}–${range[1]}`;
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
