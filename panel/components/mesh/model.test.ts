import { describe, it, expect } from "vitest";
import {
  freshAgent,
  meshEdges,
  meshTransits,
  linkMetric,
  radialLayout,
  availableRelayInbounds,
  normalizeScope,
  relayNodeId,
  sameScope,
  scopeLabel,
  nodeMTULabel,
  nodeMTURange,
  validMeshMTU,
  meshSettingsMTU,
  QUIC_MIN_MESH_MTU,
  toggleScope,
  type MeshView,
  type RelayInboundOption,
} from "./model";
const inventory = {
  n1: { host: "1", overlay: "10.0.0.1", role: "entry", rw_node: "1" },
  n2: { host: "2", overlay: "10.0.0.2", role: "exit", rw_node: "2" },
  n3: { host: "3", overlay: "10.0.0.3", role: "exit", rw_node: "3" },
};
function view(): MeshView {
  return {
    snapshot_at: 100,
    enrolled: inventory,
    topology: {
      nodes: [
        { name: "n1", agent_age: 1 },
        { name: "n2", agent_age: 2 },
        { name: "n3", agent_age: 3 },
      ],
    },
    overlay: {
      obs: {
        n1: { n2: { ok: true, rtt: 0, loss: 0 } },
        n2: { n1: { ok: true, rtt: 5, loss: 0 } },
      },
      route: { n1: { n2: "n3" } },
    },
  };
}
describe("mesh map observation semantics", () => {
  it("requires both directions and fresh reports; missing is unknown", () => {
    const v = view();
    expect(meshEdges(v, 100).map((e) => e.state)).toEqual([
      "healthy",
      "unknown",
      "unknown",
    ]);
    v.overlay!.obs.n2.n1.ok = false;
    expect(meshEdges(v, 100)[0].state).toBe("asymmetric");
    v.overlay!.obs.n1.n2.ok = false;
    expect(meshEdges(v, 100)[0].state).toBe("down");
    expect(meshEdges(v, 160)[0].state).toBe("unknown");
  });
  it("ages reports even when polling stops", () => {
    expect(freshAgent(view(), "n1", 158)).toBe(true);
    expect(freshAgent(view(), "n1", 159)).toBe(false);
  });
  it("does not invent zero metrics", () => {
    expect(linkMetric()).toBe("—");
    expect(linkMetric({ ok: true })).toBe("— · —");
    expect(linkMetric({ ok: true, rtt: 0, loss: 0 })).toBe("0.0 ms · 0%");
  });
  it("formats RTT using the selected language and unit", () => {
    expect(linkMetric({ ok: true, rtt: 1.25, loss: 0.1 }, "мс", "ru")).toBe(
      "1,3 мс · 10%",
    );
  });
  it("shows only real intermediate nodes, ignoring direct and stale routes", () => {
    const v = view();
    expect(meshTransits(v, 100)).toEqual([{ from: "n1", to: "n2", via: "n3" }]);
    v.overlay!.route.n1.n2 = "n2";
    expect(meshTransits(v, 100)).toEqual([]);
    v.overlay!.route.n1.n2 = "missing";
    expect(meshTransits(v, 100)).toEqual([]);
    expect(meshTransits(view(), 170)).toEqual([]);
  });
});

it("places exits on a radial arc with stable coordinates and centered singletons", () => {
  const layout = radialLayout(inventory, Object.keys(inventory));
  expect(layout.positions.n1.x).toBe(14);
  expect(layout.positions.n2.y).toBeLessThan(layout.positions.n1.y);
  expect(layout.positions.n3.y).toBeGreaterThan(layout.positions.n1.y);
  expect(layout.positions.n2.x).toBeCloseTo(layout.positions.n3.x);
  expect(radialLayout(inventory, ["n1"]).positions.n1).toEqual({
    x: 50,
    y: 240,
  });
  expect(radialLayout(inventory, []).positions).toEqual({});
  const allExits = radialLayout(
    { ...inventory, n1: { ...inventory.n1, role: "exit" } },
    Object.keys(inventory),
  );
  expect(
    new Set(Object.values(allExits.positions).map((p) => `${p.x}:${p.y}`)).size,
  ).toBe(3);
  expect(
    Object.values(allExits.positions).every(
      (p) => p.x >= 10 && p.x <= 90 && p.y >= 70 && p.y <= allExits.height - 70,
    ),
  ).toBe(true);
});

