import { describe, expect, it } from "vitest";
import {
  aggregate,
  byteLabel,
  display,
  fresh,
  historyTraffic,
  nodeState,
  periodLabel,
  segments,
  sortedNodes,
  speedUnit,
  totalRate,
  warningMetric,
  type History,
  type MonitorNode,
  type Value,
} from "./model";

function history(buckets: [Value, Value][], bucketSeconds = 60): History {
  const end = buckets.length * bucketSeconds * 1000;
  return {
    at: end,
    rangeStart: 0,
    rangeEnd: end,
    bucketSeconds,
    upRate: null,
    downRate: null,
    latencyP95Ms: null,
    nodeRates: {},
    nodeTraffic: {},
    points: buckets.map(([upload, download], i) => ({
      t: i * bucketSeconds * 1000,
      observed: upload === null ? 0 : 1,
      expected: 2,
      upload,
      download,
      cpu: null,
      mem: null,
      disk: null,
      latencyMs: null,
      onlineNodes: null,
      onlineClients: null,
    })),
  };
}

function node(id: number, patch: Partial<MonitorNode> = {}): MonitorNode {
  return {
    id,
    name: "Edge " + id,
    enable: true,
    status: "online",
    online: true,
    xrayState: "running",
    telemtState: "running",
    lastCheckAge: 2,
    latencyMs: null,
    cpu: null,
    mem: null,
    disk: null,
    memUsed: null,
    memTotal: null,
    netBps: null,
    trafficUp: 0,
    trafficDown: 0,
    trafficAllTime: 0,
    trafficLimit: 0,
    trafficLimitPct: null,
    upRate: null,
    downRate: null,
    bandwidthMbps: 1000,
    linkLoadPct: null,
    inbounds: 1,
    clients: 12,
    onlineClients: 9,
    ...patch,
  };
}

describe("monitor samples", () => {
  it("distinguishes no history and entirely missing data from measured zero traffic", () => {
    const empty = { bytes: null, samples: 0, total: [], up: [], down: [] };
    expect(historyTraffic()).toEqual(empty);
    expect(historyTraffic(history([]))).toEqual(empty);
    expect(historyTraffic(history([[null, null]]))).toEqual({
      bytes: null,
      samples: 0,
      total: [null],
      up: [null],
      down: [null],
    });
    expect(historyTraffic(history([[0, 0]]))).toEqual({
      bytes: 0,
      samples: 1,
      total: [0],
      up: [0],
      down: [0],
    });
    expect(aggregate([null, -1, NaN, Infinity])).toBeNull();
    expect(aggregate([null, 0, NaN])).toBe(0);
  });

  it("uses the bucket duration and counts only complete pairs while keeping each measured direction", () => {
    const source = history(
      [
        [600, 300],
        [null, 150],
        [300, null],
        [0, 0],
        [600, 900],
      ],
      300,
    );
    expect(historyTraffic(source)).toEqual({
      bytes: 2400,
      samples: 3,
      total: [900, null, null, 0, 1500],
      up: [2, null, 1, 0, 2],
      down: [1, 0.5, null, 0, 3],
    });
    expect(historyTraffic(history([[60, 120]], 0))).toEqual({
      bytes: 180,
      samples: 1,
      total: [180],
      up: [null],
      down: [null],
    });
  });

  it("splits curves at gaps and keeps original positions including single points", () => {
    expect(segments([null, NaN, -1, Infinity])).toEqual([]);
    expect(
      segments([null, 0, 7, null, null, 2, NaN, 4, Infinity, 9, -1]),
    ).toEqual([
      [
        { index: 1, value: 0 },
        { index: 2, value: 7 },
      ],
      [{ index: 5, value: 2 }],
      [{ index: 7, value: 4 }],
      [{ index: 9, value: 9 }],
    ]);
  });
});

