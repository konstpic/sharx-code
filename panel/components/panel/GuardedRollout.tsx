"use client";

import { ExternalLink, ShieldCheck } from "lucide-react";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import type { DockerUpdateJob } from "./DockerUpdateProgressModal";

type Worker = { id: number; name: string; enable: boolean; workerVersion: string };
type Plan = { multiNode: boolean; nodes: Worker[] | null };
type Props = { version: string; onShow: (job: DockerUpdateJob) => void };

const field = "mt-1 w-full rounded-md border border-[var(--border)] bg-[var(--bg)] px-2 py-1.5 text-sm text-[var(--fg)]";
const tag = /^(0|[1-9]\d{0,4})(\.(0|[1-9]\d{0,4})){2}$/;

function newer(target: string, version: string) {
  if (!tag.test(target) || !tag.test(version)) return false;
  const before = version.split(".").map(Number);
  const after = target.split(".").map(Number);
  for (let i = 0; i < 3; i++) if (after[i] !== before[i]) return after[i] > before[i];
  return false;
}

export function GuardedRollout({ version, onShow }: Props) {
  const { i18n } = useTranslation();
  const ru = i18n.language.startsWith("ru");
  const [workers, setWorkers] = useState<Worker[]>([]);
  const [last, setLast] = useState<DockerUpdateJob | null>(null);
  const [target, setTarget] = useState(version.replace(/^v/, ""));
  const [batchSize, setBatchSize] = useState(1);
  const [ids, setIds] = useState<number[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    getJson<Plan>(panel("api/server/updater/plan"))
      .then((plan) => {
        if (active && plan.success && plan.obj?.multiNode) setWorkers((plan.obj.nodes ?? []).filter((n) => n.enable));
      })
      .catch(() => {
        if (active) setError(ru ? "Не удалось получить список нод." : "Could not load worker list.");
      });
    getJson<DockerUpdateJob | null>(panel("api/server/updater/job"))
      .then((job) => {
        if (active && job.success) setLast(job.obj);
      })
      .catch(() => {
        if (active) setError(ru ? "Не удалось загрузить последнюю задачу." : "Could not load the last job.");
      });
    return () => { active = false; };
  }, [ru]);

  const start = async () => {
    setBusy(true);
    setError("");
    try {
      const res = await postJson<DockerUpdateJob>(panel("api/server/updater/job/rollout"), { nodeIds: ids, batchSize, targetVersion: target }, true);
      if (res.success && res.obj?.targetVersion) onShow(res.obj);
      else setError(res.msg || (ru ? "Запуск отклонён" : "Launch rejected"));
    } catch {
      setError(ru ? "Нет ответа. Откройте окно версии заново и проверьте последнюю задачу." : "No response. Reopen this dialog to check the latest job.");
    } finally {
      setBusy(false);
    }
  };

  const running = last?.state === "running";
  const skipped = last?.nodes?.filter((node) => node.enable && node.status === "skipped").length ?? 0;
  const sidecarJob = last && !last.targetVersion ? (
    <Button type="button" variant="secondary" onClick={() => onShow(last)}>
      {running ? (ru ? "Ход обновления Watchtower" : "Watchtower progress") : (ru ? "Последняя задача Watchtower" : "Last Watchtower job")}
      {skipped ? (ru ? ` · пропущено ${skipped}` : ` · skipped ${skipped}`) : null}
    </Button>
  ) : null;
  if (!workers.length && !last?.targetVersion && !error) return sidecarJob;
  const canary = workers.find((w) => w.id === ids[0]);
  const valid = newer(target, "2.18.0");
  const rollout = (
    <details className="rounded-xl border border-[var(--border-strong)] p-4 text-[var(--fg)]" open={running || !!error || undefined}>
      <summary className="cursor-pointer text-sm font-semibold">
        <ShieldCheck className="mx-1 inline size-4 text-[var(--ifm-color-primary)]" aria-hidden />
        {ru ? "Поэтапное обновление нод" : "Staged worker update"}
      </summary>
      <div className="mt-3 space-y-3 text-xs">
        {last?.targetVersion ? (
          <Button type="button" variant="secondary" onClick={() => onShow(last)}>
            {running ? (ru ? "Ход обновления" : "View progress") : (ru ? "Последняя задача" : "Last job")} · v{last.targetVersion}
          </Button>
        ) : null}
        {running ? (
          <p>{ru ? "Уже выполняется обновление." : "An update is in progress."}</p>
        ) : workers.length ? (
          <>
            <p className="leading-relaxed text-[var(--fg-muted)]">
              {ru
                ? "Сначала обновится одна нода. После трёх успешных проверок начнётся следующая группа. При сбое нода вернётся к прежнему образу, следующие группы остановятся. Узлы mesh обновляются по одному."
                : "One worker goes first. Each batch needs three healthy checks before the next starts. A failed worker rolls back locally and later batches stop. Mesh workers update one at a time."}
            </p>
            <a className="inline-flex items-center gap-1 text-[var(--ifm-color-primary)] hover:underline" target="_blank" rel="noopener noreferrer"
              href="https://github.com/konstpic/sharx-code/blob/main/docs/worker-rollout.md">
              {ru ? "Требуются ноды от 2.18.0 и sharx-rollout" : "Requires worker 2.18.0+ and sharx-rollout"} <ExternalLink size={12} />
            </a>
            <fieldset disabled={busy} className="space-y-3">
              <div className="grid grid-cols-2 gap-3">
                <label>{ru ? "Целевая версия" : "Target version"}
                  <input value={target} className={field} onChange={(e) => setTarget(e.target.value.trim().replace(/^v/, ""))} maxLength={17} />
                </label>
                <label>{ru ? "Размер группы" : "Batch size"}
                  <select value={batchSize} className={field} onChange={(e) => setBatchSize(Number(e.target.value))}>
                    {[1, 2, 3, 4, 5].map((n) => <option key={n}>{n}</option>)}
                  </select>
                </label>
              </div>
              {!valid ? <p>{ru ? "Укажите стабильную версию новее 2.18.0." : "Choose a stable release newer than 2.18.0."}</p> : null}
              <div className="max-h-40 overflow-auto rounded-lg border border-[var(--border)]">
                {workers.map((w) => (
                  <label key={w.id} className="flex items-center gap-2 px-3 py-2 hover:bg-[var(--bg-muted)]">
                    <input type="checkbox" checked={ids.includes(w.id)} disabled={ids.length >= 100 && !ids.includes(w.id)}
                      onChange={(e) => setIds(e.target.checked ? [...ids, w.id] : ids.filter((id) => id !== w.id))} />
                    <span className="min-w-0 flex-1 truncate">{w.name} · #{w.id}</span>
                    <span className="font-mono text-[var(--fg-muted)]">{w.workerVersion || "—"}</span>
                  </label>
                ))}
              </div>
              {canary ? (
                <label className="block">{ru ? "Первая нода для проверки" : "Canary worker"}
                  <select value={ids[0]} className={field} onChange={(e) => {
                    const id = Number(e.target.value);
                    setIds([id, ...ids.filter((other) => other !== id)]);
                  }}>
                    {workers.filter((w) => ids.includes(w.id)).map((w) => <option key={w.id} value={w.id}>{w.name} · #{w.id}</option>)}
                  </select>
                </label>
              ) : null}
              <Button type="button" variant="primary" disabled={!canary || !valid || busy} onClick={start}>
                {ru ? "Обновить выбранные ноды" : "Update selected workers"} ({ids.length})
              </Button>
            </fieldset>
          </>
        ) : null}
        {error ? <p role="alert" className="text-red-500">{error}</p> : null}
      </div>
    </details>
  );
  return <>{sidecarJob}{rollout}</>;
}
