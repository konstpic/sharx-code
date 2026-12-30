import { freshAgent, type MeshView } from "../mesh/model";
import type { Sources } from "./model";

export type History = {
  bucketSeconds: number;
  points: {
    t: number;
    upload: number | null;
    download: number | null;
    total: number | null;
  }[];
};

export function trafficSummary(points: History["points"]) {
  let up = 0,
    down = 0,
    peak = 0,
    gaps = 0;
  for (const p of points) {
    if (p.total == null || p.upload == null || p.download == null) {
      gaps++;
      continue;
    }
    up += p.upload;
    down += p.download;
    peak = Math.max(peak, p.total);
  }
  return { up, down, peak, gaps };
}

export type Snapshot = {
  at: number;
  nodes: {
    id: number;
    online: boolean;
    enable: boolean;
    lastCheckAge: number | null;
    disk: number | null;
    bandwidthMbps: number;
    linkLoadPct: number | null;
    trafficLimit: number;
    trafficUp: number;
    trafficDown: number;
    upRate: number | null;
    downRate: number | null;
  }[];
};
type Metric = Snapshot["nodes"][number];

export type Disks = {
  series: { nodeId?: number; points?: { t: number; disk: number }[] | null }[];
};

type Sample = { at: number; pct: number };
export type LinkTrends = Map<number, { mbps: number; samples: Sample[] }>;

const valid = (v?: number | null): v is number =>
  v != null && Number.isFinite(v) && v >= 0;

function active(m: Metric) {
  return m.online && m.enable && valid(m.lastCheckAge) && m.lastCheckAge <= 120;
}

// Snapshot times (ms) come from the server. Polling cached data repeatedly
// must not improve the confidence of an estimate.
export function updateTrends(
  previous: LinkTrends,
  snapshot: Snapshot,
): LinkTrends {
  const result: LinkTrends = new Map();
  for (const m of snapshot.nodes || []) {
    if (!active(m) || !valid(m.linkLoadPct) || !(m.bandwidthMbps > 0)) continue;
    const prev = previous.get(m.id);
    const samples = prev?.mbps === m.bandwidthMbps ? prev.samples : [];
    const elapsed = snapshot.at - (samples.at(-1)?.at ?? 0);
    if (elapsed < 15000 && elapsed >= 0 && prev && samples.length) {
      result.set(m.id, prev);
      continue;
    }
    const sample = { at: snapshot.at, pct: m.linkLoadPct };
    result.set(m.id, {
      mbps: m.bandwidthMbps,
      samples:
        elapsed > 75000 || elapsed <= 0
          ? [sample]
          : [...samples.slice(-9), sample],
    });
  }
  return result;
}

// Linear fit in percentage points per second. Require continuous reports,
// a strong upward trend, and a short horizon. Avoid extrapolating a lone spike.
export function trendSeconds(
  samples: Sample[],
  current: number,
  now: number,
  resource: "disk" | "link",
): number | null {
  const disk = resource === "disk";
  const n = samples.length,
    first = samples[0],
    last = samples[n - 1];
  if (
    !valid(current) ||
    current >= 100 ||
    n < (disk ? 11 : 5) ||
    last.at - first.at < (disk ? 600000 : 110000) ||
    now - last.at > (disk ? 120000 : 75000) ||
    last.at > now ||
    current <= first.pct
  )
    return null;
  let sx = 0,
    sy = 0,
    xx = 0,
    yy = 0,
    xy = 0;
  for (let i = 0; i < n; i++) {
    const { at, pct } = samples[i];
    const dt = i ? at - samples[i - 1].at : 0;
    if (
      !valid(pct) ||
      pct > 100 ||
      (i && (dt <= 0 || dt > (disk ? 90000 : 75000)))
    )
      return null;
    const x = (at - first.at) / 1000;
    sx += x;
    sy += pct;
    xx += x * x;
    yy += pct * pct;
    xy += x * pct;
  }
  const covariance = xy - (sx * sy) / n;
  const varianceX = xx - (sx * sx) / n;
  const varianceY = yy - (sy * sy) / n;
  if (
    covariance <= 0 ||
    varianceY <= 0 ||
    covariance ** 2 < 0.8 * varianceX * varianceY
  )
    return null;
  const seconds = ((100 - current) * varianceX) / covariance;
  return seconds > 0 && seconds <= (disk ? 7 * 86400 : 300) ? seconds : null;
}