it("keeps nine role-grouped nodes compact and separated", () => {
  const nodes = Object.fromEntries(
    Array.from({ length: 9 }, (_, i) => [
      `n${i + 1}`,
      { ...inventory.n1, role: i < 2 ? "entry" : "exit" },
    ]),
  );
  const layout = radialLayout(nodes, Object.keys(nodes));
  expect(layout.height).toBeLessThanOrEqual(600);
  const points = Object.values(layout.positions);
  for (let i = 0; i < points.length; i++)
    for (let j = i + 1; j < points.length; j++)
      expect(
        Math.hypot((points[i].x - points[j].x) * 10, points[i].y - points[j].y),
      ).toBeGreaterThan(70);
  const large = Object.fromEntries(
    Array.from({ length: 24 }, (_, i) => [
      `n${i + 1}`,
      { ...inventory.n1, role: i < 2 ? "entry" : "exit" },
    ]),
  );
  const ring = Object.values(radialLayout(large, Object.keys(large)).positions);
  for (let i = 0; i < ring.length; i++)
    for (let j = i + 1; j < ring.length; j++)
      expect(
        Math.hypot((ring[i].x - ring[j].x) * 10, ring[i].y - ring[j].y),
      ).toBeGreaterThan(70);
});

const ib = (
  id: number,
  nodeIds: number[],
  enable = true,
  protocol = "vless",
  remark = "",
): RelayInboundOption => ({
  id,
  remark,
  protocol,
  port: 20000 + id,
  enable,
  nodeBindings: nodeIds.map((nodeId) => ({ nodeId })),
});

describe("relay scope helpers", () => {
  it("derives the node id from rw_node or the node name", () => {
    expect(relayNodeId("tvn3-node", "node-121")).toBe(121);
    expect(relayNodeId("n160", undefined)).toBe(160);
    expect(relayNodeId("n160", "node-160")).toBe(160);
    expect(relayNodeId("b4", "balancer-4")).toBeNull();
    expect(relayNodeId("weird", "worker-1")).toBeNull();
  });

  it("lists only enabled inbounds bound to the exit node, sorted by id", () => {
    const all = [
      ib(50, [121], true, "telemt", "🇵🇱 Telemt WEB"),
      ib(42, [121, 160, 154, 157], true, "vless"),
      ib(47, [121], true, "hysteria2", "🇵🇱 Hysteria2|Польша-3"),
      ib(39, [121], false, "telemt"),
      ib(45, [160]),
      ib(46, [154]),
      ib(48, [157]),
      ib(49, [154]),
      ib(52, [999]),
      ib(24, []),
    ];
    expect(availableRelayInbounds(all, 121).map((i) => i.id)).toEqual([
      42, 47, 50,
    ]);
    expect(availableRelayInbounds(all, 160).map((i) => i.id)).toEqual([
      42, 45,
    ]);
    // Balancer without a node id keeps every enabled inbound.
    expect(availableRelayInbounds(all, null).map((i) => i.id)).toEqual([
      24, 42, 45, 46, 47, 48, 49, 50, 52,
    ]);
  });

  it("normalizes and toggles multi-select scope; empty means All", () => {
    expect(normalizeScope(undefined)).toEqual([]);
    expect(normalizeScope(null)).toEqual([]);
    expect(normalizeScope([47, 42, 47, 0, -1, 1.5])).toEqual([42, 47]);
    expect(toggleScope(null, 47)).toEqual([47]);
    expect(toggleScope([50, 42], 47)).toEqual([42, 47, 50]);
    expect(toggleScope([42, 47, 50], 47)).toEqual([42, 50]);
    expect(toggleScope([42], 42)).toEqual([]);
    expect(sameScope(null, [])).toBe(true);
    expect(sameScope([47, 42], [42, 47])).toBe(true);
    expect(sameScope([42], [42, 47])).toBe(false);
  });

  it("summarizes the selected scope on the trigger", () => {
    expect(scopeLabel(null, "Все")).toBe("Все");
    expect(scopeLabel([], "Все")).toBe("Все");
    expect(scopeLabel([42], "Все")).toBe("#42");
    expect(scopeLabel([47, 42], "Все")).toBe("#42, #47");
    expect(scopeLabel([50, 42, 47], "Все")).toBe("#42, #47 +1");
  });
});

