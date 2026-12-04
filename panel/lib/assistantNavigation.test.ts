import { afterEach, expect, it, vi } from "vitest";
import { followAssistantPage, isAssistantNavigation } from "./assistantNavigation";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it("suppresses first-visit help only on the page opened by the assistant", () => {
  vi.useFakeTimers();
  const location = { pathname: "/private/panel/clients/", assign: vi.fn() };
  const storage = new Map<string, string>();
  vi.stubGlobal("window", { __SHARX_BASE_PATH__: "/private", location });
  vi.stubGlobal("sessionStorage", {
    setItem: (key: string, value: string) => storage.set(key, value),
    getItem: (key: string) => storage.get(key) ?? null,
  });

  expect(isAssistantNavigation()).toBe(false);
  followAssistantPage("panel/nodes/balancers");
  expect(location.assign).toHaveBeenCalledWith("/private/panel/nodes/balancers/");
  expect(isAssistantNavigation()).toBe(false);
  location.pathname = "/private/panel/nodes/balancers/";
  expect(isAssistantNavigation()).toBe(true);
  vi.advanceTimersByTime(16000);
  expect(isAssistantNavigation()).toBe(false);
});

it("opens the reviewed access tab under the configured panel path", () => {
  const location = { pathname: "/private/panel/access/", assign: vi.fn() };
  vi.stubGlobal("window", { __SHARX_BASE_PATH__: "/private", location });
  followAssistantPage("panel/access", "orgs");
  expect(location.assign).toHaveBeenCalledWith("/private/panel/access/?tab=orgs");
});
