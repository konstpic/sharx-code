"use client";

import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { getJson } from "@/lib/api";
import { copyTextToClipboard } from "@/lib/copyToClipboard";
import { panel } from "@/lib/paths";

// The URL belongs to the signed-in operator. Keep it out of chat history and model input.
export function AssistantSubscription({ clientId }: { clientId: number }) {
  const { t } = useTranslation();
  const [url, setUrl] = useState("");
  const [failed, setFailed] = useState(false);
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    let mounted = true;
    setUrl("");
    setFailed(false);
    setCopied(false);
    async function load() {
      try {
        const r = await getJson<{ subscriptionUrl?: string }>(panel(`client/get/${clientId}`));
        if (!r.success || !r.obj.subscriptionUrl) throw new Error();
        const feed = new URL(r.obj.subscriptionUrl);
        if (!["http:", "https:"].includes(feed.protocol) || feed.username || feed.password)
          throw new Error();
        if (mounted) setUrl(feed.href);
      } catch {
        if (mounted) setFailed(true);
      }
    }
    void load();
    return () => { mounted = false; };
  }, [clientId]);

  if (failed) return <span role="alert">{t("assistant.subscriptionUnavailable")}</span>;
  if (!url) return <span role="status">{t("loading")}</span>;
  return (
    <div className="mt-1 space-y-1">
      <input
        readOnly
        aria-label={t("assistant.subscriptionLink")}
        value={url}
        onFocus={(e) => e.currentTarget.select()}
        className="w-full rounded-md border border-[var(--border)] bg-[var(--bg-elevated)] px-2 py-1.5"
      />
      <button type="button" className="min-h-10 underline" onClick={async () => {
        try { await copyTextToClipboard(url); setCopied(true); }
        catch { setCopied(false); }
      }}>{t(copied ? "copied" : "copy")}</button>
    </div>
  );
}
