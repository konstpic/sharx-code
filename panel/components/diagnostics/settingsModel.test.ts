import { expect, it } from "vitest";
import { settingsDiff } from "./settingsModel";
it("does not undo later edits or restore hidden or locked fields by default", () => {
  const r = settingsDiff({
    id: 9,
    actor: "test",
    changedAt: 1,
    fields: ["pageSize", "tgBotToken", "webPort", "logRotateCompress"],
    currentHash: "hash",
    before: {
      pageSize: 10,
      loginMaxFails: 4,
      webPort: 8080,
      logRotateCompress: true,
    },
    current: { pageSize: 20, loginMaxFails: 5, logRotateCompress: true },
  });
  expect(r.keys).toEqual(["loginMaxFails", "pageSize"]);
  expect(r.initial).toEqual(["pageSize"]);
  expect(r.later).toEqual(["loginMaxFails"]);
});
