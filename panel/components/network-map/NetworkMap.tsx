"use client";
import {
  useState,
  useEffect,
  useRef,
  useMemo,
  type CSSProperties,
} from "react";
import { useTranslation } from "react-i18next";
import {
  ArrowRightToLine,
  Globe,
  Earth,
  Minus,
  Pause,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Route,
  Server,
  Split,
  Users,
  Waypoints,
} from "lucide-react";
import { PageScaffold, PageHeader, Surface } from "@/components/panel";
import { useRbac } from "@/lib/rbac";
import { edgeRate, graph, route, TTL, type Point } from "./model";
import { tree, wire, type XY } from "./tree";
import { useNetwork } from "./useNetwork";
import { MapInsights } from "./MapInsights";
import s from "./map.module.css";

const icons = {
  clients: Users,
  hosts: Globe,
  inbounds: ArrowRightToLine,
  pools: Split,
  relay: Waypoints,
  nodes: Server,
  outbounds: Earth,
  egress: Earth,
};
const titles = [
  "clients",
  "inbounds",
  "hosts",
  "pools",
  "nodes",
  "outbounds",
  "egress",
];
function fmt(v: number) {
  return v === 0
    ? "0"
    : v < 0.01
      ? "<0.01"
      : v.toFixed(v >= 100 ? 0 : v >= 10 ? 1 : 2);
}
function Speed({ point }: { point?: Point }) {
  return point ? (
    <span className={s.speed}>
      <span>↓ {fmt(point.down)}</span>
      <span>↑ {fmt(point.up)}</span>
    </span>
  ) : null;
}
function Trend({ samples, now }: { samples: Point[]; now: number }) {
  const max = Math.max(0.001, ...samples.flatMap((p) => [p.down, p.up]));
  return (
    <svg
      viewBox="0 0 360 70"
      preserveAspectRatio="none"
      className={s.plot}
      aria-hidden
    >
      {[8, 34, 64].map((y) => (
        <path
          key={y}
          d={"M0 " + y + "H360"}
          stroke="var(--border)"
          strokeDasharray="2 4"
        />
      ))}
      {(["down", "up"] as const).map((dir) => {
        const points = samples.map((p) => [
          356 - ((now - p.time) * 352) / 60000,
          64 - (p[dir] * 55) / max,
        ]);
        const color = dir === "down" ? "var(--map-down)" : "var(--map-up)";
        const last = points.at(-1);
        return (
          <g key={dir}>
            <polyline
              fill="none"
              stroke={color}
              strokeWidth="2"
              vectorEffect="non-scaling-stroke"
              points={points.map((p) => p.join(",")).join(" ")}
            />
            {last && <circle cx={last[0]} cy={last[1]} r="3" fill={color} />}
          </g>
        );
      })}
    </svg>
  );
}
function Wire({
  path,
  point,
  paused,
}: {
  path: string;
  point?: Point;
  paused: boolean;
}) {
  return (
    <>
      {(["up", "down"] as const).map((dir) => {
        const rate = point?.[dir] ?? 0;
        if (rate <= 0) return null;
        const power = Math.min(1, Math.log10(1 + rate) / 3);
        const color = dir === "up" ? "var(--map-up)" : "var(--map-down)";
        return (
          <g
            key={dir}
            transform={dir === "up" ? "translate(0 3)" : "translate(0 -3)"}
            stroke={color}
            fill="none"
            strokeLinecap="round"
          >
            <path d={path} opacity=".42" strokeWidth={1 + power * 3} />
            <path
              d={path}
              className={s.particles}
              strokeWidth={3 + power * 3}
              strokeDasharray="1 47"
              style={{
                animationDuration: 1.6 - power * 1.25 + "s",
                animationDirection: dir === "down" ? "reverse" : "normal",
                animationPlayState: paused ? "paused" : "running",
              }}
            />
          </g>
        );
      })}
    </>
  );
}

