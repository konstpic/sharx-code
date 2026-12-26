"use client";
import {
  useCallback,
  useEffect,
  useRef,
  useMemo,
  cloneElement,
  isValidElement,
  useState,
  type ReactNode,
} from "react";
import { Network, RefreshCw, Database, LogOut, Trash2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import { PageScaffold, Surface } from "@/components/panel";
import {
  AlertBanner,
  Button,
  ConfirmDialog,
  Input,
  SelectNative,
  Spinner,
  Switch,
  Tabs,
  CheckboxField,
  IconButton,
} from "@/components/ui";
import { getJson, postJson } from "@/lib/api";
import { panel } from "@/lib/paths";
import { useRbac } from "@/lib/rbac";

import {
  Field as ConfigField,
  ToggleRow,
} from "@/components/xray/configurator/fields";
import { MeshHelp } from "@/components/mesh/MeshHelp";
import { MeshOverview } from "@/components/mesh/MeshOverview";
import { MeshInboundCreate } from "@/components/mesh/MeshInboundCreate";
import { MeshProbes, type MeshProbeTarget } from "@/components/mesh/MeshProbes";
import { MeshRelayScopeSelect } from "@/components/mesh/MeshRelayScopeSelect";
import {
  availableRelayInbounds,
  MESH_MTU_MIN,
  MESH_MTU_MAX,
  meshSettingsMTU,
  validMeshMTU,
  nodeMTULabel,
  relayNodeId,
  type MeshView,
  type RelayInboundOption,
} from "@/components/mesh/model";
import { LogExplorer, type LogEntry } from "@/components/LogExplorer";

type Settings = {
  enabled: boolean;
  relay_address: string;
  probe_ports: number[];
  sni: string;
  balancer_uuid: string;
  interval: number;
  /** WireGuard MTU of the mesh links (1280–1420); auto derives it per link. */
  mtu: number;
  mtu_auto: boolean;
  /** Checks per connection: one entry per node (empty node = all exit nodes). */
  probes?: MeshProbeTarget[];
};
type Worker = { id: number; name: string; enable: boolean };
type InboundOption = RelayInboundOption;
type Balancer = {
  id: number;
  name: string;
  enable: boolean;
  pools?: { id: number; inboundRemark?: string; enable: boolean }[];
};
type Status = MeshView & {
  settings: Settings;
  running?: boolean;
  error?: string;
  busy?: boolean;
  bootstrap_pending?: boolean;
  auto_relay?: boolean;
  auto_balancer?: boolean;
  auto_ip_update?: boolean;
  jobs?: {
    id: string;
    title: string;
    status: string;
    error?: string;
    steps: { t: string; ts?: number; text: string }[];
  }[];
  events?: {
    id: string;
    t: string;
    ts?: number;
    level?: string;
    msg: string;
  }[];
  balancer_error?: string;
};
const defaults: Settings = {
  enabled: false,
  relay_address: "",
  probe_ports: [],
  sni: "",
  balancer_uuid: "",
  interval: 30,
  mtu: MESH_MTU_MIN,
  mtu_auto: false,
  probes: [],
};
function Field({
  title,
  hint,
  children,
}: {
  title: string;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <ConfigField label={title} hint={hint}>
      {isValidElement<Record<string, unknown>>(children)
        ? cloneElement(children, { "aria-label": title })
        : children}
    </ConfigField>
  );
}
export function MeshPage() {
  const { t } = useTranslation();
  const tr = useCallback(
    (key: string, fallback: string) =>
      t(`pages.mesh.${key}`, { defaultValue: fallback }),
    [t],
  );
  const { can } = useRbac();
  const operate = can("mesh:operate");
  const [multi, setMulti] = useState<boolean | null>(null),
    [status, setStatus] = useState<Status | null>(null),
    [settings, setSettings] = useState(defaults);
  // Follow the live value until the user actually edits MTU. A save of
  // unrelated settings must leave another operator's MTU changes in place.
  const [mtuDraft, setMTUDraft] = useState<Pick<Settings, "mtu" | "mtu_auto"> | null>(null);
  const mtuSupported = typeof status?.settings.mtu === "number" &&
    typeof status.settings.mtu_auto === "boolean";
  const { mtu, mtu_auto: mtuAuto } = mtuDraft ?? status?.settings ?? defaults;
  const mtuInvalid = mtuSupported && !mtuAuto && !validMeshMTU(mtu);
  const [ports, setPorts] = useState(""),
    [nodes, setNodes] = useState<Worker[]>([]),
    [balancers, setBalancers] = useState<Balancer[]>([]),
    [inbounds, setInbounds] = useState<InboundOption[]>([]);
  /** Checks per connection: an empty node means "all exit nodes". */
  const probes = settings.probes || [];
  const setProbes = (next: MeshProbeTarget[]) =>
    setSettings((s) => ({ ...s, probes: next }));
  const [error, setError] = useState(""),
    [pending, setPending] = useState(false),
    [nodeId, setNodeId] = useState(0),
    [role, setRole] = useState("exit");
  const [participantKind, setParticipantKind] = useState("node");
  const [members, setMembers] = useState<string[]>([]);
  const [confirm, setConfirm] = useState<{
    title: string;
    description: string;
    action: string;
    body: object;
  } | null>(null);
  const [tab, setTab] = useState("network");
  /** Bumped to reload the list of published connections. */
  const [probeReload, setProbeReload] = useState(0);
  const initialized = useRef(false),
    alive = useRef(true);
  const load = useCallback(async () => {
    const r = await getJson<Status>(panel("mesh/status"));
    if (!r.success) throw new Error(r.msg);
    if (!alive.current) return;
    setStatus(r.obj);
    if (!initialized.current) {
      // An API without the MTU fields keeps the default of 1280.
      setSettings({
        ...defaults,
        ...r.obj.settings,
        mtu: r.obj.settings.mtu || defaults.mtu,
      });
      setPorts((r.obj.settings.probe_ports ?? []).join(", "));
      initialized.current = true;
    }
  }, []);
  useEffect(() => {
    alive.current = true;
    void (async () => {
      try {
        const mode = await postJson<{ multiNodeMode: boolean }>(
          panel("setting/all"),
        );
        if (!mode.success) throw new Error(mode.msg);
        if (!alive.current) return;
        setMulti(Boolean(mode.obj.multiNodeMode));
        if (!mode.obj.multiNodeMode) return;
        await load();
        if (can("inbounds:read")) {
          try {
            const r = await getJson<InboundOption[]>(panel("api/inbounds/list"));
            if (alive.current && r.success && Array.isArray(r.obj))
              setInbounds(r.obj);
          } catch {
            // Keep the scope list empty; the mesh status still loads.
          }
        }
        if (can("nodes:read")) {
          const r = await getJson<Worker[]>(panel("node/list"));
          if (alive.current && r.success) setNodes(r.obj ?? []);
        }
        if (can("balancers:read")) {
          const r = await getJson<Balancer[]>(panel("balancer/list"));
          if (alive.current && r.success) setBalancers(r.obj ?? []);
        }
      } catch (e) {
        if (alive.current)
          setError(
            e instanceof Error
              ? e.message
              : tr("loadError", "Could not load mesh status"),
          );
      }
    })();
    return () => {
      alive.current = false;
    };
  }, [can, load, tr]);
  useEffect(() => {
    if (!multi) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        await load();
      } catch {
        if (active) setError(tr("loadError", "Could not load mesh status"));
      }
      if (active) timer = setTimeout(poll, 5000);
    };
    timer = setTimeout(poll, 5000);
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [multi, load, tr]);
  const mutate = async (
    path: string,
    body: object,
    saved?: (obj: unknown) => void,
  ) => {
    setPending(true);
    setError("");
    try {
      const r = await postJson(panel(`mesh/${path}`), body, true);
      if (!r.success) throw new Error(r.msg);
      if (saved) saved(r.obj);
      await load();
      return true;
    } catch (e) {
      setError(
        e instanceof Error
          ? e.message
          : tr("actionError", "Mesh operation failed"),
      );
      return false;
    } finally {
      setPending(false);
    }
  };
  const action = (name: string, body: object) => mutate(`action/${name}`, body);
  const busy =
    pending ||
    status?.busy ||
    (status?.jobs ?? []).some((j) => j.status === "running");
  const names = Object.keys(status?.enrolled ?? {}),
    label = (name: string) =>
      nodes.find((n) => `n${n.id}` === name)?.name ?? balancers.find((b) => `b${b.id}` === name)?.name ?? name;
  const ask = (
    title: string,
    description: string,
    action: string,
    body: object,
  ) => setConfirm({ title, description, action, body });
  const journal = useMemo<LogEntry[]>(
    () =>
      [
        ...(status?.events || []).map((e) => ({
          ts: e.ts || Date.parse(e.t.replace(" ", "T") + "Z"),
          source: "mesh",
          component: "controller",
          level:
            e.level || (/ошиб|error|failed/i.test(e.msg) ? "error" : "info"),
          message: e.msg,
        })),
        ...(status?.jobs || []).flatMap((j) => [
          ...j.steps.map((step) => ({
            ts: step.ts || NaN,
            source: "mesh",
            component: "operation",
            level: "info",
            message: `${j.title}: ${step.text}`,
          })),
          ...(j.error
            ? [
                {
                  ts: j.steps.at(-1)?.ts || NaN,
                  source: "mesh",
                  component: "operation",
                  level: "error",
                  message: `${j.title}: ${j.error}`,
                },
              ]
            : []),
        ]),
      ].filter((e) => Number.isFinite(e.ts)),
    [status?.events, status?.jobs],
  );
  return (
    <PageScaffold>
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 flex-1 basis-72">
          <h1 className="flex items-center gap-3 text-2xl font-semibold">
            <Network className="size-6 text-[var(--accent)]" />
            {tr("title", "Mesh & relays")}
          </h1>
          <p className="mt-2 max-w-3xl text-sm text-[var(--fg-muted)]">
            {tr(
              "intro",
              "Private networking, automatic transit and managed relays between selected worker nodes.",
            )}
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <MeshHelp />
          <Button
            disabled={!multi || pending}
            onClick={() =>
              void load().catch(() =>
                setError(tr("loadError", "Could not load mesh status")),
              )
            }
          >
            <RefreshCw className="size-4" />
            {tr("refresh", "Refresh")}
          </Button>
          {multi && operate && (
            <Button variant="primary" onClick={() => setTab("nodes")}>
              {tr("enroll", "Connect a participant to mesh")}
            </Button>
          )}
        </div>
      </header>
      {error && <AlertBanner type="error" title={error} />}
      {multi === null ? (
        <Spinner />
      ) : !multi ? (
        <Surface>
          {tr(
            "standalone",
            "Mesh is unavailable in standalone mode. Enable multi-node mode to manage networking between worker nodes.",
          )}
        </Surface>
      ) : (
        <div className="space-y-5">
          <Tabs
            active={tab}
            onChange={setTab}
            layoutId="mesh-tabs"
            tabs={[
              { id: "network", label: tr("networkMap", "Network topology") },
              { id: "nodes", label: tr("nodes", "Mesh nodes") },
              { id: "automation", label: tr("automation", "Automation") },
              { id: "events", label: tr("journal", "Journal") },
              { id: "settings", label: tr("settings", "Settings") },
            ]}
          />
          {status?.error && <AlertBanner type="warning" title={status.error} />}
          {!status?.running && tab !== "settings" && (
            <Surface>
              <p className="mb-4 text-sm text-[var(--fg-muted)]">
                {tr("stopped", "Stopped")}
              </p>
              <Button onClick={() => setTab("settings")}>
                {tr("settings", "Settings")}
              </Button>
            </Surface>
          )}
          {tab === "settings" && (
            <Surface>
              <div className="flex items-center justify-between gap-4">
                <div>
                  <h2 className="font-semibold">
                    {tr("controller", "Mesh controller")}
                  </h2>
                  <p className="mt-1 text-sm text-[var(--fg-muted)]">
                    {status?.running
                      ? tr("running", "Running inside the panel")
                      : tr("stopped", "Stopped")}
                  </p>
                </div>
                <Switch
                  ariaLabel={tr("enabled", "Enable mesh")}
                  checked={settings.enabled}
                  disabled={!operate || busy}
                  onChange={(v) => setSettings((s) => ({ ...s, enabled: v }))}
                />
              </div>
              {(status?.jobs || []).some((j) => j.status === "running") && (
                <Surface>
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <span className="flex items-center gap-2 text-sm">
                      <Spinner />
                      {
                        (status?.jobs || []).find((j) => j.status === "running")
                          ?.title
                      }
                    </span>
                    <Button onClick={() => setTab("events")}>
                      {tr("journal", "Journal")}
                    </Button>
                  </div>
                </Surface>
              )}
              {status?.error && (
                <p role="status" className="mt-3 text-sm">
                  {status.error}
                </p>
              )}
              <div className="mt-5 grid gap-3 sm:grid-cols-2">
                <Field
                  title={tr("relayAddress", "Relay address (entry nodes)")}
                >
                  <Input
                    disabled={!operate}
                    value={settings.relay_address}
                    onChange={(e) =>
                      setSettings((s) => ({
                        ...s,
                        relay_address: e.target.value,
                      }))
                    }
                    placeholder="relay.example.com"
                  />
                </Field>
                <Field title={tr("pool", "Managed balancer pool")}>
                  <SelectNative
                    disabled={!operate}
                    value={settings.balancer_uuid}
                    onChange={(e) =>
                      setSettings((s) => ({
                        ...s,
                        balancer_uuid: e.target.value,
                      }))
                    }
                  >
                    <option value="">
                      {tr("noPool", "Do not manage a pool")}
                    </option>
                    {balancers
                      .filter((b) => b.enable)
                      .flatMap((b) =>
                        (b.pools ?? [])
                          .filter((p) => p.enable)
                          .map((p) => (
                            <option key={p.id} value={`pool-${p.id}`}>
                              {b.name} · {p.inboundRemark || `#${p.id}`}
                            </option>
                          )),
                      )}
                  </SelectNative>
                </Field>
                <Field title={tr("sni", "TLS probe SNI")}>
                  <Input
                    disabled={!operate || probes.length > 0}
                    value={settings.sni}
                    onChange={(e) =>
                      setSettings((s) => ({ ...s, sni: e.target.value }))
                    }
                    placeholder="probe.example.com"
                  />
                </Field>
                <Field title={tr("ports", "TLS probe ports (comma-separated)")}>
                  <Input
                    disabled={!operate || probes.length > 0}
                    value={ports}
                    onChange={(e) => setPorts(e.target.value)}
                  />
                </Field>
                {mtuSupported && (
                  <>
                    <Field
                      title={tr("mtuWireGuard", "WireGuard MTU")}
                      hint={tr(
                        "mtuHint",
                        "1280–1420. QUIC relays (Hysteria2) need at least 1308.",
                      )}
                    >
                      <Input
                        type="number"
                        min={MESH_MTU_MIN}
                        max={MESH_MTU_MAX}
                        step={1}
                        disabled={!operate || pending || mtuAuto}
                        value={mtu || ""}
                        aria-invalid={mtuInvalid}
                        onChange={(e) =>
                          setMTUDraft({ mtu: Number(e.target.value), mtu_auto: mtuAuto })
                        }
                      />
                    </Field>
                    <div className="flex items-end pb-6">
                      <CheckboxField
                        className="min-h-11"
                        label={tr(
                          "mtuAuto",
                          "Automatically calculate MTU for each link",
                        )}
                        checked={mtuAuto}
                        disabled={!operate || pending}
                        onChange={(e) =>
                          setMTUDraft({ mtu, mtu_auto: e.target.checked })
                        }
                      />
                    </div>
                    {mtuInvalid && (
                      <p role="alert" className="text-sm text-red-600 dark:text-red-400">
                        {tr("mtuInvalid", "Enter a whole number from 1280 to 1420.")}
                      </p>
                    )}
                  </>
                )}
              </div>
              {probes.length === 0 && (
                <p className="mt-3 text-sm text-[var(--fg-muted)]">
                  {tr(
                    "probeHelp",
                    "Use ports that answer HTTPS with this SNI on every exit. Leave empty for overlay monitoring only. TCP connect alone does not prove a working path.",
                  )}
                </p>
              )}
            </Surface>
          )}
          {tab === "settings" && (
            <>
              <Surface>
                <h2 className="font-semibold">
                  {tr("probesSharedTitle", "Checks for all nodes")}
                </h2>
                <p className="mt-1 text-sm text-[var(--fg-muted)]">
                  {tr(
                    "probesSharedTitleHint",
                    "Pick a connection that is published on every exit node - one check validates the whole mesh.",
                  )}
                </p>
                <div className="mt-4">
                  <MeshProbes
                    probes={probes}
                    setProbes={setProbes}
                    targets={status?.probe_targets}
                    snapshotAt={status?.snapshot_at}
                    reload={probeReload}
                    mode="shared"
                    operate={operate}
                    tr={tr}
                    onCreateAll={() => {
                      const el = document.getElementById(
                        "mesh-create-all",
                      ) as HTMLDetailsElement | null;
                      if (el) {
                        el.open = true;
                        el.scrollIntoView({
                          behavior: "smooth",
                          block: "center",
                        });
                      }
                    }}
                  />
                </div>
                <div className="mt-3">
                  <details
                    id="mesh-create-all"
                    className="rounded-xl border border-[var(--border)] px-3 py-2"
                  >
                    <summary className="cursor-pointer select-none text-sm font-medium">
                      {tr("inboundTitle", "Create a connection for all mesh nodes")}
                    </summary>
                    <p className="mt-1 text-xs text-[var(--fg-muted)]">
                      {tr(
                        "inboundHint",
                        "One connection is created and published on every mesh node; the client placements appear automatically.",
                      )}
                    </p>
                    <div className="mt-3">
                      <MeshInboundCreate
                        operate={operate}
                        tr={tr}
                        onDone={() => {
                          setProbeReload((v) => v + 1);
                          void getJson<Status>(panel("mesh/status")).then((r) => {
                            if (!r.success) return;
                            setStatus(r.obj);
                            setSettings((s) => ({
                              ...s,
                              probes: r.obj.settings.probes || [],
                            }));
                          });
                        }}
                      />
                    </div>
                  </details>
                </div>
              </Surface>
              <Surface>
                <h2 className="font-semibold">
                  {tr("probesByNodeTitle", "Checks by node and connection")}
                </h2>
                <p className="mt-1 text-sm text-[var(--fg-muted)]">
                  {tr(
                    "probesByNodeHint",
                    "Pick a node and one of its connections, then add the check.",
                  )}
                </p>
                <div className="mt-4">
                  <MeshProbes
                    probes={probes}
                    setProbes={setProbes}
                    targets={status?.probe_targets}
                    snapshotAt={status?.snapshot_at}
                    reload={probeReload}
                    mode="nodes"
                    operate={operate}
                    tr={tr}
                  />
                </div>
              </Surface>
              <Surface>
                <p className="text-sm text-[var(--fg-muted)]">
                  {tr(
                    "probesHowTo",
                    'How to add a check: 1) connect a node with the "Connect a participant to mesh" button (Mesh nodes tab); 2) create a connection for the mesh above - it appears in the list automatically; 3) pick the node and one of its connections and press "Add to check"; 4) turn the switch on and press Save.',
                  )}
                </p>
                {operate && (
                  <Button
                    className="mt-4 min-h-11"
                    variant="primary"
                    loading={pending}
                    disabled={busy || !status || mtuInvalid}
                    onClick={() =>
                      void mutate(
                        "settings",
                        {
                          ...meshSettingsMTU(
                            { ...settings, ...mtuDraft },
                            mtuSupported && mtuDraft !== null,
                          ),
                          probe_ports: ports
                            .split(",")
                            .filter((p) => p.trim())
                            .map(Number),
                          probes: probes
                            .filter(
                              (p) => p && p.port && p.sni && p.on !== false,
                            )
                            .map((p) => ({
                              node: p.node || "",
                              port: Number(p.port),
                              sni: p.sni,
                            })),
                        },
                        (obj) => {
                          const stored = obj as Settings | null;
                          if (!stored) return;
                          setStatus((s) => s && { ...s, settings: stored });
                          setMTUDraft(null);
                        },
                      )
                    }
                  >
                    {tr("save", "Save configuration")}
                  </Button>
                )}
              </Surface>
            </>
          )}
          {status?.running && (
            <>
              {tab === "network" && (
                <MeshOverview
                  view={status}
                  label={label}
                  busy={busy}
                  operate={operate}
                  action={action}
                  manage={() => setTab("nodes")}
                />
              )}
              {tab === "automation" && (
                <Surface>
                  <h2 className="font-semibold">
                    {tr("automation", "Automation")}
                  </h2>
                  <div className="mt-4 grid gap-4 md:grid-cols-3">
                    {(
                      [
                        [
                          "auto_relay",
                          "autoRelay",
                          "Switch relays automatically",
                        ],
                        [
                          "auto_balancer",
                          "autoBalancer",
                          "Exclude unreachable nodes from the selected pool",
                        ],
                        [
                          "auto_ip_update",
                          "autoIP",
                          "Follow a node's public IP",
                        ],
                      ] as const
                    ).map(([flag, key, fallback]) => (
                      <ToggleRow
                        key={flag}
                        label={tr(key, fallback)}
                        hint={tr(`${key}Hint`, "")}
                        checked={Boolean(status[flag])}
                        disabled={!operate || busy || !status.quorum?.quorum}
                        onChange={(v) => void action("flags", { [flag]: v })}
                      />
                    ))}
                  </div>
                  <p className="mt-4 text-sm text-[var(--fg-muted)]">
                    {tr(
                      "ipHelp",
                      "IP updates require the agent to stay online and report its new address. DNS is managed separately. Manual pool exclusions remain unchanged.",
                    )}
                  </p>
                  {status.balancer_error && settings.balancer_uuid && (
                    <p role="status" className="mt-3 text-sm">
                      {status.balancer_error}
                    </p>
                  )}
                </Surface>
              )}
              {tab === "nodes" && (
                <Surface>
                  <h2 className="font-semibold">{tr("nodes", "Mesh nodes")}</h2>
                  {!names.length && (
                    <p className="mt-3 text-sm text-[var(--fg-muted)]">
                      {tr(
                        "empty",
                        "Add existing workers below. The panel itself never joins the overlay.",
                      )}
                    </p>
                  )}
                  <p className="mt-2 text-xs leading-relaxed text-[var(--fg-muted)]">
                    {tr(
                      "nodeActionsHint",
                      "Relay mode affects exit publication, not mesh transit. etcd membership is independent of entry/exit roles. Remove an etcd member before removing its mesh agent.",
                    )}
                  </p>
                  <div className="mt-4 grid gap-3">
                    {names.map((name) => {
                      const n = status.enrolled![name],
                        top = status.topology?.nodes.find(
                          (v) => v.name === name,
                        ),
                        member = status.quorum?.members.some(
                          (m) => m.name === name,
                        ),
                        age = top?.agent_age,
                        mtuLabel = nodeMTULabel(top),
                        scope = status.relays?.[name]?.scope,
                        relayInbounds = availableRelayInbounds(
                          inbounds,
                          relayNodeId(name, n.rw_node),
                        );
                      return (
                        <div
                          key={name}
                          className="rounded-xl border border-[var(--border)] p-4"
                        >
                          <div className="flex flex-wrap justify-between gap-4">
                            <div>
                              <h3 className="font-medium">
                                {label(name)} ·{" "}
                                {n.role === "entry"
                                  ? tr("entry", "Entry")
                                  : tr("exit", "Exit")}
                              </h3>
                              <p className="mt-1 break-all font-mono text-xs">
                                {n.host} → {n.overlay}
                              </p>
                              <p className="mt-1 text-sm text-[var(--fg-muted)]">
                                {age == null
                                  ? tr("awaiting", "Waiting for agent")
                                  : age < 30
                                    ? tr("online", "Agent online")
                                    : `${tr("stale", "Last report")} ${age} ${tr("seconds", "s")}`}
                                {member ? " · etcd" : ""}
                                {status.relays?.[name]?.pending
                                  ? ` · ${tr("recovering", "Relay operation pending")}`
                                  : ""}
                                {top?.mtu_reported === false
                                  ? ` · ${tr("mtuNotReported", "MTU not reported by this agent image (1280 assumed)")}`
                                  : mtuLabel
                                    ? ` · MTU ${mtuLabel}`
                                    : ""}
                              </p>
                              {Object.entries(top?.mtu_error ?? {}).map(([peer, reason]) => (
                                <p key={peer} className="mt-1 break-words text-xs text-amber-700 dark:text-amber-400">
                                  {tr("mtuError", "MTU measurement failed")} · {label(peer)} · {reason}
                                </p>
                              ))}
                            </div>
                            {operate && (
                              <div className="flex flex-wrap items-center justify-end gap-2">
                                {n.role === "exit" && (
                                  <>
                                    <SelectNative
                                      className="!w-40 shrink-0"
                                      aria-label={`${tr("relayMode", "Relay mode")} ${label(name)}`}
                                      disabled={busy || !status.quorum?.quorum}
                                      value={status.relay_modes?.[name] ?? "auto"}
                                      onChange={(e) =>
                                        void action("relay", {
                                          exit: name,
                                          mode: e.target.value,
                                        })
                                      }
                                    >
                                      <option value="auto">
                                        {tr("auto", "Automatic")}
                                      </option>
                                      <option value="direct">
                                        {tr("direct", "Direct")}
                                      </option>
                                      <option value="relay">
                                        {tr("relay", "Relay")}
                                      </option>
                                    </SelectNative>
                                    <MeshRelayScopeSelect
                                      className="!w-40 shrink-0"
                                      scope={scope}
                                      available={relayInbounds}
                                      allLabel={tr("relayInboundsAll", "All")}
                                      ariaLabel={`${tr("relayInbounds", "Inbounds")} ${label(name)}`}
                                      disabled={busy || !status.quorum?.quorum || !can("inbounds:read")}
                                      onCommit={(next) =>
                                        action("relay", {
                                          exit: name,
                                          mode:
                                            status.relay_modes?.[name] ??
                                            "auto",
                                          inbounds: next,
                                        })
                                      }
                                    />
                                  </>
                                )}
                                <IconButton
                                  label={
                                    member && (status.quorum?.size ?? 0) <= 3
                                      ? tr(
                                          "minVotersHint",
                                          "Cannot remove: at least three healthy voters must remain",
                                        )
                                      : member
                                        ? tr("removeEtcd", "Remove from etcd")
                                        : tr("addEtcd", "Add to etcd")
                                  }
                                  className="!h-10 !w-10 border border-[var(--border)] bg-[var(--bg-elevated)]"
                                  disabled={
                                    busy ||
                                    !status.quorum?.quorum ||
                                    (member && (status.quorum?.size ?? 0) <= 3)
                                  }
                                  onClick={() =>
                                    ask(
                                      member
                                        ? tr("removeEtcd", "Remove from etcd")
                                        : tr("addEtcd", "Add to etcd"),
                                      tr(
                                        "etcdHelp",
                                        "A new member joins as a learner and votes after synchronization. Removal must leave at least three healthy voters. Node data is preserved.",
                                      ),
                                      "etcd",
                                      { name, member: !member },
                                    )
                                  }
                                >
                                  {member ? (
                                    <LogOut size={17} />
                                  ) : (
                                    <Database size={17} />
                                  )}
                                </IconButton>
                                <IconButton
                                  label={
                                    member
                                      ? tr(
                                          "removeAgentMemberHint",
                                          "Remove this node from etcd before removing its mesh agent",
                                        )
                                      : tr("remove", "Remove mesh from node")
                                  }
                                  className="!h-10 !w-10 border border-[var(--border)] bg-[var(--bg-elevated)] !text-rose-400"
                                  disabled={busy || member}
                                  onClick={() =>
                                    ask(
                                      tr("remove", "Remove mesh from node"),
                                      tr(
                                        "removeHelp",
                                        "Stops this panel's mesh agent and links. Worker services and etcd data are preserved.",
                                      ),
                                      "remove",
                                      { name },
                                    )
                                  }
                                >
                                  <Trash2 size={17} />
                                </IconButton>
                              </div>
                            )}
                          </div>
                        </div>
                      );
                    })}
                  </div>
                  <div className="mt-6 border-t border-[var(--border)] pt-4">
                    <h3 className="font-semibold">
                      etcd · {status.quorum?.healthy ?? 0}/
                      {status.quorum?.size ?? 0}
                    </h3>
                    <p className="mt-1 text-sm text-[var(--fg-muted)]">
                      {tr(
                        "quorumHelp",
                        "Choose three installed nodes for the initial quorum. Clients and peers use mTLS from the start.",
                      )}
                    </p>
                    <p className="mt-2 text-xs text-[var(--fg-subtle)]">
                      {tr(
                        "membershipHint",
                        "Adding a member installs etcd as a learner and promotes it after synchronization. Removing a voter is disabled when only three remain.",
                      )}
                    </p>
                    {(!status.quorum?.size || status.bootstrap_pending) &&
                      operate && (
                        <>
                          <div className="my-4 flex flex-wrap gap-4">
                            {names.map((name) => (
                              <CheckboxField
                                key={name}
                                label={label(name)}
                                className="min-h-11"
                                checked={members.includes(name)}
                                onChange={(e) =>
                                  setMembers((v) =>
                                    e.target.checked
                                      ? [...v, name]
                                      : v.filter((n) => n !== name),
                                  )
                                }
                              />
                            ))}
                          </div>
                          <Button
                            className="min-h-11"
                            disabled={
                              busy || ![3, 5, 7].includes(members.length)
                            }
                            onClick={() =>
                              ask(
                                tr("bootstrap", "Install initial etcd quorum"),
                                tr(
                                  "bootstrapHelp",
                                  "Installs a new isolated etcd on selected nodes. Existing etcd containers and data are never overwritten.",
                                ),
                                "bootstrap",
                                { names: members },
                              )
                            }
                          >
                            {tr("bootstrap", "Install initial etcd quorum")}
                          </Button>
                        </>
                      )}
                  </div>
                </Surface>
              )}
              {tab === "nodes" && operate && (
                <Surface>
                  <h2 className="font-semibold">
                    {tr("enroll", "Connect a participant to mesh")}
                  </h2>
                  <p className="mt-2 text-sm text-[var(--fg-muted)]">
                    {tr(
                      "enrollHelp",
                      "Mesh is built into the node and balancer images. Select a participant and role; the panel configures it through the existing API. Use the supplied Docker Compose with a persistent data volume.",
                    )}
                  </p>
                  <form
                    className="mt-4 grid gap-3 rounded-xl border border-[var(--border)] bg-[var(--bg-elevated)] p-4 sm:grid-cols-2"
                    onSubmit={(e) => {
                      e.preventDefault();
                      void action("enroll", {nodeId, kind: participantKind, role, transport: "embedded"});
                    }}
                  >
                    <Field
                      title={tr("worker", "Registered participant")}
                      hint={tr(
                        "workerHint",
                        "Select an enabled node or balancer registered in the panel. The panel itself does not join mesh.",
                      )}
                    >
                      <SelectNative
                        value={`${participantKind}:${nodeId}`}
                        onChange={(e) => {const [kind,id]=e.target.value.split(":");setParticipantKind(kind);setNodeId(Number(id));if(kind==="balancer")setRole("entry");}}
                      >
                        <option value="node:0">
                          {tr("choose", "Choose a node")}
                        </option>
                        {nodes
                          .filter((n) => n.enable)
                          .map((n) => (
                            <option value={`node:${n.id}`} key={`node:${n.id}`}>
                              {n.name}
                            </option>
                          ))}
                        {balancers.filter((b)=>b.enable).map((b)=><option value={`balancer:${b.id}`} key={`balancer:${b.id}`}>{tr("balancerParticipant", "Balancer")}: {b.name}</option>)}
                      </SelectNative>
                    </Field>
                    <Field
                      title={tr("role", "Mesh role")}
                      hint={tr(
                        "roleHint",
                        "Entry nodes check exit availability and accept relay traffic. Exit nodes provide worker services. Both can carry mesh transit.",
                      )}
                    >
                      <SelectNative
                        value={role}
                        onChange={(e) => setRole(e.target.value)}
                      >
                        <option value="entry">{tr("entry", "Entry")}</option>
                        <option value="exit" disabled={participantKind==="balancer"}>{tr("exit", "Exit")}</option>
                      </SelectNative>
                    </Field>
                    <div>
                      <Button
                        className="min-h-11"
                        type="submit"
                        variant="primary"
                        loading={pending}
                        disabled={
                          busy || !nodeId
                        }
                      >
                        {tr("install", "Connect to mesh")}
                      </Button>
                    </div>
                  </form>
                </Surface>
              )}
              {tab === "events" && (
                <Surface>
                  <h2 className="mb-4 font-semibold">
                    {tr("journal", "Journal")}
                  </h2>
                  <p className="mb-4 text-xs text-[var(--fg-muted)]">
                    {tr(
                      "journalHelp",
                      "Controller events and operation steps retained by mesh. Use filters or download the displayed journal.",
                    )}
                  </p>
                  <LogExplorer
                    source={{ type: "panel", id: 0 }}
                    entries={journal}
                    defaultRange="all"
                  />
                </Surface>
              )}
            </>
          )}
        </div>
      )}
      <ConfirmDialog
        open={Boolean(confirm)}
        title={confirm?.title ?? ""}
        description={confirm?.description}
        confirmLabel={tr("continue", "Continue")}
        cancelLabel={tr("cancel", "Cancel")}
        loading={pending}
        onCancel={() => setConfirm(null)}
        onConfirm={async () => {
          if (confirm && (await action(confirm.action, confirm.body)))
            setConfirm(null);
        }}
      />
    </PageScaffold>
  );
}
