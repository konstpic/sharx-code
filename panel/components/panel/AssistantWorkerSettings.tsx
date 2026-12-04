"use client";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";

type WorkerTarget = {
  name: string;
  apiUrl: string;
  publicHost: string;
  publicPort: number;
};
type WorkerSettings = { target: WorkerTarget; saved: boolean };
const endpoint = () => panel("api/assistant/prepared-worker");

export function AssistantWorkerSettings() {
  const { t } = useTranslation();
  const [opened, setOpened] = useState(false);
  const [state, setState] = useState<WorkerSettings>();
  const [target, setTarget] = useState<WorkerTarget>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState(false);
  useEffect(() => {
    if (!opened) return;
    let current = true;
    void getJson<WorkerSettings>(endpoint())
      .then((r) => {
        if (!r.success) throw Error(r.msg);
        if (current) {
          setState(r.obj);
          setTarget(r.obj.target);
        }
      })
      .catch((e) => {
        if (current) setError(String(e));
      });
    return () => {
      current = false;
    };
  }, [opened]);

  async function save(useEnvironment: boolean) {
    setBusy(true);
    setError("");
    setSaved(false);
    try {
      const r = await postJson(
        endpoint(),
        useEnvironment ? { useEnvironment: true } : { target },
        true,
      );
      if (!r.success) throw Error(r.msg);
      const refreshed = await getJson<WorkerSettings>(endpoint());
      if (!refreshed.success) throw Error(refreshed.msg);
      setState(refreshed.obj);
      setTarget(refreshed.obj.target);
      setSaved(true);
    } catch (e) {
      setError(String(e));
    } finally {
      setBusy(false);
    }
  }

  const dirty =
    state && target && JSON.stringify(state.target) !== JSON.stringify(target);
  return (
    <details
      className="mt-4 border-t border-[var(--border)] pt-3"
      data-assistant-manual="true"
      onToggle={(event) => {
        if (event.currentTarget.open) setOpened(true);
      }}
    >
      <summary className="cursor-pointer font-medium">
        {t("assistant.workerSetup")}
      </summary>
      <p className="my-2 text-sm text-[var(--fg-muted)]">
        {t("assistant.workerSetupHint")}
      </p>
      {target && (
        <fieldset disabled={busy} className="grid gap-3 sm:grid-cols-2">
          {(["name", "apiUrl", "publicHost", "publicPort"] as const).map(
            (key) => (
              <label className="text-sm" key={key}>
                {t("assistant.workerField." + key)}
                <input
                  type={
                    key === "publicPort"
                      ? "number"
                      : key === "apiUrl"
                        ? "url"
                        : "text"
                  }
                  min={key === "publicPort" ? 1 : undefined}
                  max={key === "publicPort" ? 65535 : undefined}
                  value={
                    key === "publicPort" && !target.publicPort
                      ? ""
                      : target[key]
                  }
                  className="mt-1 block w-full min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-elevated)] px-3 py-2 text-[var(--fg)]"
                  onChange={(e) => {
                    setTarget({
                      ...target,
                      [key]:
                        key === "publicPort"
                          ? Number(e.target.value)
                          : e.target.value,
                    });
                    setSaved(false);
                    setError("");
                  }}
                />
              </label>
            ),
          )}
          <div className="col-span-full flex flex-wrap gap-2">
            <button
              type="button"
              className="min-h-10 rounded-lg border border-[var(--border)] px-3 text-sm disabled:opacity-50"
              disabled={
                !dirty ||
                !target.name.trim() ||
                !target.apiUrl.trim() ||
                !target.publicHost.trim() ||
                target.publicPort < 1 ||
                target.publicPort > 65535
              }
              onClick={() => void save(false)}
            >
              {t("save")}
            </button>
            {state?.saved && (
              <button
                type="button"
                className="min-h-10 rounded-lg border border-[var(--border)] px-3 text-sm"
                onClick={() => void save(true)}
              >
                {t("assistant.workerUseEnv")}
              </button>
            )}
          </div>
        </fieldset>
      )}
      {!target && !error && <p role="status">{t("loading")}</p>}
      {saved && <p role="status">{t("assistant.workerSaved")}</p>}
      {error && <p role="alert">{error}</p>}
    </details>
  );
}