export function NetworkMap() {
  const { me } = useRbac();
  // Reset even a paused view when the administrator changes this role.
  return (
    <MapView
      key={JSON.stringify([me?.userId, me?.super, me?.orgId, me?.permissions])}
    />
  );
}
function MapView() {
  const { t } = useTranslation();
  const txt = (k: string) => t("pages.networkMap." + k);
  const { can } = useRbac();
  const [chosen, select] = useState(""),
    [branch, setBranch] = useState<string[]>([]),
    [paused, pause] = useState(false),
    [clients, setClients] = useState(false),
    [email, setEmail] = useState(""),
    [refresh, reload] = useState(0);
  const [zoom, setZoom] = useState(1),
    [positions, move] = useState<Record<string, XY>>({});
  const drag = useRef<{
    id: string;
    start: XY;
    origin: XY;
    moved: boolean;
  } | null>(null);
  const { data, now, series, isConnected, partial } = useNetwork(
    paused,
    email,
    clients,
    refresh,
  );
  const raw = useMemo(
    () => graph(data, clients, email, (k) => t("pages.networkMap." + k)),
    [data, clients, email, t],
  );
  const {
    nodes,
    edges,
    rows: groups,
  } = useMemo(
    () => tree(raw, branch, (k) => t("pages.networkMap." + k)),
    [raw, branch, t],
  );
  const selected =
    nodes.find((n) => n.id === chosen) ??
    nodes.find((n) => n.kind === "nodes") ??
    nodes[0];
  const [hover, setHover] = useState("");
  const active =
    hover && nodes.some((n) => n.id === hover)
      ? route(
          edges.map((e) => ({ ...e, disabled: false })),
          hover,
        )
      : null;
  const viewport = useRef<HTMLDivElement>(null);
  const [available, resize] = useState(0);
  const populated = nodes.length > 0;
  useEffect(() => {
    const el = viewport.current;
    if (!el) return;
    const observer = new ResizeObserver(() => resize(el.clientWidth));
    observer.observe(el);
    return () => observer.disconnect();
  }, [populated]);
  const height = Math.max(340, ...groups.map((g) => g.length * 72 + 54));
  const width = Math.max(370, groups.length * 192, available);
  const card = Math.min(196, Math.floor(width / groups.length) - 44);
  const coords = new Map<string, XY>();
  // Keep each sparse layer close to its parents, reserving room below
  // for the remaining siblings even if many share a single parent.
  const parents = new Map<string, string[]>();
  for (const e of edges) {
    if (!parents.has(e.to)) parents.set(e.to, []);
    parents.get(e.to)!.push(e.from);
  }
  groups.forEach((g, i) => {
    let floor = 78;
    g.forEach((n, j) => {
      const ys = (parents.get(n.id) ?? []).map((id) => coords.get(id)!.y);
      const ideal =
        i > 1 && ys.length
          ? ys.reduce((a, b) => a + b, 0) / ys.length
          : 42 + ((j + 0.5) * (height - 54)) / g.length;
      const y = Math.min(
        height - 48 - 72 * (g.length - j - 1),
        Math.max(floor, ideal),
      );
      floor = y + 72;
      coords.set(n.id, { x: ((i + 0.5) * width) / groups.length, y });
    });
  });
  for (const [id, p] of Object.entries(positions))
    if (coords.has(id))
      coords.set(id, {
        x: Math.max(card / 2 + 5, Math.min(width - card / 2 - 5, p.x)),
        y: Math.min(height - 34, p.y),
      });
  const columns = groups.map((g) => g.map((n) => coords.get(n.id)!));
  const current = (id?: string) => {
    const p = id ? series.get(id)?.at(-1) : undefined;
    return p && now - p.time < (p.ttl ?? TTL) ? p : undefined;
  };
  const aggregate = new Map<string, Point>();
  for (const n of nodes) {
    if (!n.members) continue;
    const points = n.members.flatMap((v) =>
      !v.disabled && current(v.metric) ? [current(v.metric)!] : [],
    );
    if (points.length)
      aggregate.set(
        n.id,
        points.reduce((a, b) => ({
          up: a.up + b.up,
          down: a.down + b.down,
          time: Math.min(a.time, b.time),
        })),
      );
  }
  const samples = (series.get(selected?.metric ?? "") ?? []).filter(
    (p) => now - p.time <= 60000,
  );
  const total = current(clients ? "clients" : "ingress");
  const fresh = aggregate.size > 0 || nodes.some((n) => !!current(n.metric));
  function show(ids: string[]) {
    setHover("");
    setBranch(ids);
    select(ids[0] ?? "");
    reset();
  }
  function reset() {
    viewport.current?.scrollTo(0, 0);
    move({});
    setZoom(1);
  }
  return (
    <PageScaffold compact>
      <div className={s.header}>
        <PageHeader title={t("menu.networkMap")} icon={Waypoints} />
        <div className={s.controls}>
          {can(["nodes:read", "clients:read"]) && (
            <>
              <button
                aria-pressed={!clients}
                onClick={() => {
                  setClients(false);
                  setEmail("");
                  pause(false);
                  show([]);
                }}
              >
                {txt("topology")}
              </button>
              <button
                aria-pressed={clients}
                onClick={() => {
                  setClients(true);
                  pause(false);
                  show([]);
                }}
              >
                {txt("clients")}
              </button>
              {clients && (
                <select
                  aria-label={txt("client")}
                  value={email}
                  onChange={(e) => {
                    setEmail(e.target.value);
                    pause(false);
                    select("clients");
                  }}
                >
                  <option value="">{txt("all")}</option>
                  {data.matrix.rows?.map((r) => (
                    <option key={r.email} value={r.email}>
                      {r.email}
                    </option>
                  ))}
                </select>
              )}
            </>
          )}
          <button
            aria-label={txt("refresh")}
            title={txt("refresh")}
            onClick={() => {
              pause(false);
              reload((v) => v + 1);
            }}
          >
            <RefreshCw size={16} />
          </button>
        </div>
      </div>
      <Surface padding="none" className={s.map}>
        <div className={s.tools}>
          <div className={s.controls}>
            <span className={s.status} data-live={!paused && fresh}>
              {paused
                ? txt("pause")
                : !now
                  ? txt("waiting")
                  : !fresh
                    ? txt("stale")
                    : isConnected
                      ? "Live"
                      : txt("polling")}
            </span>
            <Speed point={total} />
            <small>{txt("unit")}</small>
          </div>
          <div className={s.controls}>
            {!clients && (
              <select
                aria-label={txt("route")}
                value={branch.length > 1 ? "group" : (branch[0] ?? "")}
                onChange={(e) => show(e.target.value ? [e.target.value] : [])}
              >
                <option value="">{txt("overview")}</option>
                {branch.length > 1 && (
                  <option disabled value="group">
                    {txt("route")} · {branch.length}
                  </option>
                )}
                {titles.map((kind, col) => {
                  const items = raw.nodes.filter((n) => n.col === col);
                  return items.length ? (
                    <optgroup key={kind} label={txt(kind)}>
                      {items.map((n) => (
                        <option key={n.id} value={n.id}>
                          {n.name} · {n.desc}
                        </option>
                      ))}
                    </optgroup>
                  ) : null;
                })}
              </select>
            )}
            <button
              onClick={() => show(branch.length ? [] : [selected.id])}
              disabled={!branch.length && !selected}
              aria-pressed={!!branch.length}
            >
              <Route size={16} />
              {txt(branch.length ? "overview" : "route")}
            </button>
            <button onClick={() => pause(!paused)}>
              {paused ? <Play size={15} /> : <Pause size={15} />}
              {txt(paused ? "resume" : "pause")}
            </button>
            <button
              aria-label={txt("minus")}
              disabled={zoom <= 0.6}
              onClick={() => setZoom(Math.max(0.6, zoom - 0.2))}
            >
              <Minus size={16} />
            </button>
            <button
              aria-label={txt("plus")}
              disabled={zoom >= 1.8}
              onClick={() => setZoom(Math.min(1.8, zoom + 0.2))}
            >
              <Plus size={16} />
            </button>
            <button
              title={txt("reset")}
              aria-label={txt("reset")}
              onClick={reset}
            >
              <RotateCcw size={16} />
            </button>
          </div>
        </div>
        {partial && (
          <p role="status" className="px-4 pb-2 text-sm text-amber-500">
            {txt("partial")}
          </p>
        )}
        {!nodes.length ? (
          <p className="p-12 text-center">{txt(now ? "empty" : "waiting")}</p>
        ) : (
          <div ref={viewport} className={s.viewport}>
            <div
              style={{
                width: width * zoom,
                height: height * zoom,
                margin: "auto",
                overflow: "hidden",
              }}
            >
              <div
                className={s.field}
                style={{ width, height, transform: "scale(" + zoom + ")" }}
              >
                {groups.map((g, i) => (
                  <div
                    className={s.heading}
                    key={g[0].col}
                    style={{ left: ((i + 0.5) * width) / groups.length }}
                  >
                    {txt(titles[g[0].col])}
                    {g[0].kind !== "clients" &&
                      g[0].kind !== "egress" &&
                      " · " +
                        g.reduce(
                          (count, n) => count + (n.members?.length ?? 1),
                          0,
                        )}
                  </div>
                ))}
                <svg width={width} height={height} aria-hidden>
                  {edges.map((e) => {
                    const a = coords.get(e.from)!,
                      b = coords.get(e.to)!;
                    const d = wire(a, b, columns, card, height);
                    const point = edgeRate(e, current);
                    return (
                      <g
                        key={e.from + ":" + e.to}
                        opacity={
                          active && (!active.has(e.from) || !active.has(e.to))
                            ? 0.1
                            : e.disabled
                              ? 0.26
                              : 1
                        }
                      >
                        <path
                          d={d}
                          stroke="var(--fg-muted)"
                          opacity=".42"
                          strokeWidth="1.25"
                          fill="none"
                          strokeDasharray={point ? undefined : "4 5"}
                        />
                        <Wire path={d} point={point} paused={paused} />
                      </g>
                    );
                  })}
                </svg>
                {nodes.map((n) => {
                  const xy = coords.get(n.id)!,
                    Icon = icons[n.kind];
                  return (
                    <button
                      key={n.id}
                      className={s.vertex}
                      title={
                        n.members
                          ? txt("expand") +
                            " · " +
                            n.members.map((m) => m.name).join(", ")
                          : n.name + " · " + n.desc
                      }
                      aria-current={selected === n}
                      onMouseEnter={() => setHover(n.id)}
                      onMouseLeave={() => setHover("")}
                      onFocus={() => setHover(n.id)}
                      onBlur={() => setHover("")}
                      style={
                        {
                          left: xy.x,
                          top: xy.y,
                          width: card,
                          opacity:
                            active && !active.has(n.id)
                              ? 0.32
                              : n.disabled
                                ? 0.65
                                : 1,
                          "--tone": n.disabled
                            ? "var(--fg-muted)"
                            : n.kind === "pools" ||
                                n.kind === "relay" ||
                                n.kind === "outbounds"
                              ? "var(--map-up)"
                              : "var(--map-down)",
                        } as CSSProperties
                      }
                      onClick={(e) => {
                        if (e.detail && drag.current?.moved) return;
                        if (n.members) show(n.members.map((m) => m.id));
                        else if (branch.length > 1) show([n.id]);
                        else select(n.id);
                      }}
                      onPointerDown={(e) => {
                        if (e.button !== 0) return;
                        e.currentTarget.setPointerCapture(e.pointerId);
                        drag.current = {
                          id: n.id,
                          start: { x: e.clientX, y: e.clientY },
                          origin: xy,
                          moved: false,
                        };
                      }}
                      onPointerMove={(e) => {
                        const d = drag.current;
                        if (
                          !d ||
                          d.id !== n.id ||
                          !e.currentTarget.hasPointerCapture(e.pointerId)
                        )
                          return;
                        const x = e.clientX - d.start.x,
                          y = e.clientY - d.start.y;
                        if (Math.abs(x) + Math.abs(y) < 5) return;
                        d.moved = true;
                        move((v) => ({
                          ...v,
                          [n.id]: {
                            x: Math.min(
                              width - card / 2 - 5,
                              Math.max(card / 2 + 5, d.origin.x + x / zoom),
                            ),
                            y: Math.min(
                              height - 34,
                              Math.max(68, d.origin.y + y / zoom),
                            ),
                          },
                        }));
                      }}
                    >
                      <span className={s.glyph}>
                        <Icon size={17} />
                      </span>
                      <strong>
                        {n.name}
                        {n.members ? " ›" : ""}
                      </strong>
                      {n.disabled ? (
                        <small>{txt("disabled")}</small>
                      ) : current(n.metric) || aggregate.get(n.id) ? (
                        <Speed
                          point={current(n.metric) ?? aggregate.get(n.id)}
                        />
                      ) : (
                        <small>{n.desc}</small>
                      )}
                    </button>
                  );
                })}
              </div>
            </div>
          </div>
        )}
        <div className={s.legend}>
          <span>↓ {txt("down")}</span>
          <span>↑ {txt("up")}</span>
          <span>┄ {txt("binding")}</span>
        </div>
        {selected && (
          <div className={s.footer}>
            <div>
              <small>
                {selected.kind === "relay" ? "Mesh" : txt(selected.kind)}
              </small>
              <b>{selected.name}</b>
              <small>{selected.desc}</small>
            </div>
            {samples.length > 0 && (
              <div className={s.history}>
                <Trend samples={samples} now={now} />
                <div>
                  <small>{txt("minute")}</small>
                  <small>{txt("now")}</small>
                </div>
              </div>
            )}
            <div>
              {current(selected.metric) && !selected.disabled ? (
                <>
                  <Speed point={current(selected.metric)} />
                  <small>{txt("unit")}</small>
                </>
              ) : (
                <small>
                  {txt(
                    selected.disabled
                      ? "disabled"
                      : selected.metric
                        ? "waiting"
                        : "missing",
                  )}
                </small>
              )}
            </div>
          </div>
        )}
        {data.multi && !clients && (
          <MapInsights
            data={data}
            selected={selected}
            now={now}
            paused={paused}
            refresh={refresh}
            focus={(id) => show([id])}
          />
        )}
      </Surface>
    </PageScaffold>
  );
}
