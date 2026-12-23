import { describe, expect, it } from "vitest";
import {
  initial,
  graph,
  clientTotals,
  Rates,
  route,
  type Sources,
} from "./model";

const text = (k: string) => k;
const data: Sources = {
  ...initial,
  nodes: [
    { id: 1, inbounds: [{ id: 1 }, { id: 2 }] },
    { id: 2, profiles: [{ id: 8 }] },
  ],
  hosts: [{ id: 9, address: "test.example", port: 443, inboundIds: [1, 99] }],
  inbounds: [
    { id: 1, tag: "one", port: 443, protocol: "vless", nodeIds: [1, 2] },
    { id: 2, tag: "two", port: 443, protocol: "masque" },
  ],
  pools: [
    {
      id: 3,
      pools: [
        {
          id: 4,
          inboundId: 1,
          listenPort: 443,
          enable: true,
          members: [{ nodeId: 2, enable: true }],
        },
      ],
    },
  ],
  outbounds: [
    { id: 5, tag: "exit", protocol: "freedom", coreConfigProfileId: 8 },
  ],
  mesh: { relays: { n1: { on: true, pending: false, scope: [2] } } },
  matrix: {
    multiNode: true,
    nodes: [
      { id: 1, fetch: "ok" },
      { id: 2, fetch: "error" },
    ],
    rows: ["a", "b"].map((email) => ({
      email,
      values: [
        { up: 10, down: 20, online: true, ok: true },
        { up: 11, down: 22, online: true, ok: true },
      ],
    })),
  },
};
describe("Network Map", () => {
  it("computes decimal Mbps from elapsed time, not the UI clock", () => {
    const r = new Rates();
    r.add("a", { up: 1, down: 2 }, 0);
    r.add("a", { up: 999, down: 999 }, 10);
    expect(r.series.size).toBe(0);
    r.add("a", { up: 250001, down: 500002 }, 2000);
    expect(r.series.get("a")).toEqual([{ time: 2000, up: 1, down: 2 }]);
    r.add("a", { up: 0, down: 0 }, 3000);
    expect(r.series.size).toBe(0);
    r.add("a", { up: 1, down: 1 }, 40000);
    expect(r.series.size).toBe(0);
    r.add("a", { up: 1, down: 1 }, 41000);
    expect(r.series.get("a")?.[0].up).toBe(0);
    r.prune(102000);
    expect(r.series.size).toBe(0);
  });
  it("never duplicates an inbound rate across multiple workers", () => {
    const g = graph(data, false, "", text);
    expect(
      g.edges.find((e) => e.from === "i1" && e.to === "n1")?.metric,
    ).toBeUndefined();
    expect(g.edges.find((e) => e.from === "i2" && e.to === "n1")?.metric).toBe(
      "i2",
    );
    expect(g.edges.some((e) => e.to === "i99")).toBe(false);
  });
  it("connects pools, scoped relay, and assigned outbound profiles", () => {
    const g = graph(data, false, "", text);
    const pairs = g.edges.map((e) => e.from + "-" + e.to);
    expect(pairs).toEqual(
      expect.arrayContaining([
        "i1-h9",
        "i1-b3-4",
        "b3-4-n2",
        "i2-rn1",
        "rn1-n1",
        "n2-o5",
      ]),
    );
    expect(pairs).not.toContain("i1-rn1");
    expect(route(g.edges, "i2")).not.toContain("i1");
  });
  it("excludes failed columns and uses client-specific counters", () => {
    expect(clientTotals(data.matrix, "a")).toEqual({
      online: 1,
      totals: new Map([[1, { up: 10, down: 20 }]]),
    });
    expect(clientTotals(data.matrix, "").online).toBe(2);
    expect(
      graph(data, true, "a", text)
        .edges.filter((e) => e.from === "clients")
        .map((e) => e.to),
    ).toEqual(["n1"]);
  });
  it("maps standalone traffic without an enrolled worker", () => {
    const g = graph(
      { ...data, multi: false, nodes: [], mesh: {}, pools: [] },
      false,
      "",
      text,
    );
    expect(g.edges.some((e) => e.to === "n0" && e.from === "i1")).toBe(true);
  });
});

