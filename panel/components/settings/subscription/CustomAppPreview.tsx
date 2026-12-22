"use client";

import { useTranslation } from "react-i18next";
import { customAppLink, CUSTOM_APP_EXAMPLE } from "@/lib/customAppLink";

export function CustomAppPreview({ template }: { template?: string }) {
  const { t } = useTranslation();
  const link = customAppLink(template?.trim() || "{url}", {
    url: "https://example.org/sub/demo",
    urlJson: "https://example.org/json/demo",
    firstLink: "vless://demo@example.org:443",
    happEncrypted: "happ://crypt4/demo",
    v2raytunEncrypted: "v2raytun://crypt/demo",
    incyEncrypted: "incy://crypt1/demo",
  });
  return (
    <div className="min-w-0 space-y-1 break-words text-[11px] text-[var(--fg-muted)] sm:col-span-2">
      <p>{t("subBuilder.customApps.hint", { defaultValue: "Enter the app’s scheme and import template. An empty field opens the subscription URL." })}</p>
      <code className="block break-all">{CUSTOM_APP_EXAMPLE}</code>
      <p>{"{url} {urlEncoded} {b64Url} {urlJson} {urlJsonEncoded} {firstLink} {firstLinkEncoded}"}</p>
      {link ? (
        <p>{t("subBuilder.customApps.preview", { defaultValue: "Example with sample data" })} <code className="block break-all text-[var(--fg)]">{link}</code></p>
      ) : (
        <p role="alert" className="text-[var(--danger)]">{t("subBuilder.customApps.invalid", { defaultValue: "Check the scheme and placeholders. Invalid links are hidden." })}</p>
      )}
    </div>
  );
}
