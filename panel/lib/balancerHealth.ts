type Backend = {
  enable: boolean;
  nodeStatus?: string;
  nodeAddr?: string;
  addressOverride: string;
  portOverride: number;
  backendHost?: string;
  backendPort?: number;
};

export type LiveMember = { host: string; port: number; up: boolean | null; sessions: number; total: number };

export function memberHealth(
  member: Backend,
  pool: { enable: boolean; inboundPort?: number },
  live: LiveMember[] | undefined,
) {
  // Older panels only provide the configured address and port.
  const host = member.backendHost || member.addressOverride.trim() || member.nodeAddr;
  const port = member.backendPort || member.portOverride || pool.inboundPort;
  const enabled = pool.enable && member.enable && member.nodeStatus !== "disabled";
  const stats = enabled && host && port ? live?.find((x) => x.host === host && x.port === port) : undefined;
  return { host, up: stats?.up ?? null, total: stats?.total ?? 0 };
}
