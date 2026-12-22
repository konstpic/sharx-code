import { expect, it } from "vitest";
import { parseProxyLink } from "./parseProxyLink";
import { newOutboundRow, parseOutboundsSection, serializeOutboundsSection } from "./xrayOutboundForm";

it.each(["vmess", "vless", "http", "socks", "shadowsocks", "trojan"])("creates flat %s settings for both releases", (p) => {
  expect(newOutboundRow(p).raw.settings).toMatchObject({ address: "127.0.0.1", port: expect.any(Number) });
});

it("keeps the original endpoint of an existing nested profile", () => {
  const list = [{ protocol: "vless", tag: "legacy", settings: { vnext: [{ address: "example.org", port: 443, users: [{ id: "test" }] }] } }];
  const decoded = parseOutboundsSection(JSON.stringify(list));
  expect(JSON.parse(serializeOutboundsSection(decoded.rows ?? []))).toEqual(list);
});

it("imports VLESS without losing encryption", () => {
  const vless = parseProxyLink("vless://test@example.org:443?encryption=test-value");
  expect(vless?.raw.settings).toMatchObject({address:"example.org",id:"test",encryption:"test-value"});
});

it("imports XHTTP headers preserving literal percent escapes", () => {
  const headers = { "X-Demo": "a%20b & c" };
  const extra = encodeURIComponent(JSON.stringify({ headers }));
  const parsed = parseProxyLink("vless://test@example.org:443?type=xhttp&extra=" + extra);
  expect(parsed?.raw.streamSettings).toMatchObject({ xhttpSettings: { extra: { headers } } });
});
