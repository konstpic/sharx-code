"use client";
import { useEffect, useState, useMemo } from "react";
import { History as HistoryIcon, Undo2 } from "lucide-react";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import { useCan } from "@/lib/rbac";
import { Button, ConfirmDialog, useToast } from "@/components/ui";
import { Surface } from "@/components/panel";
import { compare, type Revision, type Detail } from "./model";

export type Translate = (ru: string, en: string) => string;
const muted = "text-xs text-[var(--fg-muted)]";

function Delta({
  from,
  to,
  tr,
  show,
}: {
  from: string;
  to: string;
  tr: Translate;
  show: boolean;
}) {
  const result = useMemo(() => compare(from, to), [from, to]);
  if (!result)
    return <p role="alert">{tr("Ошибка чтения JSON", "Invalid JSON")}</p>;
  if (!result.changes.length)
    return (
      <p className={muted}>
        {tr("Нет смысловых изменений", "No semantic changes")}
      </p>
    );
  return (
    <div className="max-h-80 overflow-auto rounded-xl border border-[var(--border)] font-mono text-xs">
      {result.changes.map((row) => (
        <div
          key={row.path}
          className="border-b border-[var(--border)] p-2 break-all"
        >
          <div>{row.path}</div>
          {show && row.before !== undefined && (
            <pre className="whitespace-pre-wrap text-rose-500">
              − {row.before}
            </pre>
          )}
          {show && row.after !== undefined && (
            <pre className="whitespace-pre-wrap text-emerald-500">
              + {row.after}
            </pre>
          )}
        </div>
      ))}
      {result.truncated && (
        <p className="p-2 text-amber-500">
          {tr("Показаны первые 250 изменений", "Showing the first 250 changes")}
        </p>
      )}
    </div>
  );
}
function Review({
  detail,
  tr,
  onDone,
}: {
  detail: Detail;
  tr: Translate;
  onDone: () => void;
}) {
  const [show, setShow] = useState(false),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false);
  const toast = useToast();
  const canRestore = useCan("xray:update");
  const rollback = useMemo(
    () => compare(detail.current, detail.previous),
    [detail],
  );
  async function restore() {
    if (busy) return;
    setBusy(true);
    try {
      const r = await postJson<{ syncFailed: boolean }>(
        panel("xray/history/" + detail.id + "/restore"),
        { currentHash: detail.currentHash },
        true,
      );
      if (!r.success) throw new Error();
      if (r.obj.syncFailed)
        toast.error(
          tr(
            "Сохранено, но часть нод не синхронизирована. Проверьте ноды.",
            "Saved, but node sync failed. Check node status.",
          ),
        );
      else
        toast.success(
          tr("Конфигурация восстановлена", "Configuration restored"),
        );
      onDone();
    } catch {
      toast.error(
        tr(
          "Восстановление не выполнено. Обновите историю и сверьте текущую конфигурацию.",
          "Restore failed. Refresh history and check the current configuration.",
        ),
      );
    } finally {
      setBusy(false);
      setConfirm(false);
    }
  }
  return (
    <Surface className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-semibold">
          {tr("Изменения", "Changes")} #{detail.id}
        </h3>
        <Button variant="ghost" onClick={() => setShow(!show)}>
          {show
            ? tr("Скрыть значения", "Hide values")
            : tr("Показать значения и секреты", "Reveal values and secrets")}
        </Button>
      </div>
      <Delta
        tr={tr}
        from={detail.previous}
        to={detail.replacement}
        show={show}
      />
      {canRestore && (
        <>
          <h3 className="pt-3 font-semibold">
            {tr("Что изменит откат", "Restore preview")}
          </h3>
          <p className={muted}>
            {tr(
              "Сравнение текущего JSON с версией до выбранного изменения.",
              "Compares current JSON with the version before the selected change.",
            )}
          </p>
          <Delta
            tr={tr}
            from={detail.current}
            to={detail.previous}
            show={show}
          />
          {rollback?.truncated && (
            <p className={muted}>
              {tr(
                "Откат недоступен при неполном сравнении.",
                "Restore is disabled for an incomplete preview.",
              )}
            </p>
          )}
          <Button
            data-assistant-manual
            variant="secondary"
            disabled={!rollback?.changes.length || rollback.truncated}
            onClick={() => setConfirm(true)}
          >
            <Undo2 size={15} />
            {tr("Вернуть версию до", "Restore version before")} #{detail.id}
          </Button>
          <ConfirmDialog
            danger
            open={confirm}
            loading={busy}
            onCancel={() => setConfirm(false)}
            onConfirm={restore}
            title={
              tr("Вернуть версию до", "Restore version before") +
              " #" +
              detail.id +
              "?"
            }
            description={
              detail.profileId
                ? tr(
                    "Изменения затронут привязанные ноды. Панель запишет откат в историю.",
                    "Linked nodes will receive the restored profile. The restore will be recorded.",
                  )
                : tr(
                    "Будет заменён шаблон Xray. Для применения перезапустите Xray отдельно.",
                    "The template will be replaced. Restart Xray separately to apply.",
                  )
            }
            confirmLabel={tr("Восстановить", "Restore")}
            cancelLabel={tr("Отмена", "Cancel")}
          />
        </>
      )}
    </Surface>
  );
}

