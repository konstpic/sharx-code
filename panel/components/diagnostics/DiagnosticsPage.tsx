"use client";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Activity, ArrowUpRight, RefreshCw, ShieldCheck } from "lucide-react";
import { getJson, postJson } from "@/lib/api";
import { panel, linkP } from "@/lib/paths";
import { useCan } from "@/lib/rbac";
import { formatIPTarget, parseIPCheck, type IPCheck } from "@/lib/ipCheck";
import { PageScaffold, PageHeader, Surface } from "@/components/panel";
import { Button, useToast } from "@/components/ui";
import type { MeshView } from "@/components/mesh/model";
import { SettingsHistory } from "./SettingsHistory";
import { History, type Translate } from "./History";
import { newer, type Core } from "./model";

type State = { state: string; version?: string };
type Overview = {
  panelVersion: string;
  panelUptime: number;
  xray: State;
  telemt: State;
  amneziawgCount?: number;
  disk?: { current: number; total: number };
};
type Cert = { service: string; state: string; expires?: number };
type Machine = {
  id: number;
  name: string;
  status?: string;
  lastCheck?: number;
  enable?: boolean;
  ipCheck?: string;
  agentVersion?: string;
  engine?: string;
  engineVersion?: string;
  workerVersion?: string;
  xrayState?: string;
  xrayVersion?: string;
  telemtState?: string;
  telemtVersion?: string;
  amneziawgState?: string;
  live?: {
    running?: boolean;
    pools?: {
      id: number;
      proto: string;
      port: number;
      listening?: boolean | null;
      listeningIpv6?: boolean;
      members?: { host: string; port: number; up?: boolean | null }[];
    }[];
  };
};
type Mesh = MeshView & { running?: boolean };
const muted = "text-xs text-[var(--fg-muted)]";
const accent = "text-[var(--accent)]";
const time = (at?: number) => (at ? new Date(at * 1000).toLocaleString() : "—");

function useData<T>(path: string | false, revision: number) {
  const [value, setValue] = useState<{
    path: string;
    data?: T;
    failed?: boolean;
  }>();
  useEffect(() => {
    if (!path) return;
    let active = true;
    getJson<T>(panel(path))
      .then((result) => {
        if (!result.success || result.obj == null) throw new Error();
        if (active) setValue({ path, data: result.obj });
      })
      .catch(() => {
        if (active) setValue({ path, failed: true });
      });
    return () => {
      active = false;
    };
  }, [path, revision]);
  if (!path || path !== value?.path) return { data: undefined, failed: false };
  return value;
}

