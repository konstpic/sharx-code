import { useEffect, useState } from "react";
import { getJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import { useRbac } from "@/lib/rbac";
import { usePanelWebSocketState } from "@/lib/panelWebSocket";
import {
  bindingKey,
  clientTotals,
  initial,
  Rates,
  type Sources,
} from "./model";

export function useNetwork(
  paused: boolean,
  email: string,
  clients: boolean,
  refresh: number,
) {
  const { can } = useRbac();
  const permissions = [
    "nodes",
    "inbounds",
    "hosts",
    "balancers",
    "mesh",
    "outbounds",
    "xray",
    "clients",
  ]
    .filter((name) => can(name + ":read"))
    .join(",");
  const { client: ws, isConnected } = usePanelWebSocketState();
  const [view, setView] = useState({
    data: initial,
    now: 0,
    series: new Rates().series,
    partial: false,
  });
  useEffect(() => {
    if (paused) return;
    const can = (perm: string) =>
      permissions.split(",").includes(perm.split(":")[0]);
    const rates = new Rates(5000);
    let members = "";
    function total(
      id: string,
      ids: number[],
      up: number,
      down: number,
      time: number,
    ) {
      const key = ids.sort((a, b) => a - b).join(",");
      if (key !== members || !ids.length) rates.forget(id);
      members = key;
      if (ids.length) rates.add(id, { up, down }, time);
    }
    const errors = new Set<string>();
    let data = { ...initial },
      disposed = false,
      loading = false;
    const last = new Map<string, number>();
    const publish = () => {
      if (disposed) return;
      const now = Date.now();
      rates.prune(now);
      setView({
        data,
        now,
        series: new Map(rates.series),
        partial: errors.size > 0,
      });
    };
    type Key = Exclude<keyof Sources, "multi">;
    function receive<K extends Key>(key: K, value: Sources[K]) {
      if (disposed || !value) return;
      const now = Date.now();
      last.set(key, now);
      errors.delete(key);
      data = { ...data, [key]: value };
      if (key === "nodes")
        for (const n of data.nodes) rates.add("n" + n.id, n, now);
      if (key === "inbounds") {
        let up = 0,
          down = 0;
        for (const i of data.inbounds) {
          rates.add("i" + i.id, i, now);
          for (const b of i.nodeBindings ?? []) {
            const id = bindingKey(i.id, b.nodeId);
            if (b.traffic) rates.add(id, b.traffic, now);
            else rates.forget(id);
          }
          up += i.up ?? 0;
          down += i.down ?? 0;
        }
        total(
          "ingress",
          data.inbounds.map((n) => n.id),
          up,
          down,
          now,
        );
      }
      if (key === "stats")
        for (const t of data.stats) rates.add("t" + t.tag, t, now);
      if (key === "matrix") {
        let up = 0,
          down = 0;
        const { totals } = clientTotals(data.matrix, email);
        for (const c of data.matrix.nodes ?? [])
          if (!totals.has(c.id)) rates.forget("c" + c.id);
        for (const [id, value] of totals) {
          rates.add("c" + id, value, now);
          up += value.up;
          down += value.down;
        }
        total("clients", [...totals.keys()], up, down, now);
      }
    }
    const sources: [Key, string, string, string?][] = [
      ["nodes", "node/list", "nodes:read", "nodes"],
      ["inbounds", "api/inbounds/list", "inbounds:read", "inbounds"],
      ["hosts", "host/list", "hosts:read"],
      ["pools", "balancer/list", "balancers:read"],
      ["mesh", "mesh/status", "mesh:read"],
      ["outbounds", "outbound/list", "outbounds:read"],
      ["stats", "xray/getOutboundsTraffic", "xray:read", "outbounds"],
      [
        "matrix",
        "node/client-traffic-per-node",
        "nodes:read",
        "client_traffic_per_node",
      ],
    ];
    const listeners: (() => void)[] = [];
    async function start() {
      try {
        const mode = await getJson<{ multiNodeMode: boolean }>(
          panel("setting/deploymentMode"),
        );
        if (disposed) return;
        if (!mode.success || !mode.obj) throw Error();
        data.multi = mode.obj.multiNodeMode;
      } catch {
        if (disposed) return;
        errors.add("mode");
      }
      const allowed = sources.filter(
        ([key, , perm]) =>
          can(perm) &&
          (!clients || key === "matrix" || key === "nodes") &&
          (key !== "matrix" || (clients && can("clients:read"))) &&
          (key !== "stats" || can("outbounds:read")) &&
          (data.multi || !["nodes", "pools", "mesh"].includes(key)),
      );
      for (const [key, , , event] of allowed) {
        if (!ws || !event) continue;
        const listener = (payload: unknown) => {
          if (key === "matrix") {
            if (
              payload &&
              typeof payload === "object" &&
              "multiNode" in payload
            )
              receive("matrix", payload as Sources["matrix"]);
          } else if (Array.isArray(payload)) {
            // WS lists may be broader than the signed-in user's REST response.
            // Only apply counters for entities already visible through that API.
            if (key === "nodes" || key === "inbounds") {
              const counters = new Map(payload.map((n) => [n.id, n]));
              const update = <T extends { id: number }>(n: T) => {
                const c = counters.get(n.id);
                return c
                  ? {
                      ...n,
                      up: c.up,
                      down: c.down,
                      ...(key === "nodes"
                        ? { status: c.status, responseTime: c.responseTime }
                        : {}),
                    }
                  : n;
              };
              if (key === "nodes" && data.nodes.length)
                receive("nodes", data.nodes.map(update));
              if (key === "inbounds" && data.inbounds.length)
                receive(
                  "inbounds",
                  data.inbounds.map((i) => {
                    const live: Sources["inbounds"][number] | undefined =
                      counters.get(i.id);
                    if (!live) return i;
                    const values = new Map(
                      live.nodeBindings?.map((b) => [b.nodeId, b.traffic]),
                    );
                    return {
                      ...update(i),
                      nodeBindings: i.nodeBindings?.map((b) => ({
                        ...b,
                        traffic: values.get(b.nodeId),
                      })),
                    };
                  }),
                );
            } else if (key === "stats") receive("stats", payload);
          }
        };
        ws.on(event, listener);
        listeners.push(() => ws.off(event, listener));
      }
      // Agent history has independent client-side counters for each TCP pool.
      // Poll it separately so an unavailable agent cannot delay topology refresh.
      const polling = new Set<number>();
      async function samplePools(bal: Sources["pools"][number]) {
        if (bal.enable === false || !bal.pools?.length || polling.has(bal.id))
          return;
        polling.add(bal.id);
        try {
          type Sample = {
            t: number;
            pools?: Record<string, { in: number; out: number }>;
          };
          const res = await getJson<{ samples?: Sample[]; now: number }>(
            panel(
              "balancer/metrics/" + bal.id + "?since=" + (Date.now() - 15000),
            ),
          );
          if (disposed || !res.success || !res.obj) return;
          const now = Date.now();
          for (const sample of res.obj.samples ?? []) {
            const age = res.obj.now - sample.t;
            if (!Number.isFinite(age) || age < 0 || age > 15000) continue;
            for (const pool of bal.pools) {
              const value = sample.pools?.[pool.id];
              if (value)
                rates.add(
                  "b" + bal.id + "-" + pool.id,
                  { up: value.in, down: value.out },
                  now - age,
                );
            }
          }
        } catch {
          // Older agents may lack metrics. Leave those links unmeasured.
        } finally {
          polling.delete(bal.id);
        }
      }
      let tick = 0;
      async function sync() {
        if (disposed || loading || document.hidden) return;
        loading = true;
        const full = tick++ % 6 === 0;
        await Promise.all(
          allowed.map(async ([key, path, , event]) => {
            const before = last.get(key);
            if (
              !full &&
              key !== "mesh" &&
              (!event || (isConnected && before && Date.now() - before < 10000))
            )
              return;
            try {
              const r = await getJson<Sources[typeof key]>(panel(path));
              if (disposed) return;
              if (!r.success) throw Error();
              const val = r.obj ?? initial[key];
              if (key !== "matrix" && key !== "mesh" && !Array.isArray(val))
                throw Error();
              if (last.get(key) !== before) {
                // A newer WebSocket counter wins, while REST owns the configuration.
                if (key === "nodes" || key === "inbounds") {
                  const live = new Map(data[key].map((n) => [n.id, n]));
                  const merge = <T extends { id: number }>(n: T) => {
                    const c = live.get(n.id);
                    return c ? { ...n, up: c.up, down: c.down } : n;
                  };
                  data = {
                    ...data,
                    [key]: (val as Sources["nodes"]).map(merge),
                  };
                }
                return;
              }
              receive(key, val);
            } catch {
              errors.add(key);
            }
          }),
        );
        if (!disposed) for (const bal of data.pools) void samplePools(bal);
        loading = false;
        publish();
      }
      void sync();
      const timer = setInterval(sync, 5000);
      const clock = setInterval(publish, 1000);
      listeners.push(() => {
        clearInterval(timer);
        clearInterval(clock);
      });
    }
    void start();
    return () => {
      disposed = true;
      listeners.forEach((stop) => stop());
    };
  }, [permissions, ws, isConnected, paused, clients, email, refresh]);
  return { ...view, isConnected };
}
