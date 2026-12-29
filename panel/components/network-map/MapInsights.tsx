"use client";
import { memo, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ArrowRight,
  ChartColumn,
  Gauge,
  History as HistoryIcon,
  Waypoints,
} from "lucide-react";
import { api, type Msg } from "@/lib/api";
import { panel } from "@/lib/paths";
import { sizeFormat } from "@/lib/format";
import {
  formatIPTarget,
  parseIPCheck,
  parseJSONStringArray,
} from "@/lib/ipCheck";
import { useRbac } from "@/lib/rbac";
import { relayNodeId } from "../mesh/model";
import type { Sources, Vertex } from "./model";
import {
  capacities,
  observedLinks,
  trafficSummary,
  updateTrends,
  type History,
  type Snapshot,
  type Disks,
  type LinkTrends,
} from "./insights";
import s from "./insights.module.css";

type Control = { paused: boolean; refresh: number };
type Report<T> = { path: string; value?: T };
const identity = <T,>(v: T) => v;

// A response is usable only under its original selection and permissions.
// Pause and navigation also stop requests that are still in flight.
function useReport<T, R = T>(
  path: string,
  { paused, refresh }: Control,
  merge: (data: T, previous?: R) => R,
) {
  const [report, setReport] = useState<Report<R>>();
  useEffect(() => {
    if (paused || !path) return;
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    let busy = false;
    async function read() {
      if (busy || document.hidden) return;
      busy = true;
      try {
        const { data } = await api.get<Msg<T>>(panel(path), {
          signal: controller.signal,
          timeout: 20000,
        });
        if (!data.success || !data.obj) throw Error();
        if (!controller.signal.aborted)
          setReport((prev) => ({
            path,
            value: merge(
              data.obj,
              prev?.path === path ? prev.value : undefined,
            ),
          }));
      } catch {
        if (!controller.signal.aborted) setReport({ path });
      }
      busy = false;
      if (!controller.signal.aborted && !document.hidden)
        timer = setTimeout(read, 30000);
    }
    const resume = () => {
      clearTimeout(timer);
      if (!document.hidden) void read();
    };
    document.addEventListener("visibilitychange", resume);
    void read();
    return () => {
      document.removeEventListener("visibilitychange", resume);
      controller.abort();
      clearTimeout(timer);
    };
  }, [path, paused, refresh, merge]);
  return report?.path === path ? report : undefined;
}