function Status({
  state,
  tr,
}: {
  state?: string | boolean | null;
  tr: Translate;
}) {
  const value =
    typeof state === "boolean"
      ? state
        ? "ok"
        : "error"
      : state?.toLowerCase() || "unknown";
  const labels: Record<string, string> = {
    online: tr("В сети", "Online"),
    offline: tr("Нет связи", "Offline"),
    running: tr("Работает", "Running"),
    stop: tr("Остановлен", "Stopped"),
    stopped: tr("Остановлен", "Stopped"),
    disabled: tr("Отключено", "Disabled"),
    error: tr("Ошибка", "Error"),
    unknown: tr("Нет данных", "No data"),
    ok: "OK",
    valid: tr("Действует", "Valid"),
    unconfigured: tr("Не настроен", "Not configured"),
    unavailable: tr("Недоступен", "Unavailable"),
    expiring: tr("До 30 дней", "Within 30 days"),
    expired: tr("Истёк", "Expired"),
    notyetvalid: tr("Ещё не действует", "Not yet valid"),
  };
  const color = ["running", "online", "ok", "valid"].includes(value)
    ? "text-emerald-500"
    : ["offline", "error", "expired", "notyetvalid"].includes(value)
      ? "text-rose-500"
      : ["expiring", "unavailable"].includes(value)
        ? "text-amber-500"
        : "text-[var(--fg-muted)]";
  return (
    <span
      className={"inline-flex items-center gap-1 text-xs font-medium " + color}
    >
      <span aria-hidden className="size-1.5 rounded-full bg-current" />
      {labels[value] || value}
    </span>
  );
}
function Probe({
  row,
  kind,
  tr,
}: {
  row: Machine;
  kind: "node" | "balancer";
  tr: Translate;
}) {
  // Every refreshed list creates a new row, even if ipCheck is empty
  // both before and after the endpoint was edited.
  const [local, setLocal] = useState<{
    row: Machine;
    kind: typeof kind;
    result?: IPCheck;
    request?: AbortController;
  }>();
  const current = local?.row === row && local.kind === kind ? local : undefined;
  const request = current?.request;
  useEffect(() => () => request?.abort(), [request]);
  const toast = useToast();
  const can = useCan(kind + "s:diagnose");
  const saved = parseIPCheck(row.ipCheck);
  const result = current?.result;
  const info = result && (result.at ?? 0) >= (saved?.at ?? 0) ? result : saved;
  async function probe() {
    if (request) return;
    const controller = new AbortController();
    setLocal({ row, kind, result, request: controller });
    try {
      const res = await postJson<IPCheck>(
        panel(kind + "/check-ip/" + row.id),
        {},
        true,
        controller.signal,
      );
      if (!res.success || !res.obj) throw new Error();
      if (controller.signal.aborted) return;
      setLocal((prev) =>
        prev?.request === controller ? { row, kind, result: res.obj } : prev,
      );
    } catch (e) {
      if (controller.signal.aborted) return;
      setLocal((prev) =>
        prev?.request === controller ? { row, kind, result } : prev,
      );
      toast.error(
        (e as { response?: { status: number } }).response?.status === 429
          ? tr("Повторите через 10 секунд", "Retry in 10 seconds")
          : tr("Не удалось выполнить проверку", "Probe failed"),
      );
    }
  }
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--border)] pt-3">
      <div className="min-w-0 space-y-1">
        <div className={muted}>TCP · {time(info?.at)}</div>
        {(["ipv4", "ipv6"] as const).map((f) => {
          const v = info?.[f];
          if (!v) return null;
          return (
            <div className="flex flex-wrap items-center gap-2" key={f}>
              <code className="break-all text-xs">
                {f.toUpperCase()} {formatIPTarget(v)}
              </code>
              <Status state={v.ok} tr={tr} />
              <span className={muted + " break-all"}>
                {v.ok ? (v.ms ?? 0) + " ms" : v.error}
              </span>
            </div>
          );
        })}
      </div>
      {can && (
        <Button loading={!!request} onClick={probe}>
          {tr("Проверить IP", "Check IP")}
        </Button>
      )}
    </div>
  );
}

function MachineList({
  rows,
  kind,
  tr,
}: {
  rows?: Machine[];
  kind: "node" | "balancer";
  tr: Translate;
}) {
  if (!rows) return null;
  const nodes = kind === "node";
  return (
    <section className="space-y-2">
      <a
        href={linkP(nodes ? "panel/nodes" : "panel/nodes/balancers")}
        className="inline-flex items-center gap-1 text-sm font-semibold"
      >
        {nodes ? tr("Ноды", "Nodes") : tr("Балансировщики", "Balancers")} ·{" "}
        {rows.length}
        <ArrowUpRight size={14} />
      </a>
      <div className="grid gap-3 xl:grid-cols-2">
        {rows.map((row) => (
          <Surface key={row.id} className="min-w-0 space-y-3 text-sm">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <strong className="break-all">
                {row.name}{" "}
                <span className={muted}>
                  {row.workerVersion || row.agentVersion}
                </span>
              </strong>
              <Status
                state={row.enable === false ? "disabled" : row.status}
                tr={tr}
              />
            </div>
            <div className={muted}>
              {tr("Последняя проверка", "Last check")} · {time(row.lastCheck)}
            </div>
            {nodes ? (
              <div className="flex flex-wrap gap-x-5 gap-y-1">
                {[
                  ["Xray", row.xrayVersion, row.xrayState],
                  ["Telemt", row.telemtVersion, row.telemtState],
                  ["AmneziaWG", "", row.amneziawgState],
                ].map(([name, version, state]) => (
                  <div key={name}>
                    {name} {version} <Status state={state} tr={tr} />
                  </div>
                ))}
              </div>
            ) : (
              <div className="space-y-2">
                <div>
                  {row.engine} {row.engineVersion}{" "}
                  <Status tr={tr} state={row.live?.running} />
                </div>
                {row.live?.pools?.map((p) => (
                  <details key={p.id}>
                    <summary className="cursor-pointer font-mono text-xs">
                      {p.proto} :{p.port} <Status tr={tr} state={p.listening} />{" "}
                      {p.listeningIpv6 != null && (
                        <>
                          {" "}
                          IPv6 <Status tr={tr} state={p.listeningIpv6} />
                        </>
                      )}
                    </summary>
                    {p.members?.map((m, i) => (
                      <div className="ml-3 break-all" key={i}>
                        {formatIPTarget({
                          address: m.host,
                          port: m.port,
                          ok: !!m.up,
                        })}{" "}
                        <Status tr={tr} state={m.up} />
                      </div>
                    ))}
                  </details>
                ))}
              </div>
            )}
            <Probe row={row} kind={kind} tr={tr} />
          </Surface>
        ))}
      </div>
    </section>
  );
}

