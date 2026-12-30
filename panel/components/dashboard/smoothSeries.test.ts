import { describe, expect, it } from "vitest";
import type { DashboardMetric } from "@/lib/dashboardMetrics";
import {
  curvePaths,
  nearestTime,
  selectedSampleIndex,
  smoothSeries,
  stepSample,
} from "./smoothSeries";

const metric = (id: string, values: [number, number][]): DashboardMetric => ({
  id,
  label: id,
  group: "group",
  unit: "percent",
  value: null,
  points: values.map(([ts, value]) => ({ ts, value })),
});

describe("smooth dashboard charts", () => {
  it("uses each series' own samples even when their clocks differ", () => {
    const a = metric("cpu", [
      [3, 20],
      [1, 0],
      [2, NaN],
      [4, 40],
    ]);
    const b = metric("node.1.cpu", [
      [1.5, 26],
      [4, 45],
      [4, 43],
    ]);
    const model = smoothSeries([a, b], 300);
    expect(model.times).toEqual([1, 1.5, 3, 4]);
    expect(model.lines[0].values).toEqual([0, null, 20, 40]);
    expect(model.lines[1].values).toEqual([26, 43]);
    expect(model.peak).toBe(43);
    expect(a.points?.[0].ts).toBe(3);
  });
  it("applies the point window per series and never invents history", () => {
    const empty = { ...metric("none", []), value: 70 };
    const timed = { ...metric("one", []), value: 0, updatedAt: 10 };
    const model = smoothSeries(
      [
        empty,
        timed,
        metric("a", [
          [1, 99],
          [2, 2],
          [3, 4],
          [Infinity, 33],
        ]),
      ],
      2,
    );
    expect(model.lines.map((l) => l.values)).toEqual([[], [0], [2, 4]]);
    expect(model.peak).toBe(4);
    expect(smoothSeries([empty], 300).times).toEqual([]);
  });
  it("pins a keyboard selection while a rolling history shifts and expires", () => {
    const times = Array.from({ length: 120 }, (_, i) => (i + 1) * 1000);
    const selected = times[60];
    const shifted = [...times.slice(1), 121000];
    expect(selectedSampleIndex(times, selected)).toBe(60);
    expect(selectedSampleIndex(shifted, selected)).toBe(59);
    expect(stepSample(shifted, selected, 1)).toBe(times[61]);
    expect(stepSample(shifted, selected, -1)).toBe(times[59]);
    expect(selectedSampleIndex(shifted, times[0])).toBe(0);
    expect(stepSample(shifted, times[0], -1)).toBe(shifted[0]);
    expect(stepSample(shifted, times[0], 1)).toBe(shifted[1]);
    expect(selectedSampleIndex(shifted, null)).toBeNull();
    expect(selectedSampleIndex([], selected)).toBeNull();
    expect(stepSample([], selected, 1)).toBeNull();
  });
  it("keeps the original sample order when a session clock moves backwards", () => {
    const times = [10000, 20000, 15000];
    expect(selectedSampleIndex(times, 15000)).toBe(2);
    expect(selectedSampleIndex(times, 14999)).toBe(2);
    expect(selectedSampleIndex(times, 19999)).toBe(1);
    expect(stepSample(times, 15000, -1)).toBe(20000);
    expect(stepSample(times, 20000, 1)).toBe(15000);
    expect(times).toEqual([10000, 20000, 15000]);
  });
  it("snaps to a real timestamp including both ends", () => {
    const times = [1, 4, 10];
    expect([-12, 2, 3, 4, 8, 90].map((t) => nearestTime(times, t))).toEqual([
      0, 0, 1, 1, 2, 2,
    ]);
  });
  it("starts a separate curve after gaps and keeps each reading on its own timestamp", () => {
    const values = [1, 3, null, 4, 6];
    const x = (i: number) => 10 * i,
      y = (v: number) => 10 - v;
    const paths = curvePaths(values, x, y, "smooth");
    expect(paths.map((p) => p.end)).toEqual([false, true]);
    expect(paths[0].d).toMatch(/^M0 9 C.* 10 7$/);
    expect(paths[1].d).toMatch(/^M30 6 C.* 40 4$/);
    expect(curvePaths(values, x, y, "step")[0].d).toBe("M0 9 H10 V7");
    expect(curvePaths(values, x, y, "linear")[0].d).toBe("M0 9 L10 7");
    expect(curvePaths([null, 1, null], x, y, "smooth")[0].d).toBe("M10 9");
  });
});
