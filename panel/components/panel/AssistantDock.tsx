"use client";

import { subscriptionTextEvent, type SubscriptionTextRequest } from "@/lib/assistantSubscriptionLayoutEvents";
import { dashboardRequestEvent, type DashboardCommand, type DashboardPreview, type DashboardRequest } from "@/lib/assistantDashboardEvents";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { usePathname } from "next/navigation";
import { useTranslation } from "react-i18next";
import {
  Bot,
  Check,
  ChevronDown,
  CircleAlert,
  LoaderCircle,
  Send,
  X,
} from "lucide-react";
import {
  assistantRoutingTarget,
  routingPage,
  routingPreview,
  routingResult,
  showRoutingEditor,
} from "@/lib/assistantRouting";
import { assistantQuestion, pendingAssistantQuestion, type AssistantQuestion } from "@/lib/assistantQuestion";
import { openNodeEnrollment, type NodeEnrollmentDraft } from "@/lib/assistantEnrollment";
import { followAssistantPage } from "@/lib/assistantNavigation";
import {
  applyAssistantControl,
  assistantFieldValue,
  assistantReviewableFieldValue,
  assistantLabels,
  assistantPage,
  assistantPages,
  assistantPath,
  captureAssistantScreen,
  sameAssistantControl,
  verifiedAssistantControlNumber,
  verifyAssistantControl,
  type AssistantCapture,
  type AssistantFieldReceipt,
} from "@/lib/assistantScreen";
import { ThemeGallery } from "@/components/settings/ThemeGallery";
import { AssistantSubscription } from "./AssistantSubscription";
import { PANEL_THEME_IDS, type PanelThemeId } from "@/lib/panelTheme";
import {
  applyAssistantTheme,
  assistantThemeRequest,
  savedAssistantTheme,
  type ThemeProposal,
} from "@/lib/assistantTheme";
import { getJson, postJson } from "@/lib/api";
import { panel, stripBasePath, getBasePath, linkP } from "@/lib/paths";

type Status = { enabled: boolean; configured: boolean; model: string };
type Step = {
  tool: string;
  name?: string;
  protocol?: string;
  port?: number;
  [field: string]: unknown;
};
type Result = { tool: string; id?: number; detail: string; error?: boolean; repairPlan?: Plan };
type Plan = { id: string; steps: Step[]; results: Result[] };
type Evidence = {
  resource: string;
  id?: number;
  search?: string;
  count: number;
  rows?: {
    id: number;
    name?: string;
    port?: number;
    protocol?: string;
    status?: string;
  }[];
  details?: { id: number; observed: Record<string, unknown> }[];
};
type Line = {
  subscriptionClientId?: number;
  role: "user" | "assistant";
  content: string;
  inventory?: Evidence[];
  nodeEnrollment?: NodeEnrollmentDraft;
  question?: AssistantQuestion;
  page?: string;
};
type Journey = {
  goal: string;
  trace: string[];
  performed?: string[];
  page: string;
  auto: boolean;
  expires: number;
  verify?: boolean;
  agent?: boolean;
  query?: string;
  receipt?: "success" | "error";
};
type ControlProposal = {
  snapshot: AssistantCapture;
  index: number;
  value: string;
  journey: Journey;
  activity: number;
  manual: boolean;
};
type Session = {
  agent?: boolean;
  theme?: ThemeProposal;
  resume?: Journey;
  open: boolean;
  follow: boolean;
  running: boolean;
  pauseAfter?: boolean;
  lines: Line[];
  answerDraft?: string;
  plan?: Plan;
  previous?: string;
};
const initial = (): Session => ({
  open: false,
  follow: true,
  agent: true,
  running: false,
  lines: [],
});
const url = (s: string) => panel("api/assistant/" + s);
function settingPage(setting: unknown) {
  const name = String(setting);
  if (name.startsWith("login")) return "settings/security";
  if (name.startsWith("tg")) return "settings/telegram";
  if (name.startsWith("sub")) return "settings/subscription";
  if (name.startsWith("grafana")) return "settings/grafana";
  return "settings/general";
}
const stepPages: Record<string, string> = {
  set_client_hwid_limit: "clients",
  set_client_ip_limit: "clients",
  set_client_enabled: "clients",
  set_client_expiry: "clients",
  rename_bundle: "bundles",
  add_bundle_host: "bundles",
  remove_bundle_host: "bundles",
  create_group: "groups",
  set_group_description: "groups",
  create_empty_role: "access",
  create_empty_org: "access",
  assign_group: "groups",
  clone_profile: "xray-core-config-profiles",
  assign_profile_node: "xray-core-config-profiles",
  set_grafana_endpoint: "settings/grafana",
  set_subpage_qr: "settings/subscription",
  set_mesh_interval: "nodes/mesh",
  rename_node: "nodes",
  manage_node_core: "nodes",
  register_worker: "nodes",
  create_inbound: "inbounds",
  create_client: "clients",
  show_subscription: "clients",
  create_host: "hosts",
  convert_bundles: "bundles",
  create_bundle: "bundles",
  assign_bundle: "clients",
  set_core_parameter: "inbounds",
  rename_outbound: "outbounds",
  apply_geo_revision: "xray/geo",
  set_pool_subscription: "nodes/balancers",
  create_pool: "nodes/balancers",
  apply_balancer: "nodes/balancers",
  check_balancer: "nodes/balancers",
  check_node: "nodes",
  verify_proxy: "inbounds",
  measure_tunnel: "inbounds",
  inspect_connection_path: "inbounds",
  measure_node_packets: "nodes",
  repair_measured_route: "bundles",
  repair_awg_mtu: "inbounds",
  repair_transfer: "inbounds",
  repair_idle_policy: "xray-core-config-profiles",
};

