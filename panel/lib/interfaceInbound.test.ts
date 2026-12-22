import { describe, expect, it } from "vitest";
import { buildInterfaceInbound, interfaceForm } from "./interfaceInbound";

describe("interface inbounds", () => {
  it("keeps TLS files and a custom MASQUE path across edits", () => {
    const form = interfaceForm("masque");
    expect(buildInterfaceInbound("masque", form).error).toBeTruthy();
    Object.assign(form, { cert: "/cert.pem", key: "/key.pem", path: "/ip/" });
    const first = buildInterfaceInbound("masque", form);
    expect(first.error).toBeUndefined();
    expect(JSON.parse(first.stream!).tlsSettings.alpn).toEqual(["h3"]);
    expect(interfaceForm("masque", first.settings, first.stream)).toMatchObject({
      cert: "/cert.pem", key: "/key.pem", path: "/ip/",
    });
    form.prefixes = "10.0.0.1/24,10.1.0.1/24";
    expect(buildInterfaceInbound("masque", form).error).toBeTruthy();
  });
  it("leaves automatic routing off and preserves existing TUN options", () => {
    const form = interfaceForm("tun", '{"name":"utun51"}');
    const result = buildInterfaceInbound("tun", form);
    expect(JSON.parse(result.settings!)).toEqual({ name: "utun51", mtu: 1500, gateway: ["10.78.0.1/30"] });
    expect(result.stream).toBe("{}");
    form.mtu = "0";
    expect(buildInterfaceInbound("tun", form).error).toBeTruthy();
  });
});
