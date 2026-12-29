export const probeDefaults = { destination: "https://www.gstatic.com/generate_204", interval: "60s", timeout: "10s" };
export const probeFields = ["destination", "interval", "timeout"] as const;
export type FailoverProbe = typeof probeDefaults;

// The server distinguishes "missing" from an explicit reset to the built-in value.
// Never send untouched fields, which another admin may have changed since GET.
export function probePatch(initial: FailoverProbe, draft: FailoverProbe) {
  const patch: Partial<FailoverProbe> = {};
  for (const key of probeFields) {
    const value = draft[key].trim();
    if (value !== initial[key]) patch[key] = value;
  }
  return patch;
}
