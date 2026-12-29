"use client";

import {
  Activity,
  ChartNoAxesCombined,
  Copy,
  FileText,
  Filter,
  LayoutGrid,
  LayoutList,
  ArrowDownUp,
  Network,
  Plus,
  Power,
  RefreshCw,
  Table2,
  Trash2,
} from "lucide-react";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { getJson, postJson } from "@/lib/api";
import { copyTextToClipboard } from "@/lib/copyToClipboard";
import {
  addressForHostComposeHint,
  buildAddressFromHostPort,
  DEFAULT_NODE_PORT,
  isValidNodePortString,
  parseNodeAddressToHostPort,
} from "@/lib/nodeAddress";
import { formatIPTarget, parseIPCheck, parseJSONStringArray, type IPCheck } from "@/lib/ipCheck";
import {
  joinNameFlag,
  NAME_FLAG_SELECT_OPTIONS,
  splitNameFlag,
} from "@/lib/nameFlag";
import { NodeRegisterStep } from "@/components/NodeRegisterStep";
import { NodeSSHProvisionSteps, type SSHProvisionStep } from "@/components/NodeSSHProvisionSteps";
import { TrafficHistoryModal, type TrafficTarget } from "@/components/TrafficHistoryModal";
import { NodeResourceDrawer } from "@/components/NodeResourceDrawer";
import { nodeEnrollmentEvent, nodeEnrollmentFields, takeNodeEnrollment } from "@/lib/assistantEnrollment";
import { ReadOnlyScope, useCan, useRbac } from "@/lib/rbac";
import { EntityLogsModal } from "@/components/EntityLogsModal";
import {
  NodeListView,
  NodeTilesView,
  type NodeViewMode,
} from "@/components/nodes/NodeListViews";
import { applyOrder, useReorderDnd } from "@/lib/useReorderDnd";
import { DragHandle } from "@/components/ui/drag-handle";
import { NodeColumnFiltersBar } from "@/components/nodes/NodeColumnFiltersBar";
import {
  NodeStatusBadge,
  TelemtStateBadge,
  AmneziaWgStateBadge,
  XrayStateBadge,
} from "@/components/nodes/nodeBadges";
import {
  NODES_VIEW_MODE_STORAGE_KEY,
  readListViewMode,
  writeListViewMode,
} from "@/lib/listViewModeStorage";
import { usePanelWebSocket } from "@/lib/panelWebSocket";
import { panel } from "@/lib/paths";
import { mergeNodeLoad, parseSeriesByNode, type NodeLoad } from "@/lib/nodeLoad";
import { PageScaffold, PageHeader, SectionHelpModal, Surface } from "@/components/panel";
import {
  Button,
  CheckboxField,
  RadioOptionCard,
  HelpTooltip,
  IconButton,
  IconTile,
  Input,
  Modal,
  Reveal,
  SelectNative,
  Segmented,
  Spinner,
  Switch,
  useToast,
} from "@/components/ui";
import { xrayVersionLabel } from "@/lib/nodeXrayBuild";
import { NodeCoreModal, type NodeCoreKind } from "@/components/nodes/NodeCoreModal";

/** Pre-`pairing` auth_mode from older DB / API rows. */
const LEGACY_NODE_AUTH_PAIRING = "remna";

type InboundRef = { id?: number; remark?: string };
type ProfileRef = { id?: number; name?: string };

type XrayProfileRow = { id: number; name: string; isDefault?: boolean };

function FamilyBadge({ label, ok }: { label: string; ok?: boolean }) {
  const tone =
    ok === true
      ? "text-emerald-500 border-emerald-500/40"
      : ok === false
        ? "text-rose-500 border-rose-500/40"
        : "text-[var(--fg-subtle)] border-[var(--border)]";
  return (
    <span className={`rounded border px-1 font-mono text-[10px] leading-4 ${tone}`}>
      {label}
      {ok === true ? " ✓" : ok === false ? " ✗" : ""}
    </span>
  );
}

type NodeRow = {
  id: number;
  name: string;
  address: string;
  addressIpv6?: string;
  ipVersion?: string;
  ipCheck?: string;
  ifaceIpv4?: string;
  ifaceIpv6?: string;
  apiKey?: string;
  authMode?: string;
  status: string;
  lastCheck?: number;
  responseTime?: number;
  useTls?: boolean;
  certPath?: string;
  keyPath?: string;
  insecureTls?: boolean;
  trafficLimitGB?: number;
  trafficResetDay?: number;
  bandwidthMbps?: number;
  inbounds?: InboundRef[];
  profiles?: ProfileRef[];
  xrayVersion?: string;
  /** Release the worker reports as installed (fork tag, "bundled" or empty) */
  xrayBuild?: string;
  telemtVersion?: string;
  /** SharX worker build (from node /api/v1/status sharxVersion), cached in DB */
  workerVersion?: string;
  /** Worker Xray: running | stopped | error | unknown */
  xrayState?: string;
  /** Worker Telemt sidecars: running | stopped | unknown */
  telemtState?: string;
  /** Worker AmneziaWG sidecars: running | stopped | unknown */
  amneziawgState?: string;
  /** When false, panel skips health, stats, and config to this node */
  enable?: boolean;
  sortOrder?: number;
};

type ClientNodeMatrixCell = {
  online?: boolean;
};

type ClientNodeMatrixRow = {
  values?: ClientNodeMatrixCell[];
};

type ClientNodeMatrixCol = {
  id?: number;
};

type ClientNodeMatrixPayload = {
  nodes?: ClientNodeMatrixCol[];
  rows?: ClientNodeMatrixRow[];
};

/** Stable Docker Hub image. Self-hosters may use their own mirror. */
const NODE_DOCKER_IMAGE = "docker.io/konstpic/sharxnode:latest";
const REGISTER_HANDSHAKE_PREVIEW_MS = 3500;

type PendingRegistration = {
  nodeId: number;
  secretKey?: string;
};

/** Host-network worker + Watchtower sidecar (127.0.0.1:8081) for in-panel image updates, same contract as the panel stack. */
function buildNodeDockerComposeYaml(secretKey: string, nodePort?: number) {
  // The node agent listens on 8080 unless SHARX_NODE_PORT says otherwise.
  const portEnv = nodePort && nodePort !== 8080 && nodePort > 0 && nodePort <= 65535 ? `      SHARX_NODE_PORT: "${nodePort}"\n` : "";
  return `services:
  node:
    image: ${NODE_DOCKER_IMAGE}
    container_name: sharx-node
    restart: unless-stopped
    labels:
      com.centurylinklabs.watchtower.enable: "true"
    cap_add: [NET_ADMIN, NET_RAW]
    devices:
      - /dev/net/tun:/dev/net/tun
    network_mode: host
    volumes:
      - sharx-node-bin:/app/bin
      - sharx-node-logs:/app/logs
      - sharx-node-cert:/app/cert
      - sharx-node-data:/app/data
    environment:
      SECRET_KEY: ${JSON.stringify(secretKey)}
${portEnv}      XUI_DOCKER_UPDATER_URL: http://127.0.0.1:8081/v1/update
      XUI_DOCKER_UPDATER_TOKEN: \${WATCHTOWER_HTTP_API_TOKEN:-local-dev-insecure-watchtower-token}

  watchtower:
    image: beatkind/watchtower:2.3.2
    container_name: sharx_node_watchtower
    restart: unless-stopped
    ports:
      - "127.0.0.1:8081:8080"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
    command:
      - --http-api-update
    environment:
      WATCHTOWER_HTTP_API_TOKEN: \${WATCHTOWER_HTTP_API_TOKEN:-local-dev-insecure-watchtower-token}
      WATCHTOWER_LABEL_ENABLE: "true"
      WATCHTOWER_CLEANUP: "true"
    labels:
      com.centurylinklabs.watchtower.enable: "false"
    networks:
      - sharx_node_net

networks:
  sharx_node_net:
    driver: bridge

volumes:
  sharx-node-bin:
  sharx-node-logs:
  sharx-node-cert:
  sharx-node-data:
`;
}

