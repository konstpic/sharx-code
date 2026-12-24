import { expect, it } from "vitest";
import { initial, graph, Rates } from "./model";

it("shows the effective inbound port of a pool that inherits it", () => {
  const pool = {
    id: 8,
    inboundId: 7,
    listenPort: 0,
    inboundPort: 443,
    enable: true,
  };
  const topology = graph(
    {
      ...initial,
      inbounds: [{ id: 7, port: 443, tag: "example", protocol: "vless" }],
      pools: [{ id: 1, pools: [pool] }],
    },
    false,
    "",
    (k) => k,
  );
  expect(topology.nodes.find((n) => n.id === "b1-8")?.desc).toContain("443");
});

it.each([60, 600])(
  "measures worker traffic sampled every %i seconds",
  (intervalSec) => {
    const rates = new Rates(5000);
    const start = { sampledAt: 10000000, intervalSec, up: 0, down: 0 };
    rates.add("p", start, 0);
    const gap = intervalSec * 1000;
    rates.add("p", start, gap - 5000);
    rates.prune(gap + 1);
    const next = {
      ...start,
      sampledAt: start.sampledAt + gap,
      up: 125000 * intervalSec,
    };
    rates.add("p", next, gap + 2500);
    rates.add("p", next, gap + 7500);
    const points = rates.series.get("p");
    expect(points).toHaveLength(1);
    expect(points?.[0].up).toBeCloseTo(1);
    expect(points?.[0].ttl).toBeGreaterThan(gap);
    rates.prune(4 * gap);
    expect(rates.series.has("p")).toBe(false);
  },
);