const resourcePages: Record<string, string> = {
  groups: "groups",
  profiles: "xray-core-config-profiles",
  geofiles: "xray/geo",
  outbounds: "outbounds",
  nodes: "nodes",
  hosts: "hosts",
  balancers: "nodes/balancers",
  pools: "nodes/balancers",
  inbounds: "inbounds",
  clients: "clients",
  bundles: "bundles",
};

function EvidenceValue({ value }: { value: unknown }) {
  const { t } = useTranslation();
  if (Array.isArray(value)) {
    if (!value.length) return <>—</>;
    return (
      <>
        {value.map((item, index) => (
          <span key={index} className="block">
            {item !== null && typeof item === "object"
              ? Object.entries(item).map(([key, field], i) => (
                  <span key={key}>
                    {i > 0 && " · "}
                    {t("assistant.facts." + key, { defaultValue: key })}{" "}
                    <EvidenceValue value={field} />
                  </span>
                ))
              : "#" + item}
          </span>
        ))}
      </>
    );
  }
  if (typeof value === "boolean")
    return <>{t(value ? "assistant.yes" : "assistant.no")}</>;
  return <>{String(value ?? "—")}</>;
}

function EvidenceCards({ data }: { data: Evidence[] }) {
  const { t } = useTranslation();
  return (
    <div className="mt-2 space-y-2">
      {data.map((group, i) => (
        <div key={i} className="rounded-lg border border-[var(--border)] p-2.5">
          <strong>
            {t("assistant.resources." + group.resource)}
            {group.id
              ? " #" + group.id
              : group.search
                ? " · " + group.search
                : ""}{" "}
            · {group.count}
          </strong>
          {(group.rows || []).map((row) => (
            <div key={row.id} className="mt-1 break-words">
              <span className="opacity-70">#{row.id}</span> {row.name}{" "}
              {[row.protocol, row.port, row.status].filter(Boolean).join(" · ")}
            </div>
          ))}
          {Boolean(group.rows && group.count > group.rows.length) && (
            <small>{t("assistant.truncated", { n: group.rows?.length })}</small>
          )}
          {group.details?.map((d) => (
            <details open key={d.id} className="mt-2">
              <summary>
                {t("assistant.evidence")} · #{d.id}
              </summary>
              <dl className="pl-2">
                {Object.entries(d.observed || {}).map(([k, v]) => (
                  <div key={k} className="mt-0.5 flex flex-wrap gap-x-2">
                    <dt className="opacity-70">
                      {t("assistant.facts." + k, { defaultValue: k })}
                    </dt>
                    <dd className="break-all">
                      <EvidenceValue value={v} />
                    </dd>
                  </div>
                ))}
              </dl>
            </details>
          ))}
        </div>
      ))}
    </div>
  );
}

const emptyPages: string[] = [];
const journeyTTL = 30 * 60 * 1000;
const journeyLimit = 32;

