"use client";

import { ImagePlus, Smartphone, X } from "lucide-react";
import { useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { APP_LOGO_ACCEPT, appLogoSrc, encodeAppLogo } from "@/lib/subscriptionAppIcons";

type Props = { value?: string; fallback?: string; onChange: (value: string) => void };

export function AppLogoField({ value = "", fallback, onChange }: Props) {
  const { t } = useTranslation();
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState(false);
  const src = appLogoSrc(value || fallback);
  const inline = /^data:/i.test(value.trim());
  const remove = t("subBuilder.appLogo.reset", { defaultValue: "Reset logo" });
  async function upload(file: File) {
    setFailed(false);
    setBusy(true);
    try {
      const encoded = await encodeAppLogo(file);
      if (input.current) onChange(encoded);
    } catch {
      setFailed(true);
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="min-w-0 space-y-1.5 text-xs text-[var(--fg-muted)]">
      <span>{t("subBuilder.appLogo.title", { defaultValue: "App logo" })}</span>
      <div className="flex items-center gap-2">
        <span className="grid size-9 shrink-0 place-items-center overflow-hidden rounded-lg border border-[var(--border)]">
          {/* eslint-disable-next-line @next/next/no-img-element */}
          {src ? <img src={src} alt="" className="size-full object-contain" referrerPolicy="no-referrer" /> : <Smartphone size={16} />}
        </span>
        <input ref={input} hidden type="file" accept={APP_LOGO_ACCEPT} onChange={(e) => {
          const file = e.target.files?.[0];
          e.target.value = "";
          if (file) void upload(file);
        }} />
        <button type="button" aria-describedby={id} disabled={busy} onClick={() => input.current?.click()}
          className="flex items-center gap-1.5 rounded-lg border border-[var(--border)] px-2 py-1.5 text-[var(--fg)] hover:bg-[var(--bg-elevated)] disabled:opacity-50">
          <ImagePlus size={14} />
          {t("subBuilder.appLogo.upload", { defaultValue: "Choose file" })}
        </button>
        {value ? <button type="button" title={remove} aria-label={remove} className="p-1.5" disabled={busy} onClick={() => { setFailed(false); onChange(""); }}><X size={15} /></button> : null}
      </div>
      <p id={id} className="text-[11px]">{t("subBuilder.appLogo.hint", { defaultValue: "PNG, JPEG or WebP up to 2 MB. Resized to fit 128 × 128 px." })}</p>
      {!inline ? <input aria-label={t("subBuilder.appLogo.url", { defaultValue: "Logo URL" })} value={value}
        disabled={busy} placeholder="https://…/logo.png" onChange={(e) => { setFailed(false); onChange(e.target.value); }}
        className="w-full rounded-lg border border-[var(--border)] bg-[var(--surface)] px-2 py-1.5 text-[var(--fg)]" /> : null}
      {failed || (value && !src) ? <p role="alert" className="text-red-500">{t("subBuilder.appLogo.error", { defaultValue: "Check the image format, size or URL." })}</p> : null}
    </div>
  );
}
