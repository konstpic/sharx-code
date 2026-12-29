/** Result of probing one address family (IPv4/IPv6) of a node or balancer API address. */
export type IPFamilyResult = {
  host?: string;
  address?: string;
  port?: number;
  ok: boolean;
  ms?: number;
  error?: string;
};

/** Older agents and checks can omit the per-family port. */
export function formatIPTarget(result: IPFamilyResult): string {
  const host = result.address || result.host || "";
  if (!host || !result.port) return host;
  return host.includes(":") ? `[${host}]:${result.port}` : `${host}:${result.port}`;
}

/** Stored IPv4/IPv6 reachability probe (nodes.ip_check / balancers.ip_check JSON). */
export type IPCheck = {
  at?: number;
  port?: number;
  ipv4?: IPFamilyResult;
  ipv6?: IPFamilyResult;
};

/** Parses the JSON string returned by the API (ipCheck field); null when absent or malformed. */
export function parseIPCheck(raw?: string): IPCheck | null {
  if (!raw) return null;
  try {
    const v = JSON.parse(raw);
    return v && typeof v === "object" ? (v as IPCheck) : null;
  } catch {
    return null;
  }
}

/** Parses a JSON array of strings (worker-reported interface addresses); [] when absent or malformed. */
export function parseJSONStringArray(raw?: string): string[] {
  if (!raw) return [];
  try {
    const v = JSON.parse(raw);
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === "string") : [];
  } catch {
    return [];
  }
}

/** Older panels return only the API URL. Current servers also compute the SSH install port. */
export function balancerInstallPort(b: {
  agentPort?: number;
  apiAddress: string;
  apiAddressIpv6?: string;
  ipVersion?: string;
}): number {
  if (b.agentPort) return b.agentPort;
  const url = b.ipVersion === "ipv6" && b.apiAddressIpv6 ? b.apiAddressIpv6 : b.apiAddress;
  try {
    return Number(new URL(url).port) || 8080;
  } catch {
    return 8080;
  }
}
