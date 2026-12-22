export const CUSTOM_APP_EXAMPLE = "myapp://import?url={urlEncoded}";

type AppLinkValues = {
  url: string;
  urlJson?: string;
  firstLink?: string;
  happEncrypted?: string;
  v2raytunEncrypted?: string;
  incyEncrypted?: string;
};

function base64(value: string) {
  return typeof btoa === "function"
    ? btoa(unescape(encodeURIComponent(value)))
    : Buffer.from(value, "utf8").toString("base64");
}

function hasControls(value: string) {
  return Array.from(value).some((c) => c.charCodeAt(0) < 32 || c.charCodeAt(0) === 127);
}

// Keep substitution single-pass. A client URL may itself contain braces or $&.
export function customAppLink(template: string, values: AppLinkValues): string {
  const pattern = template.trim();
  if (!pattern || hasControls(pattern)) return "";
  const variables: Record<string, string> = {
    ...values,
    urlEncoded: encodeURIComponent(values.url),
    urlJsonEncoded: encodeURIComponent(values.urlJson || ""),
    b64Url: base64(values.url),
    firstLinkEncoded: encodeURIComponent(values.firstLink || ""),
  };
  let valid = true;
  const href = pattern.replace(/\{([^{}]*)\}|[{}]/g, (_, key: string) => {
    const value = Object.hasOwn(variables, key) ? variables[key] : "";
    if (!value) valid = false;
    return value || "";
  });
  if (!valid || hasControls(href)) return "";
  // Legacy custom buttons may be a bare subscription path.
  if (/^\/(?![\\/])/.test(href)) return href;
  const scheme = /^([a-z][a-z\d+.-]*):./i.exec(href)?.[1]?.toLowerCase();
  if (!scheme || /^(javascript|vbscript|data|file|blob|filesystem|about|chrome|resource|view-source|intent)$/.test(scheme)) return "";
  try {
    new URL(href);
    return href;
  } catch {
    return "";
  }
}
