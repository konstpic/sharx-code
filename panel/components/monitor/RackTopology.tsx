"use client";

import { ChevronLeft, ChevronRight, Expand, Minimize2 } from "lucide-react";
import { useId, useMemo, useState } from "react";
import type { BalancerRow } from "@/lib/dashboardMetricsNodes";
import type { Sources } from "../network-map/model";
import {
  type MonitorNode,
  nodeState,
  warningMetric,
  display,
  fresh,
  valid,
} from "./model";
import { useMonitorAppearance } from "./MonitorTile";
import { useTileBox } from "../dashboard/useTileBox";
import { engineState, rackLayout, rackPages } from "./rackModel";
import css from "./rack.module.css";

type Common = { ru: boolean; paused: boolean };
type Props = Common & {
  nodes: MonitorNode[];
  pools: Sources["pools"];
  balancers: BalancerRow[];
  expanded?: boolean;
  onNode: (id: number) => void;
  onExpand?: () => void;
};

type State =
  | ReturnType<typeof nodeState>
  | ReturnType<typeof engineState>
  | "running"
  | "stopped";
function statusText(state: State, ru: boolean) {
  switch (state) {
    case "online":
      return ru ? "В сети" : "Online";
    case "offline":
      return ru ? "Нет связи" : "Offline";
    case "disabled":
      return ru ? "Отключено" : "Disabled";
    case "warning":
      return ru ? "Нагрузка" : "High load";
    case "error":
      return ru ? "Ошибка" : "Error";
    case "running":
      return ru ? "Работает" : "Running";
    case "stopped":
      return ru ? "Остановлен" : "Stopped";
    case "drift":
      return ru ? "Не синхронизирован" : "Out of sync";
    default:
      return ru ? "Нет данных" : "Unknown";
  }
}
function color(state: State) {
  switch (state) {
    case "online":
    case "running":
      return "var(--mon-green)";
    case "warning":
    case "drift":
      return "var(--mon-amber)";
    case "error":
    case "offline":
      return "var(--mon-bad)";
    default:
      return "var(--mon-muted)";
  }
}
function available(state: State) {
  return state === "online" || state === "warning";
}

function Definitions({ id }: { id: string }) {
  return (
    <>
      <defs>
        <linearGradient id={id + "-top"} x2="1" y2="1">
          <stop stopColor="var(--face-light)" />
          <stop offset=".5" stopColor="var(--face)" />
          <stop offset="1" stopColor="var(--face-dim)" />
        </linearGradient>
        <linearGradient id={id + "-edge"}>
          <stop stopColor="var(--face)" />
          <stop offset="1" stopColor="var(--mon-card)" />
        </linearGradient>
        <linearGradient id={id + "-led"}>
          <stop stopColor="var(--mon-fire)" />
          <stop offset="1" stopColor="var(--mon-amber)" />
        </linearGradient>
        <radialGradient id={id + "-glow"}>
          <stop stopColor="var(--mon-fire)" stopOpacity=".37" />
          <stop offset="1" stopColor="var(--mon-fire)" stopOpacity="0" />
        </radialGradient>
        <filter id={id + "-blur"} x="-65%" y="-150%" width="230%" height="400%">
          <feGaussianBlur stdDeviation="3" />
        </filter>
        <pattern
          id={id + "-grid"}
          width="70"
          height="34"
          patternUnits="userSpaceOnUse"
        >
          <path
            d="M0 0 70 34 M70 0 0 34"
            stroke="var(--mon-muted)"
            strokeOpacity=".15"
            strokeWidth=".7"
          />
          <circle
            cx="35"
            cy="17"
            r=".95"
            fill="var(--mon-muted)"
            opacity=".28"
          />
        </pattern>
        <g id={id + "-blade"} strokeWidth=".7">
          <path
            d="M-42 0 0 18 42 0v12L0 31l-42-19Z"
            fill="var(--shadow)"
            stroke="var(--shadow)"
            strokeWidth="2"
          />
          <path
            d="M-42 0 0 18v12L-42 11Z"
            fill={`url(#${id}-edge)`}
            stroke="var(--face-light)"
          />
          <path
            d="M0 18 42 0v11L0 30Z"
            fill="var(--mon-card)"
            stroke="var(--face-light)"
          />
          <path
            d="M-42 0 0-18 42 0 0 18Z"
            fill={`url(#${id}-top)`}
            stroke="var(--mon-muted)"
            strokeWidth=".8"
          />
          <path d="M-38 4.8-4 19.5v5L-38 10Z" fill="var(--shadow)" />
          {Array.from({ length: 11 }, (_, i) => (
            <path
              key={i}
              d={`M${-35 + i * 2.7} ${7 + i * 1.17}v2.65`}
              stroke="var(--face-light)"
              strokeWidth="1.15"
            />
          ))}
          <path d="M5 20.5 38 6" stroke="var(--shadow)" strokeWidth="4" />
          <path
            d="M6 20 30 9.5"
            stroke="var(--mon-fire)"
            strokeWidth="4"
            filter={`url(#${id}-blur)`}
          />
          <path d="M6 20 30 9.5" stroke={`url(#${id}-led)`} strokeWidth="2" />
          <circle cx="36" cy="7" r="1.4" fill="var(--mon-amber)" />
        </g>
      </defs>
      <rect width="100%" height="100%" fill={`url(#${id}-grid)`} />
    </>
  );
}

