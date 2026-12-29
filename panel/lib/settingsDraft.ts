import type { AllSetting } from "./allSetting";

type Field = keyof AllSetting;
export type SettingsDraft = {
  baseline: AllSetting;
  form: AllSetting;
  revision?: number;
  conflicts: Field[];
  // Explicit choices since this save began supersede its submitted values.
  accepted?: Field[];
  // A successful POST survives cancelled, failed and superseded reads.
  acknowledged?: Partial<AllSetting>;
};

export function settingsUpdateQuery(revision?: number) {
  return revision == null ? "" : "?expectedRevision=" + revision;
}

export function startSettingsSubmission(draft: SettingsDraft | null) {
  if (!draft?.accepted?.length) return draft;
  const acknowledged = draft.acknowledged && { ...draft.acknowledged };
  if (acknowledged) for (const key of draft.accepted) delete acknowledged[key];
  return { ...draft, accepted: undefined, acknowledged };
}

export function acknowledgeSettingsSubmission(draft: SettingsDraft, submitted: Partial<AllSetting>): SettingsDraft {
  // A generated path only supersedes its own field if the last read failed.
  return { ...draft, acknowledged: { ...draft.acknowledged, ...submitted } };
}

// Form fields are scalar. Carry local edits across background refreshes, but
// never silently overwrite an independent edit to the same field on save.
export function mergeSettingsDraft(
  prior: SettingsDraft | null,
  baseline: AllSetting,
  revision?: number,
  submitted: Partial<AllSetting> | undefined = prior?.acknowledged,
): SettingsDraft {
  if (!prior) return { baseline, form: baseline, revision, conflicts: [] };
  if (prior.revision != null && revision != null && revision < prior.revision) return prior;

  const form = { ...baseline };
  const conflicts: Field[] = [];
  for (const key of Object.keys(baseline) as Field[]) {
    const local = prior.form[key];
    // An edit back to the old baseline while saving is still a new edit.
    // A user who accepted a conflicting refresh wants to follow the server.
    // Later edits to this field are relative to that refresh, not the old POST.
    const sent = prior.accepted?.includes(key) ? undefined : submitted?.[key];
    const reference = sent ?? prior.baseline[key];
    if (local === baseline[key] || local === reference) continue;
    Object.assign(form, { [key]: local });
    if (baseline[key] !== reference || (sent === undefined && prior.conflicts.includes(key))) {
      conflicts.push(key);
    }
  }
  const result: SettingsDraft = { baseline, form, revision, conflicts };
  if (!submitted && prior.accepted) result.accepted = prior.accepted;
  return result;
}

function resolved(draft: SettingsDraft, fields: Field[]) {
  return Array.from(new Set([...(draft.accepted ?? []), ...fields]));
}

export function editSettingsDraft<K extends Field>(
  draft: SettingsDraft,
  key: K,
  value: AllSetting[K],
): SettingsDraft {
  const form = { ...draft.form, [key]: value };
  if (value !== draft.baseline[key] || !draft.conflicts.includes(key)) return { ...draft, form };
  return {
    ...draft,
    form,
    conflicts: draft.conflicts.filter((k) => k !== key),
    accepted: resolved(draft, [key]),
  };
}

export function acceptServerChanges(draft: SettingsDraft): SettingsDraft {
  const form = { ...draft.form };
  for (const key of draft.conflicts) Object.assign(form, { [key]: draft.baseline[key] });
  return { ...draft, form, conflicts: [], accepted: resolved(draft, draft.conflicts) };
}

export function resetSettingsDraft(draft: SettingsDraft): SettingsDraft {
  return { ...draft, form: draft.baseline, conflicts: [], accepted: resolved(draft, draft.conflicts) };
}
