"use client";

import { useCallback, useEffect, useRef, useState } from "react";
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
import { followAssistantPage } from "@/lib/assistantNavigation";
import { getJson, postJson } from "@/lib/api";
import { panel, stripBasePath, getBasePath } from "@/lib/paths";

type Status = { enabled: boolean; configured: boolean; model: string };
type Step = {
  tool: string;
  name?: string;
  protocol?: string;
  port?: number;
  [field: string]: unknown;
};
type Result = { tool: string; id?: number; detail: string; error?: boolean };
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
  role: "user" | "assistant";
  content: string;
  inventory?: Evidence[];
};
type Session = {
  open: boolean;
  follow: boolean;
  running: boolean;
  pauseAfter?: boolean;
  lines: Line[];
  plan?: Plan;
  previous?: string;
};
const initial = (): Session => ({
  open: false,
  follow: true,
  running: false,
  lines: [],
});
const url = (s: string) => panel("api/assistant/" + s);
const pages: Record<string, string> = {
  create_inbound: "inbounds",
  create_client: "clients",
  create_host: "hosts",
  create_bundle: "bundles",
  assign_bundle: "clients",
  create_pool: "nodes/balancers",
  apply_balancer: "nodes/balancers",
  check_balancer: "nodes/balancers",
  check_node: "nodes",
  verify_proxy: "inbounds",
};

const resourcePages: Record<string, string> = {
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

export function AssistantDock({ userId }: { userId: number }) {
  const { t, i18n } = useTranslation();
  const key = "sharx-assistant:" + getBasePath() + ":" + userId;
  const [enabled, setEnabled] = useState(false);
  const [session, setSession] = useState<Session>(initial);
  const live = useRef(session);
  const [input, setInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const bottom = useRef<HTMLDivElement>(null);
  const stepInFlight = useRef(false);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const launcher = useRef<HTMLButtonElement>(null);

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
    let revision = 0;
    const load = async () => {
      try {
        const id = ++revision;
        const r = await getJson<Status>(url("status"));
        if (!mounted || id !== revision) return;
        const on = r.success && r.obj.enabled;
        setEnabled(on);
        if (!on) {
          restored = false;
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

  const plan = session.plan;
  const index = plan?.results.length ?? 0;
  useEffect(() => {
    if (!enabled || !plan || !session.running || index >= plan.steps.length)
      return;
    const step = plan.steps[index];
    const dest = "panel/" + pages[step.tool];
    if (
      session.follow &&
      stripBasePath(window.location.pathname) !== "/" + dest
    ) {
      followAssistantPage(dest);
      return;
    }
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
  }, [enabled, plan, index, session.running, session.follow, t, update]);

  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "nearest" });
  }, [session.lines, session.plan?.results.length, session.open]);
  const send = async () => {
    const message = input.trim();
    if (!message || busy || live.current.running) return;
    const lines: Line[] = [
      ...live.current.lines,
      { role: "user", content: message },
    ];
    update((s) => ({ ...s, lines: lines.slice(-18) }));
    setInput("");
    setBusy(true);
    setError("");
    try {
      const messages = lines
        .filter((x) => x.content)
        .slice(-8)
        .map(({ role, content }) => ({ role, content }));
      const r = await postJson<{
        text: string;
        inventory?: Evidence[];
        plan?: Plan;
        page?: string;
      }>(
        url("chat"),
        {
          messages,
          lang: i18n.language,
          previous: live.current.plan?.id || live.current.previous,
        },
        true,
      );
      if (!r.success) throw new Error(r.msg);
      const data = r.obj;
      update((s) => ({
        ...s,
        plan: data.plan,
        previous: data.plan?.id || s.plan?.id || s.previous,
        lines: [
          ...s.lines,
          {
            role: "assistant" as const,
            content: data.text || t("assistant.observed"),
            inventory: data.inventory,
          },
        ].slice(-18),
      }));
      const page = data.page && resourcePages[data.page];
      if (
        page &&
        live.current.follow &&
        stripBasePath(window.location.pathname) !== "/panel/" + page
      )
        followAssistantPage("panel/" + page);
    } catch (e) {
      setError(e instanceof Error ? e.message : t("assistant.unavailable"));
    } finally {
      setBusy(false);
    }
  };
  if (!enabled) return null;
  const completed = Boolean(
    plan && index === plan.steps.length && !plan.results.some((x) => x.error),
  );
  function close() {
    update((s) => ({
      ...s,
      open: false,
      running: stepInFlight.current && s.running,
      pauseAfter: stepInFlight.current,
    }));
    requestAnimationFrame(() => launcher.current?.focus());
  }
  return (
    <div className="fixed bottom-20 right-3 z-50 sm:bottom-5 sm:right-5">
      {session.open ? (
        <section
          role="dialog"
          aria-label={t("assistant.title")}
          onKeyDown={(e) => {
            if (e.key === "Escape") close();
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
            className="min-h-28 overflow-y-auto p-4 text-sm"
            aria-live="polite"
          >
            {!session.lines.length && (
              <p className="opacity-75">{t("assistant.intro")}</p>
            )}
            {session.lines.map((l, i) => (
              <div
                key={i}
                className={
                  l.role === "user"
                    ? "mb-3 ml-8 rounded-xl bg-[var(--accent-ambient)] p-3"
                    : "mb-4 whitespace-pre-wrap break-words"
                }
              >
                <span className="sr-only">{l.role}</span>
                {l.content}
                {Array.isArray(l.inventory) && (
                  <EvidenceCards data={l.inventory} />
                )}
              </div>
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
                          {Object.entries(s)
                            .filter(([k]) => k !== "tool")
                            .map(
                              ([k, v]) =>
                                t("assistant.fields." + k, {
                                  defaultValue: k,
                                }) +
                                " " +
                                (v === 0 || (Array.isArray(v) && v.includes(0))
                                  ? t("assistant.previousStep")
                                  : Array.isArray(v)
                                    ? v.map((x) => "#" + x).join(", ")
                                    : String(v)),
                            )
                            .join(" · ")}
                        </div>
                        {r && (
                          <p className="break-words">
                            {r.id ? "#" + r.id + " · " : ""}
                            {r.detail === "saved"
                              ? t("assistant.saved")
                              : r.detail === "applied"
                                ? t("assistant.applied")
                                : r.detail}
                          </p>
                        )}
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
          {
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
          }
          <form
            className="flex items-end gap-1 border-t border-[var(--border)] p-2"
            onSubmit={(e) => {
              e.preventDefault();
              void send();
            }}
          >
            <textarea
              ref={inputRef}
              aria-label={t("assistant.message")}
              placeholder={t("assistant.message")}
              maxLength={700}
              rows={2}
              className="min-w-0 flex-1 resize-none rounded-lg bg-transparent p-2 text-sm"
              value={input}
              onChange={(e) => setInput(e.target.value)}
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
              className="grid size-11 place-items-center disabled:opacity-40"
              aria-label={t("assistant.send")}
              disabled={!input.trim() || busy || session.running}
            >
              <Send size={18} />
            </button>
            {session.lines.length > 0 && (
              <button
                type="button"
                className="grid size-11 place-items-center"
                aria-label={t("assistant.clear")}
                disabled={busy || session.running}
                onClick={() => {
                  setError("");
                  update((s) => ({
                    ...initial(),
                    open: true,
                    follow: s.follow,
                  }));
                }}
              >
                <X size={15} />
              </button>
            )}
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