type RackProps = {
  id: string;
  x: number;
  y: number;
  scale: number;
  hub?: boolean;
  label: string;
  title: string;
  state: State;
  onClick?: () => void;
};
function Rack({
  id,
  x,
  y,
  scale,
  hub,
  label,
  title,
  state,
  onClick,
}: RackProps) {
  const count = hub ? 3 : 2;
  const lit = available(state);
  const chars = Array.from(label);
  const text =
    chars.length > 16
      ? chars.slice(0, 10).join("") + "…" + chars.slice(-4).join("")
      : label;
  const width = Math.min(
    140,
    Math.max(hub ? 84 : 78, 28 + Math.min(chars.length, 12) * 9),
  );
  const tagY = scale * (count * 13 + 17) + 16;
  return (
    <g
      transform={`translate(${x} ${y})`}
      role={onClick ? "button" : "img"}
      aria-label={title}
      tabIndex={onClick ? 0 : undefined}
      className={onClick ? css.target : undefined}
      onClick={onClick}
      onKeyDown={
        onClick
          ? (e) => {
              if (e.key === "Enter" || e.key === " ") {
                e.preventDefault();
                onClick();
              }
            }
          : undefined
      }
    >
      <title>{title}</title>
      <rect
        x={-width / 2}
        y={-21 * scale}
        width={width}
        height={tagY + 21 * scale + 12}
        fill="transparent"
      />
      {lit && (
        <ellipse
          cy={scale * count * 13}
          rx={87 * scale}
          ry={51 * scale}
          fill={`url(#${id}-glow)`}
          pointerEvents="none"
        />
      )}
      <g transform={`scale(${scale})`} opacity={lit ? 1 : 0.55}>
        <g className={css.lift}>
          <ellipse
            cy={count * 13 + 1}
            rx="46"
            ry="17"
            fill="var(--shadow)"
            opacity=".76"
            filter={`url(#${id}-blur)`}
          />
          {Array.from({ length: count }, (_, i) => (
            <use key={i} href={"#" + id + "-blade"} y={(count - 1 - i) * 13} />
          ))}
          <path
            d="M-12 0 0-5.5 12 0 0 5.5Z"
            fill="none"
            stroke={hub ? "var(--mon-amber)" : "var(--mon-muted)"}
            strokeWidth="1.5"
          />
          <path
            d="M-7 0 0-3.1 7 0 0 3.1Z"
            fill={hub ? "var(--mon-fire)" : "var(--mon-muted)"}
          />
        </g>
      </g>
      <g transform={`translate(0 ${tagY})`}>
        <rect
          className={css.plate}
          rx="6"
          x={-width / 2}
          y="-11"
          width={width}
          height="22"
        />
        <circle cx={-width / 2 + 11} cy="0" r="3.3" fill={color(state)} />
        <text
          className={css.label}
          textAnchor="middle"
          x="6"
          y="4.3"
          lengthAdjust="spacingAndGlyphs"
          textLength={chars.length > 9 ? width - 28 : undefined}
        >
          {text}
        </text>
      </g>
    </g>
  );
}

