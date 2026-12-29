import { expect, it } from "vitest";
import { balancerInstallPort, formatIPTarget } from "./ipCheck";

it("uses the SSH install port and handles older API responses", () => {
  const b = { apiAddress: "https://lb.test:8001", apiAddressIpv6: "https://[::1]:9001" };
  expect(balancerInstallPort({ ...b, ipVersion: "ipv6", agentPort: 8443 })).toBe(8443);
  expect(balancerInstallPort({ ...b, ipVersion: "ipv6" })).toBe(9001);
  expect(balancerInstallPort(b)).toBe(8001);
  expect(balancerInstallPort({ apiAddress: "" })).toBe(8080);
});

it("shows the port of the IP actually checked and supports old probes", () => {
  expect(formatIPTarget({ ok: true, address: "::1", port: 9001 })).toBe("[::1]:9001");
  expect(formatIPTarget({ ok: true, address: "127.0.0.1", port: 8001 })).toBe("127.0.0.1:8001");
  expect(formatIPTarget({ ok: true, address: "::1" })).toBe("::1");
});
