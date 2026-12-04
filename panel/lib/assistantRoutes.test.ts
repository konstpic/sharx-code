import { readdirSync } from "node:fs";
import { join, relative } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";
import {
  assistantPage,
  assistantPages,
  assistantPath,
} from "./assistantScreen";
import { SETTINGS_TAB_IDS } from "./settingsTabs";

// Compare the assistant catalogue with Next's actual pages, including every exported settings tab.
const root = fileURLToPath(new URL("../app/panel/", import.meta.url));
function pagesIn(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((entry) => {
    if (entry.isDirectory()) return pagesIn(join(dir, entry.name));
    if (entry.name !== "page.tsx") return [];
    const route = relative(root, dir).split("\\").join("/");
    if (route === "settings/[tab]")
      return SETTINGS_TAB_IDS.map((tab) => "settings/" + tab);
    return route === "settings" ? [] : [route || "dashboard"];
  });
}
describe("panel route coverage", () => {
  for (const id of pagesIn(root))
    it(id, () => {
      expect(assistantPages([id])).toEqual([id]);
      const path = assistantPath(id);
      expect(path).toBeTruthy();
      expect(assistantPage("/" + path + "/")).toBe(id);
    });
});