import { tree, wire } from "./tree";
describe("Network branches", () => {
  const fixture: Sources = {
    ...data,
    hosts: [
      { id: 1, inboundId: 1, nodeId: 1, address: "A", port: 80 },
      { id: 2, inboundId: 1, nodeId: 2, address: "B", port: 80 },
      { id: 3, inboundId: 1, poolId: 4, address: "C", port: 80 },
      { id: 4, inboundId: 1, inboundIds: [1, 2], address: "D", port: 80 },
      {
        id: 5,
        inboundId: 2,
        kind: "local",
        address: "",
        port: 0,
        enable: false,
      },
    ],
  };
  const raw = graph(fixture, false, "", text);
  it("preserves old and new bindings without duplicate edges", () => {
    expect(raw.edges.filter((e) => e.to === "h4").map((e) => e.from)).toEqual([
      "i1",
      "i2",
    ]);
    expect(raw.edges.find((e) => e.to === "h5")?.disabled).toBe(true);
    expect(raw.edges.some((e) => e.from === "h4")).toBe(false);
  });
  it("isolates each placement and pool despite the shared inbound", () => {
    const ids = (id: string) =>
      tree(raw, [id], text)
        .nodes.map((n) => n.id)
        .sort();
    expect(ids("h1")).toEqual(["h1", "i1", "ingress", "n1"]);
    expect(ids("h3")).toEqual(
      ["b3-4", "h3", "i1", "ingress", "n2", "o5", "egress"].sort(),
    );
    expect(ids("n1")).not.toContain("h2");
  });
  it("keeps all 24 hosts accessible when folding repeated placements", () => {
    const inbounds = Array.from({ length: 14 }, (_, i) => ({
      id: i + 1,
      nodeIds: [(i % 4) + 1],
      protocol: "vless",
      tag: "",
      port: 443,
    }));
    const hosts = Array.from({ length: 24 }, (_, i) => ({
      id: i + 1,
      inboundId: (i % 14) + 1,
      nodeId: ((i % 14) % 4) + 1,
      address: "",
      port: 443,
    }));
    const raw = graph(
      {
        ...initial,
        nodes: [1, 2, 3, 4].map((id) => ({ id })),
        inbounds,
        hosts,
      },
      false,
      "",
      text,
    );
    const view = tree(raw, [], text);
    expect(Math.max(...view.rows.map((g) => g.length))).toBe(4);
    expect(view.nodes.flatMap((v) => v.members ?? [v]).length).toBe(
      raw.nodes.length,
    );
    for (const h of hosts)
      expect(
        tree(raw, ["h" + h.id], text)
          .nodes.filter((n) => n.kind === "nodes")
          .map((n) => n.id),
      ).toEqual(["n" + h.nodeId]);
  });
  it("bypasses a pool on an unrelated branch", () => {
    expect(
      wire(
        { x: 100, y: 120 },
        { x: 500, y: 120 },
        [[{ x: 300, y: 120 }]],
        160,
        340,
      ),
    ).toContain("220 84");
  });
  it("smooths duplicate frames and returns to idle", () => {
    const r = new Rates(5000);
    for (let i = 0; i < 8; i++)
      r.add("i", { up: i ? 125000 : 0, down: 0 }, i * 1000);
    expect(r.series.get("i")?.[4].up).toBeCloseTo(0.2);
    expect(r.series.get("i")?.at(-1)?.up).toBe(0);
  });
});

