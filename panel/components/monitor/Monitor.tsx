"use client";
import { useState, useRef } from "react";
import {
  ArrowLeft,
  ArrowDownUp,
  Clock3,
  Cpu,
  HardDrive,
  LayoutGrid,
  MemoryStick,
  Pause,
  Play,
  Server,
  Timer,
  Users,
} from "lucide-react";
import { Spinner } from "@/components/ui";
import {
  display,
  periods,
  periodLabel,
  byteLabel,
  fresh,
  historyTraffic,
  valid,
  type Period,
  type Value,
} from "./model";
import { Chart, Kpi, Traffic } from "./Charts";
import { NodeList } from "./NodeList";
import { RackTopology, ServerDetail } from "./RackTopology";
import { useMonitor } from "./useMonitor";
import s from "./monitor.module.css";

const fire = "var(--mon-fire)",
  amber = "var(--mon-amber)",
  ice = "var(--mon-ice)",
  green = "var(--mon-green)";
type Props = {
  ru: boolean;
  title: string;
  switching: boolean;
  onBoards: () => void;
};
export function Monitor({ ru, title, switching, onBoards }: Props) {
  const tr = (r: string, en: string) => (ru ? r : en);
  const [paused, pause] = useState(false);
  const [expanded, expand] = useState(false);
  const [hours, period] = useState<Period>(24);
  const [nodeId, select] = useState<number | null>(null);
  const top = useRef<HTMLHeadingElement>(null);
  const {
    multi,
    snapshot,
    history,
    pools,
    status,
    session,
    failed,
    partial,
    historyFailed,
    at,
  } = useMonitor(hours, nodeId, paused);
  const nodes = (snapshot?.nodes ?? []).map((n) => ({
    ...n,
    upRate: history?.nodeRates?.[n.id]?.upRate ?? null,
    downRate: history?.nodeRates?.[n.id]?.downRate ?? null,
  }));
  const node = nodes.find((n) => n.id === nodeId);
  const selected = nodeId !== null && multi === true;
  const network = multi && !selected;
  const enabled = nodes.filter((n) => n.enable);
  const online = enabled.filter(fresh);
  const p = history?.points ?? [];
  const traffic = historyTraffic(history);
  const [bytes, unit] = byteLabel(traffic.bytes, ru);
  const observed = p.reduce((sum, n) => sum + n.observed, 0),
    expected = p.reduce((sum, n) => sum + n.expected, 0);
  const last = session.at(-1);
  const current = multi ? (node && fresh(node) ? node : undefined) : last;
  const series = (key: "cpu" | "mem" | "disk") =>
    multi ? p.map((n) => n[key]) : session.map((n) => n[key]);
  const times = multi ? p.map((n) => n.t) : session.map((n) => n.at);
  const label = multi ? periodLabel(hours, ru) : tr("За сеанс", "Session");
  const overview = tr("Обзор сети", "Network overview");
  const ms = tr("мс", "ms"),
    clients = tr("Клиенты онлайн", "Clients online");
  const loading = multi === undefined || (!snapshot && !status);
  const coverage =
    expected > 0
      ? tr("Покрытие ", "Coverage ") +
        display((100 * observed) / expected, ru, 1) +
        "%"
      : tr("Нет замеров", "No samples");
  const cpu = tr("Процессор", "Processor"),
    mem = tr("Оперативная память", "Memory"),
    disk = tr("Диск", "Disk");
  const p95 = (
    <Kpi
      icon={Timer}
      name={tr("Задержка p95", "Latency p95")}
      value={display(history?.latencyP95Ms, ru, 1)}
      unit={ms}
      series={p.map((n) => n.latencyMs)}
      color={amber}
      detail={tr("Отклик API", "API response") + " · " + label}
    />
  );
  function capacity(used?: Value, total?: Value) {
    return valid(used) && valid(total) && total > 0
      ? [used, total].map((n) => byteLabel(n, ru).join(" ")).join(" / ")
      : tr("Нет данных", "No data");
  }
  function open(id: number | null) {
    select(id);
    expand(false);
    requestAnimationFrame(() => {
      top.current?.focus({ preventScroll: true });
      top.current?.scrollIntoView({ block: "start" });
    });
  }
  return (
    <div className={s.root}>
      <div className={s.header}>
        <div className={s.title}>
          {selected && (
            <button
              className={s.button}
              aria-label={overview}
              onClick={() => open(null)}
            >
              <ArrowLeft size={18} />
            </button>
          )}
          <div>
            <h1 ref={top} tabIndex={-1}>
              {selected
                ? node?.name || "#" + nodeId
                : multi === false
                  ? tr("Сервер панели", "Panel host")
                  : overview}
            </h1>
            <p>
              {selected
                ? tr("Ресурсы и трафик ноды", "Resources and traffic")
                : multi === false
                  ? tr(
                      "Нагрузка за время сеанса",
                      "Resource usage this session",
                    )
                  : tr(
                      "Состояние инфраструктуры и нагрузка на ноды",
                      "Infrastructure health and node usage",
                    )}
            </p>
          </div>
        </div>
        <div className={s.controls}>
          <button
            className={s.live}
            data-paused={paused || failed}
            aria-pressed={paused}
            onClick={() => pause(!paused)}
            title={tr("Автообновление", "Auto-refresh")}
          >
            {paused ? (
              <>
                <Play size={13} />
                {tr("Продолжить", "Resume")}
              </>
            ) : (
              <>
                {tr("Обновление · 10 с", "Refresh · 10 s")}
                <Pause size={13} />
              </>
            )}
          </button>
          {multi && (
            <div className={s.periods}>
              {periods.map((h) => (
                <button
                  key={h}
                  aria-pressed={hours === h}
                  onClick={() => period(h)}
                >
                  {periodLabel(h, ru)}
                </button>
              ))}
            </div>
          )}
          <button disabled={switching} className={s.button} onClick={onBoards}>
            <LayoutGrid size={15} />
            {tr("Мои дашборды", "My dashboards")}
          </button>
        </div>
      </div>
      {failed ? (
        <p className={s.notice} role="alert">
          {tr(
            "Не удалось обновить показатели. Проверьте соединение и права доступа.",
            "Unable to load metrics. Check your connection and permissions.",
          )}
        </p>
      ) : loading ? (
        <div className={s.empty}>
          <Spinner />
        </div>
      ) : selected && !node ? (
        <p className={s.notice}>
          {tr("Нода больше недоступна", "Node is no longer available")}
        </p>
      ) : (
        <>
          {partial && (
            <p className={s.notice} role="status">
              {historyFailed
                ? tr(
                    "История временно недоступна",
                    "History temporarily unavailable",
                  )
                : tr(
                    "Связи балансировщиков временно недоступны",
                    "Balancer links temporarily unavailable",
                  )}
            </p>
          )}
          <div className={s.cards}>
            {network ? (
              <>
                <Kpi
                  icon={Server}
                  name={tr("Ноды в сети", "Nodes online")}
                  value={String(online.length)}
                  unit={"/ " + enabled.length}
                  series={p.map((n) => n.onlineNodes)}
                  color={green}
                  detail={
                    <span
                      className={s.state}
                      data-state={
                        !enabled.length
                          ? "unknown"
                          : enabled.length === online.length
                            ? "online"
                            : "warning"
                      }
                    >
                      {!enabled.length
                        ? tr("Нет активных нод", "No enabled nodes")
                        : enabled.length === online.length
                          ? tr("Все доступны", "All available")
                          : tr("Недоступно · ", "Unavailable · ") +
                            (enabled.length - online.length)}
                    </span>
                  }
                />
                <Kpi
                  icon={Users}
                  name={clients}
                  value={display(snapshot?.nodesAgg?.uniqueOnlineClients, ru)}
                  detail={tr("Уникальные", "Distinct clients")}
                  series={p.map((n) => n.onlineClients)}
                  color={ice}
                />
                <Kpi
                  icon={ArrowDownUp}
                  name={tr("Трафик за ", "Traffic · ") + label}
                  value={bytes}
                  unit={unit}
                  detail={coverage}
                  series={traffic.total}
                />
                {p95}
              </>
            ) : (
              <>
                <Kpi
                  icon={Cpu}
                  name={cpu}
                  value={display(current?.cpu, ru, 1)}
                  unit="%"
                  detail={
                    node
                      ? tr("Текущая нагрузка", "Current load")
                      : "CPU · " + display(status?.cpuCores, ru)
                  }
                  series={series("cpu")}
                />
                <Kpi
                  icon={MemoryStick}
                  name={mem}
                  value={display(current?.mem, ru, 1)}
                  unit="%"
                  detail={
                    node
                      ? capacity(current ? node.memUsed : null, node.memTotal)
                      : capacity(status?.mem.current, status?.mem.total)
                  }
                  series={series("mem")}
                  color={ice}
                />
                <Kpi
                  icon={HardDrive}
                  name={disk}
                  value={display(current?.disk, ru, 1)}
                  unit="%"
                  detail={
                    node
                      ? capacity(current ? node.diskUsed : null, node.diskTotal)
                      : capacity(status?.disk.current, status?.disk.total)
                  }
                  series={series("disk")}
                  color={green}
                />
                {node ? (
                  p95
                ) : (
                  <Kpi
                    icon={Users}
                    name={clients}
                    value={display(last?.online, ru)}
                    series={session.map((n) => n.online)}
                    color={amber}
                    detail={tr("Уникальные", "Distinct clients")}
                  />
                )}
              </>
            )}
          </div>
          <div className={expanded && network ? s.enlarged : s.middle}>
            <Traffic
              ru={ru}
              period={label}
              times={times}
              up={multi ? traffic.up : session.map((n) => n.up)}
              down={multi ? traffic.down : session.map((n) => n.down)}
              upRate={(multi ? history?.upRate : last?.up) ?? null}
              downRate={(multi ? history?.downRate : last?.down) ?? null}
              info={
                multi
                  ? tr(
                      "Скорость за последнюю полную минуту",
                      "Rate in the last full minute",
                    ) +
                    (history
                      ? " · " +
                        tr("Шаг ", "Interval ") +
                        display(history.bucketSeconds / 60, ru) +
                        tr(" мин", " min")
                      : "")
                  : tr("Сетевые интерфейсы сервера", "Panel network interfaces")
              }
            />
            {node ? (
              <ServerDetail node={node} ru={ru} paused={paused} />
            ) : network ? (
              <RackTopology
                ru={ru}
                nodes={nodes}
                pools={pools}
                balancers={snapshot?.balancers ?? []}
                paused={paused}
                onNode={open}
                expanded={expanded}
                onExpand={() => expand(!expanded)}
              />
            ) : (
              <section className={s.chart}>
                <div className={s.head}>
                  <h2>{tr("Система", "System")}</h2>
                  <Server size={18} />
                </div>
                <dl className={s.facts}>
                  {[
                    ["SharX", status?.panelVersion],
                    ["Xray", status?.xray.state],
                    ["TCP", status?.tcpCount],
                    ["UDP", status?.udpCount],
                    [
                      tr("Время работы", "Uptime"),
                      display((status?.uptime ?? 0) / 3600, ru, 1) +
                        tr(" ч", " h"),
                    ],
                  ].map(([k, v]) => (
                    <div key={k}>
                      <dt>{k}</dt>
                      <dd>{v ?? "—"}</dd>
                    </div>
                  ))}
                </dl>
              </section>
            )}
          </div>
          {network ? (
            <NodeList nodes={nodes} history={history} ru={ru} open={open} />
          ) : (
            <div className={s.details}>
              {(["cpu", "mem", node ? "latencyMs" : "disk"] as const).map(
                (key) => {
                  const latency = key === "latencyMs";
                  return (
                    <Chart
                      key={key}
                      ru={ru}
                      mini
                      period={label}
                      times={times}
                      percent={!latency}
                      title={
                        {
                          cpu,
                          mem,
                          disk,
                          latencyMs: tr("Задержка", "Latency"),
                        }[key]
                      }
                      unit={latency ? ms : "%"}
                      lines={[
                        {
                          label: {
                            cpu: "CPU",
                            mem: "RAM",
                            disk,
                            latencyMs: "RTT · p95",
                          }[key],
                          values: latency
                            ? p.map((n) => n.latencyMs)
                            : series(key),
                          current: latency
                            ? (history?.latencyP95Ms ?? null)
                            : (current?.[key] ?? null),
                          color: latency
                            ? amber
                            : key === "cpu"
                              ? fire
                              : key === "mem"
                                ? ice
                                : green,
                        },
                      ]}
                    />
                  );
                },
              )}
            </div>
          )}
          <div className={s.footer}>
            <Clock3 size={13} />
            {title} ·{" "}
            {at ? new Date(at).toLocaleTimeString(ru ? "ru-RU" : "en-GB") : "—"}
            <span>
              {multi
                ? tr(
                    "Пропуски на графиках означают отсутствие замеров",
                    "Gaps indicate missing samples",
                  )
                : tr("Последние 360 замеров", "Last 360 samples")}
            </span>
          </div>
        </>
      )}
    </div>
  );
}
