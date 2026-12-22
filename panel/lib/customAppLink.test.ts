import { describe, expect, it } from "vitest";
import { customAppLink } from "./customAppLink";
import { buildAppsBlock, readApps, resolveNodeApps } from "./subLayout/apps";
import { buildLayoutContext } from "./subLayout/context";

const url = "https://example.org/sub/demo?a=1&b=2";
const data = { subscriptionUrl: url, subscriptionJsonUrl: "https://example.org/json/demo", links: ["vless://test"] };
describe("custom app imports", () => {
  it("supports raw, encoded, and Base64 payloads without recursive expansion", () => {
    expect(customAppLink("client+test://add/{url}", { url: url + "$&{urlJson}" })).toBe("client+test://add/" + url + "$&{urlJson}");
    expect(customAppLink("client:import?url={urlEncoded}", { url })).toBe("client:import?url=" + encodeURIComponent(url));
    expect(customAppLink("app://{b64Url}", { url })).toBe("app://" + btoa(url));
    expect(customAppLink("app://add/{urlJson}", { url })).toBe("");
  });
  it.each(["javaScript:alert(1)", "java\tscript:alert(1)", "data:text/html,test", "file:///test", "//bad", "intent://x", "app://{unknown}", "app://{constructor}"])("rejects %s", template => {
    expect(customAppLink(template, { url })).toBe("");
  });
  it("retains two distinct buttons through save, config fill and URL resolution", () => {
    const apps = [
      { app: "custom", label: "One", deepLinkTemplate: "one://{urlJsonEncoded}" },
      { app: "custom", label: "Two", deepLinkTemplate: "two://{firstLinkEncoded}" },
    ];
    const manual = readApps({ apps });
    const saved = readApps(JSON.parse(JSON.stringify(manual)));
    const block = buildAppsBlock(saved.apps);
    const ctx = buildLayoutContext(data, { addToApp: block, preview: true });
    const buttons = resolveNodeApps(saved, data, [], []);
    expect(buttons.map(b => b.href)).toEqual(["one://" + encodeURIComponent(data.subscriptionJsonUrl), "two://vless%3A%2F%2Ftest"]);
    expect(new Set(buttons.map(b => b.id)).size).toBe(2);
    expect(ctx.apps).toMatchObject(apps.map(a => ({ customTemplate: a.deepLinkTemplate })));
    expect(resolveNodeApps({ ...saved, source: "config" }, data, [], ctx.apps)).toEqual(buttons);
  });
});
