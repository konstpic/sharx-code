export type Revision = {
  id: number;
  profileId?: number | null;
  name?: string;
  actor: string;
  changedAt: number;
  restoredFrom?: number;
};
export type Detail = Revision & {
  current: string;
  currentHash: string;
  previous: string;
  replacement: string;
};
export type Change = { path: string; before?: string; after?: string };

// No values are displayed before the operator explicitly reveals the diff.
export function compare(from: string, to: string) {
  const changes: Change[] = [];
  let truncated = false;
  function walk(a: unknown, b: unknown, path: string, depth: number) {
    if (Object.is(a, b)) return;
    if (changes.length >= 250) {
      truncated = true;
      return;
    }
    if (
      depth < 40 &&
      a !== null &&
      b !== null &&
      typeof a === "object" &&
      typeof b === "object" &&
      Array.isArray(a) === Array.isArray(b)
    ) {
      const left = a as Record<string, unknown>,
        right = b as Record<string, unknown>;
      for (const key of new Set([
        ...Object.keys(left),
        ...Object.keys(right),
      ])) {
        walk(
          Object.hasOwn(left, key) ? left[key] : undefined,
          Object.hasOwn(right, key) ? right[key] : undefined,
          path + "/" + key.replaceAll("~", "~0").replaceAll("/", "~1"),
          depth + 1,
        );
        if (truncated) break;
      }
    } else {
      const before = JSON.stringify(a),
        after = JSON.stringify(b);
      if (before !== after) changes.push({ path: path || "/", before, after });
    }
  }
  try {
    walk(JSON.parse(from), JSON.parse(to), "", 0);
  } catch {
    return null;
  }
  return { changes, truncated };
}

export type Core = {
  name: string;
  repo: string;
  bundled: string;
  latest?: string;
  checkedAt: number;
  notes?: string;
  tags?: boolean;
};
export function newer(available?: string, installed?: string) {
  const a = available?.match(/^v?(\d+)\.(\d+)\.(\d+)$/);
  const b = installed?.match(
    /^(?:Xray |Telemt )?v?(\d+)\.(\d+)\.(\d+)(?:\s|$)/i,
  );
  if (!a || !b) return false;
  for (let i = 1; i <= 3; i++) {
    const diff = Number(a[i]) - Number(b[i]);
    if (diff) return diff > 0;
  }
  return false;
}