function track(
  core: Core,
  overview?: Overview,
  nodes?: Machine[],
  multi?: boolean,
) {
  const values =
    core.name === "SharX"
      ? [overview?.panelVersion]
      : core.name === "Xray"
        ? multi
          ? nodes?.map((n) => n.xrayVersion)
          : [overview?.xray?.version]
        : core.name === "Telemt"
          ? multi
            ? nodes?.map((n) => n.telemtVersion)
            : [overview?.telemt?.version]
          : [];
  return [...new Set(values?.filter((v): v is string => !!v))];
}
function releaseStatus(core: Core, installed: string[]) {
  return (
    newer(core.latest, core.bundled) ||
    installed.some((v) => newer(core.latest, v))
  );
}
function Updates({
  rows,
  tr,
  versions,
}: {
  rows?: Core[];
  tr: Translate;
  versions: (c: Core) => string[];
}) {
  return (
    <div className="space-y-3">
      <p className={muted}>
        {tr(
          "Версии сборки указаны для стандартного Docker-образа. Другие сборки и закреплённые версии могут отличаться. Проверка GitHub кэшируется на час.",
          "Bundled versions are defaults for the Docker image. Custom builds and pinned versions can differ. GitHub results are cached for an hour.",
        )}
      </p>
      {!rows && <p>…</p>}
      {rows?.map((core) => {
        const installed = versions(core);
        const newerBuild = newer(core.latest, core.bundled);
        const notice = releaseStatus(core, installed);
        const link =
          "https://github.com/" +
          core.repo +
          (core.tags
            ? "/tags"
            : "/releases" +
              (core.latest ? "/tag/" + encodeURIComponent(core.latest) : ""));
        return (
          <Surface key={core.repo} className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <h3 className="font-semibold">{core.name}</h3>
              <a
                href={link}
                rel="noreferrer"
                target="_blank"
                className={accent + " inline-flex items-center gap-1 text-sm"}
              >
                {tr("Релизы", "Releases")}
                <ArrowUpRight size={15} />
              </a>
            </div>
            <div className="grid gap-3 text-sm sm:grid-cols-3">
              {[
                [tr("Установлено", "Installed"), installed.join(" · ") || "—"],
                [tr("В сборке", "Bundled"), core.bundled],
                [
                  core.tags
                    ? tr("Новый тег", "Latest tag")
                    : tr("Стабильный релиз", "Stable release"),
                  core.latest || tr("Нет данных", "Unavailable"),
                ],
              ].map(([name, value]) => (
                <div key={name}>
                  <div className={muted}>{name}</div>
                  <code className="break-all">{value}</code>
                </div>
              ))}
            </div>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span
                className={(notice ? "text-amber-500" : muted) + " text-xs"}
              >
                {newerBuild
                  ? tr(
                      "Новее сборки. Проверьте совместимость на одной ноде.",
                      "Newer than bundled. Test compatibility on one node.",
                    )
                  : notice
                    ? tr(
                        "Есть обновление для установленной версии",
                        "Update available for the installed version",
                      )
                    : core.latest
                      ? tr(
                          "Более свежей версии не найдено",
                          "No newer version found",
                        )
                      : tr(
                          "Проверьте доступ к GitHub",
                          "Check GitHub connectivity",
                        )}
              </span>
              <span className={muted}>{time(core.checkedAt)}</span>
            </div>
            {core.notes && (
              <details>
                <summary className="cursor-pointer text-sm">
                  {tr("Что изменилось", "Release notes")}
                </summary>
                <p className={muted + " mt-2 whitespace-pre-wrap break-words"}>
                  {core.notes}
                </p>
              </details>
            )}
          </Surface>
        );
      })}
    </div>
  );
}