export function History({ tr }: { tr: Translate }) {
  const [list, setList] = useState<Revision[]>([]);
  const [before, setBefore] = useState(0),
    [id, setID] = useState(0),
    [version, refresh] = useState(0);
  const [detail, setDetail] = useState<Detail>();
  const [failed, setFailed] = useState(false),
    [loading, setLoading] = useState(true);
  const [detailFailed, setDetailFailed] = useState(false);
  useEffect(() => {
    let active = true;
    setLoading(true);
    setFailed(false);
    getJson<Revision[]>(panel("xray/history") + "?before=" + before)
      .then((r) => {
        if (!r.success) throw new Error();
        if (active) setList((old) => (before ? [...old, ...r.obj] : r.obj));
      })
      .catch(() => {
        if (active) setFailed(true);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [version, before]);
  useEffect(() => {
    let active = true;
    setDetail(undefined);
    setDetailFailed(false);
    if (id)
      getJson<Detail>(panel("xray/history/" + id))
        .then((r) => {
          if (!r.success) throw new Error();
          if (active) setDetail(r.obj);
        })
        .catch(() => {
          if (active) setDetailFailed(true);
        });
    return () => {
      active = false;
    };
  }, [id]);
  function reload() {
    setID(0);
    setBefore(0);
    setList([]);
    refresh((v) => v + 1);
  }
  return (
    <div className="grid items-start gap-3 lg:grid-cols-[minmax(18rem,2fr)_minmax(0,3fr)]">
      <Surface padding="sm">
        <div className="flex items-center justify-between">
          <h3 className="flex items-center gap-2 font-semibold">
            <HistoryIcon size={16} />
            Xray
          </h3>
          <Button variant="ghost" onClick={reload}>
            {tr("Обновить", "Refresh")}
          </Button>
        </div>
        <p className={muted + " my-2"}>
          {tr(
            "До 30 изменений шаблона и каждого профиля. Выберите строку для сравнения.",
            "Up to 30 changes per template or profile. Select a row to compare.",
          )}
        </p>
        <div className="max-h-[55vh] overflow-auto">
          {list.map((r) => (
            <button
              key={r.id}
              aria-pressed={id === r.id}
              onClick={() => setID(id === r.id ? 0 : r.id)}
              className={
                "w-full rounded-xl p-3 text-left hover:bg-[var(--surface-strong)] " +
                (r.id === id
                  ? "bg-[var(--surface-strong)] ring-1 ring-inset ring-[var(--accent)]"
                  : "")
              }
            >
              <span className="block truncate font-medium">
                #{r.id} · {r.profileId ? r.name : tr("Шаблон", "Template")}
              </span>
              <span className={muted + " break-all"}>
                {new Date(r.changedAt).toLocaleString()} · {r.actor}{" "}
                {r.restoredFrom
                  ? tr("↶ до #", "↶ before #") + r.restoredFrom
                  : ""}
              </span>
            </button>
          ))}
        </div>
        {failed ? (
          <p role="alert">
            {tr("Не удалось загрузить историю", "History unavailable")}
          </p>
        ) : loading ? (
          <p>…</p>
        ) : list.length === 0 ? (
          <p>{tr("Пока нет изменений", "No changes yet")}</p>
        ) : list.length % 50 === 0 && before !== list.at(-1)?.id ? (
          <Button onClick={() => setBefore(list.at(-1)?.id ?? 0)}>
            {tr("Ещё", "More")}
          </Button>
        ) : null}
      </Surface>
      {detail && detail.id === id ? (
        <Review key={id} detail={detail} tr={tr} onDone={reload} />
      ) : id !== 0 ? (
        <p>
          {detailFailed ? tr("Версия недоступна", "Revision unavailable") : "…"}
        </p>
      ) : null}
    </div>
  );
}
