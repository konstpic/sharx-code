import { describe, expect, it } from "vitest";
import { highlights, milestones } from "./yearMilestones";
import { published, releaseDates } from "./yearReleases";

describe("2026 release timeline", () => {
  it("links only published stable builds through 2.17.9, ordered by publication date", () => {
    expect(published).toHaveLength(148);
    expect(published[0]).toBe("v1.0.0");
    expect(published.at(-1)).toBe("v2.17.9");
    const dates = published.map((v) => releaseDates[v]);
    expect(dates).toEqual([...dates].sort());
    for (const v of published) {
      expect(v).toMatch(/^v\d+\.\d+\.\d+$/);
      expect(new Date(releaseDates[v]).toISOString().slice(0, 10)).toBe(
        releaseDates[v],
      );
    }
  });
  it("keeps all three chapters chronological, translated and free of duplicate versions", () => {
    const all = milestones.flat();
    expect(milestones.map((g) => g.length)).toEqual([26, 16, 15]);
    expect(new Set(all.map((m) => m.version)).size).toBe(all.length);
    const dates = all.map((m) =>
      m.version === "v2.18.0" ? "now" : releaseDates[m.version],
    );
    expect(dates).toEqual([...dates].sort());
    expect(all.at(-1)?.version).toBe("v2.18.0");
    for (const m of all) expect(m.ru.trim() && m.en.trim()).toBeTruthy();
    expect(highlights.map((m) => m.version)).toEqual([
      "v1.0.0",
      "v1.1.0",
      "v2.0.0",
      "v2.1.0",
      "v2.8.0",
      "v2.13.0",
      "v2.15.0",
      "v2.17.1",
      "v2.18.0",
    ]);
  });
});
