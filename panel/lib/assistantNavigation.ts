import { linkP } from "@/lib/paths";

const key = "sharx.assistant.navigation";

export function followAssistantPage(page: string) {
  const path = linkP(page);
  try {
    // Keep the user's first-visit tutorial available for a later manual visit.
    sessionStorage.setItem(
      key,
      JSON.stringify({ path, expires: Date.now() + 15000 }),
    );
  } catch {
    /* Navigation remains available when tab storage is blocked. */
  }
  window.location.assign(path);
}

export function isAssistantNavigation() {
  try {
    const route = JSON.parse(sessionStorage.getItem(key) ?? "null");
    return (
      route?.path === window.location.pathname && route.expires > Date.now()
    );
  } catch {
    return false;
  }
}