import { edgeRate, bindingKey, type Edge } from "./model";
describe("Traffic trace", () => {
  const bytes = { up: 0, down: 0 };
  const fixture: Sources = {
    ...initial,
    nodes: [{ id: 1 }, { id: 2 }],
    inbounds: [
      {
        id: 1,
        port: 443,
        protocol: "vless",
        tag: "a",
        nodeBindings: [
          { nodeId: 1, traffic: bytes },
          { nodeId: 2, traffic: bytes },
        ],
      },
    ],
    hosts: [1, 2].map((id) => ({
      id,
      inboundId: 1,
      nodeId: id,
      address: "",
      port: 0,
    })),
    mesh: {
      relays: { n1: { on: true, pending: false, scope: [1], hostIds: [1] } },
    },
  };
  const live = { time: 1, up: 3, down: 5 };
  function signals(edges: Edge[], keys: string[]) {
    return edges
      .filter((e) =>
        edgeRate(e, (key) => (keys.includes(key) ? live : undefined)),
      )
      .map((e) => e.from + ">" + e.to)
      .sort();
  }
  it("traces only the active placement through the host and the exact relay", () => {
    const g = graph(fixture, false, "", text);
    expect(signals(g.edges, ["i1", bindingKey(1, 1)])).toEqual(
      ["ingress>i1", "i1>h1", "h1>rn1", "rn1>n1"].sort(),
    );
    expect(signals(g.edges, [bindingKey(1, 2)])).toEqual(["h2>n2", "i1>h2"]);
    expect(
      tree(g, ["h1"], text)
        .nodes.map((n) => n.id)
        .sort(),
    ).toEqual(["ingress", "i1", "h1", "rn1", "n1"].sort());
  });
  it("keeps old single-node links and never assigns a shared total to each placement", () => {
    const g = (nodeIds: number[]) =>
      graph(
        {
          ...fixture,
          mesh: {},
          inbounds: [
            { ...fixture.inbounds[0], nodeIds, nodeBindings: undefined },
          ],
        },
        false,
        "",
        text,
      );
    expect(signals(g([1]).edges, ["i1"])).toEqual(
      ["ingress>i1", "i1>h1", "h1>n1"].sort(),
    );
    expect(signals(g([1, 2]).edges, ["i1"])).toEqual(["ingress>i1"]);
  });
  it("skips disabled hosts and excluded relays but retains a measured direct binding", () => {
    const g = graph(
      {
        ...fixture,
        mesh: {
          relays: {
            n1: { on: true, pending: false, scope: [2], hostIds: [1] },
          },
        },
        hosts: fixture.hosts.map((h) => ({ ...h, enable: h.id === 1 })),
      },
      false,
      "",
      text,
    );
    expect(signals(g.edges, [bindingKey(1, 1), bindingKey(1, 2)])).toEqual([
      "h1>n1",
      "i1>h1",
      "i1>n2",
    ]);
  });
  it("preserves independent metrics after folding and drilling into a group", () => {
    const inbounds = Array.from({ length: 7 }, (_, i) => ({
      ...fixture.inbounds[0],
      id: i + 1,
    }));
    const hosts = inbounds.map(({ id }) => ({
      ...fixture.hosts[0],
      inboundId: id,
      id,
    }));
    const g = graph({ ...fixture, mesh: {}, inbounds, hosts }, false, "", text);
    const folded = tree(g, [], text);
    const path = folded.edges.find((e) => e.to === "n1")!;
    expect(
      edgeRate(path, (k) =>
        [bindingKey(1, 1), bindingKey(2, 1)].includes(k) ? live : undefined,
      ),
    ).toEqual({ time: 1, up: 6, down: 10 });
    expect(signals(tree(g, ["h3"], text).edges, [bindingKey(1, 1)])).toEqual(
      [],
    );
  });
  it("uses pool counters up to a single backend, never multiplies them by the number of members", () => {
    const g = (ids: number[]) =>
      graph(
        {
          ...fixture,
          mesh: {},
          hosts: [
            { id: 3, poolId: 4, inboundId: 1, address: "pool", port: 443 },
          ],
          pools: [
            {
              id: 3,
              pools: [
                {
                  id: 4,
                  inboundId: 1,
                  listenPort: 443,
                  enable: true,
                  members: ids.map((nodeId) => ({ nodeId, enable: true })),
                },
              ],
            },
          ],
        },
        false,
        "",
        text,
      );
    expect(signals(g([1]).edges, ["b3-4"])).toEqual([
      "b3-4>n1",
      "h3>b3-4",
      "i1>h3",
    ]);
    expect(signals(g([1, 2]).edges, ["b3-4"])).toEqual(["h3>b3-4", "i1>h3"]);
  });
});
