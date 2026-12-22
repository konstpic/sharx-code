import { describe, expect, it } from "vitest";
import { makeBox, pointInBoxes, spawnPosition } from "./collision";
import { COVER, ENEMY, ROOMS } from "./config";

describe("arena geometry", () => {
  for (const room of ROOMS) {
    it(room.id + " keeps bodies and arrival rings on the floor", () => {
      const { cx, cz, w, d } = room;
      const arena = makeBox(cx, cz, w, d);
      const obstacles = (COVER[room.id] ?? []).map(c => makeBox(cx + c.dx, cz + c.dz, c.w, c.d));
      for (const { radius } of Object.values(ENEMY)) {
        for (const dx of [-w, -w / 2, 0, w / 2, w]) for (const dz of [-d, -d / 2, 0, d / 2, d]) {
          const p = spawnPosition(arena, obstacles, radius, cx + dx, cz + dz)!;
          expect(Math.abs(p.x - cx) + Math.max(radius, 2.6)).toBeLessThanOrEqual(w / 2 + 1e-8);
          expect(Math.abs(p.z - cz) + Math.max(radius, 2.6)).toBeLessThanOrEqual(d / 2 + 1e-8);
          expect(pointInBoxes(p.x, p.z, obstacles, radius)).toBeNull();
        }
      }
    });
  }
  it("finds space around overlapping cover and respects disabled barriers", () => {
    const arena = makeBox(0, 0, 20, 20);
    const cover = [makeBox(0, 0, 2, 12), makeBox(0, 0, 12, 2)];
    const p = spawnPosition(arena, cover, 1, 0, 0)!;
    expect(pointInBoxes(p.x, p.z, cover, 1)).toBeNull();
    cover.forEach(b => b.active = false);
    expect(spawnPosition(arena, cover, 1, 0, 0)).toEqual({ x: 0, z: 0 });
    expect(spawnPosition(arena, [arena], 1, 0, 0)).toBeNull();
  });
});
