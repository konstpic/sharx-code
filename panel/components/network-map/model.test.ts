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
        "h9-i1",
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
