import type { BalancerRow, NodeRow } from "@/lib/dashboardMetricsNodes";
import type { Sources } from "../network-map/model";

type Mapping = Sources["pools"][number];
type Member<N> = { node: N; enabled: boolean; down?: boolean };
type RackPage<N> = { hub?: Mapping; members: Member<N>[] };

// One balancer per view. A node may be a member of several pools on the same
// balancer or be shared by different balancers. Never join by address or name.
export function rackPages<N extends Pick<NodeRow, "id">>(
  nodes: N[],
  pools: Mapping[],
): RackPage<N>[] {
  const available = new Map(nodes.map((node) => [node.id, node]));
  const mapped = new Set<number>();
  const pages: RackPage<N>[] = [];
  function append(members: Member<N>[], hub?: Mapping) {
    const limit = hub ? 5 : 6;
    for (let i = 0; i < members.length; i += limit) {
      pages.push({ hub, members: members.slice(i, i + limit) });
    }
  }

  for (const hub of pools) {
    const links = new Map<number, Member<N>>();
    const health = new Map(
      (hub.live?.pools ?? []).map((pool) => [pool.id, pool]),
    );
    for (const pool of hub.pools ?? []) {
      // Only the resolved endpoint in the same pool can tell us about the route.
      // Older API responses omit backendHost/Port. They still have membership.
      const live = health.get(pool.id);
      const downEndpoints = new Set(
        (live?.members ?? [])
          .filter((item) => item.up === false)
          .map((item) => item.host + ":" + item.port),
      );
      for (const member of pool.members ?? []) {
        const node = available.get(member.nodeId);
        if (!node) continue;
        mapped.add(node.id);
        const enabled = hub.enable === true && pool.enable && member.enable;
        const current = links.get(node.id);
        if (current?.enabled && (!current.down || !enabled)) continue;
        const down =
          (live && "listening" in live && live.listening === false) ||
          ("backendHost" in member &&
            typeof member.backendHost === "string" &&
            "backendPort" in member &&
            typeof member.backendPort === "number" &&
            downEndpoints.has(member.backendHost + ":" + member.backendPort));
        links.set(node.id, { node, enabled, down });
      }
    }
    append([...links.values()], hub);
  }
  append(
    nodes
      .filter((node) => !mapped.has(node.id))
      .map((node) => ({ node, enabled: false })),
  );
  return pages;
}

type Engine = Pick<
  BalancerRow,
  | "enable"
  | "online"
  | "lastCheckAge"
  | "status"
  | "running"
  | "configDrift"
  | "hasError"
>;
export function engineState(live?: Engine) {
  if (!live) return "unknown";
  if (!live.enable) return "disabled";
  if (live.status === "error" || live.status === "offline") return "offline";
  if (
    !live.online ||
    live.lastCheckAge == null ||
    !Number.isFinite(live.lastCheckAge) ||
    live.lastCheckAge < 0 ||
    live.lastCheckAge > 120
  )
    return "unknown";
  if (live.hasError || live.running === false) return "error";
  if (live.configDrift) return "drift";
  return live.running ? "online" : "unknown";
}

// Coordinates are anchored at the top face, in a 510 × 309 viewport.
type Point = [number, number];
const NW: Point = [98, 63],
  NE: Point = [412, 63];
const SW: Point = [100, 208],
  SE: Point = [410, 208];
const withHub: Point[][] = [
  [],
  [NW],
  [NW, SE],
  [NW, NE, SE],
  [NW, NE, SW, SE],
  [NW, [255, 31], NE, SW, SE],
];
const standalone: Point[][] = [
  [],
  [[255, 121]],
  [
    [162, 121],
    [348, 121],
  ],
  [
    [96, 121],
    [255, 121],
    [414, 121],
  ],
  [
    [155, 61],
    [355, 61],
    [155, 195],
    [355, 195],
  ],
  [NW, [255, 63], NE, [172, 195], [338, 195]],
  [NW, [255, 63], NE, SW, [255, 208], SE],
];
export function rackLayout(count: number, linked: boolean) {
  return (linked ? withHub : standalone)[count] ?? [];
}
