import type { AllSetting } from "./allSetting";

type Field = keyof AllSetting;
export type SettingsDraft = {
  baseline: AllSetting;
  form: AllSetting;
  revision?: number;
  conflicts: Field[];
};

export function settingsUpdateQuery(revision?: number) {
  return revision == null ? "" : "?expectedRevision=" + revision;
}

// Form fields are scalar. Carry local edits across background refreshes, but
// never silently overwrite an independent edit to the same field on save.
export function mergeSettingsDraft(
  prior: SettingsDraft | null,
  baseline: AllSetting,
  revision?: number,
  submitted?: Partial<AllSetting>,
): SettingsDraft {
  if (!prior) return { baseline, form: baseline, revision, conflicts: [] };
  if (prior.revision != null && revision != null && revision < prior.revision) return prior;

  const form = { ...baseline };
  const conflicts: Field[] = [];
  for (const key of Object.keys(baseline) as Field[]) {
    const local = prior.form[key];
    // An edit back to the old baseline while saving is still a new edit.
    const sent = submitted?.[key];
    const reference = sent ?? prior.baseline[key];
    if (local === baseline[key] || local === reference) continue;
    Object.assign(form, { [key]: local });
    if (baseline[key] !== reference || (sent === undefined && prior.conflicts.includes(key))) {
      conflicts.push(key);
    }
  }
  return { baseline, form, revision, conflicts };
}

export function acceptServerChanges(draft: SettingsDraft): SettingsDraft {
  const form = { ...draft.form };
  for (const key of draft.conflicts) Object.assign(form, { [key]: draft.baseline[key] });
  return { ...draft, form, conflicts: [] };
}
