import { expect, it } from "vitest";
import { normalizeAllSetting } from "./allSetting";
import {
  acceptServerChanges,
  acknowledgeSettingsSubmission,
  editSettingsDraft,
  mergeSettingsDraft,
  resetSettingsDraft,
  settingsUpdateQuery,
  startSettingsSubmission,
} from "./settingsDraft";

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

it("follows a late acknowledgement after explicitly accepting a refreshed value", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 20 }, 1);
  const accepted = acceptServerChanges(conflict);
  expect(accepted.form.pageSize).toBe(20);
  const afterRefresh = mergeSettingsDraft(accepted, { ...base, pageSize: 25 }, 2);
  const saved = { ...edited.form, pageSize: 30, subPath: "/normalized/" };
  const result = mergeSettingsDraft(afterRefresh, saved, 3, edited.form);
  expect(result.form).toEqual(saved);
  expect(result.conflicts).toEqual([]);
  expect(edited.form.pageSize).toBe(50);
});

it("resolves only the selected conflict when typing the server value while saving", () => {
  const incoming = { ...base, pageSize: 20, subPath: "/elsewhere/" };
  const conflict = mergeSettingsDraft(edited, incoming, 1);
  const resolved = editSettingsDraft(conflict, "pageSize", 20);
  expect(resolved.conflicts).toEqual(["subPath"]);
  const result = mergeSettingsDraft(resolved, { ...edited.form, pageSize: 30 }, 2, edited.form);
  expect(result.form.pageSize).toBe(30);
  expect(result.conflicts).toEqual([]);

  const reverted = editSettingsDraft(edited, "pageSize", 10);
  expect(mergeSettingsDraft(reverted, edited.form, 1, edited.form).form.pageSize).toBe(10);
});

it("compares edits after acceptance against the refreshed value, even if they equal the prior submission", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 20 }, 1);
  const typed = editSettingsDraft(acceptServerChanges(conflict), "pageSize", 50);
  const result = mergeSettingsDraft(typed, { ...edited.form, pageSize: 30 }, 2, edited.form);
  expect(result.form.pageSize).toBe(50);
  expect(result.conflicts).toEqual(["pageSize"]);
  const unchanged = mergeSettingsDraft(typed, { ...edited.form, pageSize: 20 }, 2, edited.form);
  expect(unchanged.form.pageSize).toBe(50);
  expect(unchanged.conflicts).toEqual([]);
});

it("starts the next save with fresh submission references after a failed save", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 20 }, 1);
  const typed = editSettingsDraft(acceptServerChanges(conflict), "pageSize", 45);
  const result = mergeSettingsDraft(startSettingsSubmission(typed), { ...typed.form, pageSize: 40 }, 2, typed.form);
  expect(result.form.pageSize).toBe(40);
  expect(result.conflicts).toEqual([]);
});

it("reset accepts the conflicting refresh and still reverts unrelated pending edits", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 20 }, 1);
  const reset = resetSettingsDraft(conflict);
  expect(reset.form).toEqual(conflict.baseline);
  const result = mergeSettingsDraft(reset, { ...edited.form, pageSize: 30 }, 2, edited.form);
  expect(result.form).toEqual({ ...base, pageSize: 30 });
  expect(result.conflicts).toEqual([]);
});

it("uses the successful POST when an assistant refresh aborts the save reload", () => {
  const typed = editSettingsDraft(edited, "pageSize", 45);
  const pending = acknowledgeSettingsSubmission(typed, edited.form);
  // The cancelled request never merges. The assistant read has no submitted argument.
  const next = mergeSettingsDraft(pending, { ...edited.form, webPort: 8080 }, 1);
  expect(next.baseline.pageSize).toBe(50);
  expect(next.form).toMatchObject({ pageSize: 45, webPort: 8080 });
  expect(next.conflicts).toEqual([]);
  expect(next.acknowledged).toBeUndefined();
});

it("keeps the acknowledgement across stale reads but still detects a concurrent write", () => {
  const typed = editSettingsDraft({ ...edited, revision: 3 }, "pageSize", 45);
  const pending = acknowledgeSettingsSubmission(typed, edited.form);
  const stale = mergeSettingsDraft(pending, base, 2);
  expect(stale).toBe(pending);
  const conflict = mergeSettingsDraft(stale, { ...edited.form, pageSize: 30 }, 5);
  expect(conflict.form.pageSize).toBe(45);
  expect(conflict.conflicts).toEqual(["pageSize"]);
  expect(conflict.acknowledged).toBeUndefined();
  expect(mergeSettingsDraft(conflict, conflict.baseline, 5).conflicts).toEqual(["pageSize"]);
});

it("merges a generated path after a failed reload without dropping an edit back to the old value", () => {
  const pending = acknowledgeSettingsSubmission(edited, edited.form);
  const reverted = editSettingsDraft(pending, "pageSize", base.pageSize);
  const generated = acknowledgeSettingsSubmission(reverted, { subPath: reverted.form.subPath });
  const result = mergeSettingsDraft(generated, { ...edited.form, subPath: "/generated/" }, 2);
  expect(result.form).toMatchObject({ pageSize: 10, subPath: "/generated/" });
  expect(result.conflicts).toEqual([]);
});

it("does not revive accepted fields when a second save starts before the first reload succeeds", () => {
  const conflict = mergeSettingsDraft(edited, { ...base, pageSize: 20 }, 1);
  const pending = acknowledgeSettingsSubmission(conflict, edited.form);
  const accepted = acceptServerChanges(pending);
  const next = startSettingsSubmission(accepted);
  const refreshed = mergeSettingsDraft(next, { ...edited.form, pageSize: 30 }, 2);
  expect(refreshed.form.pageSize).toBe(30);
  expect(refreshed.conflicts).toEqual([]);
  expect(pending.acknowledged?.pageSize).toBe(50);
});