export function AssistantDock({
  userId,
  pages = emptyPages,
}: {
  userId: number;
  pages?: string[];
}) {
  const { t, i18n } = useTranslation();
  const pathname = usePathname();
  const key = "sharx-assistant:" + getBasePath() + ":" + userId;
  const [enabled, setEnabled] = useState(false);
  const [session, setSession] = useState<Session>(initial);
  const live = useRef(session);
  const [input, setInput] = useState("");
  const [dashboardPreview,setDashboardPreview] = useState<DashboardPreview & { verifiedKey?: string }>();
  useEffect(()=>setDashboardPreview(undefined),[pathname]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const bottom = useRef<HTMLDivElement>(null);
  const stepInFlight = useRef(false);
  const sending = useRef(false);
  const chatRequest = useRef<AbortController | null>(null);
  const nativeActivity = useRef(0);
  const editedFields = useRef(new Map<Element, AssistantFieldReceipt>());
  const revision = useRef(0);
  const [proposal, setProposal] = useState<ControlProposal | null>(null);
  const pageKey = pages.join(" ");
  const catalogue = useMemo(
    () => assistantPages(pageKey.split(" ")),
    [pageKey],
  );
  const language = i18n.language;
  const question = !session.plan && !session.resume && !proposal && !session.theme
    ? pendingAssistantQuestion(session.lines) : undefined;
  const composeValue = question ? session.answerDraft ?? input : input;
  const labels = useMemo(
    () =>
      assistantLabels(
        [...new Set([language, "en"])].map(
          (lang) => i18n.getResourceBundle(lang, "translation") ?? {},
        ),
      ),
    [i18n, language],
  );
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const launcher = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    if (!session.open || !question || !document.activeElement?.closest("[data-assistant-dock]")) return;
    inputRef.current?.focus({ preventScroll: true });
  }, [session.open, question?.id, question?.label]);

  const update = useCallback(
    (edit: (s: Session) => Session) => {
      const next = edit(live.current);
      live.current = next;
      setSession(next);
      try {
        sessionStorage.setItem(key, JSON.stringify(next));
      } catch {
        /* in-memory chat still works */
      }
    },
    [key],
  );

  useEffect(() => {
    let mounted = true;
    let restored = false;
    let statusRevision = 0;
    const load = async () => {
      try {
        const id = ++statusRevision;
        const r = await getJson<Status>(url("status"));
        if (!mounted || id !== statusRevision) return;
        const on = r.success && r.obj.enabled;
        setEnabled(on);
        if (!on) {
          restored = false;
          revision.current++;
          chatRequest.current?.abort();
          setProposal(null);
          setDashboardPreview(undefined);
          sessionStorage.removeItem(key);
          live.current = initial();
          setSession(live.current);
          return;
        }
        if (restored) return;
        restored = true;
        const stored = sessionStorage.getItem(key);
        if (stored) {
          const s = JSON.parse(stored) as Session;
          if (Array.isArray(s.lines) && typeof s.open === "boolean") {
            s.agent ??= true;
            live.current = s;
            setSession(s);
          }
        }
      } catch {
        if (mounted) setEnabled(false);
      }
    };
    void load();
    window.addEventListener("sharx:assistant-settings", load);
    window.addEventListener("focus", load);
    return () => {
      mounted = false;
      window.removeEventListener("sharx:assistant-settings", load);
      window.removeEventListener("focus", load);
    };
  }, [key]);

  useEffect(() => {
    if (!enabled || !session.open) return;
    const onFormInteraction = (event: Event) => {
      if (
        event.isTrusted &&
        event.target instanceof Element &&
        !event.target.closest("[data-assistant-dock]")
      )
        nativeActivity.current++;
    };
    document.addEventListener("input", onFormInteraction, true);
    document.addEventListener("click", onFormInteraction, true);
    return () => {
      document.removeEventListener("input", onFormInteraction, true);
      document.removeEventListener("click", onFormInteraction, true);
    };
  }, [enabled, session.open]);

  const plan = session.plan;
  const index = plan?.results.length ?? 0;
  useEffect(() => {
    if (!enabled || !plan || !session.running || index >= plan.steps.length)
      return;
    const step = plan.steps[index];
    const routing = assistantRoutingTarget(step);
    const target = routing
      ? routingPage(routing)
      : step.tool === "set_setting"
        ? settingPage(step.setting)
        : step.tool === "set_group_description" && assistantPage(window.location.pathname) === "db-inspector"
          ? "db-inspector"
          : stepPages[step.tool];
    const dest = catalogue.includes(target) ? assistantPath(target) : null;
    const accessTab = step.tool === "create_empty_role" ? "roles" : step.tool === "create_empty_org" ? "orgs" : undefined;
    if (
      session.follow &&
      dest &&
      (stripBasePath(window.location.pathname) !== "/" + dest ||
        (accessTab && new URLSearchParams(window.location.search).get("tab") !== accessTab))
    ) {
      followAssistantPage(dest, accessTab);
      return;
    }
    const followRouting =
      routing && session.follow && dest ? routing : undefined;
    if (followRouting) showRoutingEditor(followRouting);
    let mounted = true;
    const run = async () => {
      stepInFlight.current = true;
      try {
        const r = await postJson<Result>(
          url("step"),
          { id: plan.id, index },
          true,
        );
        if (!mounted) return;
        if (!r.success) throw new Error(r.msg);
        const result = r.obj;
        update((s) => {
          if (
            !s.plan ||
            s.plan.id !== plan.id ||
            s.plan.results.length !== index
          )
            return s;
          const results = [...s.plan.results, result];
          return {
            ...s,
            plan: { ...s.plan, results },
            pauseAfter: false,
            running:
              s.running &&
              !s.pauseAfter &&
              !result.error &&
              results.length < s.plan.steps.length,
          };
        });
        if (step.tool === "set_setting" && !result.error) {
          window.dispatchEvent(
            new CustomEvent("sharx:assistant-setting", {
              detail: { key: step.setting, value: step.value },
            }),
          );
        }
        if (followRouting) showRoutingEditor(followRouting, true);
        window.dispatchEvent(new Event("sharx:assistant-refresh"));
      } catch (e) {
        if (mounted) {
          setError(e instanceof Error ? e.message : t("assistant.unavailable"));
          update((s) => ({ ...s, running: false, pauseAfter: false }));
        }
      } finally {
        stepInFlight.current = false;
      }
    };
    const timer = window.setTimeout(() => void run(), session.follow ? 650 : 0);
    return () => {
      mounted = false;
      window.clearTimeout(timer);
    };
  }, [
    enabled,
    plan,
    index,
    session.running,
    session.follow,
    catalogue,
    t,
    update,
  ]);

  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "nearest" });
  }, [session.lines, session.plan?.results.length, session.open]);
  const ask = useCallback(
    async (journey: Journey, fresh: boolean) => {
      if (sending.current || live.current.running || !live.current.open) return;
      if (
        journey.trace.length > journeyLimit ||
        journey.expires <= Date.now()
      ) {
        update((s) => ({ ...s, resume: undefined }));
        setError(t("assistant.limit"));
        return;
      }
      const token = ++revision.current;
      const answering = fresh ? pendingAssistantQuestion(live.current.lines) : undefined;
      sending.current = true;
      setBusy(true);
      setProposal(null);
      setError("");
      const snapshot = captureAssistantScreen(
        catalogue,
        labels,
        journey.query || journey.goal,
      );
      const activity = nativeActivity.current;
      setDashboardPreview(undefined);
      if (fresh) editedFields.current.clear();
      const checkedFields = Array.from(editedFields.current.values(), (field) =>
        verifiedAssistantControlNumber(field, snapshot),
      );
      update((s) => ({
        ...s,
        resume: undefined,
        theme: undefined,
        plan: undefined,
        answerDraft: undefined,
        previous: s.plan?.id || s.previous,
        lines: fresh
          ? [
              ...s.lines,
              { role: "user" as const, content: journey.goal },
            ].slice(-18)
          : s.lines,
      }));
      try {
        const messages = live.current.lines
          .filter((x) => x.content)
          .slice(fresh ? -8 : -7)
          .map(({ role, content }, index, turns) => ({
            role,
            content:
              fresh && index === turns.length - 1
                ? content
                : Array.from(content).slice(0, 700).join(""),
          }));
        if (!fresh) {
          const instruction = journey.verify
            ? "Only verify from current panel data. Do not propose another action."
            : "Continue the original request from the current screen. Never repeat a previous form action.";
          messages.push({
            role: "user",
            content:
              instruction +
              "\nOriginal request: " +
              journey.goal +
              "\nBrowser steps: " +
              journey.trace.join(" → "),
          });
        }
        const r = await postJson<{
          text: string;
          find?: string;
          theme?: string;
          dashboard?: DashboardCommand;
          subscriptionText?: string;
          inventory?: Evidence[];
          plan?: Plan;
          page?: string;
          nodeEnrollment?: NodeEnrollmentDraft;
          question?: AssistantQuestion;
          inspect?: boolean;
          control?: number;
          subscriptionClientId?: number;
          value?: string;
        }>(
          url("chat"),
          {
            messages,
            screen: {
              ...snapshot.screen,
              questionId: answering?.id || undefined,
              receipt: journey.receipt,
              verifiedControl: checkedFields.at(-1),
              verifiedControls: checkedFields.filter((id) => id !== undefined),
            },
            lang: i18n.language,
            previous: live.current.previous,
          },
          true,
          (chatRequest.current = new AbortController()).signal,
        );
        if (token !== revision.current) return;
        if (!r.success) throw new Error(r.msg);
        if (assistantPage(window.location.pathname) !== snapshot.page)
          throw new Error(t("assistant.controlStale"));
        const data = r.obj;
        if (data.dashboard || data.subscriptionText) {
          let preview: DashboardPreview | undefined;
          const detail: DashboardRequest | undefined = data.dashboard ? {
            command: data.dashboard,
            accept: (value) => {
              preview = value;
            },
          } : undefined;
          const subscription: SubscriptionTextRequest | undefined = data.subscriptionText ? {
            value: data.subscriptionText,
            accept: (apply) => { preview = { text: data.text, apply }; },
          } : undefined;
          // A fast local model can answer before the dashboard has loaded the user's layout.
          const deadline = Date.now() + 8000;
          while (!preview) {
            if (token !== revision.current) return;
            if (assistantPage(window.location.pathname) !== snapshot.page) break;
            if (subscription) window.dispatchEvent(new CustomEvent(subscriptionTextEvent, { detail: subscription }));
            else window.dispatchEvent(new CustomEvent(dashboardRequestEvent, { detail }));
            if (preview || Date.now() >= deadline) break;
            await new Promise(resolve => setTimeout(resolve, 200));
          }
          if (!preview) throw new Error(t("assistant.controlStale"));
          const { text, apply } = preview;
          update((s) => ({
            ...s,
            lines: [...s.lines, { role: "assistant", content: text }],
          }));
          if (apply) setDashboardPreview({ ...preview, verifiedKey: subscription ? "assistant.subscriptionLayoutSaved" : undefined });
          return;
        }
        if (data.find) {
          const step = "find " + data.find;
          if (journey.trace.includes(step))
            throw new Error(t("assistant.limit"));
          update((s) => ({
            ...s,
            resume: {
              ...journey,
              page: snapshot.page,
              query: data.find,
              trace: [...journey.trace, step],
              auto: true,
            },
            lines: [
              ...s.lines,
              { role: "assistant" as const, content: data.text },
            ].slice(-18),
          }));
          return;
        }
        if (data.theme) {
          const request = assistantThemeRequest(data.theme);
          if (!request) throw new Error(t("assistant.controlStale"));
          const before = await savedAssistantTheme();
          if (token !== revision.current) return;
          if (!before) throw new Error(t("assistant.themeReadError"));
          const label = (id: PanelThemeId) =>
            t("pages.settings.panelThemePreset." + id);
          const parts = [t("assistant.themeCurrent", { theme: label(before) })];
          let theme: ThemeProposal | undefined;
          if (request.kind === "list") {
            parts.push(
              t("assistant.themeChoices", {
                themes: PANEL_THEME_IDS.map(label).join(", "),
              }),
            );
          } else if (
            !journey.verify &&
            (request.kind === "choose" ||
              (request.kind === "set" && request.target !== before))
          ) {
            parts.push(t("assistant.themeScope"));
            theme = {
              before,
              target: request.kind === "set" ? request.target : undefined,
            };
          }
          update((s) => ({
            ...s,
            theme,
            lines: [
              ...s.lines,
              { role: "assistant" as const, content: parts.join("\n") },
            ].slice(-18),
          }));
          if (
            theme &&
            live.current.follow &&
            catalogue.includes("settings/general") &&
            snapshot.page !== "settings/general"
          ) {
            followAssistantPage("panel/settings/general");
          }
          return;
        }
        const verifyOnly =
          !!journey.verify && !!(data.control || data.plan || data.inspect);
        const entry = data.control
          ? snapshot.entries[data.control - 1]
          : undefined;
        // The model can send a later field's value alongside the button that
        // opens its editor. A native navigation button takes no argument.
        const value =
          entry?.kind === "button" && entry.auto && !entry.terminal
            ? ""
            : (data.value ?? "");
        // A saved routing template and activating it on a live core are separate actions.
        const saveRoutingOnly = data.plan?.steps.length && data.plan.steps.every(step =>
          step.tool === "add_routing_rule" && !step.apply) &&
          /сохрани(?:ть|те)?(?:\s|$)|\bsave\b/i.test(journey.goal) &&
          /не\s+(?:примен|перезапуск|перезапуст)|без\s+(?:примен|перезапуск)|(?:no|without|don't|do not)\s+(?:apply|applying|restart|deploy)/i.test(journey.goal) &&
          !/без\s+(?:сохранения|отправки)|не\s+(?:сохраняй|отправляй)|without (?:saving|submitting)|(?:do not|don['’]t) (?:save|submit)/i.test(journey.goal);
        if (
          (entry?.terminal || data.plan) && !saveRoutingOnly &&
          /без (?:сохранения|отправки|применения)|не (?:сохраняй|отправляй|применяй)|do not (?:save|submit|apply)|don['’]t (?:save|submit|apply)|without (?:saving|submitting|applying)/i.test(
            journey.goal,
          )
        ) {
          update((s) => ({
            ...s,
            resume: undefined,
            lines: [
              ...s.lines,
              { role: "assistant" as const, content: t("assistant.draftLeft") },
            ].slice(-18),
          }));
          return;
        }
        const canApply =
          !!entry &&
          (entry.kind === "button"
            ? !value
            : entry.kind === "select" || entry.kind === "toggle"
              ? entry.choices.includes(value)
              : entry.kind === "field" &&
                (assistantFieldValue(value, journey.goal) ||
                  assistantReviewableFieldValue(entry, value, journey.goal)));
        const actionKey =
          entry &&
          JSON.stringify([
            snapshot.page,
            snapshot.screen.dialog,
            entry.context,
            entry.label,
            value,
          ]);
        const repeated =
          !!actionKey && !!journey.performed?.includes(actionKey);
        const proposed = !!data.control && canApply && !repeated && !verifyOnly;
        const message =
          verifyOnly || repeated
            ? t("assistant.checkForm")
            : data.control && !proposed
              ? [data.text, t("assistant.controlManual")]
                  .filter(Boolean)
                  .join("\n")
              : data.text || data.question?.label || t("assistant.observed");
        const next = data.page && (resourcePages[data.page] ?? data.page);
        const dest = next && catalogue.includes(next) && assistantPath(next);
        let resume: Journey | undefined;
        if (
          data.inspect &&
          next &&
          dest &&
          !verifyOnly &&
          next !== snapshot.page
        ) {
          if (journey.trace.includes("open " + next))
            throw new Error(t("assistant.limit"));
          resume = {
            ...journey,
            page: next,
            trace: [...journey.trace, "open " + next],
            auto: live.current.follow,
          };
        }
        update((s) => ({
          ...s,
          plan: verifyOnly ? undefined : data.plan,
          previous: data.plan?.id ?? s.previous,
          resume,
          lines: [
            ...s.lines,
            {
              role: "assistant" as const,
              content: message,
              inventory: data.inventory,
              subscriptionClientId: data.subscriptionClientId,
              question: !verifyOnly ? assistantQuestion(data) : undefined,
              nodeEnrollment: !verifyOnly && next === "nodes" ? data.nodeEnrollment : undefined,
              page: dest && (!live.current.follow || data.nodeEnrollment) && !resume ? next : undefined,
            },
          ].slice(-18),
        }));
        if (entry && !repeated && !verifyOnly)
          setProposal({
            snapshot,
            index: data.control!,
            value,
            journey,
            activity,
            manual: !proposed,
          });
        if (dest && next === "nodes" && data.nodeEnrollment && live.current.follow && !verifyOnly) {
          openNodeEnrollment(userId, data.nodeEnrollment);
        } else if (
          dest &&
          live.current.follow &&
          next !== snapshot.page &&
          !verifyOnly
        )
          followAssistantPage(dest);
      } catch (e) {
        if (token === revision.current) {
          if (answering) {
            // Keep the original question and the typed answer together for a retry.
            update((s) => ({
              ...s,
              lines: s.lines.slice(0, -1),
              answerDraft: journey.goal,
            }));
          }
          setError(e instanceof Error ? e.message : t("assistant.unavailable"));
        }
      } finally {
        chatRequest.current = null;
        sending.current = false;
        setBusy(false);
      }
    },
    [catalogue, labels, t, i18n.language, update, userId],
  );

  useEffect(() => {
    const resume = session.resume;
    if (!enabled || !resume?.auto || !session.open || busy) return;
    if (
      resume.page !== assistantPage(window.location.pathname) ||
      !catalogue.includes(resume.page)
    )
      return;
    // Allow the native form to mount after navigation before observing its controls.
    const timer = window.setTimeout(() => {
      void ask(resume, false);
    }, 300);
    return () => window.clearTimeout(timer);
  }, [enabled, session.resume, session.open, busy, catalogue, pathname, ask]);

  function send() {
    const goal = composeValue.trim();
    if (!goal || sending.current || live.current.running) return;
    setInput("");
    void ask(
      {
        goal,
        page: assistantPage(window.location.pathname),
        expires: Date.now() + journeyTTL,
        trace: [],
        auto: false,
        agent: !!live.current.agent,
      },
      true,
    );
  }

  async function changeTheme(target: PanelThemeId) {
    const theme = live.current.theme;
    if (
      !theme ||
      sending.current ||
      live.current.running ||
      (theme.target && theme.target !== target)
    )
      return;
    sending.current = true;
    setBusy(true);
    setError("");
    try {
      const result = await applyAssistantTheme(theme.before, target);
      if (result !== "saved") {
        update((s) => ({ ...s, theme: undefined }));
        throw new Error(
          t(
            result === "stale"
              ? "assistant.controlStale"
              : result === "unavailable"
                ? "assistant.themeReadError"
                : "assistant.themeWriteError",
          ),
        );
      }
      const text = t("assistant.themeSaved", {
        theme: t("pages.settings.panelThemePreset." + target),
      });
      update((s) => ({
        ...s,
        theme: undefined,
        lines: [
          ...s.lines,
          { role: "assistant" as const, content: text },
        ].slice(-18),
      }));
    } catch (e) {
      setError(e instanceof Error ? e.message : t("assistant.themeWriteError"));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  async function runControl(reviewed = false) {
    if (!proposal || busy || !enabled) return;
    const { snapshot, index, value, journey } = proposal;
    const current = captureAssistantScreen(catalogue, labels, snapshot.query);
    setProposal(null);
    if (
      proposal.activity !== nativeActivity.current ||
      journey.expires <= Date.now() ||
      !sameAssistantControl(snapshot, current, index)
    ) {
      setError(t("assistant.controlStale"));
      return;
    }
    const entry = snapshot.entries[index - 1];
    if (proposal.manual) {
      entry.element.scrollIntoView({ block: "center", behavior: "instant" });
      entry.element.focus({ preventScroll: true });
      entry.element.animate(
        [
          { outline: "3px solid var(--accent)" },
          { outline: "3px solid transparent" },
        ],
        2300,
      );
      close();
      return;
    }
    const generation = revision.current;
    const targetPage =
      entry.type === "link" && entry.element instanceof HTMLAnchorElement
        ? assistantPage(entry.element.pathname)
        : "";
    const waitForNotice = entry.terminal && entry.kind === "button";
    const receiptController = new AbortController();
    const notice = waitForNotice
      ? new Promise<"success" | "error" | undefined>((resolve) => {
          const timeout = window.setTimeout(() => resolve(undefined), 6000);
          receiptController.signal.addEventListener(
            "abort",
            () => {
              window.clearTimeout(timeout);
              resolve(undefined);
            },
            { once: true },
          );
          window.addEventListener(
            "sharx:ui-notice",
            (event) => {
              const type = (event as CustomEvent<{ type: string }>).detail
                ?.type;
              if (type === "success" || type === "error") resolve(type);
            },
            { signal: receiptController.signal },
          );
        })
      : undefined;
    setBusy(true);
    sending.current = true;
    let receipt: "success" | "error" | undefined;
    try {
      if (!applyAssistantControl(entry, value, journey.goal, reviewed)) {
        setError(t("assistant.controlManual"));
        return;
      }
      if (entry.kind !== "button") {
        await new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        );
        if (
          !verifyAssistantControl(
            entry,
            value,
            captureAssistantScreen(catalogue, labels, snapshot.query),
          )
        ) {
          setError(t("assistant.fieldNotVerified"));
          return;
        }
        editedFields.current.delete(entry.element);
        editedFields.current.set(entry.element, {
          page: snapshot.page,
          root: snapshot.root,
          entry,
          value,
        });
      }
      receipt = await notice;
      if (
        generation !== revision.current ||
        proposal.activity !== nativeActivity.current
      )
        return;
      if (receipt === "error") {
        setError(t("assistant.formFailed"));
        return;
      }
    } finally {
      receiptController.abort();
      sending.current = false;
      setBusy(false);
    }
    const targetLabel = [entry.context, entry.label]
      .filter(Boolean)
      .join(" / ");
    const trace = [...journey.trace, targetLabel];
    update((s) => ({
      ...s,
      lines: [
        ...s.lines,
        {
          role: "assistant" as const,
          content:
            t(
              receipt === "success"
                ? "assistant.formConfirmed"
                : entry.kind === "button"
                  ? "assistant.controlDone"
                  : "assistant.fieldVerified",
            ) +
            " · " +
            targetLabel,
        },
      ].slice(-18),
      resume: {
        ...journey,
        page: catalogue.includes(targetPage) ? targetPage : current.page,
        trace,
        performed: [
          ...(journey.performed ?? []),
          JSON.stringify([
            snapshot.page,
            snapshot.screen.dialog,
            entry.context,
            entry.label,
            value,
          ]),
        ],
        auto: true,
        query: undefined,
        receipt,
        verify: entry.terminal && (!journey.agent || receipt !== "success"),
      },
    }));
  }
  const executeCurrent = useRef(runControl);
  useEffect(() => {
    executeCurrent.current = runControl;
  });
  useEffect(() => {
    if (
      !enabled ||
      !session.open ||
      !session.agent ||
      !proposal?.journey.agent ||
      proposal.manual ||
      busy
    )
      return;
    const entry = proposal.snapshot.entries[proposal.index - 1];
    if (!entry?.auto) return;
    if (
      entry.kind === "field" &&
      !assistantFieldValue(proposal.value, proposal.journey.goal)
    )
      return;
    const timer = window.setTimeout(() => void executeCurrent.current(), 650);
    return () => window.clearTimeout(timer);
  }, [enabled, session.open, session.agent, proposal, busy]);

  function stopTask() {
    setDashboardPreview(undefined);
    revision.current++;
    chatRequest.current?.abort();
    setProposal(null);
    update((s) => ({
      ...s,
      resume: undefined,
      running: stepInFlight.current && s.running,
      pauseAfter: stepInFlight.current,
    }));
  }
  if (!enabled) return null;
  const completed = Boolean(
    plan && index === plan.steps.length && !plan.results.some((x) => x.error),
  );
  function close() {
    stopTask();
    update((s) => ({
      ...s,
      open: false,
      resume: undefined,
      running: stepInFlight.current && s.running,
      pauseAfter: stepInFlight.current,
    }));
    requestAnimationFrame(() => launcher.current?.focus());
  }
  return (
    <div
      data-assistant-dock
      className="fixed bottom-20 right-3 z-[110] sm:bottom-5 sm:right-5"
    >
      {session.open ? (
        <section
          role="dialog"
          aria-label={t("assistant.title")}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.stopPropagation();
              close();
            }
          }}
          className="flex max-h-[min(74dvh,640px)] w-[min(380px,calc(100vw-1.5rem))] flex-col overflow-hidden rounded-2xl border border-[var(--border)] bg-[var(--bg-elevated)] text-[var(--fg)] shadow-2xl"
        >
          <header className="flex items-center justify-between border-b border-[var(--border)] px-4 py-1">
            <h2 className="flex items-center gap-2 font-semibold">
              <Bot size={19} />
              {t("assistant.title")}
            </h2>
            <button
              className="grid size-11 place-items-center"
              aria-label={t("assistant.collapse")}
              onClick={close}
            >
              <ChevronDown size={18} />
            </button>
          </header>
          <div
            className={question ? "min-h-0 overflow-y-auto p-4 text-sm" : "min-h-28 overflow-y-auto p-4 text-sm"}
            aria-live="polite"
          >
            {!session.lines.length && (
              <p className="opacity-75">{t("assistant.intro")}</p>
            )}
            {session.lines.map((l, i) => {
              const movedQuestion = i === session.lines.length - 1 && question && l.content.endsWith(question.label);
              const content = movedQuestion ? l.content.slice(0, -question.label.length).trimEnd() : l.content;
              if (!content && !l.page && !l.inventory && !l.subscriptionClientId) return null;
              return (
              <div
                key={i}
                className={
                  l.role === "user"
                    ? "mb-3 ml-8 rounded-xl bg-[var(--accent-ambient)] p-3"
                    : "mb-4 whitespace-pre-wrap break-words"
                }
              >
                <span className="sr-only">{l.role}</span>
                {content}
                {l.page &&
                  catalogue.includes(l.page) &&
                  assistantPath(l.page) && (
                    <a
                      className="mt-1 block text-[var(--accent)] underline"
                      href={linkP(assistantPath(l.page)!)}
                      onClick={(event) => {
                        if (l.page !== "nodes" || !l.nodeEnrollment || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
                        event.preventDefault();
                        openNodeEnrollment(userId, l.nodeEnrollment);
                      }}
                    >
                      {l.nodeEnrollment ? t("pages.nodes.addNode") : l.page}
                    </a>
                  )}
                {Array.isArray(l.inventory) && (
                  <EvidenceCards data={l.inventory} />
                )}
                {l.subscriptionClientId ? (
                  <AssistantSubscription clientId={l.subscriptionClientId} />
                ) : null}
              </div>
              );
            })}
            {dashboardPreview?.apply && (
              <button
                type="button"
                className="min-h-11 w-full rounded-lg bg-[var(--accent)] px-3 font-medium text-white"
                disabled={busy}
                onClick={async () => {
                  const apply = dashboardPreview.apply!;
                  const token = revision.current;
                  setDashboardPreview(undefined);
                  setBusy(true);
                  try {
                    const status = await getJson<Status>(url("status"));
                    if (token !== revision.current) return;
                    if (!status.success || !status.obj.enabled) throw new Error(t("assistant.unavailable"));
                    await apply();
                    if (token !== revision.current) return;
                    update((s) => ({
                      ...s,
                      lines: [
                        ...s.lines,
                        {
                          role: "assistant",
                          content: t(dashboardPreview.verifiedKey ?? "assistant.dashboard.verified"),
                        },
                      ],
                    }));
                  } catch (e) {
                    setError(
                      e instanceof Error
                        ? e.message
                        : t("assistant.unavailable"),
                    );
                  } finally {
                    setBusy(false);
                  }
                }}
              >
                {t("apply")}
              </button>
            )}
            {session.theme &&
              (session.theme.target ? (
                <button
                  type="button"
                  className="min-h-11 w-full rounded-lg bg-[var(--accent)] px-3 font-medium text-white"
                  disabled={busy}
                  onClick={() => void changeTheme(session.theme!.target!)}
                >
                  {t("assistant.themeApply", {
                    theme: t(
                      "pages.settings.panelThemePreset." + session.theme.target,
                    ),
                  })}
                </button>
              ) : (
                <ThemeGallery
                  compact
                  disabled={busy}
                  value={session.theme.before}
                  onChange={(id) => void changeTheme(id)}
                />
              ))}
            {plan && (
              <ol className="space-y-2 border-t border-[var(--border)] pt-3">
                {plan.steps.map((s, i) => {
                  const r = plan.results[i];
                  return (
                    <li key={i} className="flex items-start gap-2">
                      {r?.error ? (
                        <CircleAlert size={16} />
                      ) : r ? (
                        <Check size={16} />
                      ) : session.running && i === index ? (
                        <LoaderCircle
                          className="animate-spin motion-reduce:animate-none"
                          size={16}
                        />
                      ) : (
                        <span>{i + 1}.</span>
                      )}
                      <div className="min-w-0">
                        <b>{t("assistant.tools." + s.tool)}</b>
                        <div className="break-words text-xs">
                          {s.tool === "add_routing_rule"
                            ? routingPreview(s, t).map((line) => (
                                <div key={line}>{line}</div>
                              ))
                            : Object.entries(s)
                                .filter(([k]) => k !== "tool")
                                .map(
                                  ([k, v]) =>
                                    t("assistant.fields." + k, {
                                      defaultValue: k,
                                    }) +
                                    " " +
                                    (k === "purpose" && s.tool === "measure_tunnel"
                                      ? t("assistant.measurement." + String(v))
                                      : (v === 0 && k !== "intervalMs") ||
                                    (Array.isArray(v) && v.includes(0))
                                      ? t("assistant.previousStep")
                                      : Array.isArray(v)
                                        ? v.map((x) => "#" + x).join(", ")
                                        : String(v)),
                                )
                                .join(" · ")}
                        </div>
                        {r && (
                          <p className="whitespace-pre-line break-words">
                            {r.id ? "#" + r.id + " · " : ""}
                            {s.tool === "add_routing_rule"
                              ? routingResult(r.detail, t)
                              : r.detail === "saved"
                                ? t("assistant.saved")
                                : r.detail === "applied"
                                  ? t("assistant.applied")
                                  : r.detail}
                          </p>
                        )}
                        {s.tool === "show_subscription" && r?.id && !r.error ? (
                          <AssistantSubscription key={r.id} clientId={r.id} />
                        ) : null}
                      </div>
                    </li>
                  );
                })}
              </ol>
            )}
            {completed && (
              <p className="mt-2 font-semibold">{t("assistant.complete")}</p>
            )}
            {busy && <p role="status">{t("assistant.thinking")}</p>}
            {error && (
              <p role="alert" className="mt-2 break-words">
                {error}
              </p>
            )}
            <div ref={bottom} />
          </div>
          {(!question || busy || session.running) && (
            <div className="border-t px-4 py-2">
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={session.follow}
                  disabled={session.running}
                  onChange={(e) =>
                    update((s) => ({ ...s, follow: e.target.checked }))
                  }
                />
                {t("assistant.follow")}
              </label>
              <label
                className="flex items-center gap-2 text-sm"
                title={t("assistant.agentHint")}
              >
                <input
                  type="checkbox"
                  checked={!!session.agent}
                  onChange={(e) => {
                    const checked = e.target.checked;
                    if (!checked) stopTask();
                    update((s) => ({ ...s, agent: checked }));
                  }}
                />
                {t("assistant.agentMode")}
              </label>
              {(busy || session.resume || proposal || dashboardPreview || session.running) && (
                <button
                  type="button"
                  className="min-h-10 text-sm underline"
                  onClick={stopTask}
                >
                  {t("assistant.stopTask")}
                </button>
              )}
              {proposal && (
                <button
                  type="button"
                  className="mt-2 min-h-11 w-full rounded-lg bg-[var(--accent)] px-3 font-medium text-white"
                  disabled={busy}
                  onClick={() => void runControl(true)}
                >
                  {t(
                    proposal.manual
                      ? "assistant.showField"
                      : "assistant.controlApply",
                  )}{" "}
                  ·{" "}
                  {[
                    proposal.snapshot.entries[proposal.index - 1].context,
                    proposal.snapshot.entries[proposal.index - 1].label,
                  ]
                    .filter(Boolean)
                    .join(" / ")}
                  {proposal.value && !proposal.manual
                    ? " → " + proposal.value
                    : ""}
                </button>
              )}
              {session.resume && !session.resume.auto && (
                <button
                  type="button"
                  className="mt-2 min-h-11 w-full rounded-lg border px-3"
                  disabled={busy}
                  onClick={() => {
                    const resume = live.current.resume;
                    if (!resume || !catalogue.includes(resume.page)) {
                      setError(t("assistant.controlStale"));
                      return;
                    }
                    const dest = assistantPath(resume.page);
                    if (
                      dest &&
                      resume.page !== assistantPage(window.location.pathname)
                    ) {
                      update((s) => ({
                        ...s,
                        resume: { ...resume, auto: true },
                      }));
                      followAssistantPage(dest);
                    } else {
                      void ask(resume, false);
                    }
                  }}
                >
                  {t("assistant.inspect")} · {session.resume.page}
                </button>
              )}
              {completed && plan?.results.at(-1)?.repairPlan && (
                <button type="button" disabled={busy}
                  className="mt-2 min-h-11 w-full rounded-lg bg-[var(--accent)] px-3 font-medium text-white"
                  onClick={() => update((s) => {
                    const proposal = s.plan?.results.at(-1);
                    if (!proposal?.repairPlan || s.running) return s;
                    return { ...s, lines: [...s.lines, {role: "assistant", content: proposal.detail}],
                      plan: proposal.repairPlan, running: true, pauseAfter: false };
                  })}>
                  {t("assistant.applyVerifiedRepair")}
                </button>
              )}
              {plan && !completed && !plan.results.some((x) => x.error) && (
                <button
                  type="button"
                  disabled={busy}
                  className="mt-2 min-h-11 w-full rounded-lg bg-[var(--accent)] px-3 font-medium text-white"
                  onClick={() => {
                    setError("");
                    update((s) =>
                      s.running && stepInFlight.current
                        ? { ...s, pauseAfter: true }
                        : { ...s, running: !s.running, pauseAfter: false },
                    );
                  }}
                >
                  {t(session.running ? "assistant.pause" : "assistant.execute")}
                </button>
              )}
            </div>
          )}
          <form
            className="shrink-0 border-t border-[var(--border)] p-2"
            onSubmit={(e) => {
              e.preventDefault();
              void send();
            }}
          >
            {question && (
              <label htmlFor="sharx-assistant-message" className="mb-2 block max-h-[min(20dvh,8rem)] overflow-y-auto whitespace-pre-wrap break-words px-1 text-sm font-medium" aria-live="polite">
                {question.label}
              </label>
            )}
            <div className="flex items-end gap-1">
            <textarea
              id="sharx-assistant-message"
              ref={inputRef}
              aria-label={question ? undefined : t("assistant.message")}
              placeholder={t(question ? "assistant.yourAnswer" : "assistant.message")}
              maxLength={2400}
              rows={question ? 1 : 2}
              className={question
                ? "min-h-11 min-w-0 flex-1 resize-none rounded-lg border border-[var(--border-strong)] bg-[var(--bg)] px-3 py-2 text-base outline-none placeholder:text-[var(--fg-muted)] focus:border-[var(--accent)] focus:ring-2 focus:ring-[var(--accent)]"
                : "min-w-0 flex-1 resize-none rounded-lg bg-transparent p-2 text-sm"}
              value={composeValue}
              onChange={(e) => {
                const value = e.target.value;
                if (question) update((s) => ({ ...s, answerDraft: value }));
                else setInput(value);
              }}
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  void send();
                }
              }}
            />
            <button
              type="submit"
              className={question
                ? "min-h-11 rounded-lg bg-[var(--accent)] px-3 text-sm font-medium text-white disabled:opacity-40"
                : "grid size-11 place-items-center disabled:opacity-40"}
              aria-label={t(question ? "assistant.reply" : "assistant.send")}
              disabled={!composeValue.trim() || busy || session.running}
            >
              {question ? t("assistant.reply") : <Send size={18} />}
            </button>
            {session.lines.length > 0 && (
              <button
                type="button"
                className="grid size-11 place-items-center"
                aria-label={t("assistant.clear")}
                disabled={busy || session.running}
                onClick={() => {
                  setError("");
                  setInput("");
                  revision.current++;
                  setProposal(null);
                  setDashboardPreview(undefined);
                  update((s) => ({
                    ...initial(),
                    open: true,
                    follow: s.follow,
                    agent: s.agent,
                  }));
                }}
              >
                <X size={15} />
              </button>
            )}
            </div>
          </form>
        </section>
      ) : (
        <button
          ref={launcher}
          type="button"
          onClick={() => {
            update((s) => ({ ...s, open: true }));
            requestAnimationFrame(() => inputRef.current?.focus());
          }}
          className="flex min-h-11 items-center gap-2 rounded-full border border-[var(--border)] bg-[var(--bg-elevated)] px-4 font-medium shadow-md"
          aria-label={t("assistant.title")}
        >
          <Bot size={19} />
          {t("assistant.title")}
        </button>
      )}
    </div>
  );
}
