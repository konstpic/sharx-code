import { describe, expect, it } from "vitest";
import { Vector3 } from "three";
import { makeBox, moveCircle, pointInBoxes, spawnPosition } from "./collision";
import { COVER, ENEMY, PLAYER, ROOMS } from "./config";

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

describe("player movement", () => {
  const { radius, dashSpeed, dashTime } = PLAYER;
  const distance = dashSpeed * dashTime;

  it("stays inside a closed room at every angle, even with a full dash in one frame", () => {
    const walls = [
      makeBox(-5.5, 0, 1, 12), makeBox(5.5, 0, 1, 12),
      makeBox(0, -5.5, 10, 1), makeBox(0, 5.5, 10, 1),
    ];
    for (let i = 0; i < 360; i++) {
      const pos = new Vector3();
      const a = i * Math.PI / 180;
      for (let dash = 0; dash < 3; dash++) {
        moveCircle(pos, Math.cos(a) * distance, Math.sin(a) * distance, radius, walls);
        expect(Math.max(Math.abs(pos.x), Math.abs(pos.z))).toBeLessThanOrEqual(5 - radius + 1e-8);
      }
    }
  });

  it("slides along a closed door and crosses when it opens", () => {
    const door = makeBox(0, 0, 1, 6.2);
    const pos = new Vector3(-2, 0, 0);
    moveCircle(pos, distance, 1, radius, [door]);
    expect(pos.x).toBeCloseTo(-0.5 - radius);
    expect(pos.z).toBeCloseTo(1);
    door.active = false;
    moveCircle(pos, distance, 0, radius, [door]);
    expect(pos.x).toBeCloseTo(distance - 0.5 - radius);
  });

  it("does not cross thin cover when a frame is delayed", () => {
    const pos = new Vector3(0, 0, 1);
    moveCircle(pos, 0, -distance, radius, [makeBox(0, 0, 6, 0.1)]);
    expect(pos.z).toBeCloseTo(radius + 0.05);
  });
});
