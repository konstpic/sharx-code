"use client";

import { HeartPulse } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button, Input, Modal, useToast } from "@/components/ui";
import { getJson, postJson } from "@/lib/api";
import { probeDefaults, probeFields, probePatch, type FailoverProbe } from "@/lib/failoverProbe";
import { panel } from "@/lib/paths";
import { useCan } from "@/lib/rbac";

export function FailoverProbeEditor() {
  const { t, i18n } = useTranslation();
  const ru = i18n.language?.toLowerCase().startsWith("ru");
  const toast = useToast();
  const canRead = useCan("settings:read");
  const canUpdate = useCan("settings:update");
  const [initial, setInitial] = useState<FailoverProbe | null>(null);
  const [draft, setDraft] = useState<FailoverProbe | null>(null);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  if (!canRead) return null;

  const title = ru ? "Проверка JSON Failover" : "JSON Failover probe";
  const labels = ru
    ? { destination: "URL проверки", interval: "Интервал", timeout: "Тайм-аут" }
    : { destination: "Probe URL", interval: "Interval", timeout: "Timeout" };
  const path = panel("setting/failover-probe");
  const load = async () => {
    setLoading(true);
    try {
      const r = await getJson<FailoverProbe>(path);
      if (!r.success || !r.obj) {
        toast.error(r.msg || t("fail"));
        return;
      }
      setInitial(r.obj);
      setDraft(r.obj);
    } catch {
      toast.error(t("fail"));
    } finally {
      setLoading(false);
    }
  };

  const patch = initial && draft ? probePatch(initial, draft) : {};
  const dirty = Object.keys(patch).length > 0;
  const save = async () => {
    if (!canUpdate || !dirty || saving) return;
    setSaving(true);
    try {
      const r = await postJson(path, patch, true);
      if (!r.success) {
        toast.error(r.msg || t("fail"));
        return;
      }
      toast.success(ru ? "Параметры проверки сохранены" : "Probe settings saved");
      setDraft(null);
    } catch {
      toast.error(t("fail"));
    } finally {
      setSaving(false);
    }
  };

  return (
    <>
      <Button variant="secondary" className="!gap-2" loading={loading} onClick={() => void load()}>
        <HeartPulse size={16} />
        {title}
      </Button>
      {draft ? (
        <Modal
          open
          width={540}
          title={title}
          onClose={() => !saving && setDraft(null)}
          footer={
            <div className="flex justify-end gap-2">
              <Button variant="secondary" disabled={saving} onClick={() => setDraft(null)}>
                {canUpdate ? t("cancel") : t("close")}
              </Button>
              {canUpdate ? (
                <Button variant="primary" loading={saving} disabled={!dirty} onClick={() => void save()}>
                  {t("confirm")}
                </Button>
              ) : null}
            </div>
          }
        >
          <div className="flex flex-col gap-4 text-sm">
            <p className="text-[var(--fg-muted)]">
              {ru
                ? "Общие настройки для всех пулов JSON Failover. После обновления подписки клиенты проверяют доступность маршрутов по этому URL. Адрес виден подписчикам, не добавляйте секреты."
                : "Shared by all JSON Failover pools. After a subscription refresh, clients use this URL to check route availability. Subscribers can see the URL, so keep secrets out of it."}
            </p>
            <div className="grid grid-cols-2 gap-3">
              {probeFields.map((key) => (
                <label key={key} className={key === "destination" ? "col-span-2" : undefined}>
                  <span className="mb-1.5 block text-xs font-medium text-[var(--fg-muted)]">{labels[key]}</span>
                  <Input
                    value={draft[key]}
                    placeholder={probeDefaults[key]}
                    readOnly={!canUpdate}
                    disabled={saving}
                    onChange={(e) => setDraft({ ...draft, [key]: e.target.value })}
                  />
                </label>
              ))}
            </div>
            <p className="text-xs text-[var(--fg-muted)]">
              {ru
                ? "Выберите HTTP(S) URL с ответом 204 на HEAD. Укажите время с единицами, например 60s или 1m30s. Очистите поле, чтобы вернуть значение по умолчанию."
                : "Use an HTTP(S) URL that returns 204 for HEAD. Include time units such as 60s or 1m30s. Clear a field to restore its default."}
            </p>
          </div>
        </Modal>
      ) : null}
    </>
  );
}
