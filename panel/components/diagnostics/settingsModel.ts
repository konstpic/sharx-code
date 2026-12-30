import type { Revision } from "./model";

export type SettingEntry = Omit<Revision, "profileId" | "name"> & {
  fields: string[];
};
type Values = Record<string, string | boolean | number>;
export type SettingPreview = SettingEntry & {
  currentHash: string;
  before: Values;
  after?: Values;
  current: Values;
};

// Start with only the fields edited by this save. Later differences are
// visible for restoring a larger snapshot, but never selected implicitly.
export function settingsDiff(row: SettingPreview) {
  const keys = Object.keys(row.before)
    .filter(
      (k) => Object.hasOwn(row.current, k) && row.before[k] !== row.current[k],
    )
    .sort();
  const changed = new Set(row.fields);
  return {
    keys,
    initial: keys.filter((k) => changed.has(k)),
    later: keys.filter((k) => !changed.has(k)),
  };
}
