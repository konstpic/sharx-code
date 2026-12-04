import { afterEach, beforeEach, expect, it, vi } from "vitest";

vi.mock("./uiPrefs", () => ({ getUiPref: vi.fn() }));
vi.mock("./api", () => ({ postJson: vi.fn() }));

import { getUiPref } from "./uiPrefs";
import { postJson } from "./api";
import {
  applyAssistantTheme,
  assistantThemeRequest,
  savedAssistantTheme,
} from "./assistantTheme";

const values = new Map<string, string>();
beforeEach(() => {
  vi.resetAllMocks();
  values.clear();
  vi.stubGlobal("window", { dispatchEvent: vi.fn() });
  vi.stubGlobal("document", {
    documentElement: {
      setAttribute: (key: string, value: string) => values.set(key, value),
      getAttribute: (key: string) => values.get(key) ?? null,
      removeAttribute: (key: string) => values.delete(key),
    },
    querySelector: () => null,
  });
});
afterEach(() => vi.unstubAllGlobals());

it("offers the real installed presets for unspecified, named, light and dark requests", () => {
  expect(assistantThemeRequest("choose")).toEqual({ kind: "choose" });
  expect(assistantThemeRequest("current")).toEqual({ kind: "current" });
  expect(assistantThemeRequest("list")).toEqual({ kind: "list" });
  expect(assistantThemeRequest("starWars")).toEqual({
    kind: "set",
    target: "starWars",
  });
  expect(assistantThemeRequest("light")).toEqual({
    kind: "set",
    target: "vision",
  });
  expect(assistantThemeRequest("dark")).toEqual({
    kind: "set",
    target: "midnight",
  });
  expect(assistantThemeRequest("sunset")).toBeNull(); // old translation, no gallery preset
});

it("retains a failed read instead of displaying the default as observed state", async () => {
  vi.mocked(getUiPref).mockResolvedValue(null);
  expect(await savedAssistantTheme()).toBeNull();
});

it("checks persisted preference independently from the authenticated write and applies the native palette", async () => {
  vi.mocked(getUiPref)
    .mockResolvedValueOnce("web")
    .mockResolvedValueOnce("vision");
  vi.mocked(postJson).mockResolvedValue({
    success: true,
    msg: "",
    obj: { value: "vision" },
  });
  expect(await applyAssistantTheme("web", "vision")).toBe("saved");
  expect(postJson).toHaveBeenCalledWith(
    "/panel/api/assistant/theme",
    { before: "web", value: "vision" },
    true,
  );
  expect(values.get("data-panel-theme")).toBe("vision");
  expect(values.get("data-theme")).toBe("light");
});

it("preserves an intervening change by another administrator", async () => {
  vi.mocked(getUiPref).mockResolvedValue("ember");
  expect(await applyAssistantTheme("web", "vision")).toBe("stale");
  expect(postJson).not.toHaveBeenCalled();
  expect(values.size).toBe(0);
});

it("does not apply an unverified theme or report a stale success", async () => {
  vi.mocked(getUiPref)
    .mockResolvedValueOnce("web")
    .mockResolvedValueOnce("ember");
  vi.mocked(postJson).mockResolvedValue({
    success: true,
    msg: "",
    obj: { value: "vision" },
  });
  expect(await applyAssistantTheme("web", "vision")).toBe("unverified");
  expect(values.size).toBe(0);
});
