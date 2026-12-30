import type { DashboardMetric } from "@/lib/dashboardMetrics";
import { valid, segments, type Value } from "../monitor/model";

function timestamp(value: unknown): value is number {
  return valid(value) && value <= 8.64e15;
}

// Different sources (server history, session, worker) use different clocks.
// Use one time axis, but only break a series on gaps in its own samples.
export function smoothSeries(metrics: DashboardMetric[], window: number) {
  const ticks = new Set<number>();
  let peak = 0;
  const lines = metrics.map((metric) => {
    const samples = new Map<number, Value>();
    for (const point of metric.points ?? []) {
      if (timestamp(point.ts))
        samples.set(point.ts, valid(point.value) ? point.value : null);
    }
    if (!samples.size && timestamp(metric.updatedAt) && valid(metric.value)) {
      samples.set(metric.updatedAt, metric.value);
    }
    const times = [...samples.keys()].sort((a, b) => a - b).slice(-window);
    const values = times.map((ts) => {
      const value = samples.get(ts) ?? null;
      if (value !== null) {
        ticks.add(ts);
        peak = Math.max(peak, value);
      }
      return value;
    });
    return { metric, times, values };
  });
  return { lines, times: [...ticks].sort((a, b) => a - b), peak };
}

export function nearestTime(times: number[], target: number) {
  let low = 0,
    high = times.length - 1;
  while (low < high) {
    const mid = Math.floor((low + high) / 2);
    if (times[mid] < target) low = mid + 1;
    else high = mid;
  }
  return low > 0 && target - times[low - 1] <= times[low] - target
    ? low - 1
    : low;
}

// Keep the timestamp while polling shifts the history window. Only snap
// to the closest remaining sample if the selected timestamp has expired.
export function selectedSampleIndex(
  times: number[],
  selectedAt: number | null,
) {
  if (selectedAt == null || !times.length) return null;
  // Session samples are in arrival order. Wall clocks can move backwards,
  // so keep the original indices paired with their readings.
  const exact = times.lastIndexOf(selectedAt);
  if (exact !== -1) return exact;
  let closest = 0;
  for (let index = 1; index < times.length; index++) {
    if (
      Math.abs(times[index] - selectedAt) <
      Math.abs(times[closest] - selectedAt)
    ) {
      closest = index;
    }
  }
  return closest;
}

export function stepSample(
  times: number[],
  selectedAt: number | null,
  delta: -1 | 1,
) {
  const index = selectedSampleIndex(times, selectedAt) ?? times.length - 1;
  return times[Math.max(0, Math.min(times.length - 1, index + delta))] ?? null;
}

export function curvePaths(
  values: Value[],
  x: (index: number) => number,
  y: (value: number) => number,
  curve: "smooth" | "linear" | "step",
) {
  return segments(values).map((part) => {
    const first = part[0],
      last = part[part.length - 1];
    const d = part
      .map(({ value, index }, i) => {
        if (!i) return `M${x(index)} ${y(value)}`;
        if (curve === "linear") return `L${x(index)} ${y(value)}`;
        if (curve === "step") return `H${x(index)} V${y(value)}`;
        const prev = part[i - 1],
          dx = (x(index) - x(prev.index)) * 0.36;
        return `C${x(prev.index) + dx} ${y(prev.value)} ${x(index) - dx} ${y(value)} ${x(index)} ${y(value)}`;
      })
      .join(" ");
    const end = last.index === values.length - 1;
    return { part, first, last, d, end };
  });
}