export function NodesPage() {
  const { t } = useTranslation();
  const canCreate = useCan("nodes:create");
  const { me } = useRbac();
  const canUpdate = useCan("nodes:update");
  const canDelete = useCan("nodes:delete");
  const canOperate = useCan("nodes:operate");
  const canDiagnose = useCan("nodes:diagnose");
  const canLogs = useCan("logs:read");
  const toast = useToast();
  const ws = usePanelWebSocket();
  const resyncAfterDisconnect = useRef(false);
  const [rows, setRows] = useState<NodeRow[]>([]);
  const [onlineUsersByNode, setOnlineUsersByNode] = useState<Record<number, number>>(
    {},
  );
  const [loading, setLoading] = useState(true);
  const [nameFilter, setNameFilter] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [xrayStateFilter, setXrayStateFilter] = useState("all");
  const [filtersVisible, setFiltersVisible] = useState(false);
  const [viewMode, setViewModeState] = useState<NodeViewMode>("table");

  useEffect(() => {
    setViewModeState(readListViewMode(NODES_VIEW_MODE_STORAGE_KEY));
  }, []);

  const setViewMode = useCallback((mode: NodeViewMode) => {
    setViewModeState(mode);
    writeListViewMode(NODES_VIEW_MODE_STORAGE_KEY, mode);
  }, []);

  const [addOpen, setAddOpen] = useState(false);
  const [addWizardStep, setAddWizardStep] = useState<1 | 2 | 3>(1);
  const [isRegistering, setIsRegistering] = useState(false);
  const [registerPhase, setRegisterPhase] = useState<"create" | "verify">(
    "create",
  );
  const [registerError, setRegisterError] = useState<string | null>(null);
  const [registerFailKind, setRegisterFailKind] = useState<
    "add" | "check" | null
  >(null);
  const [pendingReg, setPendingReg] = useState<PendingRegistration | null>(
    null,
  );
  const [createdSecretKey, setCreatedSecretKey] = useState<string | null>(null);
  // Panel-wide pairing secret: same for every node, fetched once on modal open.
  const [panelSecretKey, setPanelSecretKey] = useState<string | null>(null);
  const [panelSecretLoading, setPanelSecretLoading] = useState(false);

  // Install mode: "manual" is the existing copy-paste-compose flow; "auto" has the panel SSH
  // into the target server and deploy it directly.
  const [installMode, setInstallMode] = useState<"manual" | "auto">("manual");
  const [sshPort, setSshPort] = useState("22");
  const [sshUsername, setSshUsername] = useState("root");
  const [sshAuthMethod, setSshAuthMethod] = useState<"password" | "key">("password");
  const [sshPassword, setSshPassword] = useState("");
  const [sshPrivateKey, setSshPrivateKey] = useState("");
  const [sshPassphrase, setSshPassphrase] = useState("");
  const [sshInstallDir, setSshInstallDir] = useState("");
  const [sshWatchtowerPort, setSshWatchtowerPort] = useState("");
  const [sshTaskId, setSshTaskId] = useState<string | null>(null);
  const [sshSteps, setSshSteps] = useState<SSHProvisionStep[]>([]);
  const [sshTaskStatus, setSshTaskStatus] = useState<"running" | "success" | "error" | null>(null);
  const [sshTaskError, setSshTaskError] = useState<string | null>(null);
  const sshPollAbort = useRef<{ cancelled: boolean } | null>(null);

  const [trafficTarget, setTrafficTarget] = useState<TrafficTarget | null>(null);
  const [metricsNode, setMetricsNode] = useState<{ id: number; name: string } | null>(null);
  const [logsNode, setLogsNode] = useState<{ id: number; name: string } | null>(null);
  const [multiNode, setMultiNode] = useState<boolean | null>(null);
  const [profileList, setProfileList] = useState<XrayProfileRow[]>([]);
  const [profileListLoading, setProfileListLoading] = useState(false);
  const [profileAssignNodeId, setProfileAssignNodeId] = useState<number | null>(null);
  const [selectedProfileId, setSelectedProfileId] = useState<number | null>(null);
  const [profileAssignSubmitting, setProfileAssignSubmitting] = useState(false);

  const [deleteTarget, setDeleteTarget] = useState<NodeRow | null>(null);
  const [hostKeyPrompt, setHostKeyPrompt] = useState<{ fingerprint: string; keyType: string } | null>(null);
  const hostKeyResolver = useRef<((ok: boolean) => void) | null>(null);
  const askHostKey = useCallback(
    (info: { fingerprint: string; keyType: string }) =>
      new Promise<boolean>((resolve) => {
        hostKeyResolver.current = resolve;
        setHostKeyPrompt(info);
      }),
    [],
  );
  const answerHostKey = useCallback((ok: boolean) => {
    hostKeyResolver.current?.(ok);
    hostKeyResolver.current = null;
    setHostKeyPrompt(null);
  }, []);
  const [deleteSubmitting, setDeleteSubmitting] = useState(false);
  const [draftDeleteBusy, setDraftDeleteBusy] = useState(false);
  const [form, setForm] = useState({
    nameFlag: "",
    name: "",
    host: "",
    port: DEFAULT_NODE_PORT,
    useTls: false,
    certPath: "",
    keyPath: "",
    insecureTls: false,
    trafficLimitGB: "0",
    trafficResetDay: "0",
    bandwidthMbps: "0",
  });

  const [editOpen, setEditOpen] = useState(false);
  const [editSubmitting, setEditSubmitting] = useState(false);
  const [editId, setEditId] = useState<number | null>(null);
  const [togglingEnableId, setTogglingEnableId] = useState<number | null>(null);
  const [telemtStoppingId, setTelemtStoppingId] = useState<number | null>(null);
  const [xrayStoppingId, setXrayStoppingId] = useState<number | null>(null);
  const [telemtRestartingId, setTelemtRestartingId] = useState<number | null>(null);
  const [amneziawgStoppingId, setAmneziawgStoppingId] = useState<number | null>(null);
  const [amneziawgRestartingId, setAmneziawgRestartingId] = useState<number | null>(null);
  const [xrayRestartingId, setXrayRestartingId] = useState<number | null>(null);
  const [coreNode, setCoreNode] = useState<NodeRow | null>(null);
  const [coreKind, setCoreKind] = useState<NodeCoreKind>("xray");
  const [editForm, setEditForm] = useState({
    name: "",
    nameFlag: "",
    host: "",
    port: DEFAULT_NODE_PORT,
    addressIpv6: "",
    ipVersion: "auto",
    trafficLimitGB: "0",
    trafficResetDay: "0",
    bandwidthMbps: "0",
    enable: true,
    useTls: false,
    certPath: "",
    keyPath: "",
    insecureTls: false,
  });
  const [ipCheck, setIpCheck] = useState<IPCheck | null>(null);
  const [ipChecking, setIpChecking] = useState(false);
  const [ifaceV4, setIfaceV4] = useState<string[]>([]);
  const [ifaceV6, setIfaceV6] = useState<string[]>([]);
  // Saved address of the node being edited (host|port|addressIpv6): the probe runs
  // against the saved record, so edits in the form must be saved before checking.
  const [savedAddressKey, setSavedAddressKey] = useState("");
  const ipCheckSeq = useRef(0);

  const load = useCallback(async () => {
    setLoading(true);
    const r = await getJson<NodeRow[]>(panel("node/list"));
    setLoading(false);
    if (r.success && Array.isArray(r.obj)) {
      setRows(r.obj as NodeRow[]);
    } else {
      setRows([]);
      if (!r.success) {
        toast.error(t("pages.nodes.loadError"));
      }
    }
  }, [t, toast]);
  useEffect(() => {
    const refresh = () => { void load(); };
    window.addEventListener("sharx:assistant-refresh", refresh);
    return () => window.removeEventListener("sharx:assistant-refresh", refresh);
  }, [load]);

  const loadOnlineUsersByNode = useCallback(async () => {
    const r = await getJson<ClientNodeMatrixPayload>(panel("node/client-traffic-per-node"));
    if (!r.success || !r.obj) {
      setOnlineUsersByNode({});
      return;
    }
    const payload = r.obj as ClientNodeMatrixPayload;
    const nodes = Array.isArray(payload.nodes) ? payload.nodes : [];
    const matrixRows = Array.isArray(payload.rows) ? payload.rows : [];
    const counts: Record<number, number> = {};
    nodes.forEach((node, idx) => {
      if (typeof node.id === "number") {
        counts[node.id] = matrixRows.reduce((acc, row) => {
          const cell = Array.isArray(row.values) ? row.values[idx] : undefined;
          return acc + (cell?.online ? 1 : 0);
        }, 0);
      }
    });
    setOnlineUsersByNode(counts);
  }, []);

  useEffect(() => {
    void load();
    void loadOnlineUsersByNode();
  }, [load, loadOnlineUsersByNode]);

  const loadMultiNode = useCallback(async () => {
    const s = await postJson<Record<string, unknown>>(panel("setting/all"));
    if (s.success && s.obj) {
      setMultiNode(Boolean((s.obj as { multiNodeMode?: boolean }).multiNodeMode));
    }
  }, []);

  useEffect(() => {
    void loadMultiNode();
  }, [loadMultiNode]);

  useEffect(() => {
    if (!ws) return;
    const onNodes = (p: unknown) => {
      if (!Array.isArray(p)) return;
      setRows(p as NodeRow[]);
    };
    const onDisc = () => {
      resyncAfterDisconnect.current = true;
    };
    const onConn = () => {
      if (resyncAfterDisconnect.current) {
        resyncAfterDisconnect.current = false;
        void load();
        void loadOnlineUsersByNode();
      }
    };
    const onClientMatrix = (p: unknown) => {
      if (!p || typeof p !== "object") return;
      const payload = p as ClientNodeMatrixPayload;
      const nodes = Array.isArray(payload.nodes) ? payload.nodes : [];
      const matrixRows = Array.isArray(payload.rows) ? payload.rows : [];
      const counts: Record<number, number> = {};
      nodes.forEach((node, idx) => {
        if (typeof node.id === "number") {
          counts[node.id] = matrixRows.reduce((acc, row) => {
            const cell = Array.isArray(row.values) ? row.values[idx] : undefined;
            return acc + (cell?.online ? 1 : 0);
          }, 0);
        }
      });
      setOnlineUsersByNode(counts);
    };
    ws.on("nodes", onNodes);
    ws.on("client_traffic_per_node", onClientMatrix);
    ws.on("disconnected", onDisc);
    ws.on("connected", onConn);
    return () => {
      ws.off("nodes", onNodes);
      ws.off("client_traffic_per_node", onClientMatrix);
      ws.off("disconnected", onDisc);
      ws.off("connected", onConn);
    };
  }, [ws, load, loadOnlineUsersByNode]);

  const resetAddModal = useCallback(() => {
    setAddWizardStep(1);
    setIsRegistering(false);
    setRegisterPhase("create");
    setRegisterError(null);
    setRegisterFailKind(null);
    setPendingReg(null);
    setForm({
      nameFlag: "",
      name: "",
      host: "",
      port: DEFAULT_NODE_PORT,
      useTls: false,
      certPath: "",
      keyPath: "",
      insecureTls: false,
      trafficLimitGB: "0",
      trafficResetDay: "0",
      bandwidthMbps: "0",
    });
    setCreatedSecretKey(null);
    setProfileList([]);
    setProfileListLoading(false);
    setProfileAssignNodeId(null);
    setSelectedProfileId(null);
    setProfileAssignSubmitting(false);
    setInstallMode("manual");
    setSshPort("22");
    setSshUsername("root");
    setSshAuthMethod("password");
    setSshPassword("");
    setSshPrivateKey("");
    setSshPassphrase("");
    setSshInstallDir("");
    setSshWatchtowerPort("");
    setSshTaskId(null);
    setSshSteps([]);
    setSshTaskStatus(null);
    setSshTaskError(null);
    if (sshPollAbort.current) sshPollAbort.current.cancelled = true;
  }, []);

  const loadProfilesForAssign = useCallback(async () => {
    setProfileListLoading(true);
    const r = await getJson<XrayProfileRow[]>(panel("xray-core-config-profile/list"));
    setProfileListLoading(false);
    if (r.success && Array.isArray(r.obj)) {
      const list = r.obj;
      setProfileList(list);
      const def = list.find((p) => p.isDefault) ?? list[0];
      setSelectedProfileId(def ? def.id : null);
    } else {
      setProfileList([]);
      setSelectedProfileId(null);
    }
  }, []);

  const loadPanelSecret = useCallback(async () => {
    if (panelSecretKey) return;
    setPanelSecretLoading(true);
    try {
      const r = await getJson<{ secretKey?: string }>(panel("node/secret"));
      if (r.success && r.obj?.secretKey) {
        setPanelSecretKey(r.obj.secretKey);
      }
    } finally {
      setPanelSecretLoading(false);
    }
  }, [panelSecretKey]);

  const openAdd = () => {
    resetAddModal();
    setAddOpen(true);
    void loadPanelSecret();
    void loadMultiNode();
  };

  useEffect(() => {
    const userId = me?.userId;
    if (!userId || !canCreate || !multiNode) return;
    const receive = () => {
      const draft = takeNodeEnrollment(userId);
      if (!draft || Array.from(document.querySelectorAll('[role="dialog"]')).some((modal) => !modal.closest("[data-assistant-dock]"))) return;
      resetAddModal();
      setForm((current) => ({ ...current, ...nodeEnrollmentFields(draft) }));
      setAddOpen(true);
      void loadPanelSecret();
    };
    receive();
    window.addEventListener(nodeEnrollmentEvent, receive);
    return () => window.removeEventListener(nodeEnrollmentEvent, receive);
  }, [canCreate, multiNode, me?.userId, resetAddModal, loadPanelSecret]);

  const closeAdd = () => {
    if (isRegistering || profileAssignSubmitting) return;
    setAddOpen(false);
    resetAddModal();
  };


  const getAddBody = useCallback(():
    | { name: string; address: string; body: Record<string, unknown> }
    | null => {
    const name = joinNameFlag(form.nameFlag, form.name.trim());
    if (!isValidNodePortString(form.port)) return null;
    const address = buildAddressFromHostPort(form.host, form.port, {
      useTls: form.useTls,
    });
    if (!name || !address) return null;
    const trafficLimitGB = Number(form.trafficLimitGB);
    const tl =
      Number.isFinite(trafficLimitGB) && trafficLimitGB >= 0
        ? trafficLimitGB
        : 0;
    const body: Record<string, unknown> = {
      name,
      address,
      useTls: form.useTls,
      certPath: form.certPath.trim(),
      keyPath: form.keyPath.trim(),
      insecureTls: form.insecureTls,
    };
    if (tl > 0) {
      body.trafficLimitGB = tl;
    }
    const trafficResetDay = Number(form.trafficResetDay);
    if (Number.isFinite(trafficResetDay) && trafficResetDay >= 0 && trafficResetDay <= 31) {
      body.trafficResetDay = Math.floor(trafficResetDay);
    }
    const bandwidthMbps = Number(form.bandwidthMbps);
    if (Number.isFinite(bandwidthMbps) && bandwidthMbps >= 0) {
      body.bandwidthMbps = Math.floor(bandwidthMbps);
    }
    return { name, address, body };
  }, [form]);

  const runRegisterRef = useRef<
    (checkOnly: boolean) => Promise<void>
  >(async () => {});

  const wait = useCallback(
    (ms: number) => new Promise<void>((resolve) => window.setTimeout(resolve, ms)),
    [],
  );

  // Shared verify + finish tail: node/check, then either hand off to the profile-assignment
  // step (multi-node) or close the wizard. Takes `stash` as a plain argument rather than
  // reading it back from `pendingReg` state, so a caller that just computed it (runAutoInstallFlow,
  // right after its own node/add call) can hand it over directly instead of going through a
  // setPendingReg + re-render + stale-closure-ref round trip to get it back — that round trip
  // is exactly what used to leave the SSH auto-install wizard stuck forever on "Installed —
  // verifying connection…" once every SSH step had already finished.
  const verifyAndFinishRegistration = useCallback(
    async (stash: PendingRegistration) => {
      const sk0 = stash.secretKey?.trim() ?? "";
      if (sk0) {
        setCreatedSecretKey(sk0);
      }
      setRegisterPhase("verify");
      await wait(REGISTER_HANDSHAKE_PREVIEW_MS);
      const checkR = await postJson<unknown>(
        panel(`node/check/${stash.nodeId}`),
        {},
        true,
      );
      if (!checkR.success) {
        setRegisterFailKind("check");
        setRegisterError(
          (checkR as { msg?: string }).msg || t("pages.nodes.checkError"),
        );
        return;
      }

      if (multiNode === true) {
        setProfileAssignNodeId(stash.nodeId);
        setPendingReg(null);
        setAddWizardStep(3);
        void load();
        toast.success(t("pages.nodes.addSuccess"));
        void loadProfilesForAssign();
        return;
      }

      const sk = stash.secretKey?.trim() ?? "";
      if (!sk) {
        setPendingReg(null);
        setAddOpen(false);
        resetAddModal();
        void load();
        toast.success(t("pages.nodes.addSuccess"));
        return;
      }
      setPendingReg(null);
      void load();
      setAddOpen(false);
      resetAddModal();
      toast.success(t("pages.nodes.addSuccess"));
    },
    [t, toast, load, resetAddModal, multiNode, loadProfilesForAssign, wait],
  );

  const runRegisterFlow = useCallback(
    async (checkOnly: boolean) => {
      if (checkOnly && !pendingReg) return;
      setIsRegistering(true);
      setRegisterError(null);
      setRegisterFailKind(null);
      setRegisterPhase("create");

      try {
        let stash: PendingRegistration;
        if (!checkOnly) {
          const pack = getAddBody();
          if (!pack) {
            setRegisterFailKind("add");
            setRegisterError(t("pages.nodes.addError"));
            return;
          }
          const r = await postJson<NodeRow & { secretKey?: string }>(
            panel("node/add"),
            pack.body,
            true,
          );
          if (!r.success || !r.obj) {
            setRegisterFailKind("add");
            setRegisterError(
              (r as { msg?: string }).msg || t("pages.nodes.addError"),
            );
            return;
          }
          const obj = r.obj as NodeRow & { secretKey?: string };
          stash = {
            nodeId: obj.id,
            secretKey: obj.secretKey?.trim() || undefined,
          };
          setPendingReg(stash);
        } else {
          if (!pendingReg) return;
          stash = { ...pendingReg };
        }

        await verifyAndFinishRegistration(stash);
      } catch {
        setRegisterError(t("pages.nodes.addError"));
        setRegisterFailKind(checkOnly ? "check" : "add");
      } finally {
        setIsRegistering(false);
      }
    },
    [getAddBody, pendingReg, t, verifyAndFinishRegistration],
  );

  runRegisterRef.current = runRegisterFlow;

  // Resolves to the task's final status ("success"/"error") instead of void: the caller needs
  // that value the instant polling ends, and reading it back afterwards via React state is
  // unreliable here — setSshTaskStatus(cur => ...) mutating an outer `let` from its updater is
  // a common trick, but React does not guarantee the updater runs synchronously at call time
  // (only that it eventually resolves against the latest queued state), so a check performed
  // right after calling it can still observe the updater's default/unset value. That was
  // exactly why the wizard used to stall forever on "Installed — verifying connection…": the
  // caller's "was it a success?" read raced the state update and (normally) lost.
  const pollSSHProvisionTask = useCallback(
    async (taskId: string): Promise<"success" | "error"> => {
      const token = { cancelled: false };
      sshPollAbort.current = token;
      for (;;) {
        if (token.cancelled) return "error";
        const r = await getJson<{
          status: "running" | "success" | "error";
          steps: SSHProvisionStep[];
          error?: string;
        }>(panel(`node/ssh-provision-status/${taskId}`));
        if (token.cancelled) return "error";
        if (!r.success || !r.obj) {
          setSshTaskStatus("error");
          setSshTaskError(r.msg || t("pages.nodes.sshTaskLost", { defaultValue: "Lost track of the install task" }));
          return "error";
        }
        setSshSteps(r.obj.steps ?? []);
        setSshTaskStatus(r.obj.status);
        if (r.obj.status === "error") {
          setSshTaskError(r.obj.error || t("pages.nodes.sshInstallFailed", { defaultValue: "Automatic install failed" }));
          return "error";
        }
        if (r.obj.status === "success") {
          return "success";
        }
        await wait(1500);
      }
    },
    [t, wait],
  );

  /** Automatic (SSH) counterpart to runRegisterFlow: creates the node (same as manual), then
   * has the panel SSH into the target and deploy the compose stack itself, then hands off to
   * runRegisterFlow(true) for the same final verify/profile-assign tail as the manual path. */
  /** Automatic (SSH) counterpart to runRegisterFlow. Deliberately provisions BEFORE creating the
   * node record: node/add health-checks the node immediately and deletes the row again if it
   * can't reach it — which is exactly the case before the SSH install has actually run. Once the
   * install succeeds and the node is genuinely reachable, node/add is called the same way the
   * manual flow does, then control hands off to runRegisterFlow(true) for the same final
   * verify/profile-assign tail. */
  const runAutoInstallFlow = useCallback(async () => {
    setIsRegistering(true);
    setRegisterError(null);
    setRegisterFailKind(null);
    setSshTaskError(null);

    try {
      // Tracks the task's outcome directly (see pollSSHProvisionTask's doc comment for why this
      // must not be re-derived from React state afterwards). Defaults to the already-settled
      // state for the (practically unreached, since the button/form is hidden once a task
      // starts) case where this runs again with an existing non-error task.
      let finalStatus: "success" | "error" = sshTaskStatus === "success" ? "success" : "error";
      if (!sshTaskId || sshTaskStatus === "error") {
        setSshSteps([]);
        setSshTaskStatus("running");
        // Read the server's SSH host key and let the admin confirm it before any credentials are sent.
        const probe = await postJson<{ fingerprint: string; keyType: string }>(
          panel("node/ssh-hostkey"),
          { host: form.host.trim(), port: parseInt(sshPort, 10) || 22 },
          true,
        );
        if (!probe.success || !probe.obj?.fingerprint) {
          setSshTaskStatus("error");
          setSshTaskError((probe as { msg?: string }).msg || t("pages.nodes.sshInstallFailed", { defaultValue: "Automatic install failed" }));
          return;
        }
        if (!(await askHostKey(probe.obj))) {
          setSshTaskStatus(null);
          return;
        }
        const triggerBody = {
          hostKeyFingerprint: probe.obj.fingerprint,
          host: form.host.trim(),
          port: parseInt(sshPort, 10) || 22,
          username: sshUsername.trim() || "root",
          authMethod: sshAuthMethod,
          password: sshAuthMethod === "password" ? sshPassword : undefined,
          privateKey: sshAuthMethod === "key" ? sshPrivateKey : undefined,
          privateKeyPassphrase: sshAuthMethod === "key" ? sshPassphrase : undefined,
          installDir: sshInstallDir.trim() || undefined,
          watchtowerPort: parseInt(sshWatchtowerPort, 10) || undefined,
          // The node must listen on the port the panel will register it under (SHARX_NODE_PORT).
          nodePort: parseInt(form.port, 10) || undefined,
        };
        const startR = await postJson<{ taskId: string }>(panel("node/ssh-provision"), triggerBody, true);
        if (!startR.success || !startR.obj?.taskId) {
          setSshTaskStatus("error");
          setSshTaskError(
            (startR as { msg?: string }).msg ||
              t("pages.nodes.sshInstallFailed", { defaultValue: "Automatic install failed" }),
          );
          return;
        }
        setSshTaskId(startR.obj.taskId);
        finalStatus = await pollSSHProvisionTask(startR.obj.taskId);
      }

      if (finalStatus !== "success") return;

      const pack = getAddBody();
      if (!pack) {
        setRegisterFailKind("add");
        setRegisterError(t("pages.nodes.addError"));
        return;
      }
      const r = await postJson<NodeRow & { secretKey?: string }>(panel("node/add"), pack.body, true);
      if (!r.success || !r.obj) {
        setRegisterFailKind("add");
        setRegisterError((r as { msg?: string }).msg || t("pages.nodes.addError"));
        return;
      }
      const obj = r.obj as NodeRow & { secretKey?: string };
      const stash: PendingRegistration = {
        nodeId: obj.id,
        secretKey: obj.secretKey?.trim() || undefined,
      };
      setPendingReg(stash);
      // Hand `stash` to the shared verify+finish tail directly instead of going through
      // runRegisterRef.current(true) (which reads pendingReg back from state): that state
      // update hasn't rendered yet here, so the ref would still run its *previous* closure —
      // the one still seeing pendingReg=null — and bail out immediately, which is exactly what
      // used to leave the wizard stuck forever on "Installed — verifying connection…" right
      // after every SSH step had finished.
      await verifyAndFinishRegistration(stash);
    } catch {
      setSshTaskStatus("error");
      setSshTaskError(t("pages.nodes.sshInstallFailed", { defaultValue: "Automatic install failed" }));
    } finally {
      setIsRegistering(false);
    }
  }, [
    sshTaskId,
    sshTaskStatus,
    askHostKey,
    getAddBody,
    t,
    form.host,
    form.port,
    sshPort,
    sshUsername,
    sshAuthMethod,
    sshPassword,
    sshPrivateKey,
    sshPassphrase,
    sshInstallDir,
    sshWatchtowerPort,
    pollSSHProvisionTask,
    verifyAndFinishRegistration,
  ]);

  const goToRegister = useCallback(() => {
    if (!isValidNodePortString(form.port)) {
      toast.error(t("pages.nodes.validPort"));
      return;
    }
    if (!form.host.trim()) {
      toast.error(t("pages.nodes.enterNodeAddress"));
      return;
    }
    const pack = getAddBody();
    if (!pack) {
      if (!joinNameFlag(form.nameFlag, form.name.trim())) {
        toast.error(t("pages.nodes.enterNodeName"));
        return;
      }
      toast.error(t("pages.nodes.enterNodeAddress"));
      return;
    }
    // buildAddressFromHostPort always returns a scheme-prefixed address — a bare host gets an
    // implicit http/https:// added — and parseNodeAddressToHostPort's URL branch keeps that
    // scheme baked into the returned host (e.g. "http://1.2.3.4") so an admin-typed URL
    // round-trips losslessly. Re-deriving host/port here was only meant to canonicalize an
    // explicit URL the admin pasted into the host field; for a bare host/IP it corrupts the
    // field with the implicit scheme, which then goes straight to SSH on the automatic-install
    // step and breaks the connection. Only reparse when the admin's own input already had one.
    if (/^https?:\/\//i.test(form.host.trim())) {
      setForm((f) => ({
        ...f,
        ...parseNodeAddressToHostPort(pack.address),
      }));
    }
    setAddWizardStep(2);
    setRegisterError(null);
    setRegisterFailKind(null);
    if (installMode === "auto") {
      // Automatic mode needs SSH credentials first, entered on step 2 — the admin triggers
      // the actual install explicitly there instead of it starting immediately.
      return;
    }
    const checkOnly = Boolean(pendingReg);
    setTimeout(() => {
      void runRegisterRef.current(checkOnly);
    }, 0);
  }, [getAddBody, form.name, form.nameFlag, form.host, form.port, pendingReg, installMode, t, toast]);

  const backToFormStep = useCallback(() => {
    if (isRegistering) return;
    setAddWizardStep(1);
  }, [isRegistering]);

  const retryRegister = useCallback(() => {
    if (isRegistering) return;
    void runRegisterRef.current(registerFailKind === "check");
  }, [isRegistering, registerFailKind]);

  const clearDraftFromFormEdit = useCallback(() => {
    setPendingReg(null);
    setCreatedSecretKey(null);
  }, []);

  const deleteDraftNode = useCallback(async () => {
    if (!pendingReg?.nodeId) return;
    setDraftDeleteBusy(true);
    try {
      const r = await postJson(panel(`node/del/${pendingReg.nodeId}`), {}, true);
      if (r.success) {
        toast.success(t("pages.nodes.deleteSuccess"));
        setPendingReg(null);
        setCreatedSecretKey(null);
        setRegisterError(null);
        setRegisterFailKind(null);
        void load();
      } else {
        toast.error(
          (r as { msg?: string }).msg || t("pages.nodes.deleteError"),
        );
      }
    } catch {
      toast.error(t("pages.nodes.deleteError"));
    } finally {
      setDraftDeleteBusy(false);
    }
  }, [pendingReg, t, toast, load]);

  const publicUrlHint = useMemo(() => {
    if (!isValidNodePortString(form.port)) return "";
    const combined = buildAddressFromHostPort(form.host, form.port, {
      useTls: form.useTls,
    });
    if (!combined) return "";
    return addressForHostComposeHint(combined, {
      useTls: form.useTls,
    });
  }, [form.host, form.port, form.useTls]);

  const addModalTitle = useMemo(() => {
    if (addWizardStep === 2) return t("pages.nodes.wizardRegisterTitle");
    if (addWizardStep === 3) {
      return t("pages.nodes.wizardProfileTitle");
    }
    return t("pages.nodes.wizardFormTitle");
  }, [addWizardStep, t]);

  const submitProfileAssign = useCallback(async () => {
    if (selectedProfileId == null || profileAssignNodeId == null) {
      toast.error(
        t("pages.nodes.selectProfileError"),
      );
      return;
    }
    setProfileAssignSubmitting(true);
    const r = await postJson(
      panel(`xray-core-config-profile/assign-nodes/${selectedProfileId}`),
      { nodeIds: [profileAssignNodeId], mode: "add" },
      true,
    );
    setProfileAssignSubmitting(false);
    if (r.success) {
      toast.success(r.msg || t("success"));
      setAddOpen(false);
      resetAddModal();
      void load();
    } else {
      toast.error((r as { msg?: string }).msg || t("fail"));
    }
  }, [selectedProfileId, profileAssignNodeId, t, toast, load, resetAddModal]);

  const skipProfileStep = useCallback(() => {
    setAddOpen(false);
    resetAddModal();
  }, [resetAddModal]);

  const backToRegisterStep = useCallback(() => {
    if (profileAssignSubmitting) return;
    setAddWizardStep(2);
  }, [profileAssignSubmitting]);

  const copyDockerCompose = async () => {
    if (!createdSecretKey) return;
    try {
      const yaml = buildNodeDockerComposeYaml(createdSecretKey, parseInt(form.port, 10) || undefined);
      await copyTextToClipboard(yaml);
      toast.success(t("copied"));
    } catch {
      toast.error(t("pages.nodes.copyError"));
    }
  };

  const copyPanelCompose = async () => {
    if (!panelSecretKey) return;
    try {
      const yaml = buildNodeDockerComposeYaml(panelSecretKey);
      await copyTextToClipboard(yaml);
      toast.success(t("copied"));
    } catch {
      toast.error(t("pages.nodes.copyError"));
    }
  };

  const confirmDeleteNode = async () => {
    if (!deleteTarget) return;
    setDeleteSubmitting(true);
    try {
      const r = await postJson(
        panel(`node/del/${deleteTarget.id}`),
        {},
        true,
      );
      if (r.success) {
        toast.success(t("pages.nodes.deleteSuccess"));
        setDeleteTarget(null);
        void load();
      } else {
        toast.error(
          (r as { msg?: string }).msg || t("pages.nodes.deleteError"),
        );
      }
    } catch {
      toast.error(t("pages.nodes.deleteError"));
    } finally {
      setDeleteSubmitting(false);
    }
  };

  const patchNodeEnable = useCallback(
    async (row: NodeRow, next: boolean) => {
      setTogglingEnableId(row.id);
      try {
        const r = await postJson(panel(`node/update/${row.id}`), { enable: next }, true);
        if (r.success) {
          setRows((prev) =>
            prev.map((x) => (x.id === row.id ? { ...x, enable: next } : x)),
          );
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.updateError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.updateError"));
      } finally {
        setTogglingEnableId(null);
      }
    },
    [t, toast],
  );

  const stopTelemtOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable || row.telemtState !== "running") return;
      setTelemtStoppingId(row.id);
      try {
        const r = await postJson(panel(`node/stopTelemt/${row.id}`), {}, true);
        if (r.success) {
          toast.success(
            t("pages.nodes.telemtStopSuccess"),
          );
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg ||
              t("pages.nodes.telemtStopError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.telemtStopError"));
      } finally {
        setTelemtStoppingId(null);
      }
    },
    [load, t, toast],
  );

  const stopAmneziaWgOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable || row.amneziawgState !== "running") return;
      setAmneziawgStoppingId(row.id);
      try {
        const r = await postJson(panel(`node/stopAmneziaWg/${row.id}`), {}, true);
        if (r.success) {
          toast.success(t("pages.nodes.amneziawgStopSuccess"));
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.amneziawgStopError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.amneziawgStopError"));
      } finally {
        setAmneziawgStoppingId(null);
      }
    },
    [load, t, toast],
  );

  const restartAmneziaWgOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable) return;
      setAmneziawgRestartingId(row.id);
      try {
        const r = await postJson(panel(`node/restartAmneziaWg/${row.id}`), {}, true);
        if (r.success) {
          toast.success(t("pages.nodes.amneziawgRestartSuccess"));
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.amneziawgRestartError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.amneziawgRestartError"));
      } finally {
        setAmneziawgRestartingId(null);
      }
    },
    [load, t, toast],
  );

  const stopXrayOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable || row.xrayState !== "running") return;
      setXrayStoppingId(row.id);
      try {
        const r = await postJson(panel(`node/stopXray/${row.id}`), {}, true);
        if (r.success) {
          toast.success(t("pages.nodes.xrayStopSuccess"));
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.xrayStopError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.xrayStopError"));
      } finally {
        setXrayStoppingId(null);
      }
    },
    [load, t, toast],
  );

  const restartXrayOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable) return;
      setXrayRestartingId(row.id);
      try {
        const r = await postJson(panel(`node/restartXray/${row.id}`), {}, true);
        if (r.success) {
          toast.success(t("pages.nodes.xrayRestartSuccess"));
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.xrayRestartError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.xrayRestartError"));
      } finally {
        setXrayRestartingId(null);
      }
    },
    [load, t, toast],
  );

  const restartTelemtOnRow = useCallback(
    async (row: NodeRow) => {
      if (!row.enable) return;
      setTelemtRestartingId(row.id);
      try {
        const r = await postJson(panel(`node/restartTelemt/${row.id}`), {}, true);
        if (r.success) {
          toast.success(t("pages.nodes.telemtRestartSuccess"));
          void load();
        } else {
          toast.error(
            (r as { msg?: string }).msg || t("pages.nodes.telemtRestartError"),
          );
        }
      } catch {
        toast.error(t("pages.nodes.telemtRestartError"));
      } finally {
        setTelemtRestartingId(null);
      }
    },
    [load, t, toast],
  );

  const runIPCheck = async () => {
    if (!canDiagnose || editId == null) return;
    const seq = ++ipCheckSeq.current;
    setIpChecking(true);
    try {
      const r = await postJson(panel(`node/check-ip/${editId}`), {}, true);
      if (seq !== ipCheckSeq.current) return; // the editor closed or switched while probing
      if (r.success && r.obj && typeof r.obj === "object") {
        setIpCheck(r.obj as IPCheck);
        void load();
      } else {
        toast.error((r as { msg?: string }).msg || t("fail"));
      }
    } catch {
      if (seq === ipCheckSeq.current) toast.error(t("fail"));
    } finally {
      if (seq === ipCheckSeq.current) setIpChecking(false);
    }
  };

  const openEdit = async (row: NodeRow) => {
    ipCheckSeq.current++;
    setIpChecking(false);
    setEditId(row.id);
    const fromRow = parseNodeAddressToHostPort(row.address);
    const fromName = splitNameFlag(row.name);
    setSavedAddressKey(`${fromRow.host}|${fromRow.port}|${row.addressIpv6 ?? ""}|${Boolean(row.useTls)}`);
    setIpCheck(parseIPCheck(row.ipCheck));
    setIfaceV4(parseJSONStringArray(row.ifaceIpv4));
    setIfaceV6(parseJSONStringArray(row.ifaceIpv6));
    setEditForm({
      name: fromName.text,
      nameFlag: fromName.flag,
      host: fromRow.host,
      port: fromRow.port,
      addressIpv6: row.addressIpv6 ?? "",
      ipVersion: row.ipVersion || "auto",
      trafficLimitGB: String(
        row.trafficLimitGB != null && row.trafficLimitGB > 0
          ? row.trafficLimitGB
          : 0,
      ),
      trafficResetDay: String(row.trafficResetDay ?? 0),
      bandwidthMbps: String(row.bandwidthMbps ?? 0),
      enable: row.enable !== false,
      useTls: Boolean(row.useTls),
      certPath: row.certPath ?? "",
      keyPath: row.keyPath ?? "",
      insecureTls: Boolean(row.insecureTls),
    });
    const r = await getJson<NodeRow>(panel(`node/get/${row.id}`));
    if (r.success && r.obj && typeof r.obj === "object") {
      const o = r.obj as NodeRow;
      const parsed = parseNodeAddressToHostPort(o.address);
      const sp = splitNameFlag(o.name);
      setIpCheck(parseIPCheck(o.ipCheck));
      setSavedAddressKey(`${parsed.host}|${parsed.port}|${o.addressIpv6 ?? ""}|${Boolean(o.useTls)}`);
      setIfaceV4(parseJSONStringArray(o.ifaceIpv4));
      setIfaceV6(parseJSONStringArray(o.ifaceIpv6));
      setEditForm((f) => ({
        ...f,
        name: sp.text,
        nameFlag: sp.flag,
        host: parsed.host,
        port: parsed.port,
        addressIpv6: o.addressIpv6 ?? "",
        ipVersion: o.ipVersion || "auto",
        trafficLimitGB: String(
          o.trafficLimitGB != null && o.trafficLimitGB > 0
            ? o.trafficLimitGB
            : 0,
        ),
        trafficResetDay: String(o.trafficResetDay ?? 0),
        bandwidthMbps: String(o.bandwidthMbps ?? 0),
        enable: o.enable !== false,
        useTls: Boolean(o.useTls),
        certPath: o.certPath ?? "",
        keyPath: o.keyPath ?? "",
        insecureTls: Boolean(o.insecureTls),
      }));
    }
    setEditOpen(true);
  };

  const closeEdit = () => {
    if (!editSubmitting) {
      ipCheckSeq.current++;
      setIpChecking(false);
      setEditOpen(false);
      setEditId(null);
    }
  };

  // The check probes the saved node record: unsaved address edits would make the
  // result describe the previous address, so the button is disabled until saved.
  const addressDirty =
    editId != null &&
    `${editForm.host.trim()}|${editForm.port.trim()}|${editForm.addressIpv6.trim()}|${editForm.useTls}` !== savedAddressKey;

  const submitEdit = async () => {
    if (editId == null) return;
    const name = joinNameFlag(editForm.nameFlag, editForm.name.trim());
    if (!name) {
      toast.error(t("pages.nodes.enterNodeName"));
      return;
    }
    if (!isValidNodePortString(editForm.port)) {
      toast.error(t("pages.nodes.validPort"));
      return;
    }
    if (!editForm.host.trim()) {
      toast.error(t("pages.nodes.enterNodeAddress"));
      return;
    }
    const address = buildAddressFromHostPort(
      editForm.host,
      editForm.port,
      {
        useTls: editForm.useTls,
      },
    );
    if (!address) {
      toast.error(t("pages.nodes.enterNodeAddress"));
      return;
    }
    const trafficLimitGB = Number(editForm.trafficLimitGB);
    const tl =
      Number.isFinite(trafficLimitGB) && trafficLimitGB >= 0
        ? trafficLimitGB
        : 0;
    const trafficResetDay = Number(editForm.trafficResetDay);
    const resetDay =
      Number.isFinite(trafficResetDay) && trafficResetDay >= 0 && trafficResetDay <= 31
        ? Math.floor(trafficResetDay)
        : 0;
    const bandwidthMbpsNum = Number(editForm.bandwidthMbps);
    const bandwidthMbps =
      Number.isFinite(bandwidthMbpsNum) && bandwidthMbpsNum >= 0
        ? Math.floor(bandwidthMbpsNum)
        : 0;

    setEditSubmitting(true);
    try {
      const body: Record<string, unknown> = {
        name,
        address,
        addressIpv6: editForm.addressIpv6.trim(),
        ipVersion: editForm.ipVersion,
        enable: editForm.enable,
        useTls: editForm.useTls,
        certPath: editForm.certPath.trim(),
        keyPath: editForm.keyPath.trim(),
        insecureTls: editForm.insecureTls,
        trafficLimitGB: tl,
        trafficResetDay: resetDay,
        bandwidthMbps,
      };
      const r = await postJson(panel(`node/update/${editId}`), body, true);
      if (r.success) {
        toast.success(
          (r as { msg?: string }).msg || t("pages.nodes.updateSuccess"),
        );
        setEditOpen(false);
        setEditId(null);
        void load();
      } else {
        toast.error(
          (r as { msg?: string }).msg || t("pages.nodes.updateError"),
        );
      }
    } catch {
      toast.error(t("pages.nodes.updateError"));
    } finally {
      setEditSubmitting(false);
    }
  };

  const authModeLabel = useCallback(
    (m?: string) => {
      const k = (m ?? "legacy").toLowerCase();
      if (k === "pairing" || k === LEGACY_NODE_AUTH_PAIRING)
        return t("pages.nodes.authPairing");
      return t("pages.nodes.authLegacy");
    },
    [t],
  );

  const sortedAndFilteredRows = useMemo(() => {
    const q = nameFilter.trim().toLowerCase();
    const byId = [...rows].sort((a, b) => {
      const so = (a.sortOrder ?? 0) - (b.sortOrder ?? 0);
      if (so !== 0) return so;
      if (a.id !== b.id) return a.id - b.id;
      return a.name.localeCompare(b.name);
    });
    return byId.filter((r) => {
      if (q) {
        const name = (r.name || "").toLowerCase();
        const address = (r.address || "").toLowerCase();
        if (!name.includes(q) && !address.includes(q)) return false;
      }
      if (statusFilter !== "all") {
        const status = (r.status || "unknown").toLowerCase();
        if (status !== statusFilter) return false;
      }
      if (xrayStateFilter !== "all") {
        const xstate = (r.xrayState || "unknown").toLowerCase();
        if (xstate !== xrayStateFilter) return false;
      }
      return true;
    });
  }, [rows, nameFilter, statusFilter, xrayStateFilter]);

  const hasActiveNodeFilters = useMemo(() => {
    return (
      nameFilter.trim() !== "" ||
      statusFilter !== "all" ||
      xrayStateFilter !== "all"
    );
  }, [nameFilter, statusFilter, xrayStateFilter]);

  const [loadByNode, setLoadByNode] = useState<Record<number, NodeLoad>>({});
  useEffect(() => {
    if (viewMode !== "tiles") return;
    let cancelled = false;
    const pull = async () => {
      try {
        const [c, m, d] = await Promise.all([
          getJson<unknown>(panel("api/server/cpuHistory/60")),
          getJson<unknown>(panel("api/server/memHistory/60")),
          getJson<unknown>(panel("api/server/diskHistory/60")),
        ]);
        if (cancelled) return;
        setLoadByNode(
          mergeNodeLoad(
            c.success ? parseSeriesByNode(c.obj, "cpu") : {},
            m.success ? parseSeriesByNode(m.obj, "mem") : {},
            d.success ? parseSeriesByNode(d.obj, "disk") : {},
          ),
        );
      } catch {
        /* tiles simply show no load until the next refresh */
      }
    };
    void pull();
    const timer = window.setInterval(() => void pull(), 30000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [viewMode]);

  const nodeDndEnabled = canUpdate && sortedAndFilteredRows.length === rows.length;
  const reorderNodes = useCallback(
    async (nextIds: number[]) => {
      const pos = new Map(nextIds.map((id, i) => [id, i]));
      setRows((prev) =>
        [...prev]
          .sort((a, b) => (pos.get(a.id) ?? 1e9) - (pos.get(b.id) ?? 1e9))
          .map((r, i) => ({ ...r, sortOrder: i + 1 })),
      );
      const res = await postJson(panel("node/reorder"), { ids: nextIds }, true);
      if (!res.success) {
        toast.error(res.msg || t("pages.nodes.loadError"));
        void load();
      }
    },
    [load, t, toast],
  );
  const nodeDnd = useReorderDnd({
    ids: sortedAndFilteredRows.map((r) => r.id),
    enabled: nodeDndEnabled,
    orientation: viewMode === "tiles" ? "horizontal" : "vertical",
    onReorder: (ids) => void reorderNodes(ids),
  });
  const shownNodeRows = applyOrder(sortedAndFilteredRows, nodeDnd.order);
  const nodeDndHint = t("pages.nodes.dndNeedNoFilter", { defaultValue: "Clear filters to change the order" });

  const listViewCtx = useMemo(
    () => ({
      t,
      dnd: nodeDnd,
      dndHint: nodeDndHint,
      authModeLabel,
      onlineUsersByNode,
      loadByNode,
      onOpenEdit: (r: NodeRow) => void openEdit(r),
      onPatchEnable: patchNodeEnable,
      togglingEnableId,
      onStopXray: (r: NodeRow) => void stopXrayOnRow(r),
      onRestartXray: (r: NodeRow) => void restartXrayOnRow(r),
      onChangeCore: (r: NodeRow, core: NodeCoreKind) => {
        setCoreKind(core);
        setCoreNode(r);
      },
      xrayStoppingId,
      xrayRestartingId,
      onStopTelemt: (r: NodeRow) => void stopTelemtOnRow(r),
      onRestartTelemt: (r: NodeRow) => void restartTelemtOnRow(r),
      telemtStoppingId,
      telemtRestartingId,
      onStopAmneziaWg: (r: NodeRow) => void stopAmneziaWgOnRow(r),
      onRestartAmneziaWg: (r: NodeRow) => void restartAmneziaWgOnRow(r),
      amneziawgStoppingId,
      amneziawgRestartingId,
      onTraffic: (r: NodeRow) => setTrafficTarget({ kind: "node", id: r.id, name: r.name }),
      onMetrics: (r: NodeRow) => setMetricsNode({ id: r.id, name: r.name }),
      onLogs: (r: NodeRow) => setLogsNode({ id: r.id, name: r.name }),
      onDelete: (r: NodeRow) => setDeleteTarget(r),
      canUpdate,
      canDelete,
      canOperate,
      canLogs,
    }),
    [
      t,
      nodeDnd,
      nodeDndHint,
      authModeLabel,
      onlineUsersByNode,
      loadByNode,
      patchNodeEnable,
      togglingEnableId,
      stopXrayOnRow,
      restartXrayOnRow,
      xrayStoppingId,
      xrayRestartingId,
      stopTelemtOnRow,
      restartTelemtOnRow,
      telemtStoppingId,
      telemtRestartingId,
      stopAmneziaWgOnRow,
      restartAmneziaWgOnRow,
      amneziawgStoppingId,
      amneziawgRestartingId,
      canUpdate,
      canDelete,
      canOperate,
      canLogs,
    ],
  );

  return (
    <PageScaffold compact>
      <PageHeader
        title={t("pages.nodes.title")}
        icon={Network}
        iconTone="success"
        actions={
          <>
            {canCreate ? (
              <Button variant="secondary" onClick={openAdd} className="!gap-2">
                <Plus size={16} />
                {t("pages.nodes.addNode")}
              </Button>
            ) : null}
            <SectionHelpModal
              scene="nodes"
              titleKey="pages.nodes.helpModalTitle"
              paragraphKeys={[
                "pages.nodes.helpModalP1",
                "pages.nodes.helpModalP2",
                "pages.nodes.helpModalP3",
                "pages.nodes.helpModalP4",
                "pages.nodes.helpModalP5",
              ]}
            />
          </>
        }
      />
      <Reveal>
      {rows.length > 0 ? (
        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <IconButton
              type="button"
              label={
                filtersVisible
                  ? t("pages.clients.filterToggleHide", {
                      defaultValue: "Hide column filters",
                    })
                  : t("pages.clients.filterToggleShow", {
                      defaultValue: "Show column filters",
                    })
              }
              aria-pressed={filtersVisible}
              className={
                filtersVisible
                  ? "!border-[color-mix(in_oklab,var(--accent)_40%,var(--border))] !bg-[color-mix(in_oklab,var(--accent)_12%,transparent)] !text-[var(--accent)]"
                  : undefined
              }
              onClick={() => setFiltersVisible((v) => !v)}
            >
              <Filter size={18} />
            </IconButton>
            {hasActiveNodeFilters ? (
              <Button
                type="button"
                variant="secondary"
                className="!h-9 shrink-0 !gap-2 !text-xs"
                onClick={() => {
                  setNameFilter("");
                  setStatusFilter("all");
                  setXrayStateFilter("all");
                }}
              >
                {t("pages.clients.filterClear", {
                  defaultValue: "Reset filters",
                })}
              </Button>
            ) : null}
          </div>
          <Segmented<NodeViewMode>
            value={viewMode}
            onChange={setViewMode}
            size="sm"
            layoutId="nodes-view-mode"
            items={[
              {
                id: "table",
                label: t("pages.nodes.viewModeTable", { defaultValue: "Table" }),
                icon: Table2,
              },
              {
                id: "list",
                label: t("pages.nodes.viewModeList", { defaultValue: "List" }),
                icon: LayoutList,
              },
              {
                id: "tiles",
                label: t("pages.nodes.viewModeTiles", { defaultValue: "Tiles" }),
                icon: LayoutGrid,
              },
            ]}
          />
        </div>
      ) : null}
      {rows.length > 0 && filtersVisible ? (
        <Surface padding="none" className="mb-2 overflow-hidden">
          <NodeColumnFiltersBar
            t={t}
            nameFilter={nameFilter}
            onNameFilterChange={setNameFilter}
            statusFilter={statusFilter}
            onStatusFilterChange={setStatusFilter}
            xrayStateFilter={xrayStateFilter}
            onXrayStateFilterChange={setXrayStateFilter}
          />
        </Surface>
      ) : null}
      {loading && !rows.length ? (
        <Surface padding="none" className="overflow-hidden">
          <div className="grid min-h-48 place-items-center">
            <Spinner size={32} />
          </div>
        </Surface>
      ) : rows.length === 0 ? (
        <Surface padding="none" className="overflow-hidden">
          <div className="grid min-h-48 place-content-center gap-4 px-4 py-8 text-center text-sm text-[var(--fg-muted)]">
            <div className="flex flex-col items-center gap-3">
              <IconTile icon={Network} tone="neutral" size="lg" />
              <p>{t("noData")}</p>
            </div>
            {canCreate ? (
              <div>
                <Button variant="primary" onClick={openAdd} className="!gap-2">
                  <Plus size={16} />
                  {t("pages.nodes.addNode")}
                </Button>
              </div>
            ) : null}
          </div>
        </Surface>
      ) : viewMode === "table" ? (
        <Surface padding="none" className="overflow-hidden">
          <div className="panel-data-table overflow-x-auto">
            <table className="w-full min-w-[1120px] border-collapse text-left text-sm">
              <thead>
                <tr className="border-b border-[var(--border)] text-[11px] font-semibold uppercase tracking-wider text-[var(--fg-subtle)]">
                  <th className="w-10 p-2" scope="col" />
                  <th
                    className="w-14 p-3"
                    scope="col"
                    aria-label={t("pages.nodes.nodeEnabled")}
                  />
                  <th className="p-3">{t("pages.nodes.name")}</th>
                  <th className="p-3">{t("pages.nodes.address")}</th>
                  <th className="p-3">{t("pages.nodes.authMode")}</th>
                  <th className="p-3">{t("pages.nodes.status")}</th>
                  <th className="p-3">
                    {t("pages.nodes.onlineUsers")}
                  </th>
                  <th className="p-3">{t("pages.nodes.responseTime")}</th>
                  <th className="p-3">{t("pages.nodes.workerVersion")}</th>
                  <th className="p-3">{t("pages.nodes.xrayVersion")}</th>
                  <th className="p-3">{t("pages.nodes.xrayState")}</th>
                  <th className="p-3">{t("pages.nodes.telemtVersion")}</th>
                  <th className="p-3">
                    {t("pages.nodes.sidecarsState", { defaultValue: "Sidecars" })}
                  </th>
                  <th className="p-3">{t("pages.nodes.assignedInbounds")}</th>
                  <th className="p-3 w-28">{t("pages.nodes.operate")}</th>
                </tr>
              </thead>
              <tbody>
                {sortedAndFilteredRows.length === 0 ? (
                  <tr>
                    <td
                      colSpan={15}
                      className="p-6 text-center text-sm text-[var(--fg-subtle)]"
                    >
                      {t("pages.nodes.noMatches")}
                    </td>
                  </tr>
                ) : shownNodeRows.map((r) => (
                  <tr
                    key={r.id}
                    role="button"
                    tabIndex={0}
                    {...nodeDnd.itemProps(r.id)}
                    className={`border-b border-[var(--border)] text-[var(--fg-muted)] hover:bg-[color-mix(in_oklab,var(--accent)_5%,transparent)] ${
                      r.enable === false ? "opacity-[0.7]" : ""
                    } cursor-pointer`}
                    onClick={() => void openEdit(r)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
                        e.preventDefault();
                        void openEdit(r);
                      }
                    }}
                  >
                    <td className="w-10 p-2" onClick={(e) => e.stopPropagation()}>
                      <DragHandle
                        enabled={nodeDnd.enabled}
                        label={t("pages.nodes.dndDrag", { defaultValue: "Drag to reorder" })}
                        disabledHint={nodeDndHint}
                        {...nodeDnd.handleProps(r.id)}
                      />
                    </td>
                    <td
                      className="p-3 w-14"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <Switch
                        size="sm"
                        checked={r.enable !== false}
                        disabled={togglingEnableId === r.id || !canUpdate}
                        ariaLabel={t("pages.nodes.nodeEnabled")}
                        onChange={(next) => {
                          void patchNodeEnable(r, next);
                        }}
                      />
                    </td>
                    <td className="p-3 text-[var(--fg)]">{r.name}</td>
                    <td className="p-3 font-mono text-xs">
                      <div className="flex flex-col gap-1">
                        <span>{r.address}</span>
                        {parseIPCheck(r.ipCheck) ? (
                          <span className="flex flex-wrap gap-1">
                            <FamilyBadge label="IPv4" ok={parseIPCheck(r.ipCheck)?.ipv4?.ok} />
                            <FamilyBadge label="IPv6" ok={parseIPCheck(r.ipCheck)?.ipv6?.ok} />
                          </span>
                        ) : null}
                      </div>
                    </td>
                    <td className="p-3 text-xs">{authModeLabel(r.authMode)}</td>
                    <td className="p-3">
                      <NodeStatusBadge status={r.status} t={t} />
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {onlineUsersByNode[r.id] ?? 0}
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {r.responseTime != null && r.responseTime > 0
                        ? `${r.responseTime} ms`
                        : "—"}
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {r.workerVersion || "—"}
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {xrayVersionLabel(r.xrayVersion, r.xrayBuild)}
                    </td>
                    <td
                      className="p-3"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div className="flex items-center gap-1">
                        <XrayStateBadge state={r.xrayState} t={t} />
                        {r.enable ? (
                          <>
                            <Button
                              type="button"
                              variant="ghost"
                              className="!p-1.5 text-[var(--fg-muted)] hover:text-amber-300 disabled:opacity-40"
                              loading={xrayStoppingId === r.id}
                              disabled={
                                (r.xrayState || "").toLowerCase() !== "running" ||
                                xrayStoppingId === r.id ||
                                xrayRestartingId === r.id
                              }
                              title={
                                (r.xrayState || "").toLowerCase() === "running"
                                  ? t("pages.nodes.stopXrayOnNode")
                                  : t("pages.nodes.xrayStoppedPowerInactiveHint", {
                                      defaultValue:
                                        "Xray is stopped — use the curved arrow beside this button (restart / force reload) to start it again.",
                                    })
                              }
                              aria-label={
                                (r.xrayState || "").toLowerCase() === "running"
                                  ? t("pages.nodes.stopXrayOnNode")
                                  : t("pages.nodes.xrayStoppedPowerInactiveHint", {
                                      defaultValue:
                                        "Xray is stopped — use the curved arrow beside this button (restart / force reload) to start it again.",
                                    })
                              }
                              onClick={() => void stopXrayOnRow(r)}
                            >
                              <Power size={16} />
                            </Button>
                            <Button
                              type="button"
                              variant="ghost"
                              className="!p-1.5 text-[var(--fg-muted)] hover:text-sky-300 disabled:opacity-40"
                              loading={xrayRestartingId === r.id}
                              disabled={
                                xrayRestartingId === r.id || xrayStoppingId === r.id
                              }
                              title={t("pages.nodes.restartXrayOnNode")}
                              aria-label={t("pages.nodes.restartXrayOnNode")}
                              onClick={() => void restartXrayOnRow(r)}
                            >
                              <RefreshCw size={16} />
                            </Button>
                            {canOperate ? (
                              <Button
                                type="button"
                                variant="ghost"
                                className="!p-1.5 text-[var(--fg-muted)] hover:text-emerald-300 disabled:opacity-40"
                                disabled={xrayRestartingId === r.id || xrayStoppingId === r.id}
                                title={t("pages.nodes.changeCoreButton", { defaultValue: "Change Xray core on this node" })}
                                aria-label={t("pages.nodes.changeCoreButton", { defaultValue: "Change Xray core on this node" })}
                                onClick={() => {
                                  setCoreKind("xray");
                                  setCoreNode(r);
                                }}
                              >
                                <ArrowDownUp size={16} />
                              </Button>
                            ) : null}
                          </>
                        ) : null}
                      </div>
                    </td>
                    <td className="p-3 font-mono text-xs">
                      {r.telemtVersion || "—"}
                    </td>
                    <td
                      className="p-3"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div className="flex flex-col gap-2">
                        <div className="flex items-center gap-1">
                          <span className="w-10 shrink-0 text-[10px] font-semibold uppercase tracking-wider text-[var(--fg-subtle)]">
                            {t("pages.nodes.telemtState")}
                          </span>
                          <TelemtStateBadge state={r.telemtState} t={t} />
                          {r.enable ? (
                            <>
                              <Button
                                type="button"
                                variant="ghost"
                                className="!p-1.5 text-[var(--fg-muted)] hover:text-amber-300 disabled:opacity-40"
                                loading={telemtStoppingId === r.id}
                                disabled={
                                  (r.telemtState || "").toLowerCase() !== "running" ||
                                  telemtStoppingId === r.id ||
                                  telemtRestartingId === r.id
                                }
                                title={t("pages.nodes.stopTelemtOnNode")}
                                aria-label={t("pages.nodes.stopTelemtOnNode")}
                                onClick={() => void stopTelemtOnRow(r)}
                              >
                                <Power size={16} />
                              </Button>
                              <Button
                                type="button"
                                variant="ghost"
                                className="!p-1.5 text-[var(--fg-muted)] hover:text-sky-300 disabled:opacity-40"
                                loading={telemtRestartingId === r.id}
                                disabled={
                                  telemtRestartingId === r.id || telemtStoppingId === r.id
                                }
                                title={t("pages.nodes.restartTelemtOnNode")}
                                aria-label={t("pages.nodes.restartTelemtOnNode")}
                                onClick={() => void restartTelemtOnRow(r)}
                              >
                                <RefreshCw size={16} />
                              </Button>
                              {canOperate ? (
                                <Button
                                  type="button"
                                  variant="ghost"
                                  className="!p-1.5 text-[var(--fg-muted)] hover:text-emerald-300 disabled:opacity-40"
                                  disabled={telemtRestartingId === r.id || telemtStoppingId === r.id}
                                  title={t("pages.nodes.changeTelemtCoreButton", { defaultValue: "Change Telemt core on this node" })}
                                  aria-label={t("pages.nodes.changeTelemtCoreButton", { defaultValue: "Change Telemt core on this node" })}
                                  onClick={() => {
                                    setCoreKind("telemt");
                                    setCoreNode(r);
                                  }}
                                >
                                  <ArrowDownUp size={16} />
                                </Button>
                              ) : null}
                            </>
                          ) : null}
                        </div>
                        <div className="flex items-center gap-1">
                          <span className="w-10 shrink-0 text-[10px] font-semibold uppercase tracking-wider text-[var(--fg-subtle)]">
                            AWG
                          </span>
                          <AmneziaWgStateBadge state={r.amneziawgState} t={t} />
                          {r.enable ? (
                            <>
                              <Button
                                type="button"
                                variant="ghost"
                                className="!p-1.5 text-[var(--fg-muted)] hover:text-amber-300 disabled:opacity-40"
                                loading={amneziawgStoppingId === r.id}
                                disabled={
                                  (r.amneziawgState || "").toLowerCase() !== "running" ||
                                  amneziawgStoppingId === r.id ||
                                  amneziawgRestartingId === r.id
                                }
                                title={t("pages.nodes.stopAmneziaWgOnNode")}
                                aria-label={t("pages.nodes.stopAmneziaWgOnNode")}
                                onClick={() => void stopAmneziaWgOnRow(r)}
                              >
                                <Power size={16} />
                              </Button>
                              <Button
                                type="button"
                                variant="ghost"
                                className="!p-1.5 text-[var(--fg-muted)] hover:text-sky-300 disabled:opacity-40"
                                loading={amneziawgRestartingId === r.id}
                                disabled={
                                  amneziawgRestartingId === r.id ||
                                  amneziawgStoppingId === r.id
                                }
                                title={t("pages.nodes.restartAmneziaWgOnNode")}
                                aria-label={t("pages.nodes.restartAmneziaWgOnNode")}
                                onClick={() => void restartAmneziaWgOnRow(r)}
                              >
                                <RefreshCw size={16} />
                              </Button>
                            </>
                          ) : null}
                        </div>
                      </div>
                    </td>
                    <td className="p-3 max-w-[220px] text-xs">
                      {!r.inbounds?.length
                        ? "—"
                        : r.inbounds
                            .map(
                              (ib) =>
                                ib.remark ||
                                (ib.id != null ? `#${ib.id}` : "—"),
                            )
                            .join(", ")}
                    </td>
                    <td
                      className="p-3"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div className="flex items-center gap-0.5">
                        <Button
                          type="button"
                          variant="ghost"
                          className="!p-1.5 text-[var(--fg-muted)] hover:text-[var(--accent)]"
                          title={t("pages.nodes.viewMetrics", { defaultValue: "CPU / RAM / Disk" })}
                          aria-label={t("pages.nodes.viewMetrics", { defaultValue: "CPU / RAM / Disk" })}
                          onClick={() => setMetricsNode({ id: r.id, name: r.name })}
                        >
                          <Activity size={16} />
                        </Button>
                        {canLogs ? (
                          <Button
                            type="button"
                            variant="ghost"
                            className="!p-1.5 text-[var(--fg-muted)] hover:text-[var(--accent)]"
                            title={t("pages.logs.title", { defaultValue: "Logs" })}
                            aria-label={t("pages.logs.title", { defaultValue: "Logs" })}
                            onClick={() => setLogsNode({ id: r.id, name: r.name })}
                          >
                            <FileText size={16} />
                          </Button>
                        ) : null}
                        {canDelete ? (
                          <Button
                            type="button"
                            variant="ghost"
                            className="!p-1.5 text-[var(--fg-muted)] hover:text-[var(--danger)]"
                            onClick={() => setDeleteTarget(r)}
                            title={t("pages.nodes.deleteNode")}
                            aria-label={t("pages.nodes.deleteNode")}
                          >
                            <Trash2 size={16} />
                          </Button>
                        ) : null}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Surface>
      ) : viewMode === "list" ? (
        <NodeListView
          rows={shownNodeRows}
          ctx={listViewCtx}
          emptyLabel={t("pages.nodes.noMatches")}
        />
      ) : (
        <NodeTilesView
          rows={shownNodeRows}
          ctx={listViewCtx}
          emptyLabel={t("pages.nodes.noMatches")}
        />
      )}
      </Reveal>

      <Modal
        open={addOpen}
        onClose={() => {
          if (isRegistering || profileAssignSubmitting) return;
          closeAdd();
        }}
        closable={!isRegistering && !profileAssignSubmitting}
        title={addModalTitle}
        assistantManual
        width={
          addWizardStep === 2 && createdSecretKey
            ? 640
            : addWizardStep === 3
              ? 520
              : 580
        }
        footer={(() => {
          if (addWizardStep === 3) {
            return (
              <div className="flex flex-wrap justify-end gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={profileAssignSubmitting}
                  onClick={backToRegisterStep}
                >
                  {t("back")}
                </Button>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={profileAssignSubmitting}
                  onClick={skipProfileStep}
                >
                  {t("pages.nodes.skipProfile")}
                </Button>
                <Button
                  type="button"
                  variant="primary"
                  loading={profileAssignSubmitting}
                  disabled={profileAssignSubmitting}
                  onClick={() => void submitProfileAssign()}
                >
                  {t("pages.nodes.assignProfileDone")}
                </Button>
              </div>
            );
          }
          if (addWizardStep === 2 && installMode === "auto") {
            return (
              <div className="flex flex-wrap justify-end">
                <Button
                  type="button"
                  variant="secondary"
                  disabled={isRegistering}
                  onClick={backToFormStep}
                >
                  {t("pages.nodes.backToEdit")}
                </Button>
              </div>
            );
          }
          if (addWizardStep === 2) {
            if (registerError && !isRegistering) {
              return (
                <div className="flex flex-wrap justify-end gap-2">
                  <Button
                    type="button"
                    variant="secondary"
                    onClick={backToFormStep}
                  >
                    {t("pages.nodes.backToEdit")}
                  </Button>
                  {createdSecretKey ? (
                    <Button
                      type="button"
                      variant="secondary"
                      className="!gap-2"
                      onClick={() => void copyDockerCompose()}
                    >
                      <Copy size={16} />
                      {t("pages.nodes.copyDockerCompose")}
                    </Button>
                  ) : null}
                  <Button
                    type="button"
                    variant="primary"
                    onClick={retryRegister}
                  >
                    {t("pages.nodes.retry")}
                  </Button>
                </div>
              );
            }
            if (isRegistering) {
              return (
                <div className="flex min-h-10 flex-wrap items-center justify-end gap-2">
                  {createdSecretKey ? (
                    <Button
                      type="button"
                      variant="primary"
                      className="!gap-2"
                      onClick={() => void copyDockerCompose()}
                    >
                      <Copy size={16} />
                      {t("pages.nodes.copyDockerCompose")}
                    </Button>
                  ) : null}
                  <span className="text-xs text-[var(--fg-subtle)]">
                    {t("pages.nodes.registerInProgress")}
                  </span>
                </div>
              );
            }
            return (
              <div className="flex flex-wrap justify-end">
                <Button
                  type="button"
                  variant="secondary"
                  onClick={backToFormStep}
                >
                  {t("pages.nodes.backToEdit")}
                </Button>
              </div>
            );
          }
          return (
            <div className="flex flex-wrap justify-end gap-2">
              <Button
                type="button"
                variant="secondary"
                disabled={isRegistering}
                onClick={closeAdd}
              >
                {t("cancel")}
              </Button>
              <Button
                type="button"
                variant="primary"
                disabled={isRegistering}
                onClick={goToRegister}
              >
                {t("pages.nodes.addWizardNext")}
              </Button>
            </div>
          );
        })()}
      >
        {addWizardStep === 3 ? (
          <div className="flex flex-col gap-4 text-sm">
            <p className="text-xs leading-relaxed text-[var(--fg-muted)]">
              {t("pages.nodes.wizardProfileHint")}
            </p>
            {profileListLoading ? (
              <div className="grid min-h-32 place-items-center">
                <Spinner size={32} />
              </div>
            ) : profileList.length === 0 ? (
              <p className="text-sm text-[var(--fg-subtle)]">
                {t("pages.nodes.wizardProfileEmpty")}
              </p>
            ) : (
              <div className="flex max-h-64 flex-col gap-2 overflow-y-auto pr-1" role="radiogroup">
                {profileList.map((pr) => (
                  <RadioOptionCard
                    key={pr.id}
                    name="node-xray-profile"
                    checked={selectedProfileId === pr.id}
                    onChange={() => setSelectedProfileId(pr.id)}
                    heading={
                      <>
                        {pr.name}
                        {pr.isDefault ? (
                          <span className="ml-1.5 font-normal text-[var(--accent)]">
                            {t("pages.nodes.profileDefaultTag")}
                          </span>
                        ) : null}
                      </>
                    }
                  />
                ))}
              </div>
            )}
          </div>
        ) : addWizardStep === 2 && installMode === "auto" ? (
          <div className="flex flex-col gap-4 text-sm">
            {!sshTaskId ? (
              <>
                <p className="text-xs text-[var(--fg-subtle)]">
                  {t("pages.nodes.sshCredentialsHint", {
                    defaultValue:
                      "One-time SSH access to install and start the node. Credentials are used only for this install and are never stored.",
                  })}
                </p>
                <div className="grid grid-cols-[1fr,6.5rem] gap-3">
                  <label className="grid gap-1">
                    <span className="text-xs text-[var(--fg-muted)]">
                      {t("pages.nodes.sshHost", { defaultValue: "SSH host" })}
                    </span>
                    <Input value={form.host} disabled placeholder="node.example.com" />
                  </label>
                  <label className="grid gap-1">
                    <span className="text-xs text-[var(--fg-muted)]">
                      {t("pages.nodes.sshPort", { defaultValue: "SSH port" })}
                    </span>
                    <Input
                      value={sshPort}
                      onChange={(e) => setSshPort(e.target.value)}
                      inputMode="numeric"
                      placeholder="22"
                    />
                  </label>
                </div>
                <label className="grid gap-1">
                  <span className="text-xs text-[var(--fg-muted)]">
                    {t("pages.nodes.sshUsername", { defaultValue: "SSH username" })}
                  </span>
                  <Input value={sshUsername} onChange={(e) => setSshUsername(e.target.value)} placeholder="root" />
                </label>
                <div className="grid grid-cols-2 gap-1 rounded-lg border border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_3%,transparent)] p-1">
                  {(["password", "key"] as const).map((m) => (
                    <button
                      key={m}
                      type="button"
                      onClick={() => setSshAuthMethod(m)}
                      className={`rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
                        sshAuthMethod === m
                          ? "bg-[var(--accent)] text-[var(--accent-fg,white)]"
                          : "text-[var(--fg-muted)] hover:text-[var(--fg)]"
                      }`}
                    >
                      {m === "password"
                        ? t("pages.nodes.sshAuthPassword", { defaultValue: "Password" })
                        : t("pages.nodes.sshAuthKey", { defaultValue: "Private key" })}
                    </button>
                  ))}
                </div>
                {sshAuthMethod === "password" ? (
                  <label className="grid gap-1">
                    <span className="text-xs text-[var(--fg-muted)]">
                      {t("pages.nodes.sshPassword", { defaultValue: "SSH password" })}
                    </span>
                    <Input
                      type="password"
                      value={sshPassword}
                      onChange={(e) => setSshPassword(e.target.value)}
                      autoComplete="off"
                    />
                  </label>
                ) : (
                  <>
                    <label className="grid gap-1">
                      <span className="text-xs text-[var(--fg-muted)]">
                        {t("pages.nodes.sshPrivateKey", { defaultValue: "Private key (PEM)" })}
                      </span>
                      <textarea
                        className="min-h-24 w-full rounded-lg border border-[var(--border)] bg-[var(--bg-elevated)] px-3 py-2 font-mono text-xs text-[var(--fg)]"
                        value={sshPrivateKey}
                        onChange={(e) => setSshPrivateKey(e.target.value)}
                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                        spellCheck={false}
                      />
                    </label>
                    <label className="grid gap-1">
                      <span className="text-xs text-[var(--fg-muted)]">
                        {t("pages.nodes.sshPassphrase", { defaultValue: "Key passphrase (if any)" })}
                      </span>
                      <Input
                        type="password"
                        value={sshPassphrase}
                        onChange={(e) => setSshPassphrase(e.target.value)}
                        autoComplete="off"
                      />
                    </label>
                  </>
                )}
                <label className="grid gap-1">
                  <span className="text-xs text-[var(--fg-muted)]">
                    {t("pages.nodes.sshInstallDir", { defaultValue: "Install directory (optional)" })}
                  </span>
                  <Input
                    value={sshInstallDir}
                    onChange={(e) => setSshInstallDir(e.target.value)}
                    placeholder="/opt/sharxnode"
                  />
                </label>
                <label className="grid gap-1">
                  <span className="text-xs text-[var(--fg-muted)]">
                    {t("pages.nodes.sshWatchtowerPort", { defaultValue: "Updater local port (optional)" })}
                  </span>
                  <Input
                    value={sshWatchtowerPort}
                    onChange={(e) => setSshWatchtowerPort(e.target.value)}
                    inputMode="numeric"
                    placeholder="8081"
                  />
                  <span className="text-[11px] text-[var(--fg-subtle)]">
                    {t("pages.nodes.sshWatchtowerPortDesc", {
                      defaultValue:
                        "Loopback port for the node's own update sidecar. Change it only if 127.0.0.1:8081 is already used by something else on that server.",
                    })}
                  </span>
                </label>
                {registerError ? (
                  <p className="text-center text-sm text-[var(--danger)]">
                    {t("pages.nodes.registerFail")}: {registerError}
                  </p>
                ) : null}
                <Button
                  type="button"
                  variant="primary"
                  loading={isRegistering}
                  disabled={
                    isRegistering ||
                    (sshAuthMethod === "password" ? !sshPassword : !sshPrivateKey.trim())
                  }
                  onClick={() => void runAutoInstallFlow()}
                >
                  {t("pages.nodes.sshStartInstall", { defaultValue: "Install automatically" })}
                </Button>
              </>
            ) : (
              <>
                <p className="text-center text-xs text-[var(--fg-muted)]">
                  {sshTaskStatus === "success"
                    ? t("pages.nodes.sshInstallDone", { defaultValue: "Installed — verifying connection…" })
                    : sshTaskStatus === "error"
                      ? t("pages.nodes.sshInstallFailed", { defaultValue: "Automatic install failed" })
                      : t("pages.nodes.sshInstallRunning", { defaultValue: "Installing on the target server…" })}
                </p>
                <NodeSSHProvisionSteps steps={sshSteps} />
                {sshTaskStatus === "error" ? (
                  <>
                    {sshTaskError ? (
                      <p className="text-center text-sm text-[var(--danger)]">{sshTaskError}</p>
                    ) : null}
                    <Button
                      type="button"
                      variant="primary"
                      loading={isRegistering}
                      onClick={() => {
                        setSshTaskId(null);
                        setSshSteps([]);
                        setSshTaskStatus(null);
                        setSshTaskError(null);
                      }}
                    >
                      {t("pages.nodes.sshRetry", { defaultValue: "Try again" })}
                    </Button>
                  </>
                ) : null}
              </>
            )}
          </div>
        ) : addWizardStep === 2 ? (
          <div className="flex flex-col gap-4 text-sm">
            {createdSecretKey ? (
              <div className="rounded-lg border border-[var(--border)] bg-[color-mix(in_oklab,var(--accent)_6%,transparent)] p-3">
                <p className="text-xs text-[var(--fg-muted)]">
                  {t("pages.nodes.registerStepDeployHint")}
                </p>
                <div className="mt-2 flex flex-wrap gap-2">
                  <Button
                    type="button"
                    variant="primary"
                    className="!gap-2"
                    onClick={() => void copyDockerCompose()}
                  >
                    <Copy size={16} />
                    {t("pages.nodes.copyDockerCompose")}
                  </Button>
                </div>
              </div>
            ) : null}
            <p className="text-center text-xs text-[var(--fg-muted)]">
              {t("pages.nodes.registerFlowHint")}
            </p>
            <NodeRegisterStep
              phase={registerPhase}
              isError={Boolean(registerError) && !isRegistering}
            />
            {registerError && !isRegistering ? (
              <p className="text-center text-sm text-[var(--danger)]">
                {t("pages.nodes.registerFail")}: {registerError}
              </p>
            ) : null}
          </div>
        ) : (
          <div className="flex flex-col gap-3 text-sm">
            <div className="grid grid-cols-2 gap-1 rounded-lg border border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_3%,transparent)] p-1">
              {(["manual", "auto"] as const).map((mode) => (
                <button
                  key={mode}
                  type="button"
                  onClick={() => setInstallMode(mode)}
                  className={`rounded-md px-3 py-1.5 text-xs font-medium transition-colors ${
                    installMode === mode
                      ? "bg-[var(--accent)] text-[var(--accent-fg,white)]"
                      : "text-[var(--fg-muted)] hover:text-[var(--fg)]"
                  }`}
                >
                  {mode === "manual"
                    ? t("pages.nodes.installModeManual", { defaultValue: "Manual" })
                    : t("pages.nodes.installModeAuto", { defaultValue: "Automatic (SSH)" })}
                </button>
              ))}
            </div>
            <p className="text-xs text-[var(--fg-subtle)]">
              {installMode === "auto"
                ? t("pages.nodes.installModeAutoDesc", {
                    defaultValue:
                      "The panel connects over SSH, installs Docker if needed, and deploys the node itself.",
                  })
                : t("pages.nodes.fullUrlHint")}
            </p>
            {pendingReg ? (
              <div className="rounded-md border border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_3%,transparent)] p-3">
                <p className="text-xs text-[var(--fg-muted)]">
                  {t("pages.nodes.draftPendingHint")}
                </p>
                <div className="mt-2 flex flex-wrap gap-2">
                  <Button
                    type="button"
                    variant="secondary"
                    className="!px-3 !py-1.5 !text-xs"
                    onClick={() => {
                      setAddWizardStep(2);
                      setRegisterError(null);
                      setRegisterFailKind(null);
                      setTimeout(
                        () => void runRegisterRef.current(true),
                        0,
                      );
                    }}
                  >
                    {t("pages.nodes.draftVerifyAgain")}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    className="!px-3 !py-1.5 !text-xs !text-[var(--danger)] hover:!bg-[color-mix(in_oklab,var(--danger)_12%,transparent)]"
                    loading={draftDeleteBusy}
                    disabled={draftDeleteBusy}
                    onClick={() => void deleteDraftNode()}
                  >
                    {t("pages.nodes.draftDelete")}
                  </Button>
                </div>
              </div>
            ) : null}
            {installMode === "manual" ? (
              <>
                <div className="rounded-md border border-[var(--border)] bg-[color-mix(in_oklab,var(--accent)_6%,transparent)] p-3">
                  <p className="mb-1 text-xs font-medium text-[var(--fg-muted)]">
                    {t("pages.nodes.composeFirstStepTitle")}
                  </p>
                  <p className="mb-2 text-[11px] text-[var(--fg-subtle)]">
                    {t("pages.nodes.composeFirstStepDesc")}
                  </p>
                  <Button
                    type="button"
                    variant="primary"
                    className="!gap-2"
                    disabled={!panelSecretKey}
                    loading={panelSecretLoading && !panelSecretKey}
                    onClick={() => void copyPanelCompose()}
                  >
                    <Copy size={16} />
                    {t("pages.nodes.copyDockerCompose")}
                  </Button>
                </div>
                {publicUrlHint ? (
                  <p className="text-[11px] text-[var(--fg-subtle)]">
                    {t("pages.nodes.hostUrlNoPortHint", { url: publicUrlHint })}
                  </p>
                ) : null}
              </>
            ) : null}
            <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
              <div className="w-full shrink-0 sm:max-w-[7.5rem]">
                <label
                  className="mb-1.5 block text-xs text-[var(--fg-muted)]"
                  htmlFor="node-name-flag"
                >
                  {t("pages.nodes.country")}
                </label>
                <SelectNative
                  id="node-name-flag"
                  value={form.nameFlag}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({ ...f, nameFlag: e.target.value }));
                  }}
                >
                  {NAME_FLAG_SELECT_OPTIONS.map((o) => (
                    <option key={o.value || "none"} value={o.value}>
                      {o.label}
                    </option>
                  ))}
                </SelectNative>
              </div>
              <label className="min-w-0 flex-1 grid gap-1">
                <span className="text-xs text-[var(--fg-muted)]">
                  {t("pages.nodes.nodeName")}
                </span>
                <Input
                  value={form.name}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({ ...f, name: e.target.value }));
                  }}
                />
              </label>
            </div>
            <div className="grid gap-1 sm:grid-cols-[1fr,6.5rem] sm:items-end sm:gap-3">
              <label className="grid min-w-0 gap-1">
                <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
                  {t("pages.nodes.nodeHost")}
                  <HelpTooltip helpKey="nodes.address" />
                </span>
                <Input
                  value={form.host}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({ ...f, host: e.target.value }));
                  }}
                  placeholder="node.example.com"
                />
              </label>
              <label className="grid gap-1">
                <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
                  {t("pages.nodes.nodePort")}
                  <HelpTooltip helpKey="nodes.port" />
                </span>
                <Input
                  value={form.port}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({ ...f, port: e.target.value }));
                  }}
                  inputMode="numeric"
                  placeholder={DEFAULT_NODE_PORT}
                />
              </label>
            </div>
            <p className="text-[11px] text-[var(--fg-subtle)]">
              {t("pages.nodes.authPairingDescription")}
            </p>
            <label className="grid gap-1">
              <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.trafficLimitGB")}
                <HelpTooltip helpKey="nodes.trafficLimit" />
              </span>
              <Input
                type="number"
                min={0}
                step="0.01"
                value={form.trafficLimitGB}
                onChange={(e) => {
                  clearDraftFromFormEdit();
                  setForm((f) => ({ ...f, trafficLimitGB: e.target.value }));
                }}
              />
              <span className="text-[11px] text-[var(--fg-subtle)]">
                {t("pages.nodes.trafficLimitGBHint")}
              </span>
            </label>
            <label className="grid gap-1">
              <span className="text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.trafficResetDay", {
                  defaultValue: "Traffic reset day (month)",
                })}
              </span>
              <Input
                type="number"
                min={0}
                max={31}
                step={1}
                value={form.trafficResetDay}
                onChange={(e) => {
                  clearDraftFromFormEdit();
                  setForm((f) => ({ ...f, trafficResetDay: e.target.value }));
                }}
              />
              <span className="text-[11px] text-[var(--fg-subtle)]">
                {t("pages.nodes.trafficResetDayHint", {
                  defaultValue: "0 = off. 1–31 = reset node counters on that day each month.",
                })}
              </span>
            </label>
            <label className="grid gap-1">
              <span className="text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.bandwidthMbps", {
                  defaultValue: "Uplink bandwidth (Mbps)",
                })}
              </span>
              <Input
                type="number"
                min={0}
                step={1}
                value={form.bandwidthMbps}
                onChange={(e) => {
                  clearDraftFromFormEdit();
                  setForm((f) => ({ ...f, bandwidthMbps: e.target.value }));
                }}
              />
              <span className="text-[11px] text-[var(--fg-subtle)]">
                {t("pages.nodes.bandwidthMbpsHint", {
                  defaultValue:
                    "0 = unknown. Used by balancer pools set to weight by load.",
                })}
              </span>
            </label>
            <div className="border-t border-[var(--border)] pt-3">
              <p className="mb-2 text-xs font-medium text-[var(--fg-muted)]">
                {t("pages.nodes.tlsSettings")}
              </p>
              <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
                <CheckboxField
                  label={t("pages.nodes.useTls")}
                  checked={form.useTls}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({ ...f, useTls: e.target.checked }));
                  }}
                />
                <CheckboxField
                  label={t("pages.nodes.insecureTls")}
                  checked={form.insecureTls}
                  onChange={(e) => {
                    clearDraftFromFormEdit();
                    setForm((f) => ({
                      ...f,
                      insecureTls: e.target.checked,
                    }));
                  }}
                />
              </div>
            </div>
          </div>
        )}
      </Modal>

      <Modal
        open={editOpen}
        onClose={closeEdit}
        closeOnEscape={trafficTarget == null}
        title={<div className="flex items-center gap-3"><span>{t("pages.nodes.editNode")}</span>
          {editId != null ? <IconButton label={t("pages.trafficHistory.open")} onClick={() => setTrafficTarget({ kind: "node", id: editId, name: joinNameFlag(editForm.nameFlag, editForm.name) })}><ChartNoAxesCombined size={18} /></IconButton> : null}
        </div>}
        width={640}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              variant="secondary"
              type="button"
              disabled={editSubmitting}
              onClick={closeEdit}
            >
              {t("cancel")}
            </Button>
            {canUpdate ? (
              <Button
                variant="primary"
                type="button"
                loading={editSubmitting}
                onClick={() => void submitEdit()}
              >
                {t("update")}
              </Button>
            ) : null}
          </div>
        }
      >
        <ReadOnlyScope readOnly={!canUpdate}>
        <div className="flex flex-col gap-3 text-sm">
          <div className="flex items-center justify-between gap-3 rounded-lg border border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_4%,transparent)] px-3 py-2.5">
            <span className="text-sm font-medium text-[var(--fg)]">
              {t("pages.nodes.nodeEnabled")}
            </span>
            <Switch
              checked={editForm.enable}
              onChange={(next) =>
                setEditForm((f) => ({ ...f, enable: next }))
              }
              ariaLabel={t("pages.nodes.nodeEnabled")}
            />
          </div>
          <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
            <div className="w-full shrink-0 sm:max-w-[7.5rem]">
              <label
                className="mb-1.5 block text-xs text-[var(--fg-muted)]"
                htmlFor="edit-node-name-flag"
              >
                {t("pages.nodes.country")}
              </label>
              <SelectNative
                id="edit-node-name-flag"
                value={editForm.nameFlag}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, nameFlag: e.target.value }))
                }
              >
                {NAME_FLAG_SELECT_OPTIONS.map((o) => (
                  <option key={o.value || "none"} value={o.value}>
                    {o.label}
                  </option>
                ))}
              </SelectNative>
            </div>
            <label className="min-w-0 flex-1 grid gap-1">
              <span className="text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.nodeName")}
              </span>
              <Input
                value={editForm.name}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, name: e.target.value }))
                }
              />
            </label>
          </div>
          <div className="grid gap-1 sm:grid-cols-[1fr,6.5rem] sm:items-end sm:gap-3">
            <label className="grid min-w-0 gap-1">
              <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.nodeHost")}
                <HelpTooltip helpKey="nodes.address" />
              </span>
              <Input
                value={editForm.host}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, host: e.target.value }))
                }
              />
            </label>
            <label className="grid gap-1">
              <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.nodePort")}
                <HelpTooltip helpKey="nodes.port" />
              </span>
              <Input
                value={editForm.port}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, port: e.target.value }))
                }
                inputMode="numeric"
                placeholder={DEFAULT_NODE_PORT}
              />
            </label>
          </div>
          <div className="grid gap-1 sm:grid-cols-[1fr,11rem] sm:items-end sm:gap-3">
            <label className="grid min-w-0 gap-1">
              <span className="text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.nodeHostIpv6", { defaultValue: "IPv6 API address (optional)" })}
              </span>
              <Input
                value={editForm.addressIpv6}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, addressIpv6: e.target.value }))
                }
                placeholder="http://[2a12:...]:8080"
              />
            </label>
            <label className="grid gap-1">
              <span className="text-xs text-[var(--fg-muted)]">
                {t("pages.nodes.apiAddressFamily", { defaultValue: "Panel → node address" })}
              </span>
              <SelectNative
                value={editForm.ipVersion}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, ipVersion: e.target.value }))
                }
              >
                <option value="auto">{t("pages.nodes.ipVersionAuto", { defaultValue: "Auto (main address)" })}</option>
                <option value="ipv4">{t("pages.nodes.ipVersionIpv4", { defaultValue: "IPv4" })}</option>
                <option value="ipv6">{t("pages.nodes.ipVersionIpv6", { defaultValue: "IPv6" })}</option>
              </SelectNative>
            </label>
          </div>
          <label className="grid gap-1">
            <span className="flex items-center gap-1 text-xs text-[var(--fg-muted)]">
              {t("pages.nodes.trafficLimitGB")}
              <HelpTooltip helpKey="nodes.trafficLimit" />
            </span>
            <Input
              type="number"
              min={0}
              step="0.01"
              value={editForm.trafficLimitGB}
              onChange={(e) =>
                setEditForm((f) => ({
                  ...f,
                  trafficLimitGB: e.target.value,
                }))
              }
            />
          </label>
          <label className="grid gap-1">
            <span className="text-xs text-[var(--fg-muted)]">
              {t("pages.nodes.trafficResetDay", {
                defaultValue: "Traffic reset day (month)",
              })}
            </span>
            <Input
              type="number"
              min={0}
              max={31}
              step={1}
              value={editForm.trafficResetDay}
              onChange={(e) =>
                setEditForm((f) => ({
                  ...f,
                  trafficResetDay: e.target.value,
                }))
              }
            />
            <span className="text-[11px] text-[var(--fg-subtle)]">
              {t("pages.nodes.trafficResetDayHint", {
                defaultValue: "0 = off. 1–31 = reset node counters on that day each month.",
              })}
            </span>
          </label>
          <label className="grid gap-1">
            <span className="text-xs text-[var(--fg-muted)]">
              {t("pages.nodes.bandwidthMbps", {
                defaultValue: "Uplink bandwidth (Mbps)",
              })}
            </span>
            <Input
              type="number"
              min={0}
              step={1}
              value={editForm.bandwidthMbps}
              onChange={(e) =>
                setEditForm((f) => ({
                  ...f,
                  bandwidthMbps: e.target.value,
                }))
              }
            />
            <span className="text-[11px] text-[var(--fg-subtle)]">
              {t("pages.nodes.bandwidthMbpsHint", {
                defaultValue:
                  "0 = unknown. Used by balancer pools set to weight by load.",
              })}
            </span>
          </label>
          <p className="text-[11px] text-[var(--fg-subtle)]">
            {t("pages.nodes.editPairingNote")}
          </p>
          <div className="border-t border-[var(--border)] pt-3">
            <p className="mb-2 text-xs font-medium text-[var(--fg-muted)]">
              {t("pages.nodes.tlsSettings")}
            </p>
            <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
              <CheckboxField
                label={t("pages.nodes.useTls")}
                checked={editForm.useTls}
                onChange={(e) =>
                  setEditForm((f) => ({ ...f, useTls: e.target.checked }))
                }
              />
              <CheckboxField
                label={t("pages.nodes.insecureTls")}
                checked={editForm.insecureTls}
                onChange={(e) =>
                  setEditForm((f) => ({
                    ...f,
                    insecureTls: e.target.checked,
                  }))
                }
              />
            </div>
          </div>
        </div>
        </ReadOnlyScope>
        <div className="mt-3">
          <div className="rounded-lg border border-[var(--border)] px-3 py-2.5 text-xs">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="flex items-center gap-1 font-medium text-[var(--fg)]">
                {t("pages.nodes.ipReachability", { defaultValue: "IPv4 / IPv6 reachability" })}
              </span>
              {canDiagnose ? <Button
                variant="secondary"
                type="button"
                disabled={addressDirty || editId == null}
                loading={ipChecking}
                onClick={() => void runIPCheck()}
              >
                {t("pages.nodes.checkIp", { defaultValue: "Check IPv4/IPv6" })}
              </Button> : null}
            </div>
            {ipCheck?.at ? <time className="text-[var(--fg-muted)]">{new Date(ipCheck.at * 1000).toLocaleString()}</time> : null}
            {addressDirty ? (
              <p className="mt-1 text-[var(--fg-subtle)]">
                {t("pages.nodes.ipCheckSaveFirst", {
                  defaultValue: "Save the address changes first — the check probes the saved node address.",
                })}
              </p>
            ) : null}
            {ipCheck ? (
              <div className="mt-2 grid gap-1 font-mono">
                {(["ipv4", "ipv6"] as const).map((fam) => {
                  const res = ipCheck[fam];
                  return (
                    <div key={fam} className="flex flex-wrap items-center gap-2">
                      <span className="uppercase text-[var(--fg-muted)]">{fam}</span>
                      {res?.ok ? (
                        <span className="text-emerald-500">
                          ✓ {formatIPTarget(res)}
                          {res.ms != null ? ` · ${res.ms} ms` : ""}
                        </span>
                      ) : (
                        <span className="text-rose-500">✗ {res?.error || "—"}</span>
                      )}
                    </div>
                  );
                })}
              </div>
            ) : (
              <p className="mt-1 text-[var(--fg-subtle)]">
                {t("pages.nodes.ipCheckHint", {
                  defaultValue: "Probes the A/AAAA records of the address (or the IPv6 address above) on the API port.",
                })}
              </p>
            )}
            {ifaceV4.length > 0 || ifaceV6.length > 0 ? (
              <div className="mt-2 grid gap-1 font-mono text-[11px] text-[var(--fg-subtle)]">
                {ifaceV4.length > 0 ? (
                  <div>
                    {t("pages.nodes.serverInterfacesV4", { defaultValue: "Server IPv4" })}: {ifaceV4.join(", ")}
                  </div>
                ) : null}
                {ifaceV6.length > 0 ? (
                  <div>
                    {t("pages.nodes.serverInterfacesV6", { defaultValue: "Server IPv6" })}: {ifaceV6.join(", ")}
                  </div>
                ) : null}
              </div>
            ) : null}
          </div>
        </div>
      </Modal>

      <Modal
        open={!!deleteTarget}
        onClose={() => {
          if (deleteSubmitting) return;
          setDeleteTarget(null);
        }}
        closable={!deleteSubmitting}
        title={t("pages.nodes.deleteConfirm")}
        width={480}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="secondary"
              disabled={deleteSubmitting}
              onClick={() => setDeleteTarget(null)}
            >
              {t("cancel")}
            </Button>
            <Button
              type="button"
              variant="danger"
              loading={deleteSubmitting}
              onClick={() => void confirmDeleteNode()}
            >
              {t("pages.nodes.deleteNode")}
            </Button>
          </div>
        }
      >
        <p className="text-sm text-[var(--fg-muted)]">
          {t("pages.nodes.deleteConfirmText")}
        </p>
        {deleteTarget ? (
          <p className="mt-2 font-mono text-xs text-[var(--fg)]">
            {deleteTarget.name} — {deleteTarget.address}
          </p>
        ) : null}
      </Modal>

      <Modal
        open={hostKeyPrompt != null}
        onClose={() => answerHostKey(false)}
        title={t("pages.nodes.sshHostKeyTitle", { defaultValue: "Confirm the server's SSH host key" })}
        width={520}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button type="button" variant="secondary" onClick={() => answerHostKey(false)}>
              {t("cancel")}
            </Button>
            <Button type="button" variant="primary" onClick={() => answerHostKey(true)}>
              {t("pages.nodes.sshHostKeyTrust", { defaultValue: "Fingerprint matches, connect" })}
            </Button>
          </div>
        }
      >
        <p className="text-sm text-[var(--fg-muted)]">
          {t("pages.nodes.sshHostKeyText", {
            defaultValue:
              "Compare this fingerprint with the one on the server (ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub). If it differs, someone may be impersonating the server: do not continue.",
          })}
        </p>
        <p className="mt-3 break-all rounded-lg border border-[var(--border)] px-3 py-2 font-mono text-xs text-[var(--fg)]">
          {hostKeyPrompt?.fingerprint}
        </p>
        <p className="mt-1 text-xs text-[var(--fg-subtle)]">{hostKeyPrompt?.keyType}</p>
      </Modal>

      <TrafficHistoryModal target={trafficTarget} onClose={() => setTrafficTarget(null)} nested={editOpen} />
      <NodeResourceDrawer
        open={metricsNode != null}
        nodeId={metricsNode?.id ?? null}
        nodeName={metricsNode?.name ?? ""}
        onClose={() => setMetricsNode(null)}
      />
      <NodeCoreModal
        node={coreNode}
        core={coreKind}
        t={t}
        onClose={() => setCoreNode(null)}
        onInstalled={() => void load()}
      />

      <EntityLogsModal
        open={logsNode != null}
        entityType="node"
        entityId={logsNode?.id ?? null}
        title={`${t("pages.logs.title", { defaultValue: "Logs" })}: ${logsNode?.name ?? ""}`}
        onClose={() => setLogsNode(null)}
      />
    </PageScaffold>
  );
}