describe("mesh WireGuard MTU", () => {
  it("keeps the QUIC threshold at the measured 1308", () => {
    expect(QUIC_MIN_MESH_MTU).toBe(1308);
  });
  it("shows one value for equal links and a range for auto mode", () => {
    expect(nodeMTULabel({ mtu_min: 1420, mtu_max: 1420 })).toBe("1420");
    expect(nodeMTULabel({ mtu_min: 1280, mtu_max: 1420 })).toBe(
      "1280–1420",
    );
    expect(nodeMTURange({ mtu_min: 1280, mtu_max: 1420 })).toEqual([1280, 1420]);
  });
  it("reports nothing for agents that predate the setting", () => {
    // What the controller publishes for an agent image without the MTU settings.
    expect(nodeMTULabel({ mtu_min: null, mtu_max: null })).toBeNull();
    expect(nodeMTULabel({})).toBeNull();
    // An agent without a single peer: reported, but no link to show.
    expect(nodeMTULabel({ mtu_min: null, mtu_max: null })).toBeNull();
    expect(nodeMTULabel({ mtu_min: 0, mtu_max: 0 })).toBeNull();
    expect(nodeMTULabel(undefined)).toBeNull();
  });
  it("does not display malformed MTU reports as valid ranges", () => {
    expect(nodeMTULabel({ mtu_min: 1420, mtu_max: 1280 })).toBeNull();
    expect(nodeMTULabel({ mtu_min: 1200, mtu_max: 1400 })).toBeNull();
    expect(nodeMTULabel({ mtu_min: 1280, mtu_max: 1500 })).toBeNull();
  });
  it("accepts only whole bytes within the WireGuard MTU limits", () => {
    expect(validMeshMTU(1280)).toBe(true);
    expect(validMeshMTU(1420)).toBe(true);
    for (const value of [0, 1279, 1421, 1308.5, NaN, Infinity])
      expect(validMeshMTU(value)).toBe(false);
  });
  it("does not reset MTU when saving unrelated settings from a stale or legacy page", () => {
    const initial = { interval: 45, mtu: 1280, mtu_auto: false };
    expect(meshSettingsMTU(initial, false)).toEqual({ interval: 45 });
    expect(meshSettingsMTU(initial, true)).toEqual(initial);
  });
  it("sends a valid manual MTU, or none once auto mode leaves it out", () => {
    expect(
      meshSettingsMTU({ interval: 30, mtu: 1360, mtu_auto: false }),
    ).toEqual({ interval: 30, mtu: 1360, mtu_auto: false });
    // The value behind the disabled input is out of range: the stored one is kept.
    expect(
      meshSettingsMTU({ interval: 30, mtu: 9999, mtu_auto: true }),
    ).toEqual({ interval: 30, mtu_auto: true });
    expect(meshSettingsMTU({ interval: 30, mtu: 0, mtu_auto: true })).toEqual(
      { interval: 30, mtu_auto: true },
    );
    expect(
      meshSettingsMTU({ interval: 30, mtu: 1308, mtu_auto: true }),
    ).toEqual({ interval: 30, mtu: 1308, mtu_auto: true });
    // Manual mode keeps the refusal: the value is what the agents get.
    expect(
      meshSettingsMTU({ interval: 30, mtu: 9999, mtu_auto: false }),
    ).toEqual({ interval: 30, mtu: 9999, mtu_auto: false });
  });
});
