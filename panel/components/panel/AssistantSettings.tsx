"use client";
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import { AssistantWorkerSettings } from "./AssistantWorkerSettings";
import { useRbac } from "@/lib/rbac";

type Config = {
  mode: string;
  baseUrl: string;
  model: string;
  modelUrl: string;
  sha256: string;
};
type Status = Config & {
  enabled: boolean;
  configured: boolean;
  hasKey: boolean;
  environment: boolean;
  download: {
    state: string;
    file?: string;
    bytes?: number;
    size?: number;
    message?: string;
    digest?: string;
  };
};
const endpoint = (name: string) => panel("api/assistant/" + name);
const fieldClass =
  "mt-1 block w-full min-w-0 rounded-lg border border-[var(--border)] bg-[var(--bg-elevated)] px-3 py-2 text-[var(--fg)]";
const buttonClass =
  "min-h-10 rounded-lg border border-[var(--border)] px-3 text-sm font-medium disabled:opacity-50";
function configFrom(s: Status): Config {
  return {
    mode: s.mode,
    baseUrl: s.baseUrl,
    model: s.model,
    modelUrl: s.modelUrl,
    sha256: s.sha256,
  };
}

export function AssistantSettings() {
  const { t } = useTranslation();
  const { me } = useRbac();
  const [status, setStatus] = useState<Status>();
  const [draft, setDraft] = useState<Config>();
  const [key, setKey] = useState("");
  const [removeKey, setRemoveKey] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const reload = useCallback(async (reset: boolean) => {
    const r = await getJson<Status>(endpoint("status"));
    if (!r.success) throw Error(r.msg);
    setStatus(r.obj);
    if (reset) {
      setDraft(configFrom(r.obj));
      setKey("");
      setRemoveKey(false);
    }
  }, []);
  useEffect(() => {
    if (me?.super && !me.scoped)
      void reload(true).catch((e) => setError(String(e)));
  }, [me?.super, me?.scoped, reload]);
  useEffect(() => {
    if (status?.download.state !== "downloading") return;
    const timer = window.setInterval(
      () => void reload(false).catch((e) => setError(String(e))),
      2000,
    );
    return () => window.clearInterval(timer);
  }, [status?.download.state, reload]);
  if (!me?.super || me.scoped) return null;
  const dirty =
    !!status &&
    !!draft &&
    (JSON.stringify(draft) !== JSON.stringify(configFrom(status)) ||
      !!key ||
      removeKey);
  const patch = (k: keyof Config, v: string) => {
    setDraft(
      (s) => s && { ...s, [k]: v, ...(k === "modelUrl" ? { sha256: "" } : {}) },
    );
    setNotice("");
  };
  async function act(route: string, body: unknown, success?: string) {
    setBusy(true);
    setError("");
    setNotice("");
    try {
      const r = await postJson(endpoint(route), body, true);
      if (!r.success) throw Error(r.msg);
      await reload(true);
      window.dispatchEvent(new Event("sharx:assistant-settings"));
      if (success) setNotice(t(success));
    } catch (e) {
      setError(e instanceof Error ? e.message : t("assistant.unavailable"));
    } finally {
      setBusy(false);
    }
  }
  const dl = status?.download;
  return (
    <section className="col-span-full rounded-xl border border-[var(--border)] bg-[var(--bg-elevated)] p-4">
      <div className="flex items-center justify-between gap-3">
        <h3 className="font-semibold">{t("assistant.title")}</h3>
        <button
          type="button"
          className={buttonClass}
          role="switch"
          aria-label={t("assistant.title")}
          aria-checked={!!status?.enabled}
          disabled={busy || !status || dirty}
          onClick={() => void act("enable", { enabled: !status?.enabled })}
        >
          {t(status?.enabled ? "assistant.on" : "assistant.off")}
        </button>
      </div>
      {status && draft && (
        <div className="mt-3 space-y-3">
          <label className="block text-sm">
            {t("assistant.mode")}
            <select
              className={fieldClass}
              value={draft.mode}
              onChange={(e) => patch("mode", e.target.value)}
            >
              <option value="builtin">{t("assistant.localMode")}</option>
              <option value="remote">{t("assistant.apiMode")}</option>
              {status.environment && (
                <option value="env">{t("assistant.envMode")}</option>
              )}
            </select>
          </label>
          {draft.mode === "builtin" && (
            <>
              <p className="text-sm">{t("assistant.localHint")}</p>
              <label className="block text-sm">
                {t("assistant.modelUrl")}
                <input
                  type="url"
                  className={fieldClass}
                  value={draft.modelUrl}
                  onChange={(e) => patch("modelUrl", e.target.value)}
                />
              </label>
              <label className="block text-sm">
                {t("assistant.digest")}
                <input
                  className={fieldClass}
                  value={draft.sha256}
                  onChange={(e) => patch("sha256", e.target.value)}
                />
              </label>
              {status.mode === "builtin" && dl && (
                <div role="status" className="text-sm">
                  {t("assistant.download." + dl.state)} {dl.file}{" "}
                  {dl.bytes ? Math.round(dl.bytes / 1048576) + " MiB" : ""}{" "}
                  {dl.size && dl.size > 0
                    ? "/ " + Math.round(dl.size / 1048576) + " MiB"
                    : ""}{" "}
                  {dl.message}
                  {dl.digest && !draft.sha256 && (
                    <code className="block break-all">SHA-256 {dl.digest}</code>
                  )}
                  {dl.state === "downloading" && dl.size && dl.size > 0 ? (
                    <progress
                      className="block w-full"
                      max={dl.size}
                      value={dl.bytes || 0}
                    />
                  ) : null}
                  {dl.state === "error" && status.enabled && (
                    <button
                      type="button"
                      className={buttonClass}
                      disabled={busy || dirty}
                      onClick={() => void act("enable", { enabled: true })}
                    >
                      {t("retry")}
                    </button>
                  )}
                </div>
              )}
            </>
          )}
          {draft.mode === "remote" && (
            <>
              <div className="grid gap-3 md:grid-cols-2">
                <label className="block text-sm">
                  {t("assistant.baseUrl")}
                  <input
                    type="url"
                    className={fieldClass}
                    placeholder="https://models.example.org/v1"
                    value={draft.baseUrl}
                    onChange={(e) => patch("baseUrl", e.target.value)}
                  />
                </label>
                <label className="block text-sm">
                  {t("assistant.modelId")}
                  <input
                    className={fieldClass}
                    value={draft.model}
                    onChange={(e) => patch("model", e.target.value)}
                  />
                </label>
              </div>
              <label className="block text-sm">
                {t("assistant.apiKey")}
                <input
                  type="password"
                  autoComplete="new-password"
                  className={fieldClass}
                  value={key}
                  placeholder={
                    status.mode === "remote" &&
                    status.hasKey &&
                    status.baseUrl === draft.baseUrl
                      ? t("assistant.keySet")
                      : ""
                  }
                  onChange={(e) => {
                    setKey(e.target.value);
                    setRemoveKey(false);
                  }}
                />
              </label>
              {status.mode === "remote" && status.hasKey && (
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={removeKey}
                    onChange={(e) => {
                      setRemoveKey(e.target.checked);
                      setKey("");
                    }}
                  />
                  {t("assistant.removeKey")}
                </label>
              )}
              <p className="text-sm">{t("assistant.remoteHint")}</p>
            </>
          )}
          {draft.mode === "env" && (
            <p className="text-sm">
              {t("assistant.provider", { model: status.model })}{" "}
              {status.baseUrl}
            </p>
          )}
          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              className={buttonClass}
              disabled={busy || !dirty}
              onClick={() =>
                void act(
                  "provider",
                  {
                    ...draft,
                    ...(removeKey ? { key: "" } : key ? { key } : {}),
                  },
                  "assistant.configSaved",
                )
              }
            >
              {t("assistant.saveProvider")}
            </button>
            <button
              type="button"
              className={buttonClass}
              disabled={
                busy ||
                dirty ||
                !status.configured ||
                (draft.mode === "builtin" &&
                  (!status.enabled || dl?.state !== "ready"))
              }
              onClick={() => void act("test", {}, "assistant.providerVerified")}
            >
              {t("assistant.testProvider")}
            </button>
          </div>
        </div>
      )}
      {status && <AssistantWorkerSettings />}
      {busy && <p role="status">{t("assistant.working")}</p>}
      {notice && <p role="status">{notice}</p>}
      {error && <p role="alert">{error}</p>}
    </section>
  );
}
