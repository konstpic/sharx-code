import { expect, it } from "vitest";
import {
  assistantRoutingTarget,
  routingPage,
  routingPreview,
  routingResult,
} from "./assistantRouting";

const t = (key: string, options: Record<string, unknown> = {}) =>
  [key, ...Object.values(options)].join(" ");
it("follows the exact proposed Xray scope and position, showing native tag/domain values", () => {
  const step = {
    tool: "add_routing_rule",
    routingScope: "profile",
    profileId: 7,
    position: 1,
    domains: ["domain:example.org"],
    protocols: ["bittorrent"],
    balancerTag: "pool A",
    apply: true,
  };
  expect(routingPage(assistantRoutingTarget(step)!)).toBe(
    "xray-core-config-profiles",
  );
  expect(routingPreview(step, t)).toEqual([
    "assistant.routing.profile 7",
    "assistant.routing.position 1",
    "assistant.routing.domains domain:example.org",
    "assistant.routing.protocols bittorrent",
    "assistant.routing.balancer pool A",
    "assistant.routing.apply",
  ]);
  const template = {
    tool: "add_routing_rule",
    routingScope: "template",
    position: 2,
    ips: ["192.0.2.0/24"],
    outboundTag: "direct",
  };
  expect(routingPage(assistantRoutingTarget(template)!)).toBe("xray");
  expect(routingPreview(template, t)).toEqual([
    "assistant.routing.template",
    "assistant.routing.position 2",
    "assistant.routing.ips 192.0.2.0/24",
    "assistant.routing.outbound direct",
    "assistant.routing.save",
  ]);
  expect(assistantRoutingTarget({ ...step, profileId: 0 })).toBeUndefined();
});

it("reports storage and runtime acknowledgment independently and preserves server errors", () => {
  const detail = (s: unknown) => routingResult(JSON.stringify(s), t);
  expect(
    detail({
      saved: true,
      position: 3,
      applyStatus: "workers_acknowledged",
      workers: 2,
    }),
  ).toBe("assistant.routing.saved 3 assistant.routing.workers_acknowledged 2");
  expect(
    detail({
      saved: true,
      position: 3,
      applyStatus: "workers_acknowledged",
      workers: 0,
    }),
  ).toBe("assistant.routing.saved 3");
  expect(
    detail({ saved: true, position: 1, applyStatus: "not_requested" }),
  ).toContain("assistant.routing.not_requested");
  expect(
    detail({ saved: true, position: 3, applyStatus: "no_assigned_workers" }),
  ).toContain("assistant.routing.no_assigned_workers");
  expect(
    detail({ saved: true, position: 3, applyStatus: "local_verified" }),
  ).toContain("assistant.routing.local_verified");
  expect(
    routingResult("Routing rule saved at position 2. Worker offline", t),
  ).toBe("assistant.routing.saved 2 Worker offline");
  expect(routingResult("Saved, apply failed", t)).toBe("Saved, apply failed");
});
