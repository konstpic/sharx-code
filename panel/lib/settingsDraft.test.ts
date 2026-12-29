import { expect, it } from "vitest";
import { normalizeAllSetting } from "./allSetting";
import { acceptServerChanges, mergeSettingsDraft, settingsUpdateQuery } from "./settingsDraft";

const base = normalizeAllSetting({ pageSize: 10, webPort: 3121, subPath: "/original/" });
const edited = {
  ...mergeSettingsDraft(null, base, 0),
  form: { ...base, pageSize: 50, subPath: "/draft/" },
};

it("rebases a generated URL and assistant change without dropping other edits", () => {
  const generated = { ...base, webBasePath: "/generated/" };
  const after = mergeSettingsDraft(edited, generated, 1, { webBasePath: edited.form.webBasePath });
  const result = mergeSettingsDraft(after, { ...generated, webPort: 8080 }, 2);
  expect(result.form).toMatchObject({ webBasePath: "/generated/", webPort: 8080, pageSize: 50, subPath: "/draft/" });
  expect(result.conflicts).toEqual([]);
  expect(settingsUpdateQuery(result.revision)).toBe("?expectedRevision=2");
});

it("keeps a conflict visible across refreshes and resolves just the affected fields", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 15 }, 1);
  const updated = mergeSettingsDraft(conflict, { ...base, pageSize: 15, webPort: 9080 }, 2);
  expect(updated.conflicts).toEqual(["pageSize"]);
  expect(updated.form.pageSize).toBe(50);
  const accepted = acceptServerChanges(updated);
  expect(accepted.conflicts).toEqual([]);
  expect(accepted.form).toMatchObject({ pageSize: 15, webPort: 9080, subPath: "/draft/" });
});

it("does not regress to a stale response or report conflicts for equal edits", () => {
  const refreshed = mergeSettingsDraft(edited, { ...base, pageSize: 50 }, 4);
  expect(refreshed.conflicts).toEqual([]);
  expect(mergeSettingsDraft(refreshed, base, 2)).toBe(refreshed);
});

it("acknowledges the submitted field but retains edits made while saving", () => {
  const typed = { ...edited, form: { ...edited.form, pageSize: 45 } };
  const result = mergeSettingsDraft(typed, { ...edited.form, subPath: "/normalized/" }, 1, edited.form);
  expect(result.form).toMatchObject({ pageSize: 45, subPath: "/normalized/" });
  expect(result.conflicts).toEqual([]);
});

it("keeps a local revert to the old baseline while the save is in flight", () => {
  const reverted = { ...edited, form: { ...edited.form, pageSize: base.pageSize } };
  const result = mergeSettingsDraft(reverted, edited.form, 1, edited.form);
  expect(result.baseline.pageSize).toBe(50);
  expect(result.form.pageSize).toBe(10);
  expect(result.conflicts).toEqual([]);
});

it("retains a real conflict when the server diverges from the submitted field", () => {
  const typed = { ...edited, form: { ...edited.form, pageSize: 45 } };
  const result = mergeSettingsDraft(typed, { ...edited.form, pageSize: 20 }, 2, edited.form);
  expect(result.baseline.pageSize).toBe(20);
  expect(result.form.pageSize).toBe(45);
  expect(result.conflicts).toEqual(["pageSize"]);
});

it("clears a temporary conflict when a refresh preceded the save acknowledgement", () => {
  const typed = { ...edited, form: { ...edited.form, pageSize: 45 } };
  const refreshed = mergeSettingsDraft(typed, edited.form, 1);
  expect(refreshed.conflicts).toEqual(["pageSize"]);
  const result = mergeSettingsDraft(refreshed, edited.form, 1, edited.form);
  expect(result.form.pageSize).toBe(45);
  expect(result.conflicts).toEqual([]);
});

it("guards revision zero and keeps old servers compatible", () => {
  expect(settingsUpdateQuery(0)).toBe("?expectedRevision=0");
  expect(settingsUpdateQuery()).toBe("");
});
