import { describe, expect, it } from "vitest";
import { memberHealth } from "./balancerHealth";

const pool = { enable: true, listenPort: 9443, inboundPort: 443 };
const member = {
  enable: true, nodeStatus: "online", nodeAddr: "203.0.113.8",
  addressOverride: "", portOverride: 0, backendHost: "10.8.0.8", backendPort: 443,
};
const live = { host: "10.8.0.8", port: 443, up: true, sessions: 2, total: 17 };

describe("balancer member health", () => {
  it("uses the Mesh endpoint including its backend port for both status and counters", () => {
    const rows = [
      { ...live, host: member.nodeAddr, up: false, total: 1 },
      { ...live, port: pool.listenPort, up: false, total: 2 },
      live,
    ];
    expect(memberHealth(member, pool, rows)).toEqual({ host: live.host, up: true, total: 17 });
  });

  it("keeps DOWN distinct from missing or unknown stats", () => {
    expect(memberHealth(member, pool, [{ ...live, up: false }]).up).toBe(false);
    expect(memberHealth(member, pool, [{ ...live, up: null }]).up).toBeNull();
    expect(memberHealth(member, pool, [{ ...live, host: member.nodeAddr }]).up).toBeNull();
    expect(memberHealth(member, pool, undefined).up).toBeNull();
  });

  it("ignores stale data for disabled nodes, members and pools", () => {
    expect(memberHealth({ ...member, nodeStatus: "disabled" }, pool, [live]).up).toBeNull();
    expect(memberHealth({ ...member, enable: false }, pool, [live]).total).toBe(0);
    expect(memberHealth(member, { ...pool, enable: false }, [live]).up).toBeNull();
  });

  it("supports older API responses with public addresses or overrides", () => {
    const old = { ...member, backendHost: undefined, backendPort: undefined };
    expect(memberHealth(old, pool, [{ ...live, host: member.nodeAddr }]).up).toBe(true);
    const custom = { ...old, addressOverride: " example.org ", portOverride: 8443 };
    expect(memberHealth(custom, pool, [{ ...live, host: "example.org", port: 8443 }]).up).toBe(true);
  });
});