function stamp(ms: number, locale: string) {
  return new Date(ms).toLocaleString(locale, {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}

// Do not rebuild hundreds of SVG columns on each live WebSocket tick.
const Traffic = memo(function Traffic({
  id,
  name,
  ...controls
}: Control & { id: number; name?: string }) {
  const { t, i18n } = useTranslation();
  const [minutes, setMinutes] = useState(60);
  const report = useReport<History>(
    "node/traffic-history/" + id + "?minutes=" + minutes,
    controls,
    identity,
  );
  const points = report?.value?.points || [];
  const { up, down, peak, gaps } = trafficSummary(points);
  return (
    <>
      <div className={s.line}>
        <strong>{name || "#" + id}</strong>
        <select
          aria-label={t("pages.trafficHistory.range")}
          disabled={controls.paused}
          value={minutes}
          onChange={(e) => setMinutes(Number(e.target.value))}
        >
          {[15, 60, 360, 1440, 10080, 43200, 129600].map((n) => (
            <option value={n} key={n}>
              {n === 15
                ? t("pages.trafficHistory.minutes", { count: n })
                : n <= 1440
                  ? t("pages.trafficHistory.hours", { count: n / 60 })
                  : t("pages.trafficHistory.days", { count: n / 1440 })}
            </option>
          ))}
        </select>
        {points.length > gaps && (
          <>
            <strong className={s.down}>↓ {sizeFormat(down)}</strong>
            <strong className={s.up}>↑ {sizeFormat(up)}</strong>
            <span>
              {t("pages.networkMap.peak")} {sizeFormat(peak)}
            </span>
          </>
        )}
      </div>
      {!report?.value || points.length === gaps ? (
        <small>
          {t(
            !report
              ? "pages.networkMap.waiting"
              : !report.value
                ? "pages.trafficHistory.error"
                : "pages.trafficHistory.empty",
          )}
        </small>
      ) : (
        <>
          <svg
            className={s.chart}
            role="img"
            aria-label={t("pages.trafficHistory.chartLabel")}
            viewBox={"0 0 " + points.length + " 100"}
            preserveAspectRatio="none"
          >
            {points.map((p, i) => {
              const up = (96 * (p.upload ?? 0)) / (peak || 1),
                down = (96 * (p.download ?? 0)) / (peak || 1);
              return (
                <g key={p.t}>
                  <title>
                    {stamp(p.t, i18n.language)} ·{" "}
                    {p.total == null
                      ? t("pages.networkMap.missing")
                      : "↓ " +
                        sizeFormat(p.download ?? 0) +
                        " ↑ " +
                        sizeFormat(p.upload ?? 0)}
                  </title>
                  <rect
                    x={i}
                    width={1}
                    height={100}
                    fill={p.total == null ? "var(--border)" : "transparent"}
                  />
                  <rect
                    x={i}
                    y={100 - down}
                    width={0.91}
                    height={down}
                    fill="var(--map-down)"
                  />
                  <rect
                    x={i}
                    y={100 - down - up}
                    width={0.91}
                    height={up}
                    fill="var(--map-up)"
                  />
                </g>
              );
            })}
          </svg>
          <div className={s.axis}>
            <small>{stamp(points[0].t, i18n.language)}</small>
            <small>{stamp(points[points.length - 1].t, i18n.language)}</small>
          </div>
          <small>
            {t("pages.trafficHistory.interval", {
              seconds: report.value.bucketSeconds,
            })}
            {gaps > 0 && " " + t("pages.networkMap.gaps", { count: gaps })}
          </small>
        </>
      )}
    </>
  );
});

function Addresses({
  node,
  pool,
  poolId,
}: {
  node?: Sources["nodes"][number];
  pool?: Sources["pools"][number];
  poolId?: number;
}) {
  const { t, i18n } = useTranslation();
  const check = parseIPCheck(node?.ipCheck || pool?.ipCheck);
  const interfaces = [
    ...parseJSONStringArray(node?.ifaceIpv4),
    ...parseJSONStringArray(node?.ifaceIpv6),
  ];
  const members =
    pool?.live?.pools?.find((p) => p.id === poolId)?.members || [];
  if (!check && !interfaces.length && !members.length) return null;
  return (
    <div className={s.addresses}>
      {check && (
        <div className={s.line}>
          <small>
            {t("pages.networkMap.probe")}{" "}
            {check.at && stamp(check.at * 1000, i18n.language)}
          </small>
          {[check.ipv4, check.ipv6].map((v, i) =>
            v?.address ? (
              <span className={s.chip} key={i} data-level={v.ok ? 0 : 2}>
                {formatIPTarget({ ...v, port: v.port || check.port })} ·{" "}
                {v.ok ? (v.ms != null ? v.ms + " ms" : "✓") : "×"}
              </span>
            ) : null,
          )}
        </div>
      )}
      {interfaces.length > 0 && (
        <div className={s.line}>
          <small>{t("pages.networkMap.interfaces")}</small>
          {interfaces.map((v, i) => (
            <span className={s.chip} key={i}>
              {v}
            </span>
          ))}
        </div>
      )}
      {members.length > 0 && (
        <div className={s.line}>
          <small>{t("pages.networkMap.backends")}</small>
          {members.map((m, i) => (
            <span
              className={s.chip}
              key={i}
              data-level={m.up === false ? 2 : 0}
            >
              {formatIPTarget({ address: m.host, port: m.port, ok: !!m.up })} ·{" "}
              {m.up === false
                ? "×"
                : m.rttMs != null
                  ? m.rttMs + " ms"
                  : m.up
                    ? "✓"
                    : "—"}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}

type Focus = (id: string) => void;
function Mesh({
  data,
  now,
  changes,
  focus,
}: {
  data: Sources;
  now: number;
  changes: boolean;
  focus: Focus;
}) {
  const { t, i18n } = useTranslation();
  const { mesh } = data;
  const [scope, setScope] = useState("");
  const [limit, setLimit] = useState(50);
  const names = Object.keys(mesh.enrolled || {}).sort();
  const filter = names.includes(scope) ? scope : "";
  const visible = new Set(data.nodes.map((n) => n.id));
  const second = Math.floor(now / 1000);
  const links = useMemo(() => observedLinks(mesh, second), [mesh, second]);
  const rows = links.filter(
    (r) => !filter || r.from === filter || r.to === filter || r.next === filter,
  );
  const events = (mesh.route_changes || []).filter(
    (r) => !filter || [r.from, r.to, r.before, r.after].includes(filter),
  );
  function hop(name: string) {
    const n = mesh.enrolled?.[name];
    const id = relayNodeId(name, n?.rw_node);
    const label = (
      <>
        {name}
        {!changes && n?.overlay && <small>{n.overlay}</small>}
      </>
    );
    return id != null && visible.has(id) ? (
      <button className={s.hop} onClick={() => focus("n" + id)}>
        {label}
      </button>
    ) : (
      <span className={s.hop}>{label}</span>
    );
  }
  return (
    <>
      <div className={s.line}>
        <select
          value={filter}
          onChange={(e) => {
            setScope(e.target.value);
            setLimit(50);
          }}
          aria-label={t("pages.trafficHistory.node")}
        >
          <option value="">{t("pages.trafficHistory.allNodes")}</option>
          {names.map((n) => (
            <option key={n}>{n}</option>
          ))}
        </select>
        <small>
          {t(
            changes
              ? "pages.networkMap.changeHint"
              : "pages.networkMap.linkHint",
          )}
        </small>
      </div>
      <div className={s.scroll}>
        {changes
          ? events.map((e, i) => (
              <div className={s.row} key={i}>
                <small>{stamp(e.at, i18n.language)}</small>
                <div className={s.line}>
                  {hop(e.from)} <ArrowRight size={14} /> {hop(e.to)}
                </div>
                <div className={s.line}>
                  <span className={s.old}>
                    {e.before || t("pages.networkMap.direct")}
                  </span>
                  <ArrowRight size={14} />
                  <strong className={s.down}>
                    {e.after || t("pages.networkMap.direct")}
                  </strong>
                </div>
              </div>
            ))
          : rows.slice(0, limit).map(({ from, to, next, measurement: m }) => (
              <div
                className={s.row}
                key={from + ":" + to}
                data-level={!m.ok ? 2 : m.loss ? 1 : 0}
              >
                <div className={s.line}>
                  {hop(from)} <ArrowRight size={14} /> {hop(to)}
                </div>
                <span>
                  RTT {m.rtt && m.rtt > 0 ? m.rtt.toFixed(1) + " ms" : "—"}
                </span>
                <span className={s.signal}>
                  {t("pages.networkMap.loss")}{" "}
                  {m.loss == null ? "—" : (100 * m.loss).toFixed(1) + "%"}{" "}
                  {!m.ok && "×"}
                </span>
                <span>
                  {next == null
                    ? "—"
                    : next === to
                      ? t("pages.networkMap.direct")
                      : t("pages.networkMap.via", { name: next })}
                </span>
              </div>
            ))}
        {!changes && rows.length > limit && (
          <button className={s.hop} onClick={() => setLimit((n) => n + 50)}>
            {t("pages.networkMap.moreLinks", { count: rows.length - limit })}
          </button>
        )}
        {(changes ? !events.length : !rows.length) && (
          <small>{t("pages.networkMap.missing")}</small>
        )}
      </div>
    </>
  );
}

type Readings = { snapshot: Snapshot; trends: LinkTrends };
function record(snapshot: Snapshot, prev?: Readings): Readings {
  return {
    snapshot,
    trends: updateTrends(prev?.trends || new Map(), snapshot),
  };
}

function Capacity({
  rows,
  focus,
  at,
  diskError,
}: {
  rows: ReturnType<typeof capacities>;
  focus: Focus;
  at?: number;
  diskError: boolean;
}) {
  const { t, i18n } = useTranslation();
  const duration = (sec: number) =>
    sec >= 86400
      ? t("pages.trafficHistory.days", { count: Math.ceil(sec / 86400) })
      : sec >= 3600
        ? t("pages.trafficHistory.hours", { count: Math.ceil(sec / 3600) })
        : t("pages.trafficHistory.minutes", { count: Math.ceil(sec / 60) });
  return (
    <>
      <small>
        {at && stamp(at, i18n.language) + " · "}
        {t("pages.networkMap.thresholds")}
      </small>
      <div className={s.scroll}>
        {rows.map((r) => (
          <div key={r.id} className={s.resources}>
            <button className={s.hop} onClick={() => focus("n" + r.id)}>
              {r.name}
            </button>
            {(["traffic", "link", "disk"] as const).map((key) => {
              const { pct, level, seconds } = r[key];
              return (
                <div className={s.resource} key={key} data-level={level}>
                  <div className={s.axis}>
                    <span>{t("pages.networkMap." + key)}</span>
                    <strong className={s.signal}>
                      {level === 2 ? "!! " : level === 1 ? "! " : ""}
                      {pct == null ? "—" : pct.toFixed(1) + "%"}
                    </strong>
                  </div>
                  <div className={s.track}>
                    <div style={{ width: Math.min(100, pct || 0) + "%" }} />
                  </div>
                  <small>
                    {key === "traffic" && r.limit > 0 && sizeFormat(r.limit)}
                    {key === "traffic" &&
                      !!r.reset &&
                      " · " + t("pages.networkMap.resetDay", { day: r.reset })}
                    {key === "link" &&
                      r.bandwidth > 0 &&
                      r.bandwidth + " " + t("pages.networkMap.unit")}
                    {seconds != null &&
                      " " +
                        t("pages.networkMap.eta", { time: duration(seconds) })}
                  </small>
                </div>
              );
            })}
          </div>
        ))}
        {!rows.length && <small>{t("pages.networkMap.missing")}</small>}
      </div>
      <small>{t("pages.networkMap.forecast")}</small>
      {diskError && <small>{t("pages.networkMap.partial")}</small>}
    </>
  );
}

export function MapInsights({
  data,
  selected,
  now,
  focus,
  ...controls
}: Control & {
  data: Sources;
  selected?: Vertex;
  now: number;
  focus: Focus;
}) {
  const { t } = useTranslation();
  const { can } = useRbac();
  const node = can("nodes:read")
    ? data.nodes.find((n) => "n" + n.id === selected?.id)
    : undefined;
  const poolParts = /^b(\d+)-(\d+)$/.exec(selected?.id || "");
  const pool =
    poolParts &&
    can("balancers:read") &&
    data.pools.find((p) => p.id === Number(poolParts[1]));
  const mesh =
    can("mesh:read") && !!Object.keys(data.mesh.enrolled || {}).length;
  const capacity =
    can("nodes:read") && can("dashboard:read") && !!data.nodes.length;
  const readings = useReport(
    capacity ? "api/server/dashboardMetrics" : "",
    controls,
    record,
  );
  const disk = useReport<Disks>(
    capacity ? "api/server/diskHistory/60" : "",
    controls,
    identity,
  );
  const rows = useMemo(
    () =>
      readings?.value
        ? capacities(
            data.nodes,
            readings.value.snapshot,
            readings.value.trends,
            disk?.value,
          )
        : [],
    [data.nodes, readings, disk],
  );
  const alerts = rows.filter((r) => r.level > 0).length;
  const tabs = [
    {
      key: "traffic",
      enabled: !!node && can("nodes:read"),
      icon: ChartColumn,
      count: 0,
    },
    { key: "links", enabled: mesh, icon: Waypoints, count: 0 },
    {
      key: "changes",
      enabled: mesh,
      icon: HistoryIcon,
      count: data.mesh.route_changes?.length || 0,
    },
    { key: "capacity", enabled: capacity, icon: Gauge, count: alerts },
  ].filter((x) => x.enabled);
  const [chosen, select] = useState("");
  const active = tabs.find((x) => x.key === chosen)?.key ?? tabs[0]?.key;
  if (!active && !pool && !node) return null;
  return (
    <section className={s.insights}>
      <Addresses
        node={node}
        pool={pool || undefined}
        poolId={Number(poolParts?.[2])}
      />
      {active && (
        <div className={s.tabs}>
          {tabs.map(({ key, icon: Icon, count }) => (
            <button
              key={key}
              aria-pressed={key === active}
              onClick={() => select(key)}
            >
              <Icon size={15} />
              {t("pages.networkMap." + key)}
              {count > 0 && (
                <strong
                  data-level={key === "capacity" ? rows[0].level : 0}
                  className={s.chip}
                >
                  {count}
                </strong>
              )}
            </button>
          ))}
        </div>
      )}
      {active === "traffic" && node && (
        <Traffic id={node.id} name={node.name} {...controls} />
      )}
      {(active === "links" || active === "changes") && (
        <Mesh
          data={data}
          now={now}
          changes={active === "changes"}
          focus={focus}
        />
      )}
      {active === "capacity" &&
        (readings?.value ? (
          <Capacity
            rows={rows}
            focus={focus}
            at={readings.value.snapshot.at}
            diskError={!!disk && !disk.value}
          />
        ) : (
          <small>
            {t(
              readings
                ? "pages.networkMap.partial"
                : "pages.networkMap.waiting",
            )}
          </small>
        ))}
    </section>
  );
}