describe("monitor node state", () => {
  it("trusts current measurements for up to 120 seconds only", () => {
    expect(nodeState(node(1, { lastCheckAge: 120 }))).toBe("online");
    for (const lastCheckAge of [121, null, -1, Infinity, NaN]) {
      const row = node(1, { lastCheckAge, cpu: 100 });
      expect(nodeState(row)).toBe("unknown");
      expect(fresh(row)).toBe(false);
    }
    expect(nodeState(node(1, { online: false }))).toBe("unknown");
    expect(nodeState(node(1, { status: "offline", cpu: 100 }))).toBe("offline");
    expect(nodeState(node(1, { status: "error", online: false }))).toBe(
      "offline",
    );
    expect(nodeState(node(1, { enable: false, status: "error" }))).toBe(
      "disabled",
    );
  });

  it("reports the first overloaded metric and keeps warning nodes online", () => {
    expect(
      warningMetric(node(1, { cpu: 79.9, mem: NaN, disk: Infinity })),
    ).toBeNull();
    for (const [field, label] of [
      ["cpu", "CPU"],
      ["mem", "RAM"],
      ["disk", "Disk"],
      ["linkLoadPct", "Link"],
      ["trafficLimitPct", "Quota"],
    ] as const) {
      const row = node(1, { [field]: 80 });
      expect(warningMetric(row)).toBe(label);
      expect(nodeState(row)).toBe("warning");
      expect(fresh(row)).toBe(true);
    }
    expect(warningMetric(node(1, { cpu: 83, disk: 96 }))).toBe("CPU");
  });
});

describe("node table", () => {
  it("matches names and IDs, sorts numeric suffixes naturally and leaves the input order intact", () => {
    const rows = [node(10), node(2), node(3, { name: "Berlin" })];
    expect(sortedNodes(rows, " EdGE ", "name", false).map((n) => n.id)).toEqual(
      [2, 10],
    );
    expect(sortedNodes(rows, "3", "name", false)).toEqual([rows[2]]);
    expect(rows.map((n) => n.id)).toEqual([10, 2, 3]);
  });

  it("places stale and missing measurements last in either direction and breaks ties by ID", () => {
    const rows = [
      node(5, { cpu: 98, lastCheckAge: 130 }),
      node(2),
      node(4, { cpu: 18 }),
      node(3, { cpu: 18 }),
      node(1, { cpu: 0 }),
    ];
    expect(sortedNodes(rows, "", "cpu", false).map((n) => n.id)).toEqual([
      1, 3, 4, 2, 5,
    ]);
    expect(sortedNodes(rows, "", "cpu", true).map((n) => n.id)).toEqual([
      3, 4, 1, 2, 5,
    ]);
  });

  it("uses observed clients and complete bidirectional rates without legacy fallbacks", () => {
    const rows = [
      node(1, { upRate: 999, onlineClients: 120 }),
      node(2, { observedOnlineClients: 0, upRate: 10, downRate: 20 }),
      node(3, { observedOnlineClients: 10, upRate: 12, downRate: 0 }),
    ];
    expect(
      sortedNodes(rows, "", "observedOnlineClients", true).map((n) => n.id),
    ).toEqual([3, 2, 1]);
    expect(sortedNodes(rows, "", "rate", true).map((n) => n.id)).toEqual([
      2, 3, 1,
    ]);
    expect(totalRate(rows[0])).toBeNull();
    expect(totalRate(rows[1])).toBe(30);
  });
});

describe("monitor units", () => {
  it("chooses one decimal bit-rate scale for the entire chart using bytes per second", () => {
    for (const [rate, en, ru] of [
      [0.125, "bps", "бит/с"],
      [125, "Kbps", "Кбит/с"],
      [125000, "Mbps", "Мбит/с"],
      [125000000, "Gbps", "Гбит/с"],
    ] as const) {
      const unit = speedUnit([null, rate, Infinity, rate / 2], false);
      expect(unit.name).toBe(en);
      expect(speedUnit([rate], true).name).toBe(ru);
      expect(unit.scale(rate)).toBe(1);
      expect(unit.scale(rate / 2)).toBe(0.5);
      expect(unit.scale(null)).toBeNull();
      expect(unit.scale(-1)).toBeNull();
    }
  });

  it("uses binary size boundaries, localized decimals and a dash for unknown values", () => {
    expect(byteLabel(undefined, true)).toEqual(["—", ""]);
    expect(byteLabel(-1, false)).toEqual(["—", ""]);
    expect(byteLabel(0, false)).toEqual(["0", "B"]);
    expect(byteLabel(1024, false)).toEqual(["1", "KB"]);
    expect(byteLabel(1.5 * 1024 ** 2, true)).toEqual(["1,5", "МБ"]);
    expect(byteLabel(1024 ** 5, false)).toEqual(["1", "PB"]);
    expect(display(Infinity, true)).toBe("—");
    expect(periodLabel(168, true)).toBe("7 д");
    expect(periodLabel(24, false)).toBe("24 h");
  });
});
