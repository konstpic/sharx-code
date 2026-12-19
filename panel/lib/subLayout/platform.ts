/** Visitor operating system, as exposed to layouts through `page.platform`. */
export type VisitorPlatform = "ios" | "android" | "windows" | "macos" | "linux" | "other";

/** Maps a user-agent string to the same platform ids used by APP_CATALOG. */
export function detectPlatform(ua: string, maxTouchPoints = 0): VisitorPlatform {
  const s = ua || "";
  if (/Android/i.test(s)) return "android";
  if (/iPhone|iPad|iPod/i.test(s)) return "ios";
  // iPadOS 13+ reports a desktop Macintosh UA; touch points expose it.
  if (/Mac OS X|Macintosh/i.test(s) && maxTouchPoints > 1) return "ios";
  if (/Windows/i.test(s)) return "windows";
  if (/Mac OS X|Macintosh/i.test(s)) return "macos";
  if (/Linux/i.test(s)) return "linux";
  return "other";
}

/** Platform of the current visitor (client components only; "other" during SSR). */
export function visitorPlatform(): VisitorPlatform {
  if (typeof navigator === "undefined") return "other";
  return detectPlatform(navigator.userAgent || "", navigator.maxTouchPoints || 0);
}