function forecast(
  pct: number | null,
  seconds: number | null,
  warnWithin: number,
) {
  const level =
    pct == null
      ? 0
      : pct >= 95
        ? 2
        : pct >= 80 || (seconds != null && seconds <= warnWithin)
          ? 1
          : 0;
  return { pct, seconds, level };
}

export function capacities(
  nodes: Sources["nodes"],
  snapshot: Snapshot,
  trends: LinkTrends,
  disks?: Disks,
) {
  const allowed = new Map(nodes.map((n) => [n.id, n]));
  const diskSeries = new Map(
    (disks?.series || []).map((s) => [s.nodeId, s.points]),
  );
  return (snapshot.nodes || [])
    .flatMap((m) => {
      const node = allowed.get(m.id);
      if (!node || !active(m)) return [];
      const used = m.trafficUp + m.trafficDown;
      const rate =
        valid(m.upRate) && valid(m.downRate) ? m.upRate + m.downRate : 0;
      const quota =
        m.trafficLimit > 0 && valid(used)
          ? (100 * used) / m.trafficLimit
          : null;
      const remaining = rate > 0 ? (m.trafficLimit - used) / rate : 0;
      const reset = node.trafficResetDay;
      // Scheduled reset runs in the panel's timezone. Only emit a predictive
      // warning for a non-resetting quota, even if a hypothetical ETA is shown.
      const traffic = forecast(
        quota,
        remaining > 0 && remaining <= 30 * 86400 ? remaining : null,
        reset === 0 ? 86400 : 0,
      );
      const diskSamples = (diskSeries.get(m.id) || []).map((p) => ({
        at: p.t * 1000,
        pct: p.disk,
      }));
      const disk = valid(m.disk)
        ? forecast(
            m.disk,
            trendSeconds(diskSamples, m.disk, snapshot.at, "disk"),
            86400,
          )
        : forecast(null, null, 0);
      const link =
        valid(m.linkLoadPct) && m.bandwidthMbps > 0
          ? forecast(
              m.linkLoadPct,
              trendSeconds(
                trends.get(m.id)?.samples || [],
                m.linkLoadPct,
                snapshot.at,
                "link",
              ),
              300,
            )
          : forecast(null, null, 0);
      const level = Math.max(traffic.level, disk.level, link.level);
      return [
        {
          id: m.id,
          name: node.name || "#" + m.id,
          traffic,
          link,
          disk,
          level,
          limit: m.trafficLimit,
          bandwidth: m.bandwidthMbps,
          reset,
        },
      ];
    })
    .sort(
      (a, b) =>
        b.level - a.level ||
        Math.max(b.traffic.pct ?? 0, b.link.pct ?? 0, b.disk.pct ?? 0) -
          Math.max(a.traffic.pct ?? 0, a.link.pct ?? 0, a.disk.pct ?? 0) ||
        a.id - b.id,
    );
}

export function observedLinks(view: MeshView, now: number) {
  const inventory = view.enrolled || {};
  const rows = [];
  for (const [from, obs] of Object.entries(view.overlay?.obs || {})) {
    if (!inventory[from] || !freshAgent(view, from, now)) continue;
    const routes = view.overlay?.route?.[from];
    for (const [to, measurement] of Object.entries(obs || {})) {
      if (!inventory[to] || from === to || !measurement) continue;
      const via = routes?.[to];
      const next = !routes
        ? null
        : !via
          ? to
          : via !== from && inventory[via]
            ? via
            : null;
      rows.push({ from, to, next, measurement });
    }
  }
  return rows.sort(
    (a, b) =>
      Number(a.measurement.ok) - Number(b.measurement.ok) ||
      (b.measurement.loss ?? 0) - (a.measurement.loss ?? 0) ||
      a.from.localeCompare(b.from) ||
      a.to.localeCompare(b.to),
  );
}
