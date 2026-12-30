import { useEffect, useRef, useState } from "react";
import { api, type Msg } from "@/lib/api";
import { panel } from "@/lib/paths";
import { useCan } from "@/lib/rbac";
import type { Sources } from "../network-map/model";
import type { StatusData } from "../dashboard/BuiltinAtoms";
import type { Period, Snapshot, History } from "./model";

type Sample<T> = { path: string; data?: T; failed: boolean; at?: number };
// One request per source in flight. Changing scope discards the old result
// immediately, even when automatic refresh is paused.
function useSample<T>(path: string, paused: boolean, interval = 10000) {
  const [sample, update] = useState<Sample<T>>({ path: "", failed: false });
  const lastPath = useRef("");
  useEffect(() => {
    if (!path) {
      lastPath.current = "";
      return;
    }
    if (paused && lastPath.current === path) return;
    const ctrl = new AbortController();
    let timer: number;
    async function load() {
      if (!document.hidden || paused) {
        let data: T | undefined;
        try {
          const r = await api.get<Msg<T>>(panel(path), {
            signal: ctrl.signal,
            timeout: 12000,
          });
          if (r.data?.success && r.data.obj != null) data = r.data.obj;
        } catch {
          /* Clear failed feeds, including permission changes. */
        }
        if (ctrl.signal.aborted) return;
        lastPath.current = path;
        update({ path, data, failed: data === undefined, at: Date.now() });
      }
      if (!paused) timer = window.setTimeout(load, interval);
    }
    void load();
    return () => {
      ctrl.abort();
      clearTimeout(timer);
    };
  }, [path, paused, interval]);
  return sample.path === path && path ? sample : { failed: false, path };
}
export function useMonitor(
  hours: Period,
  nodeId: number | null,
  paused: boolean,
  enabled: boolean,
) {
  const canNodes = useCan("nodes:read"),
    canBalance = useCan("balancers:read");
  const mode = useSample<{ multiNodeMode: boolean }>(
    enabled && canNodes ? "setting/deploymentMode" : "",
    paused,
    60000,
  );
  const multi = !enabled
    ? undefined
    : canNodes
      ? mode.data?.multiNodeMode
      : false;
  const metrics = useSample<Snapshot>(
    multi ? "api/server/dashboardMetrics" : "",
    paused,
  );
  const history = useSample<History>(
    multi
      ? `api/server/monitorHistory?hours=${hours}${nodeId === null ? "" : "&nodeId=" + nodeId}`
      : "",
    paused,
    60000,
  );
  const pools = useSample<Sources["pools"]>(
    multi && canBalance && nodeId === null ? "balancer/list" : "",
    paused,
    30000,
  );
  const status = useSample<StatusData>(
    multi === false ? "api/server/status" : "",
    paused,
  );
  const [session, store] = useState<
    {
      at: number;
      cpu: number;
      mem: number | null;
      disk: number | null;
      online: number | null;
      up: number;
      down: number;
    }[]
  >([]);
  useEffect(() => {
    if (multi !== false) {
      store([]);
      return;
    }
    if (!status.at) return;
    const ratio = (n: { current: number; total: number }) =>
      n?.total > 0 ? (100 * n.current) / n.total : null;
    const m = status.data;
    if (!m) return;
    const frame = {
      at: status.at,
      cpu: m.cpu,
      mem: ratio(m.mem),
      disk: ratio(m.disk),
      online: m.usersOnline ?? null,
      up: m.netIO.up,
      down: m.netIO.down,
    };
    store((prev) => [...prev.slice(-359), frame]);
  }, [status.at, status.data, multi]);
  return {
    multi,
    snapshot: metrics.data,
    history: history.data,
    pools: pools.data ?? [],
    session,
    status: status.data,
    failed: mode.failed || metrics.failed || status.failed,
    partial: history.failed || pools.failed,
    historyFailed: history.failed,
    at: metrics.data?.at ?? status.at,
  };
}
