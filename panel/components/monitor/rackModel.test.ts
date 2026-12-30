import { describe, it, expect } from "vitest";
import { engineState, rackPages, rackLayout } from "./rackModel";

const nodes = Array.from({ length: 17 }, (_, i) => ({
  id: i + 1,
  name: "shared label",
}));
const pool = (id: number, ids: number[], enable = true) => ({
  id,
  inboundId: id,
  listenPort: 443,
  enable,
  members: ids.map((nodeId) => ({ nodeId, enable: true })),
});

describe("dashboard rack pages", () => {
  it("uses explicit backend memberships and keeps a separate page per balancer", () => {
    const result = rackPages(nodes.slice(0, 4), [
      { id: 1, enable: true, pools: [pool(1, [2, 99]), pool(2, [1, 2])] },
      { id: 2, enable: true, pools: [pool(3, [2, 3])] },
      { id: 3, enable: true, pools: [pool(4, [99])] },
    ]);
    expect(
      result.map((page) => [page.hub?.id, page.members.map((m) => m.node.id)]),
    ).toEqual([
      [1, [2, 1]],
      [2, [2, 3]],
      [undefined, [4]],
    ]);
  });
  it("never creates a hub or links if no bindings are visible", () => {
    expect(rackPages([], [])).toEqual([]);
    const result = rackPages(nodes, []);
    expect(result.map((x) => x.members.length)).toEqual([6, 6, 5]);
    expect(result.some((x) => x.hub)).toBe(false);
    expect(result.flatMap((x) => x.members).some((m) => m.enabled)).toBe(false);
  });
  it("preserves live bindings across duplicates and never re-enables inactive pools or members", () => {
    const inactive = pool(4, [3]);
    inactive.members[0].enable = false;
    const pages = rackPages(nodes.slice(0, 3), [
      {
        id: 1,
        enable: true,
        pools: [
          pool(1, [1], false),
          pool(2, [1]),
          pool(3, [1, 2], false),
          inactive,
        ],
      },
      { id: 2, enable: false, pools: [pool(5, [1])] },
    ]);
    expect(pages.map((page) => page.members.map((m) => m.enabled))).toEqual([
      [true, false, false],
      [false],
    ]);
  });
  it("respects failed backend checks for that exact pool and endpoint only", () => {
    const target = { backendHost: "example.test", backendPort: 443 };
    const link = {
      ...pool(1, []),
      members: [1, 2].map((nodeId) => ({
        nodeId,
        enable: true,
        ...target,
        backendPort: nodeId === 1 ? 443 : 444,
      })),
    };
    const hub = {
      id: 1,
      enable: true,
      pools: [link],
      live: {
        pools: [
          {
            id: 1,
            members: [{ host: target.backendHost, port: 443, up: false }],
          },
        ],
      },
    };
    expect(rackPages(nodes, [hub])[0].members.map((m) => m.down)).toEqual([
      true,
      false,
    ]);
    const second = { ...link, id: 2 };
    for (const pools of [
      [link, second],
      [second, link],
    ]) {
      expect(rackPages(nodes, [{ ...hub, pools }])[0].members[0].down).toBe(
        false,
      );
    }
  });
  it("places each member once in bounded, non-overlapping rows", () => {
    for (const linked of [true, false]) {
      for (let size = 1; size <= nodes.length; size++) {
        const rows = nodes.slice(0, size);
        const groups = linked
          ? [
              {
                id: 1,
                enable: true,
                pools: [
                  pool(
                    1,
                    rows.map((n) => n.id),
                  ),
                ],
              },
            ]
          : [];
        const pages = rackPages(rows, groups);
        expect(pages.flatMap((p) => p.members.map((m) => m.node))).toEqual(
          rows,
        );
        for (const page of pages) {
          const coords = rackLayout(page.members.length, linked);
          expect(coords).toHaveLength(page.members.length);
          for (const [i, [x, y]] of coords.entries()) {
            expect(x >= 70 && x <= 440 && y >= 20 && y <= 235).toBe(true);
            expect(
              coords
                .slice(i + 1)
                .some(
                  ([x2, y2]) => Math.abs(x - x2) < 140 && Math.abs(y - y2) < 80,
                ),
            ).toBe(false);
          }
        }
      }
    }
  });
  it("only lights an engine when it is synchronized, reachable and running", () => {
    const online = {
      online: true,
      enable: true,
      status: "online",
      running: true,
      lastCheckAge: 1,
      configDrift: false,
      hasError: false,
    };
    expect(engineState(online)).toBe("online");
    expect(engineState({ ...online, running: null })).toBe("unknown");
    expect(engineState({ ...online, running: false })).toBe("error");
    expect(engineState({ ...online, lastCheckAge: 121 })).toBe("unknown");
    expect(engineState({ ...online, enable: false })).toBe("disabled");
    expect(engineState({ ...online, configDrift: true })).toBe("drift");
    expect(engineState({ ...online, hasError: true })).toBe("error");
    expect(engineState()).toBe("unknown");
  });
});
