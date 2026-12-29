"use client";
import { useEffect, useState } from "react";
import { History as HistoryIcon, Undo2 } from "lucide-react";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import { useCan } from "@/lib/rbac";
import { Button, ConfirmDialog, useToast } from "@/components/ui";
import { Surface } from "@/components/panel";
import {
  settingsDiff,
  type SettingPreview,
  type SettingEntry,
} from "./settingsModel";
import type { Translate } from "./History";

const muted = "text-xs text-[var(--fg-muted)]";
function FieldChange({
  name,
  from,
  to,
}: {
  name: string;
  from: unknown;
  to: unknown;
}) {
  return (
    <div className="min-w-0 flex-1 break-all font-mono text-xs">
      <div className="font-semibold">{name}</div>
      <div className="mt-1 flex flex-wrap gap-x-4 gap-y-1">
        <span className="text-rose-500">− {JSON.stringify(from)}</span>
        <span className="text-emerald-500">+ {JSON.stringify(to)}</span>
      </div>
    </div>
  );
}

function Preview({
  row,
  tr,
  done,
}: {
  row: SettingPreview;
  tr: Translate;
  done: () => void;
}) {
  const { keys, initial, later } = settingsDiff(row);
  const [selected, setSelected] = useState(initial);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const canRestore = useCan(["settings:update", "settings:security"]);
  const toast = useToast();
  async function restore() {
    if (busy || !selected.length) return;
    setBusy(true);
    try {
      const res = await postJson(
        panel("setting/history/" + row.id + "/restore"),
        { currentHash: row.currentHash, fields: selected },
        true,
      );
      if (!res.success) throw new Error();
      toast.success(
        tr(
          "Выбранные параметры восстановлены. Для сетевых настроек может понадобиться перезапуск панели.",
          "Selected settings restored. Network settings may require a panel restart.",
        ),
      );
      if (selected.includes("multiNodeMode")) {
        window.dispatchEvent(new Event("sharx:deployment-mode"));
      }
      done();
    } catch {
      toast.error(
        tr(
          "Не удалось восстановить параметры. Обновите историю и сверьте изменения.",
          "Restore failed. Refresh history and review the changes.",
        ),
      );
    } finally {
      setConfirm(false);
      setBusy(false);
    }
  }
  return (
    <Surface className="min-w-0 space-y-3">
      <h3 className="text-sm font-semibold">
        {tr("Изменения", "Changes")} #{row.id}
      </h3>
      <div className="max-h-60 divide-y divide-[var(--border)] overflow-y-auto rounded-xl border border-[var(--border)]">
        {row.fields.map((k) => (
          <div key={k} className="p-3">
            {Object.hasOwn(row.before, k) &&
            row.after &&
            Object.hasOwn(row.after, k) ? (
              <FieldChange name={k} from={row.before[k]} to={row.after[k]} />
            ) : (
              <p className={muted + " break-all"}>
                <code>{k}</code> ·{" "}
                {tr(
                  "Защищённое поле. Доступен только факт изменения",
                  "Protected field. Only the change was recorded",
                )}
              </p>
            )}
          </div>
        ))}
      </div>
      <h3 className="text-sm font-semibold">
        {tr("Что изменит откат", "Restore preview")}
      </h3>
      <p className={muted}>
        {tr(
          "Слева текущее значение, справа значение до этой записи. Изменения других полей оставлены без отметки.",
          "Current values on the left, values before this save on the right. Changes to other fields start unchecked.",
        )}
      </p>
      {!keys.length ? (
        <p className={muted}>
          {tr(
            "Доступные параметры уже совпадают со снимком.",
            "Available values already match this snapshot.",
          )}
        </p>
      ) : (
        <div className="max-h-72 overflow-y-auto rounded-xl border border-[var(--border)]">
          {[initial, later].map((group, i) =>
            group.length ? (
              <div key={i}>
                {i === 1 && (
                  <div className={muted + " bg-[var(--surface-strong)] p-2"}>
                    {tr(
                      "Другие изменения после снимка",
                      "Other changes since this snapshot",
                    )}
                  </div>
                )}
                {group.map((k) => (
                  <label
                    key={k}
                    className="flex items-start gap-3 border-b border-[var(--border)] p-3 last:border-0"
                  >
                    {canRestore && (
                      <input
                        type="checkbox"
                        className="mt-1 accent-[var(--accent)]"
                        checked={selected.includes(k)}
                        onChange={(event) =>
                          setSelected(
                            event.target.checked
                              ? [...selected, k]
                              : selected.filter((name) => name !== k),
                          )
                        }
                      />
                    )}
                    <FieldChange
                      name={k}
                      from={row.current[k]}
                      to={row.before[k]}
                    />
                  </label>
                ))}
              </div>
            ) : null,
          )}
        </div>
      )}
      {canRestore && keys.length > 0 && (
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => setConfirm(true)} disabled={!selected.length}>
            <Undo2 size={15} />
            {tr("Восстановить", "Restore")} · {selected.length}
          </Button>
          <Button
            variant="ghost"
            onClick={() =>
              setSelected(selected.length === keys.length ? [] : keys)
            }
          >
            {selected.length === keys.length
              ? tr("Снять выбор", "Deselect all")
              : tr("Выбрать всё", "Select all")}
          </Button>
        </div>
      )}
      <ConfirmDialog
        danger
        open={confirm}
        loading={busy}
        onCancel={() => setConfirm(false)}
        onConfirm={restore}
        title={
          tr("Восстановить параметры", "Restore settings") +
          " · " +
          selected.length +
          "?"
        }
        description={tr(
          "Панель сохранит новую версию. Изменения портов и адресов могут повлиять на доступ после перезапуска.",
          "The panel will save a new revision. Port and address changes can affect access after restart.",
        )}
        confirmLabel={tr("Восстановить", "Restore")}
        cancelLabel={tr("Отмена", "Cancel")}
      >
        <div className="max-h-56 space-y-3 overflow-y-auto pt-3">
          {selected.map((k) => (
            <FieldChange
              key={k}
              name={k}
              from={row.current[k]}
              to={row.before[k]}
            />
          ))}
        </div>
      </ConfirmDialog>
    </Surface>
  );
}
export function SettingsHistory({
  tr,
  done,
}: {
  tr: Translate;
  done: () => void;
}) {
  const [rows, setRows] = useState<SettingEntry[]>();
  const [failed, setFailed] = useState(false);
  const [id, setId] = useState<number>();
  const [row, setRow] = useState<SettingPreview>();
  const [detailFailed, setDetailFailed] = useState(false);
  useEffect(() => {
    let active = true;
    getJson<SettingEntry[]>(panel("setting/history"))
      .then((r) => {
        if (!r.success) throw new Error();
        if (active) setRows(r.obj);
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
    };
  }, []);
  useEffect(() => {
    let active = true;
    setRow(undefined);
    setDetailFailed(false);
    if (id)
      getJson<SettingPreview>(panel("setting/history/" + id))
        .then((r) => {
          if (!r.success) throw new Error();
          if (active) setRow(r.obj);
        })
        .catch(() => {
          if (active) setDetailFailed(true);
        });
    return () => {
      active = false;
    };
  }, [id]);
  return (
    <div
      data-assistant-manual="true"
      className="grid items-start gap-3 lg:grid-cols-[minmax(18rem,2fr)_minmax(0,3fr)]"
    >
      <Surface className="min-w-0 space-y-3">
        <h3 className="flex items-center gap-2 font-semibold">
          <HistoryIcon size={16} />
          {tr("Настройки панели", "Panel settings")}
        </h3>
        <p className={muted + " leading-relaxed"}>
          {tr(
            "Последние 30 сохранений. Для секретов, закрытых адресов и заголовков записываем только факт изменения. Параметры окружения управляются на сервере.",
            "Last 30 saves. Secrets, private URLs and headers are tracked by name only. The host manages environment overrides.",
          )}
        </p>
        {failed ? (
          <p role="alert">{tr("История недоступна", "History unavailable")}</p>
        ) : !rows ? (
          <p>…</p>
        ) : !rows.length ? (
          <p>{tr("Пока нет изменений", "No changes yet")}</p>
        ) : (
          <div className="max-h-[55vh] overflow-auto">
            {rows.map((r) => (
              <button
                key={r.id}
                aria-pressed={id === r.id}
                className={
                  "block w-full rounded-xl p-3 text-left hover:bg-[var(--surface-strong)] " +
                  (r.id === id
                    ? "bg-[var(--surface-strong)] ring-1 ring-inset ring-[var(--accent)]"
                    : "")
                }
                onClick={() => setId(id === r.id ? undefined : r.id)}
              >
                <div className="truncate text-sm font-medium">
                  #{r.id} · {r.actor}{" "}
                  {r.restoredFrom
                    ? tr("↶ до #", "↶ before #") + r.restoredFrom
                    : ""}
                </div>
                <div className={muted + " my-1"}>
                  {new Date(r.changedAt).toLocaleString()} ·{" "}
                  {tr("Полей", "Fields")} {r.fields.length}
                </div>
                <div className={muted + " truncate font-mono"}>
                  {r.fields.join(", ")}
                </div>
              </button>
            ))}
          </div>
        )}
      </Surface>
      {row && row.id === id ? (
        <Preview key={id} row={row} tr={tr} done={done} />
      ) : id ? (
        <p>
          {detailFailed ? tr("Версия недоступна", "Revision unavailable") : "…"}
        </p>
      ) : null}
    </div>
  );
}