export function DiagnosticsPage() {
  const ru = useTranslation().i18n.language.startsWith("ru");
  const tr: Translate = (r, e) => (ru ? r : e);
  const [tab, setTab] = useState("status"),
    [revision, refresh] = useState(0);
  const canSettingsHistory = useCan(["settings:read", "audit:read"]);
  const canHistory = useCan(["xray:read", "audit:read"]);
  const mode = useData<{ multiNodeMode: boolean }>(
    "setting/deploymentMode",
    revision,
  );
  const multi = mode.data?.multiNodeMode;
  const status = useData<Overview>("api/server/status", revision);
  const nodes = useData<Machine[]>(
    useCan("nodes:read") && multi === true && "node/list",
    revision,
  );
  const bal = useData<Machine[]>(
    useCan("balancers:read") && multi === true && "balancer/list",
    revision,
  );
  const mesh = useData<Mesh>(
    useCan("mesh:read") && multi === true && "mesh/status",
    revision,
  );
  const cert = useData<Cert[]>(
    useCan("settings:read") && "api/server/certificates",
    revision,
  );
  const releases = useData<Core[]>("api/server/core-releases", revision);
  const versions = (core: Core) => track(core, status.data, nodes.data, multi);
  const count =
    releases.data?.filter((c) => releaseStatus(c, versions(c))).length ?? 0;
  const partial = [mode, status, nodes, bal, mesh, cert, releases].some(
    (r) => r.failed,
  );
  const s = status.data;
  const q = mesh.data?.quorum;
  const pages = [
    ["status", tr("Состояние", "Status")],
    ["updates", tr("Обновления", "Updates") + (count ? " · " + count : "")],
    ...(canSettingsHistory
      ? [["settings", tr("История настроек", "Settings history")]]
      : []),
    ...(canHistory ? [["history", tr("История Xray", "Xray history")]] : []),
  ];
  return (
    <PageScaffold compact>
      <PageHeader
        title={tr("Диагностика", "Diagnostics")}
        icon={Activity}
        actions={
          <Button onClick={() => refresh((r) => r + 1)}>
            <RefreshCw size={15} />
            {tr("Обновить", "Refresh")}
          </Button>
        }
      />
      <div className="space-y-3">
        <nav
          className="flex flex-wrap gap-1"
          aria-label={tr("Диагностика", "Diagnostics")}
        >
          {pages.map(([id, label]) => (
            <Button
              key={id}
              aria-pressed={tab === id}
              variant={tab === id ? "primary" : "ghost"}
              onClick={() => setTab(id)}
            >
              {label}
            </Button>
          ))}
        </nav>
        {partial && (
          <p role="alert" className="text-sm text-amber-500">
            {tr(
              "Часть данных недоступна. Повторите проверку позже.",
              "Some data is unavailable. Try again later.",
            )}
          </p>
        )}
        {tab === "settings" && canSettingsHistory && (
          <SettingsHistory
            key={revision}
            tr={tr}
            done={() => refresh((v) => v + 1)}
          />
        )}
        {tab === "history" && canHistory && (
          <div data-assistant-manual="true">
            <History key={revision} tr={tr} />
          </div>
        )}
        {tab === "updates" && (
          <Updates
            rows={releases.failed ? [] : releases.data}
            tr={tr}
            versions={versions}
          />
        )}
        {tab === "status" && (
          <>
            {count > 0 && (
              <button
                className="flex w-full items-center justify-between rounded-xl bg-amber-500/10 p-3 text-left text-sm text-amber-600 dark:text-amber-400"
                onClick={() => setTab("updates")}
              >
                {tr("Доступны обновления", "Updates available")} · {count}
                <ArrowUpRight size={16} />
              </button>
            )}
            {!s && !status.failed && (
              <p>{tr("Собираем данные…", "Loading…")}</p>
            )}
            <div className="grid gap-3 md:grid-cols-2">
              {s && (
                <Surface className="space-y-3 text-sm">
                  <h3 className="font-semibold">SharX {s.panelVersion}</h3>
                  <div className="flex flex-wrap gap-5">
                    <div>
                      <p className={muted}>{tr("Время работы", "Uptime")}</p>
                      {Math.floor(s.panelUptime / 3600)} h{" "}
                      {Math.floor(s.panelUptime / 60) % 60} min
                    </div>
                    {s.disk && s.disk.total > 0 && (
                      <div>
                        <p className={muted}>
                          {tr("Занято на диске", "Disk used")}
                        </p>
                        {Math.round((s.disk.current * 100) / s.disk.total)}%
                      </div>
                    )}
                  </div>
                  {multi === false && (
                    <div className="space-y-1">
                      <div>
                        Xray {s.xray?.version}{" "}
                        <Status tr={tr} state={s.xray?.state} />
                      </div>
                      <div>
                        Telemt {s.telemt?.version}{" "}
                        <Status tr={tr} state={s.telemt?.state} />
                      </div>
                      <div>
                        AmneziaWG{" "}
                        <Status
                          tr={tr}
                          state={
                            s.amneziawgCount == null
                              ? undefined
                              : s.amneziawgCount
                                ? "running"
                                : "stopped"
                          }
                        />
                      </div>
                    </div>
                  )}
                </Surface>
              )}
              {cert.data && (
                <Surface className="space-y-3 text-sm">
                  <h3 className="flex items-center gap-2 font-semibold">
                    <ShieldCheck size={16} />
                    {tr("Сертификаты TLS", "TLS certificates")}
                  </h3>
                  {cert.data.map((c) => (
                    <div
                      key={c.service}
                      className="flex flex-wrap items-center justify-between gap-1"
                    >
                      <div>
                        {c.service === "panel"
                          ? tr("Панель", "Panel")
                          : tr("Подписка", "Subscription")}
                        <p className={muted}>{time(c.expires)}</p>
                      </div>
                      <Status tr={tr} state={c.state} />
                    </div>
                  ))}
                  <p className={muted}>
                    {tr(
                      "Срок действия локальных сертификатов. TLS внешнего прокси не проверяется.",
                      "Local certificate validity only. External proxy TLS is not checked.",
                    )}
                  </p>
                </Surface>
              )}
              {mesh.data && (
                <Surface className="space-y-2 text-sm">
                  <a
                    className="inline-flex items-center gap-1 font-semibold"
                    href={linkP("panel/nodes/mesh")}
                  >
                    Mesh <ArrowUpRight size={14} />
                  </a>
                  <div>
                    {tr("Контроллер", "Controller")}{" "}
                    <Status
                      state={
                        mesh.data.running === false
                          ? "stopped"
                          : mesh.data.running
                      }
                      tr={tr}
                    />{" "}
                    · {Object.keys(mesh.data.enrolled ?? {}).length}{" "}
                    {tr("узлов", "nodes")}
                  </div>
                  {q && (
                    <div>
                      etcd · {q.healthy}/{q.size}{" "}
                      <Status state={q.quorum} tr={tr} />
                      <p className={muted}>{time(q.observed_at)}</p>
                    </div>
                  )}
                </Surface>
              )}
            </div>
            <MachineList rows={nodes.data} kind="node" tr={tr} />
            <MachineList rows={bal.data} kind="balancer" tr={tr} />
          </>
        )}
      </div>
    </PageScaffold>
  );
}
