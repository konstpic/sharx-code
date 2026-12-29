import { describe, expect, it } from "vitest";
import {
  capacities,
  observedLinks,
  trafficSummary,
  trendSeconds,
  updateTrends,
  type Snapshot,
} from "./insights";
import type { MeshView } from "../mesh/model";

const now = 1_800_000_000_000;
const metric: Snapshot["nodes"][number] = {
  id: 1,
  online: true,
  enable: true,
  lastCheckAge: 3,
  disk: 77,
  bandwidthMbps: 200,
  linkLoadPct: 40,
  trafficLimit: 10000,
  trafficUp: 1500,
  trafficDown: 500,
  upRate: 2,
  downRate: 3,
};
const nodes = [{ id: 1, trafficResetDay: 0 }];
const disk = Array.from({ length: 11 }, (_, i) => ({
  at: now - (10 - i) * 60000,
  pct: 67 + i,
}));
const view: MeshView = {
  snapshot_at: 300,
  enrolled: Object.fromEntries(
    ["n1", "n2", "n3"].map((name) => [
      name,
      { host: name, overlay: "", role: "", rw_node: "" },
    ]),
  ),
  topology: {
    nodes: [
      { name: "n1", agent_age: 0 },
      { name: "n2", agent_age: 59 },
    ],
  },
  overlay: {
    route: { n1: { n2: "n3" }, n2: {} },
    obs: {
      n1: { n2: { ok: false, rtt: 32, loss: 0.6 }, extra: { ok: true } },
      n2: { n1: { ok: true, rtt: 54, loss: 0 } },
      unknown: { n2: { ok: true } },
    },
  },
};

describe("Network map measurements", () => {
  it("counts gaps separately from idle intervals and totals only measured bytes", () => {
    expect(
      trafficSummary([
        { t: 1, total: 0, upload: 0, download: 0 },
        { t: 2, total: null, upload: null, download: null },
        { t: 3, total: 150, upload: 50, download: 100 },
        { t: 4, total: 100, upload: 75, download: 25 },
      ]),
    ).toEqual({ up: 125, down: 125, peak: 150, gaps: 1 });
  });
  it("keeps the direction and original RTT of probes even when traffic is relayed", () => {
    expect(observedLinks(view, 300)).toEqual([
      {
        from: "n1",
        to: "n2",
        next: "n3",
        measurement: { ok: false, rtt: 32, loss: 0.6 },
      },
      {
        from: "n2",
        to: "n1",
        next: "n1",
        measurement: { ok: true, rtt: 54, loss: 0 },
      },
    ]);
  });
  it("ignores expired reports and does not infer a direct route from an absent report", () => {
    const missing = { ...view, overlay: { obs: view.overlay!.obs, route: {} } };
    expect(observedLinks(missing, 301)).toHaveLength(1);
    expect(observedLinks(missing, 301)[0].next).toBeNull();
    expect(observedLinks(view, 360)).toHaveLength(0);
    expect(observedLinks({}, 300)).toHaveLength(0);
  });
});

describe("Capacity forecasts", () => {
  it("uses only fresh online nodes visible in the selected topology and orders by severity", () => {
    const rows = capacities(
      [...nodes, { id: 2 }, { id: 3 }, { id: 4 }],
      {
        at: now,
        nodes: [
          metric,
          { ...metric, id: 2, disk: 95 },
          { ...metric, id: 3, lastCheckAge: 121 },
          { ...metric, id: 4, online: false },
          { ...metric, id: 5, disk: 99 },
        ],
      },
      new Map(),
    );
    expect(rows.map((r) => r.id)).toEqual([2, 1]);
    expect(rows[0].disk.level).toBe(2);
    expect(rows[1].traffic).toEqual({ level: 1, pct: 20, seconds: 1600 });
  });
  it("skips a predictive quota alarm across an unknown reset and omits unavailable metrics", () => {
    const [reset] = capacities(
      [{ id: 1, trafficResetDay: 23 }],
      { at: now, nodes: [metric] },
      new Map(),
    );
    expect(reset.traffic.level).toBe(0);
    const [unset] = capacities(
      nodes,
      {
        at: now,
        nodes: [{ ...metric, trafficLimit: 0, bandwidthMbps: 0, disk: null }],
      },
      new Map(),
    );
    for (const value of [unset.traffic, unset.disk, unset.link])
      expect(value).toEqual({ pct: null, seconds: null, level: 0 });
  });
  it("flags a breached cap without an ETA and avoids division by zero for idle nodes", () => {
    const [full] = capacities(
      nodes,
      { at: now, nodes: [{ ...metric, trafficUp: 12000 }] },
      new Map(),
    );
    expect(full.traffic).toEqual({ pct: 125, seconds: null, level: 2 });
    const [idle] = capacities(
      nodes,
      { at: now, nodes: [{ ...metric, upRate: 0, downRate: 0 }] },
      new Map(),
    );
    expect(idle.traffic.seconds).toBeNull();
  });
  it("matches the correct disk series by id and converts seconds to milliseconds", () => {
    const [row] = capacities(nodes, { at: now, nodes: [metric] }, new Map(), {
      series: [
        { points: [{ t: now / 1000, disk: 100 }] },
        {
          nodeId: 1,
          points: disk.map((s) => ({ t: s.at / 1000, disk: s.pct })),
        },
      ],
    });
    expect(row.disk).toEqual({ level: 1, pct: 77, seconds: 23 * 60 });
  });
  it("rejects spikes, gaps, stale data and short, declining or flat trends", () => {
    expect(trendSeconds(disk.slice(1), 77, now, "disk")).toBeNull();
    expect(trendSeconds(disk, 77, now + 180000, "disk")).toBeNull();
    expect(
      trendSeconds(
        disk.map((p, i) => ({ ...p, pct: i === 10 ? 77 : 67 })),
        77,
        now,
        "disk",
      ),
    ).toBeNull();
    expect(
      trendSeconds(
        disk.map((p, i) => ({ ...p, at: p.at - (i ? 0 : 90000) })),
        77,
        now,
        "disk",
      ),
    ).toBeNull();
    expect(
      trendSeconds(
        disk.map((p) => ({ ...p, pct: 100 - p.pct })),
        23,
        now,
        "disk",
      ),
    ).toBeNull();
    expect(
      trendSeconds(
        disk.map((p) => ({ ...p, pct: 77 })),
        77,
        now,
        "disk",
      ),
    ).toBeNull();
  });
  it("warns about rising link load, ignores cached snapshots and drops stale samples or a changed bandwidth", () => {
    let trends = new Map();
    for (let i = 0; i < 5; i++) {
      const snapshot = {
        at: now + (i - 4) * 30000,
        nodes: [{ ...metric, linkLoadPct: 30 + 10 * i }],
      };
      trends = updateTrends(updateTrends(trends, snapshot), snapshot);
    }
    expect(trends.get(1).samples).toHaveLength(5);
    const [row] = capacities(
      nodes,
      { at: now, nodes: [{ ...metric, linkLoadPct: 70 }] },
      trends,
    );
    expect(row.link).toEqual({ level: 1, pct: 70, seconds: 90 });
    expect(
      updateTrends(trends, { at: now + 76000, nodes: [metric] }).get(1)
        ?.samples,
    ).toHaveLength(1);
    expect(
      updateTrends(trends, {
        at: now,
        nodes: [{ ...metric, bandwidthMbps: 400 }],
      }).get(1)?.samples,
    ).toHaveLength(1);
    expect(
      updateTrends(trends, {
        at: now,
        nodes: [{ ...metric, linkLoadPct: null }],
      }).size,
    ).toBe(0);
  });
});