// Wires denote configured membership. A moving highlight indicates an enabled
// route with responsive endpoints, never a per-member traffic measurement.
function Wire({
  id,
  path,
  active,
  moving,
}: {
  id: string;
  path: string;
  active: boolean;
  moving: boolean;
}) {
  if (!active)
    return (
      <path
        d={path}
        fill="none"
        stroke="var(--mon-muted)"
        strokeWidth="1.3"
        strokeDasharray="4 5"
      />
    );
  return (
    <g
      fill="none"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={path} stroke="var(--shadow)" strokeWidth="5" />
      <path
        d={path}
        stroke="var(--mon-fire)"
        strokeWidth="4"
        strokeOpacity=".45"
        filter={`url(#${id}-blur)`}
      />
      <path d={path} stroke="var(--mon-fire)" strokeWidth="1.6" />
      {moving && (
        <path
          d={path}
          stroke="var(--mon-amber)"
          strokeWidth="2.8"
          pathLength="100"
          strokeDasharray="7 93"
          className={css.pulse}
        />
      )}
    </g>
  );
}

function nodeName(node: MonitorNode) {
  return node.name?.trim() || "#" + node.id;
}
function describe(node: MonitorNode, ru: boolean) {
  const state = nodeState(node);
  const heading = nodeName(node) + " · " + statusText(state, ru);
  if (!available(state)) return heading;
  return [
    heading,
    warningMetric(node),
    ...[
      ["CPU", node.cpu],
      ["RAM", node.mem],
    ].map(([key, v]) => (valid(v) ? key + " " + Math.round(v) + "%" : null)),
  ]
    .filter(Boolean)
    .join(" · ");
}

export function RackTopology({
  nodes,
  pools,
  balancers,
  paused,
  ru,
  onNode,
  onExpand,
  expanded,
}: Props) {
  const id = useId();
  const appearance = useMonitorAppearance();
  const { hideTitle } = useTileBox();
  const pages = useMemo(() => rackPages(nodes, pools), [nodes, pools]);
  const [selected, setSelected] = useState(0);
  const index = Math.max(0, Math.min(selected, pages.length - 1));
  const page = pages[index];
  const hub = page?.hub;
  const bal = hub && balancers.find((b) => b.id === hub.id);
  const status = hub?.enable === false ? "disabled" : engineState(bal);
  const centerName = hub?.name?.trim() || bal?.name?.trim() || "LB #" + hub?.id;
  const points = rackLayout(page?.members.length ?? 0, Boolean(hub));
  const online = nodes.filter(fresh).length;
  const expandLabel = expanded
    ? ru
      ? "Свернуть"
      : "Collapse"
    : ru
      ? "Развернуть"
      : "Expand";
  const paginated = pages.length > 1;
  return (
    <section className={`${css.card} ${expanded ? css.expanded : ""}`}>
      <div className={css.head}>
        <h2 hidden={expanded || hideTitle || appearance?.showTitle === false}>
          {appearance?.title || (ru ? "Топология сети" : "Network topology")}
        </h2>
        <span
          className={css.summary}
          title={ru ? "Ноды в сети" : "Nodes online"}
        >
          <i
            style={{ color: online ? "var(--mon-green)" : "var(--mon-muted)" }}
          />
          {online} {ru ? "из" : "of"} {nodes.length}
        </span>
        {onExpand && (
          <button
            className={css.icon}
            type="button"
            onClick={onExpand}
            title={expandLabel}
            aria-label={expandLabel}
          >
            {expanded ? <Minimize2 size={16} /> : <Expand size={16} />}
          </button>
        )}
      </div>
      {!page ? (
        <p className={css.empty}>
          {ru ? "Нет доступных нод" : "No available nodes"}
        </p>
      ) : (
        <svg
          role="group"
          aria-label={ru ? "Выберите ноду" : "Select a node"}
          className={css.mesh}
          viewBox="0 0 510 309"
        >
          <Definitions id={id} />
          {hub &&
            points.map(([x, y], i) => {
              const { node, enabled, down } = page.members[i];
              return (
                <Wire
                  key={node.id}
                  id={id}
                  path={`M255 161 L${x} ${y + 24}`}
                  active={
                    enabled && !down && status === "online" && fresh(node)
                  }
                  moving={!paused}
                />
              );
            })}
          {points.map(([x, y], i) => {
            const { node, enabled, down } = page.members[i];
            const disabled =
              hub && !enabled
                ? ru
                  ? " · Связь отключена"
                  : " · Link disabled"
                : down && status === "online"
                  ? ru
                    ? " · Связь недоступна"
                    : " · Link down"
                  : "";
            return (
              <Rack
                key={node.id}
                id={id}
                x={x}
                y={y}
                scale={page.members.length === 1 && !hub ? 1.65 : 0.8}
                state={nodeState(node)}
                label={nodeName(node)}
                title={describe(node, ru) + disabled}
                onClick={() => onNode(node.id)}
              />
            );
          })}
          {hub && (
            <Rack
              id={id}
              x={255}
              y={131}
              scale={1.05}
              hub
              state={status}
              label={centerName}
              title={`${ru ? "Балансировщик" : "Balancer"} ${centerName} · ${statusText(status, ru)}`}
            />
          )}
        </svg>
      )}
      {paginated && (
        <div className={css.pages}>
          <span className={css.name} title={hub ? centerName : undefined}>
            {hub ? centerName : ru ? "Ноды" : "Nodes"}
          </span>
          <button
            className={css.icon}
            type="button"
            disabled={!index}
            aria-label={ru ? "Предыдущая страница" : "Previous page"}
            onClick={() => setSelected(index - 1)}
          >
            <ChevronLeft size={16} />
          </button>
          <span aria-live="polite">
            {index + 1} / {pages.length}
          </span>
          <button
            className={css.icon}
            type="button"
            disabled={index >= pages.length - 1}
            aria-label={ru ? "Следующая страница" : "Next page"}
            onClick={() => setSelected(index + 1)}
          >
            <ChevronRight size={16} />
          </button>
        </div>
      )}
    </section>
  );
}

