import { useState } from "react";
import { useMonitorAppearance } from "./MonitorTile";
import {
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  ChevronRight,
  Search,
} from "lucide-react";
import {
  display,
  fresh,
  nodeState,
  sortedNodes,
  speedUnit,
  totalRate,
  valid,
  warningMetric,
  type History,
  type MonitorNode,
  type SortKey,
  type Value,
} from "./model";
import { Spark } from "./Charts";
import s from "./monitor.module.css";

function Gauge({ n, ice, ru }: { n: Value; ice?: boolean; ru: boolean }) {
  return (
    <div className={s.gauge}>
      {valid(n) ? display(n, ru) + "%" : "—"}
      {valid(n) && (
        <i>
          <span
            style={{
              width: Math.min(100, n) + "%",
              background:
                n >= 80
                  ? "var(--mon-amber)"
                  : ice
                    ? "var(--mon-ice)"
                    : "var(--mon-fire)",
            }}
          />
        </i>
      )}
    </div>
  );
}
export function NodeList({
  nodes,
  history,
  ru,
  open,
}: {
  nodes: MonitorNode[];
  history?: History;
  ru: boolean;
  open: (id: number) => void;
}) {
  const [query, filter] = useState("");
  const [limit, more] = useState(25);
  const [sort, set] = useState<{ key: SortKey; desc: boolean }>({
    key: "name",
    desc: false,
  });
  const rows = sortedNodes(nodes, query, sort.key, sort.desc);
  const tr = (r: string, en: string) => (ru ? r : en);
  function heading(key: SortKey, name: string) {
    const active = key === sort.key;
    const Icon = !active ? ArrowUpDown : sort.desc ? ArrowDown : ArrowUp;
    return (
      <th
        scope="col"
        aria-sort={active ? (sort.desc ? "descending" : "ascending") : "none"}
      >
        <button
          onClick={() =>
            set({ key, desc: active ? !sort.desc : key !== "name" })
          }
        >
          {name}
          <Icon size={12} />
        </button>
      </th>
    );
  }
  const appearance = useMonitorAppearance();
  const find = tr("Поиск ноды", "Search nodes");
  return (
    <section className={s.list}>
      <div className={s.head}>
        <h2>
          {appearance?.title || tr("Состояние нод", "Node health")}{" "}
          <small>{rows.length}</small>
        </h2>
        <label>
          <Search size={16} />
          <input
            aria-label={find}
            type="search"
            value={query}
            onChange={(e) => {
              filter(e.target.value);
              more(25);
            }}
            placeholder={find}
          />
        </label>
      </div>
      <div className={s.scroll}>
        <table>
          <thead>
            <tr>
              {heading("name", tr("Нода", "Node"))}
              <th scope="col">{tr("Статус", "Status")}</th>
              {heading("observedOnlineClients", tr("Онлайн", "Online"))}
              {heading("cpu", "CPU")}
              {heading("mem", "RAM")}
              {heading("rate", tr("Трафик", "Traffic"))}
              {heading("latencyMs", "RTT")}
              <th aria-hidden />
            </tr>
          </thead>
          <tbody>
            {rows.slice(0, limit).map((n) => {
              const state = nodeState(n),
                ok = fresh(n),
                rate = totalRate(n);
              const { name, scale } = speedUnit([rate], ru);
              const label = {
                online: tr("В сети", "Online"),
                offline: tr("Не в сети", "Offline"),
                disabled: tr("Отключена", "Disabled"),
                unknown: tr("Нет данных", "Unknown"),
                warning: warningMetric(n) + " ≥ 80%",
              }[state];
              return (
                <tr key={n.id} onClick={() => open(n.id)}>
                  <td>
                    <button
                      className={s.name}
                      title={n.name}
                      onClick={(e) => {
                        e.stopPropagation();
                        open(n.id);
                      }}
                    >
                      {n.name || "#" + n.id}
                    </button>
                  </td>
                  <td>
                    <span className={s.state} data-state={state}>
                      {label}
                    </span>
                  </td>
                  <td>{display(ok ? n.observedOnlineClients : null, ru)}</td>
                  <td>
                    <Gauge n={ok ? n.cpu : null} ru={ru} />
                  </td>
                  <td>
                    <Gauge n={ok ? n.mem : null} ru={ru} ice />
                  </td>
                  <td>
                    <div className={s.rate}>
                      {valid(rate) ? (
                        <span>
                          {display(scale(rate), ru, 2)} <em>{name}</em>
                        </span>
                      ) : (
                        "—"
                      )}
                      <Spark
                        compact
                        values={history?.nodeTraffic?.[n.id] ?? []}
                      />
                    </div>
                  </td>
                  <td>
                    {ok && valid(n.latencyMs)
                      ? display(n.latencyMs, ru) + tr(" мс", " ms")
                      : "—"}
                  </td>
                  <td>
                    <ChevronRight size={14} />
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {!rows.length && (
        <div className={s.empty}>
          {nodes.length
            ? tr("Ноды не найдены", "No matching nodes")
            : tr("Нод пока нет", "No nodes yet")}
        </div>
      )}
      {limit < rows.length && (
        <button className={s.more} onClick={() => more(limit + 25)}>
          {tr("Показать ещё", "Show more")}
        </button>
      )}
    </section>
  );
}