export function ServerDetail({
  node,
  paused,
  ru,
}: Common & { node: MonitorNode }) {
  const id = useId();
  const state = nodeState(node);
  const online = available(state);
  const count = node.observedOnlineClients;
  const fields = [
    node.workerVersion
      ? [ru ? "Агент" : "Agent", node.workerVersion]
      : ["ID", String(node.id)],
    [
      ru ? "Канал" : "Link",
      valid(node.bandwidthMbps) && node.bandwidthMbps > 0
        ? display(node.bandwidthMbps, ru) + (ru ? " Мбит/с" : " Mbps")
        : "—",
    ],
    [
      ru ? "Клиенты онлайн" : "Online clients",
      display(online ? count : null, ru),
    ],
    [
      ru ? "Отклик API" : "API latency",
      online && valid(node.latencyMs)
        ? display(node.latencyMs, ru) + (ru ? " мс" : " ms")
        : "—",
    ],
  ];
  const cores = [
    ["Xray", node.xrayState],
    ["Telemt", node.telemtState],
    ["AmneziaWG", node.amneziawgState],
  ];
  return (
    <section className={css.card}>
      <div className={css.head}>
        <h2 title={nodeName(node)}>
          {ru ? "Сервер" : "Server"} {nodeName(node)}
        </h2>
        <span
          className={css.tag}
          style={{ color: color(online ? "online" : state) }}
        >
          {online ? statusText("online", ru) : statusText(state, ru)}
        </span>
      </div>
      <div className={css.detail}>
        <svg className={css.art} viewBox="0 0 510 242" aria-hidden="true">
          <Definitions id={id} />
          {[
            "M0 180L138 111",
            "M141 111L311 195L510 100",
            "M32 22L142 77L263 16",
          ].map((path) => (
            <Wire
              key={path}
              path={path}
              id={id}
              active={online}
              moving={!paused && (node.netBps ?? 0) > 0}
            />
          ))}
          <Rack
            id={id}
            x={137}
            y={68}
            scale={1.66}
            label={nodeName(node)}
            title={describe(node, ru)}
            state={state}
          />
        </svg>
        <dl className={css.info}>
          {fields.map(([name, value]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd title={value}>{value}</dd>
            </div>
          ))}
        </dl>
      </div>
      <div className={css.cores}>
        {cores.map(([name, s]) => {
          const core =
            online && (s === "running" || s === "stopped" || s === "error")
              ? s
              : "unknown";
          const text = statusText(core, ru);
          return (
            <span
              key={name}
              title={name + " · " + text}
              aria-label={name + " · " + text}
            >
              <i style={{ color: color(core) }} />
              {name}
              {core !== "running" && <small>{text}</small>}
            </span>
          );
        })}
      </div>
    </section>
  );
}
