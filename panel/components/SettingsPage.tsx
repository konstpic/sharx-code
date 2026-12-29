"use client";

import { AssistantSettings } from "@/components/panel/AssistantSettings";
import {
  BarChart3,
  Bell,
  Download,
  Globe,
  Gauge,
  MonitorSmartphone,
  KeyRound,
  Link2,
  Palette,
  PanelTop,
  Power,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  Settings as SettingsGearIcon,
  Shield,
  SlidersHorizontal,
  Tags,
  Fingerprint,
  Network,
  ScrollText,
  Type,
  UserCog,
  Webhook,
  type LucideIcon,
} from "lucide-react";
import type { ReactNode } from "react";
import Link from "next/link";
import { useCan, useRbac } from "@/lib/rbac";
import { LinkedAccounts } from "@/components/access/LinkedAccounts";
import { SecurityMethods } from "@/components/access/SecurityMethods";
import { RecoveryCodesModal } from "@/components/access/RecoveryCodesModal";
import { useParams } from "next/navigation";
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import type { AllSetting } from "@/lib/allSetting";
import { normalizeAllSetting } from "@/lib/allSetting";
import {
  acceptServerChanges,
  acknowledgeSettingsSubmission,
  editSettingsDraft,
  mergeSettingsDraft,
  resetSettingsDraft,
  settingsUpdateQuery,
  startSettingsSubmission,
  type SettingsDraft,
} from "@/lib/settingsDraft";
import { getJson, postJson } from "@/lib/api";
import { copyTextToClipboard } from "@/lib/copyToClipboard";
import { getPanelTimeZoneOptions } from "@/lib/panelTimeZones";
import { changeLanguage, panelSelectLangValue, supported } from "@/lib/i18n";
import { linkP, panel, p } from "@/lib/paths";
import {
  applyPanelTheme,
  PANEL_THEME_DEFAULT,
  readAppliedPanelTheme,
  restorePanelTheme,
  type PanelThemeId,
} from "@/lib/panelTheme";
import { parseSettingsTab, type SettingsTabId } from "@/lib/settingsTabs";
import { getUiPref, setUiPref } from "@/lib/uiPrefs";
import { PageScaffold, PageHeader, Surface } from "@/components/panel";
import { RemarkModelConstructor } from "@/components/settings/RemarkModelConstructor";
import { SubscriptionBuilder } from "@/components/settings/subscription/SubscriptionBuilder";
import { TgRunTimeField } from "@/components/settings/TgRunTimeField";
import { MenuStyleGallery } from "@/components/settings/MenuStyleGallery";
import { ThemeGallery } from "@/components/settings/ThemeGallery";
import {
  AlertBanner,
  Button,
  ConfirmDialog,
  HelpTooltip,
  IconButton,
  IconTile,
  Input,
  Modal,
  SelectNative,
  Spinner,
  Switch,
  useToast,
  type IconTileTone,
} from "@/components/ui";
import type { HelpKey } from "@/components/ui/help-tooltip";

type LoginSessionRow = {
  id: string;
  ip: string;
  userAgent: string;
  device: string;
  location: string;
  createdAt: number;
  lastSeenAt: number;
  expiresAt: number;
  current: boolean;
};

type ApiTokenRow = {
  id: number;
  name: string;
  createdAt: number;
  lastUsedAt?: number | null;
};


function SettingsSection({
  title,
  hint,
  children,
  icon,
  iconTone = "accent",
  full,
  requires,
}: {
  title: string;
  hint?: string;
  children: ReactNode;
  icon?: LucideIcon;
  iconTone?: IconTileTone;
  full?: boolean;
  /** permission needed to see this section at all (it is hidden otherwise) */
  requires?: string;
}) {
  const allowed = useCan(requires);
  if (!allowed) return null;
  return (
    <Surface
      padding="none"
      className={`h-full overflow-hidden ${full ? "lg:col-span-2" : ""}`}
    >
      <div className="border-b border-[var(--border)] px-4 py-3">
        <div className="flex items-start gap-3">
          {icon ? <IconTile icon={icon} tone={iconTone} size="sm" className="mt-0.5" /> : null}
          <div className="min-w-0 flex-1">
            <h2 className="text-base font-semibold text-[var(--fg)]">{title}</h2>
            {hint ? <p className="mt-1 text-xs leading-relaxed text-[var(--fg-muted)]">{hint}</p> : null}
          </div>
        </div>
      </div>
      <div className="divide-y divide-[var(--border)]">{children}</div>
    </Surface>
  );
}

function SettingsGrid({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-1 gap-4 lg:grid-cols-2 lg:gap-5">{children}</div>;
}

function SectionAlert({ children }: { children: ReactNode }) {
  return <div className="px-4 py-3">{children}</div>;
}

function Row({
  label,
  hint,
  helpKey,
  children,
}: {
  label: string;
  hint?: string;
  helpKey?: HelpKey;
  children: ReactNode;
}) {
  return (
    <div data-assistant-label={label} className="grid gap-2 px-4 py-3 sm:grid-cols-[minmax(160px,280px)_1fr] sm:items-start">
      <div className="min-w-0">
        <div className="flex items-center gap-1 text-sm font-medium text-[var(--fg-muted)]">
          {label}
          {helpKey ? <HelpTooltip helpKey={helpKey} /> : null}
        </div>
        {hint ? <div className="mt-0.5 text-xs text-[var(--fg-subtle)]">{hint}</div> : null}
      </div>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

type SettingsTabConfig = {
  id: SettingsTabId;
  label: string;
  icon: LucideIcon;
};

/** Maps BCP-47 locale codes (used by the bot) to panel short codes for label lookup. */
const BCP47_TO_PANEL_CODE: Record<string, (typeof supported)[number]["code"]> = {
  "en-US": "en",
  "ru-RU": "ru",
  "fa-IR": "fa",
  "zh-CN": "zh",
  "zh-TW": "tw",
  "ar-EG": "ar",
  "es-ES": "es",
  "ja-JP": "ja",
  "id-ID": "id",
  "tr-TR": "tr",
  "pt-BR": "pt",
  "uk-UA": "uk",
  "vi-VN": "vi",
};

const PANEL_CODE_LABEL = Object.fromEntries(supported.map((s) => [s.code, s.label]));

const TG_BOT_LANGUAGE_OPTIONS = Object.entries(BCP47_TO_PANEL_CODE).map(([bcp47, code]) => ({
  value: bcp47,
  label: PANEL_CODE_LABEL[code] ?? bcp47,
}));

/** What each settings tab needs to be opened. The account tab (own password, sessions, API tokens) needs no permission. */
const TAB_VIEW_PERM: Record<string, string> = {
  general: "settings:read",
  telegram: "settings:read",
  subscription: "settings:read",
  grafana: "settings:read",
};
/** What each tab needs to be edited. Telegram and Grafana carry security settings: a separate permission. */
const TAB_EDIT_PERM: Record<string, string> = {
  general: "settings:update",
  subscription: "settings:update",
  telegram: "settings:security",
  grafana: "settings:security",
};

const DURATION_UNITS = [
  { id: "s", sec: 1, fallback: "seconds" },
  { id: "m", sec: 60, fallback: "minutes" },
  { id: "h", sec: 3600, fallback: "hours" },
] as const;

/** A duration kept in seconds, edited as a number with a seconds / minutes / hours unit. */
function DurationInput({ seconds, min, max, onChange }: { seconds: number; min: number; max: number; onChange: (sec: number) => void }) {
  const { t } = useTranslation();
  const [unit, setUnit] = useState<number>(() => [...DURATION_UNITS].reverse().find((u) => seconds >= u.sec && seconds % u.sec === 0)?.sec ?? 1);
  const shown = Math.round((seconds / unit) * 100) / 100;
  return (
    <div className="flex items-center gap-2">
      <Input
        type="number"
        min={1}
        className="max-w-[120px]"
        value={shown}
        onChange={(e) => {
          const v = parseFloat(e.target.value);
          onChange(Number.isFinite(v) ? Math.min(max, Math.max(min, Math.round(v * unit))) : min);
        }}
      />
      <SelectNative value={String(unit)} onChange={(e) => setUnit(Number(e.target.value))}>
        {DURATION_UNITS.map((u) => (
          <option key={u.id} value={u.sec}>
            {t(`pages.settings.security.unit.${u.id}`, { defaultValue: u.fallback })}
          </option>
        ))}
      </SelectNative>
    </div>
  );
}

export function SettingsPage() {
  const { t, i18n } = useTranslation();
  const toast = useToast();
  const { can, me, reload: reloadMe } = useRbac();
  const params = useParams();
  const activeTab = parseSettingsTab(
    typeof params?.tab === "string" ? params.tab : undefined,
  );
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [draft, setDraft] = useState<SettingsDraft | null>(null);
  const form = draft?.form;
  const baseline = draft?.baseline;
  const hasConflicts = Boolean(draft?.conflicts.length);
  const request = useRef<AbortController | null>(null);
  const [restartOpen, setRestartOpen] = useState(false);
  const [restartLoading, setRestartLoading] = useState(false);
  const [multiConfirmOpen, setMultiConfirmOpen] = useState(false);
  const [twoFactorModalOpen, setTwoFactorModalOpen] = useState(false);
  const [twoFactorQrB64, setTwoFactorQrB64] = useState("");
  const [twoFactorSecret, setTwoFactorSecret] = useState("");
  const [twoFactorCodeInput, setTwoFactorCodeInput] = useState("");
  const [twoFactorBusy, setTwoFactorBusy] = useState(false);
  const [twoFactorSubmitting, setTwoFactorSubmitting] = useState(false);
  const [twoFactorDisableOpen, setTwoFactorDisableOpen] = useState(false);
  const [twoFactorDisableLoading, setTwoFactorDisableLoading] = useState(false);
  const [twoFactorDisableCode, setTwoFactorDisableCode] = useState("");
  const [recoveryCodes, setRecoveryCodes] = useState<string[] | null>(null);
  const [panelTheme, setPanelTheme] = useState<PanelThemeId>(PANEL_THEME_DEFAULT);
  const [themeSaving, setThemeSaving] = useState(false);
  useEffect(() => {
    const sync = () => setPanelTheme(readAppliedPanelTheme());
    sync();
    window.addEventListener("sharx-panel-theme", sync);
    const cancel = restorePanelTheme(getUiPref("panelTheme"));
    return () => {
      cancel();
      window.removeEventListener("sharx-panel-theme", sync);
    };
  }, []);

  const [account, setAccount] = useState({
    oldUsername: "",
    oldPassword: "",
    newUsername: "",
    newPassword: "",
  });
  const [loginSessions, setLoginSessions] = useState<LoginSessionRow[]>([]);
  const [loginSessionsLoading, setLoginSessionsLoading] = useState(false);
  const [sessionRevokeTarget, setSessionRevokeTarget] = useState<LoginSessionRow | "others" | null>(null);
  const [sessionRevoking, setSessionRevoking] = useState(false);
  const [apiTokens, setApiTokens] = useState<ApiTokenRow[]>([]);
  const [apiTokensLoading, setApiTokensLoading] = useState(false);
  const [newApiTokenName, setNewApiTokenName] = useState("");
  const [apiTokenCreating, setApiTokenCreating] = useState(false);
  const [apiTokenModalOpen, setApiTokenModalOpen] = useState(false);
  const [apiTokenModalValue, setApiTokenModalValue] = useState("");
  const [apiTokenRevokeOpen, setApiTokenRevokeOpen] = useState(false);
  const [apiTokenRevokeId, setApiTokenRevokeId] = useState<number | null>(null);
  const [apiTokenRevoking, setApiTokenRevoking] = useState(false);
  const [secretPathsGenerating, setSecretPathsGenerating] = useState<"web" | "sub" | null>(null);
  const [secretPathsSaving, setSecretPathsSaving] = useState(false);
  const [panelEnv, setPanelEnv] = useState<Record<string, boolean>>({});
  const [secretPathsResult, setSecretPathsResult] = useState<{
    webBasePath: string;
    subPath: string;
  } | null>(null);

  const load = useCallback(async (submitted?: Partial<AllSetting>) => {
    // The next successful read may be an assistant refresh instead of this request.
    if (submitted) setDraft((current) => current && acknowledgeSettingsSubmission(current, submitted));
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setLoading(true);
    try {
      const r = await postJson<Record<string, unknown>>(panel("setting/all") + "?withRevision=1", {}, false, controller.signal);
      if (controller.signal.aborted) return;
      if (!r.success || !r.obj || typeof r.obj !== "object" || Array.isArray(r.obj)) {
        toast.error(r.msg || t("pages.settings.toasts.getSettings"));
        return;
      }
      const { settingsRevision: version, ...values } = r.obj;
      const incoming = normalizeAllSetting(values);
      setDraft((current) => mergeSettingsDraft(current, incoming, typeof version === "number" ? version : undefined));
    } catch {
      if (!controller.signal.aborted) toast.error(t("pages.settings.toasts.getSettings"));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [t, toast]);

  useEffect(() => {
    void load();
    // The assistant fires both events for set_setting, and only refresh for
    // Grafana. Coalesce them and always read actual values and revision together.
    let timer: number | undefined;
    function changed() {
      window.clearTimeout(timer);
      timer = window.setTimeout(() => void load(), 0);
    }
    window.addEventListener("sharx:assistant-setting", changed);
    window.addEventListener("sharx:assistant-refresh", changed);
    return () => {
      request.current?.abort();
      window.clearTimeout(timer);
      window.removeEventListener("sharx:assistant-setting", changed);
      window.removeEventListener("sharx:assistant-refresh", changed);
    };
  }, [load]);

  const loadApiTokens = useCallback(async () => {
    setApiTokensLoading(true);
    const r = await getJson<ApiTokenRow[]>(panel("api/tokens/list"));
    setApiTokensLoading(false);
    if (r.success && Array.isArray(r.obj)) {
      setApiTokens(r.obj);
    } else {
      toast.error(r.msg || t("pages.settings.security.apiTokenLoadError"));
    }
  }, [t, toast]);

  const loadLoginSessions = useCallback(async () => {
    setLoginSessionsLoading(true);
    const r = await postJson<LoginSessionRow[]>(panel("setting/sessions/list"));
    setLoginSessionsLoading(false);
    if (r.success && Array.isArray(r.obj)) {
      setLoginSessions(r.obj);
    } else {
      toast.error(r.msg || t("pages.settings.security.sessionsLoadError", { defaultValue: "Could not load sessions" }));
    }
  }, [t, toast]);

  useEffect(() => {
    if (activeTab !== "security" || !form) return;
    void loadApiTokens();
    void loadLoginSessions();
  }, [activeTab, form, loadApiTokens, loadLoginSessions]);

  const dirty = useMemo(() => {
    if (!form || !baseline) return false;
    return JSON.stringify(form) !== JSON.stringify(baseline);
  }, [form, baseline]);

  useEffect(() => {
    void (async () => {
      const r = await getJson<Record<string, boolean>>(panel("setting/secretPathsMeta"));
      if (r.success && r.obj) {
        setPanelEnv(r.obj);
      }
    })();
  }, []);

  const panelEnvLocked = useMemo(
    () => Object.values(panelEnv).some(Boolean),
    [panelEnv],
  );

  const onGenerateSecretPath = async (target: "web" | "sub") => {
    setDraft(startSettingsSubmission);
    setSecretPathsGenerating(target);
    try {
      const r = await postJson<{ webBasePath: string; subPath: string }>(
        panel("setting/generateSecretPaths"),
        { target },
        true,
      );
      if (r.success && r.obj) {
        setSecretPathsResult(r.obj);
        toast.success(t("pages.settings.secretPathsGenerated"));
        const key = target === "web" ? "webBasePath" : "subPath";
        await load(form ? { [key]: form[key] } : undefined);
      } else {
        toast.error(r.msg || t("pages.settings.secretPathsGenerateError"));
      }
    } catch {
      toast.error(t("fail"));
    } finally {
      setSecretPathsGenerating(null);
    }
  };

  const settingsUpdatePath = panel("setting/update") + settingsUpdateQuery(draft?.revision);
  const saveBlocked = loading || saving || secretPathsSaving || secretPathsGenerating != null || hasConflicts;
  const save = async (paths = false) => {
    if (!form || saveBlocked) return;
    setDraft(startSettingsSubmission);
    const setBusy = paths ? setSecretPathsSaving : setSaving;
    setBusy(true);
    try {
      const r = await postJson(settingsUpdatePath, form, true);
      if (r.success) {
        if (paths) setSecretPathsResult({ webBasePath: form.webBasePath, subPath: form.subPath });
        toast.success(paths ? t("pages.settings.secretPathsSaved") : r.msg || t("success"));
        if (baseline?.multiNodeMode !== form.multiNodeMode)
          window.dispatchEvent(new Event("sharx:deployment-mode"));
        await load(form);
      } else {
        toast.error(r.msg || (paths ? t("pages.settings.secretPathsSaveError") : t("fail")));
        await load();
      }
    } catch {
      toast.error(t("fail"));
    } finally {
      setBusy(false);
    }
  };

  const secretPathField = (
    target: "web" | "sub",
    value: string,
    disabled: boolean,
    onChange: (value: string) => void,
  ) => (
    <div className="flex min-w-0 items-center gap-1">
      <Input
        value={value}
        disabled={disabled}
        className="min-w-0 flex-1 font-mono text-xs"
        onChange={(e) => onChange(e.target.value)}
      />
      <IconButton
        label={
          target === "web"
            ? t("pages.settings.secretPathsGenerateWebBtn")
            : t("pages.settings.secretPathsGenerateSubBtn")
        }
        disabled={disabled || saveBlocked}
        className="shrink-0"
        onClick={() => void onGenerateSecretPath(target)}
      >
        <RefreshCw
          className={`size-4 ${secretPathsGenerating === target ? "animate-spin" : ""}`}
          aria-hidden
        />
      </IconButton>
    </div>
  );

  const timeZoneListId = useId();
  const timeZoneOptions = useMemo(() => getPanelTimeZoneOptions(), []);

  const patch = useCallback(<K extends keyof AllSetting>(key: K, value: AllSetting[K]) => {
    setDraft((current) => current && editSettingsDraft(current, key, value));
  }, []);

  const revert = () => {
    setDraft((current) => current && resetSettingsDraft(current));
  };

  const saveAccount = async () => {
    const r = await postJson(
      panel("setting/updateUser"),
      {
        oldUsername: account.oldUsername,
        oldPassword: account.oldPassword,
        newUsername: account.newUsername,
        newPassword: account.newPassword,
      },
      true,
    );
    if (r.success) {
      toast.success(r.msg || t("pages.settings.toasts.modifyUser"));
      setAccount({ oldUsername: "", oldPassword: "", newUsername: "", newPassword: "" });
    } else {
      toast.error(r.msg || t("pages.settings.toasts.modifyUserError"));
    }
  };

  const doRestart = async () => {
    setRestartLoading(true);
    const r = await postJson(panel("setting/restartPanel"));
    setRestartLoading(false);
    setRestartOpen(false);
    if (r.success) {
      toast.success(r.msg || t("pages.settings.restartPanelSuccess"));
    } else {
      toast.error(r.msg || t("fail"));
    }
  };


  const downloadGrafana = () => {
    window.location.href = p("panel/setting/grafana/dashboard");
  };

  const settingsTabs: SettingsTabConfig[] = useMemo(
    () =>
      (
        [
          { id: "general", label: t("pages.settings.tabs.general"), icon: SlidersHorizontal },
          { id: "security", label: t("pages.settings.tabs.security"), icon: Shield },
          { id: "telegram", label: t("pages.settings.tabs.telegram"), icon: Send },
          { id: "subscription", label: t("pages.settings.tabs.subscription"), icon: Link2 },
          { id: "grafana", label: t("pages.settings.tabs.grafana"), icon: BarChart3 },
        ] as SettingsTabConfig[]
      ).filter((tab) => can(TAB_VIEW_PERM[tab.id])),
    [t, can],
  );
  const tabAllowed = can(TAB_VIEW_PERM[activeTab]);
  // A tab the user may see but not edit is shown read-only: the controls are disabled, there is no Save button.
  const tabReadOnly = !can(TAB_EDIT_PERM[activeTab]);

  const activeTabLabel = useMemo(
    () => settingsTabs.find((x) => x.id === activeTab)?.label,
    [settingsTabs, activeTab],
  );

  if (loading && !form) {
    return (
      <PageScaffold compact>
        <PageHeader
          title={t("menu.settings")}
          eyebrow={activeTabLabel}
          description={t("pages.settings.infoDesc")}
          icon={SettingsGearIcon}
          iconTone="neutral"
        />
        <div className="min-w-0">
          <div
            className="mb-4 flex gap-1 overflow-x-auto border-b border-[var(--border)] pb-px md:hidden"
            aria-hidden
          >
            {settingsTabs.map((tab) => (
              <div
                key={tab.id}
                className="h-9 w-24 shrink-0 rounded-t-lg bg-[var(--surface)]/50 animate-pulse"
              />
            ))}
          </div>
          <div className="grid min-w-0 grid-cols-1 gap-4 lg:grid-cols-2" aria-hidden>
            <div className="h-56 rounded-xl border border-[var(--border)]/30 bg-[var(--surface)]/50 animate-pulse" />
            <div className="h-56 rounded-xl border border-[var(--border)]/30 bg-[var(--surface)]/50 animate-pulse" />
          </div>
        </div>
      </PageScaffold>
    );
  }

  if (!form) {
    return (
      <PageScaffold compact>
        <PageHeader title={t("menu.settings")} icon={SettingsGearIcon} iconTone="neutral" />
        <p className="text-sm text-[var(--fg-muted)]">{t("noData")}</p>
      </PageScaffold>
    );
  }

  const envHint = t("pages.settings.envOnlyHint");

  const tabNav = (
    <nav
      className="mb-4 flex gap-1 overflow-x-auto border-b border-[var(--border)] pb-px [-ms-overflow-style:none] [scrollbar-width:none] md:hidden [&::-webkit-scrollbar]:hidden"
      role="tablist"
      aria-label={t("menu.settings")}
    >
      {settingsTabs.map((tab) => {
        const on = activeTab === tab.id;
        const Icon = tab.icon;
        return (
          <Link
            key={tab.id}
            href={linkP(`panel/settings/${tab.id}`)}
            scroll={false}
            role="tab"
            aria-selected={on}
            id={`settings-tab-${tab.id}`}
            aria-controls={`settings-panel-${tab.id}`}
            className={`flex shrink-0 items-center gap-2 px-3 py-2 text-sm font-medium transition-colors ${
              on
                ? "rounded-t-lg bg-[var(--surface-strong)] text-[var(--fg)] ring-1 ring-[var(--border-strong)] ring-b-0"
                : "whitespace-nowrap rounded-t-lg text-[var(--fg-muted)] hover:bg-[color-mix(in_oklab,var(--accent)_6%,transparent)] hover:text-[var(--fg)]"
            }`}
          >
            <Icon className="size-4 shrink-0 opacity-90" aria-hidden />
            {tab.label}
          </Link>
        );
      })}
    </nav>
  );

  if (!tabAllowed) {
    return (
      <PageScaffold compact>
        <PageHeader title={t("menu.settings")} icon={SettingsGearIcon} iconTone="neutral" />
        <p className="text-sm text-[var(--fg-muted)]">
          {t("rbac.noAccessText", { defaultValue: "Your role does not include access to this section. Ask an administrator if you need it." })}
        </p>
      </PageScaffold>
    );
  }

  const panelBody = (
    <>
      {activeTab === "general" ? (
        <SettingsGrid>
          <AssistantSettings />
          <SettingsSection
            title={t("pages.settings.sections.generalInterface")}
            hint={t("pages.settings.languageDesc")}
            icon={Globe}
            iconTone="accent"
            full
          >
            <Row label={t("pages.settings.language")}>
              <SelectNative
                value={panelSelectLangValue()}
                onChange={async (e) => {
                  await changeLanguage(e.target.value);
                }}
              >
                {supported.map((s) => (
                  <option key={s.code} value={s.code}>
                    {s.label}
                  </option>
                ))}
              </SelectNative>
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.panelTheme")}
            hint={t("pages.settings.panelThemeDesc")}
            icon={Palette}
            iconTone="accent"
            full
          >
            <ThemeGallery
              value={panelTheme}
              disabled={themeSaving}
              onChange={async (id) => {
                if (themeSaving) return;
                setThemeSaving(true);
                const saved = await setUiPref("panelTheme", id);
                setThemeSaving(false);
                if (saved) applyPanelTheme(id);
                else toast.error(t("fail"));
              }}
            />
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.menuStyle.title", { defaultValue: "Menu style" })}
            hint={t("pages.settings.menuStyle.hint", { defaultValue: "How navigation looks and behaves. Applies to the whole panel." })}
            icon={PanelTop}
            iconTone="accent"
            full
          >
            <MenuStyleGallery />
          </SettingsSection>

          <SettingsSection
            requires="settings:security"
            title={t("pages.settings.sections.secretPaths")}
            hint={t("pages.settings.secretPathsSectionHint")}
            icon={Shield}
            iconTone="warning"
          >
            <SectionAlert>
              <AlertBanner
                type="info"
                title={t("pages.settings.secretPathsInfoTitle")}
                description={t("pages.settings.secretPathsInfoDesc")}
              />
            </SectionAlert>
            <Row label={t("pages.settings.panelListeningIP")} hint={t("pages.settings.panelListeningIPDesc")}>
              <Input
                value={form.webListen}
                disabled={panelEnv.webListen}
                onChange={(e) => patch("webListen", e.target.value)}
              />
            </Row>
            <Row label={t("pages.settings.panelListeningDomain")} hint={t("pages.settings.panelListeningDomainDesc")}>
              <Input
                value={form.webDomain}
                disabled={panelEnv.webDomain}
                onChange={(e) => patch("webDomain", e.target.value)}
              />
            </Row>
            <Row label={t("pages.settings.panelPort")} hint={t("pages.settings.panelPortDesc")} helpKey="settings.panelPort">
              <Input
                type="number"
                value={form.webPort}
                disabled={panelEnv.webPort}
                onChange={(e) => patch("webPort", parseInt(e.target.value, 10) || 0)}
              />
            </Row>
            <Row label={t("pages.settings.publicKeyPath")} hint={t("pages.settings.publicKeyPathDesc")}>
              <Input
                value={form.webCertFile}
                disabled={panelEnv.webCertFile}
                onChange={(e) => patch("webCertFile", e.target.value)}
              />
            </Row>
            <Row label={t("pages.settings.privateKeyPath")} hint={t("pages.settings.privateKeyPathDesc")}>
              <Input
                value={form.webKeyFile}
                disabled={panelEnv.webKeyFile}
                onChange={(e) => patch("webKeyFile", e.target.value)}
              />
            </Row>
            <Row label={t("pages.settings.secretPathsPanelPrefix")} hint={t("pages.settings.secretPathsPanelPrefixDesc")}>
              {secretPathField("web", form.webBasePath, panelEnv.webBasePath, (value) =>
                patch("webBasePath", value),
              )}
            </Row>
            <Row label={t("pages.settings.secretPathsSubPrefix")} hint={t("pages.settings.secretPathsSubPrefixDesc")}>
              {secretPathField("sub", form.subPath, panelEnv.subPath, (value) => patch("subPath", value))}
            </Row>
            {panelEnvLocked ? (
              <SectionAlert>
                <AlertBanner
                  type="warning"
                  title={t("pages.settings.secretPathsEnvTitle")}
                  description={t("pages.settings.secretPathsEnvDesc")}
                />
              </SectionAlert>
            ) : null}
            <Row label={t("pages.settings.secretPathsSave")} hint={t("pages.settings.secretPathsSaveDesc")}>
              <Button
                type="button"
                variant="primary"
                disabled={saveBlocked}
                onClick={() => void save(true)}
              >
                {secretPathsSaving ? t("loading") : t("pages.settings.secretPathsSaveBtn")}
              </Button>
            </Row>
            <Row label={t("pages.settings.secretPathsStartupLog")} hint={t("pages.settings.secretPathsStartupLogDesc")}>
              <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.secretPathsStartupLogHint")}</p>
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.generalThresholdsDisplay")}
            icon={Gauge}
            iconTone="warning"
          >
            <Row label={t("pages.settings.pageSize")} hint={t("pages.settings.pageSizeDesc")}>
              <Input
                type="number"
                value={form.pageSize}
                onChange={(e) => patch("pageSize", parseInt(e.target.value, 10) || 0)}
              />
            </Row>
            <Row label={t("pages.settings.expireTimeDiff")} hint={t("pages.settings.expireTimeDiffDesc")}>
              <div className="flex max-w-xs items-center gap-2">
                <Input
                  type="number"
                  min={0}
                  className="min-w-0 flex-1"
                  value={form.expireDiff}
                  onChange={(e) => patch("expireDiff", parseInt(e.target.value, 10) || 0)}
                />
                <span className="shrink-0 text-xs tabular-nums text-[var(--fg-muted)]">
                  {t("pages.settings.thresholdUnitDays")}
                </span>
              </div>
            </Row>
            <Row label={t("pages.settings.trafficDiff")} hint={t("pages.settings.trafficDiffDesc")}>
              <div className="flex max-w-xs items-center gap-2">
                <Input
                  type="number"
                  min={0}
                  className="min-w-0 flex-1"
                  value={form.trafficDiff}
                  onChange={(e) => patch("trafficDiff", parseInt(e.target.value, 10) || 0)}
                />
                <span className="shrink-0 text-xs tabular-nums text-[var(--fg-muted)]">
                  {t("pages.settings.thresholdUnitGb")}
                </span>
              </div>
            </Row>
            <div className="space-y-2 px-4 py-3">
              <div className="text-sm font-medium text-[var(--fg-muted)]">
                {t("pages.settings.remarkModelLegendTitle")}
              </div>
              <div className="text-xs leading-relaxed text-[var(--fg-subtle)]">
                {t("pages.settings.remarkModelLegendIntro")}
              </div>
              <RemarkModelConstructor
                value={form.remarkModel}
                onChange={(model) => patch("remarkModel", model)}
              />
            </div>
            <Row label={t("pages.settings.datepicker")} hint={t("pages.settings.datepickerDescription")}>
              <SelectNative
                className="max-w-md"
                value={form.datepicker}
                onChange={(e) => patch("datepicker", e.target.value)}
              >
                {form.datepicker &&
                form.datepicker !== "gregorian" &&
                form.datepicker !== "jalalian" ? (
                  <option value={form.datepicker}>{form.datepicker}</option>
                ) : null}
                <option value="gregorian">
                  {t("pages.settings.datepickerGregorian")}
                </option>
                <option value="jalalian">
                  {t("pages.settings.datepickerJalalian")}
                </option>
              </SelectNative>
            </Row>
            <Row label={t("pages.settings.timeZone")} hint={t("pages.settings.timeZoneDesc")}>
              <div className="max-w-md space-y-1.5">
                <Input
                  list={timeZoneListId}
                  value={form.timeLocation}
                  onChange={(e) => patch("timeLocation", e.target.value)}
                  placeholder={t("pages.settings.timeZonePlaceholder")}
                  autoComplete="off"
                />
                <datalist id={timeZoneListId}>
                  {timeZoneOptions.map((z) => (
                    <option key={z} value={z} />
                  ))}
                </datalist>
              </div>
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.generalLogging", { defaultValue: "Logging" })}
            icon={ScrollText}
            iconTone="success"
          >
            <Row
              label={t("pages.settings.panelLogLevel")}
              hint={t("pages.settings.panelLogLevelDesc")}
            >
              <SelectNative value={form.panelLogLevel} onChange={(e) => patch("panelLogLevel", e.target.value)}>
                <option value="debug">debug</option>
                <option value="info">info</option>
                <option value="notice">notice</option>
                <option value="warning">warning</option>
                <option value="error">error</option>
              </SelectNative>
            </Row>
            <Row label={t("pages.settings.logRotateMaxSize", { defaultValue: "Log max size (MB)" })} hint={t("pages.settings.logRotateMaxSizeDesc", { defaultValue: "Rotate panel and node log files when they exceed this size." })}>
              <Input
                type="number"
                min={1}
                max={1024}
                className="max-w-[120px]"
                value={form.logRotateMaxSizeMB}
                onChange={(e) => {
                  const v = parseInt(e.target.value, 10);
                  patch("logRotateMaxSizeMB", Number.isFinite(v) ? Math.min(1024, Math.max(1, v)) : 50);
                }}
              />
            </Row>
            <Row label={t("pages.settings.logRotateMaxAge", { defaultValue: "Log retention (days)" })} hint={t("pages.settings.logRotateMaxAgeDesc", { defaultValue: "Delete rotated log files older than this many days." })}>
              <Input
                type="number"
                min={1}
                max={365}
                className="max-w-[120px]"
                value={form.logRotateMaxAgeDays}
                onChange={(e) => {
                  const v = parseInt(e.target.value, 10);
                  patch("logRotateMaxAgeDays", Number.isFinite(v) ? Math.min(365, Math.max(1, v)) : 14);
                }}
              />
            </Row>
            <Row label={t("pages.settings.logRotateMaxBackups", { defaultValue: "Rotated log files" })} hint={t("pages.settings.logRotateMaxBackupsDesc", { defaultValue: "Number of rotated log files to keep per service." })}>
              <Input
                type="number"
                min={1}
                max={100}
                className="max-w-[120px]"
                value={form.logRotateMaxBackups}
                onChange={(e) => {
                  const v = parseInt(e.target.value, 10);
                  patch("logRotateMaxBackups", Number.isFinite(v) ? Math.min(100, Math.max(1, v)) : 5);
                }}
              />
            </Row>
            <Row label={t("pages.settings.logRotateCompress", { defaultValue: "Compress rotated logs" })} hint={t("pages.settings.logRotateCompressDesc", { defaultValue: "Gzip old log files to save disk space." })}>
              <Switch checked={form.logRotateCompress} onChange={(on) => patch("logRotateCompress", on)} ariaLabel={t("pages.settings.logRotateCompress", { defaultValue: "Compress rotated logs" })} />
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.generalNodesNetwork", { defaultValue: "Nodes and network" })}
            icon={Network}
            iconTone="accent"
          >
            <div id="multi-node-mode"><Row label={t("pages.settings.multiNodeMode")} hint={t("pages.settings.multiNodeModeDesc")}>
              <Switch
                checked={form.multiNodeMode}
                onChange={(on) => {
                  if (on && !form.multiNodeMode) {
                    setMultiConfirmOpen(true);
                  } else {
                    patch("multiNodeMode", on);
                  }
                }}
                ariaLabel={t("pages.settings.enableMultiNodeMode")}
              />
            </Row></div>
            <Row
              label={t("pages.settings.enableIPv6")}
              hint={t("pages.settings.enableIPv6Desc")}
            >
              <Switch
                checked={form.enableIPv6}
                onChange={(on) => patch("enableIPv6", on)}
                ariaLabel={t("pages.settings.enableIPv6")}
              />
            </Row>
            {form.multiNodeMode ? (
              <>
                <Row label={t("pages.settings.nodeStatsInterval")} hint={t("pages.settings.nodeStatsIntervalDesc")}>
                  <Input
                    type="number"
                    min={1}
                    max={600}
                    className="max-w-[120px]"
                    value={form.nodeStatsCollectionIntervalSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "nodeStatsCollectionIntervalSec",
                        Number.isFinite(v) ? Math.min(600, Math.max(1, v)) : 3,
                      );
                    }}
                  />
                </Row>
                <Row label={t("pages.settings.nodeHealthInterval")} hint={t("pages.settings.nodeHealthIntervalDesc")}>
                  <Input
                    type="number"
                    min={1}
                    max={600}
                    className="max-w-[120px]"
                    value={form.nodeHealthCheckIntervalSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "nodeHealthCheckIntervalSec",
                        Number.isFinite(v) ? Math.min(600, Math.max(1, v)) : 15,
                      );
                    }}
                  />
                </Row>
                <Row
                  label={t("pages.settings.nodeHealthDegradedInterval")}
                  hint={t("pages.settings.nodeHealthDegradedIntervalDesc")}
                >
                  <Input
                    type="number"
                    min={1}
                    max={600}
                    className="max-w-[120px]"
                    value={form.nodeHealthCheckDegradedIntervalSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "nodeHealthCheckDegradedIntervalSec",
                        Number.isFinite(v) ? Math.min(600, Math.max(1, v)) : 5,
                      );
                    }}
                  />
                </Row>
              </>
            ) : null}
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.generalClientLimits", { defaultValue: "Client restrictions" })}
            hint={t("pages.settings.sections.generalClientLimitsDesc", {
              defaultValue: "Device binding (HWID) and concurrent IP limits per client.",
            })}
            icon={Fingerprint}
            iconTone="warning"
          >
            <Row label={t("hwidSettings")} hint={t("hwidBetaWarningDesc")}>
              <SelectNative value={form.hwidMode} onChange={(e) => patch("hwidMode", e.target.value)}>
                <option value="off">{t("pages.settings.hwidMode.off")}</option>
                <option value="client_header">
                  {t("pages.settings.hwidMode.header")}
                </option>
                <option value="legacy_fingerprint">
                  {t("pages.settings.hwidMode.legacy")}
                </option>
              </SelectNative>
            </Row>
            <Row
              label={t("pages.settings.ipLimitGlobalEnable", { defaultValue: "Enable IP limit enforcement" })}
              hint={t("pages.settings.ipLimitGlobalEnableDesc", {
                defaultValue: "Background job that enforces per-client concurrent IP limits.",
              })}
            >
              <Switch
                checked={form.ipLimitGlobalEnable}
                onChange={(on) => patch("ipLimitGlobalEnable", on)}
                ariaLabel={t("pages.settings.ipLimitGlobalEnable", { defaultValue: "Enable IP limit enforcement" })}
              />
            </Row>
            {form.ipLimitGlobalEnable ? (
              <>
                <Row
                  label={t("pages.settings.ipLimitCheckInterval", { defaultValue: "Check interval (sec)" })}
                  hint={t("pages.settings.ipLimitCheckIntervalDesc", {
                    defaultValue: "How often the panel scans online sessions for IP limit violations (5–600).",
                  })}
                >
                  <Input
                    type="number"
                    min={5}
                    max={600}
                    className="max-w-[120px]"
                    value={form.ipLimitCheckIntervalSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "ipLimitCheckIntervalSec",
                        Number.isFinite(v) ? Math.min(600, Math.max(5, v)) : 30,
                      );
                    }}
                  />
                </Row>
                <Row
                  label={t("pages.settings.ipLimitRecencyWindow", { defaultValue: "Online recency window (sec)" })}
                  hint={t("pages.settings.ipLimitRecencyWindowDesc", {
                    defaultValue:
                      "This window applies to timestamp-based sources. Live Xray IPs count until their last connection closes.",
                  })}
                >
                  <Input
                    type="number"
                    min={10}
                    max={86400}
                    className="max-w-[120px]"
                    value={form.ipLimitRecencyWindowSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "ipLimitRecencyWindowSec",
                        Number.isFinite(v) ? Math.min(86400, Math.max(10, v)) : 600,
                      );
                    }}
                  />
                </Row>
                <Row
                  label={t("pages.settings.ipLimitBanDuration", { defaultValue: "Ban duration (sec)" })}
                  hint={t("pages.settings.ipLimitBanDurationDesc", {
                    defaultValue: "How long excess IPs stay blocked in subscription routing. 0 = permanent until manual unblock.",
                  })}
                >
                  <Input
                    type="number"
                    min={0}
                    max={2592000}
                    className="max-w-[120px]"
                    value={form.ipLimitBanDurationSec}
                    onChange={(e) => {
                      const v = parseInt(e.target.value, 10);
                      patch(
                        "ipLimitBanDurationSec",
                        Number.isFinite(v) ? Math.min(2592000, Math.max(0, v)) : 3600,
                      );
                    }}
                  />
                </Row>
                <Row
                  label={t("pages.settings.ipLimitEnforcement", { defaultValue: "Enforcement mode" })}
                  hint={t("pages.settings.ipLimitEnforcementDesc", {
                    defaultValue: "Drop closes active connections; block denies subscription/routing for the IP; both applies drop and block.",
                  })}
                >
                  <SelectNative
                    value={form.ipLimitEnforcement}
                    onChange={(e) => patch("ipLimitEnforcement", e.target.value)}
                  >
                    <option value="drop">{t("pages.settings.ipLimitEnforcement.drop", { defaultValue: "Drop connections only" })}</option>
                    <option value="block">{t("pages.settings.ipLimitEnforcement.block", { defaultValue: "Block IP in subscription" })}</option>
                    <option value="drop_and_block">
                      {t("pages.settings.ipLimitEnforcement.dropAndBlock", { defaultValue: "Drop and block" })}
                    </option>
                  </SelectNative>
                </Row>
                <Row
                  label={t("pages.settings.ipLimitExcessPolicy", { defaultValue: "Excess IP policy" })}
                  hint={t("pages.settings.ipLimitExcessPolicyDesc", {
                    defaultValue: "Which connections to target when the client exceeds the concurrent IP limit.",
                  })}
                >
                  <SelectNative
                    value={form.ipLimitExcessPolicy}
                    onChange={(e) => patch("ipLimitExcessPolicy", e.target.value)}
                  >
                    <option value="newest">
                      {t("pages.settings.ipLimitExcessPolicy.newest", { defaultValue: "Kick newest IPs" })}
                    </option>
                    <option value="oldest">
                      {t("pages.settings.ipLimitExcessPolicy.oldest", { defaultValue: "Kick oldest IPs" })}
                    </option>
                  </SelectNative>
                </Row>
              </>
            ) : null}
            <Row
              label={t("pages.settings.subAppGateEnable", { defaultValue: "Gate subscriptions by client app" })}
              hint={t("pages.settings.subAppGateEnableDesc", {
                defaultValue:
                  "Best-effort filter, not a security boundary: User-Agent is fully client-controlled, so this only discourages casual non-compliant clients and scrapers, not a determined spoofer.",
              })}
            >
              <Switch
                checked={form.subAppGateEnable}
                onChange={(on) => patch("subAppGateEnable", on)}
                ariaLabel={t("pages.settings.subAppGateEnable", { defaultValue: "Gate subscriptions by client app" })}
              />
            </Row>
            {form.subAppGateEnable ? (
              <>
                <Row
                  label={t("pages.settings.subAppGateRequireKnownApp", { defaultValue: "Require a recognized app" })}
                  hint={t("pages.settings.subAppGateRequireKnownAppDesc", {
                    defaultValue: "Block requests whose User-Agent doesn't match any known client app.",
                  })}
                >
                  <Switch
                    checked={form.subAppGateRequireKnownApp}
                    onChange={(on) => patch("subAppGateRequireKnownApp", on)}
                    ariaLabel={t("pages.settings.subAppGateRequireKnownApp", { defaultValue: "Require a recognized app" })}
                  />
                </Row>
                <Row
                  label={t("pages.settings.subAppGateAllowedApps", { defaultValue: "Allowed apps (allowlist)" })}
                  hint={t("pages.settings.subAppGateAllowedAppsDesc", {
                    defaultValue:
                      "Comma-separated app keys. When not empty, ONLY these apps get the subscription and everything else is blocked, e.g. \"incy\". The blocked list takes priority over this one. Leave empty to allow any app.",
                  })}
                >
                  <Input
                    value={form.subAppGateAllowedApps}
                    placeholder="incy"
                    onChange={(e) => patch("subAppGateAllowedApps", e.target.value)}
                  />
                </Row>
                <Row
                  label={t("pages.settings.subAppGateBlockedApps", { defaultValue: "Blocked apps" })}
                  hint={t("pages.settings.subAppGateBlockedAppsDesc", {
                    defaultValue:
                      "Comma-separated app keys to always block, e.g. \"incy\". Known keys: happ, v2raytun, incy, v2rayng, hiddify, streisand, shadowrocket, clashmeta, karing, nekobox, throne, singbox, browser.",
                  })}
                >
                  <Input
                    value={form.subAppGateBlockedApps}
                    placeholder="incy"
                    onChange={(e) => patch("subAppGateBlockedApps", e.target.value)}
                  />
                </Row>
              </>
            ) : null}
          </SettingsSection>
          <SettingsSection
            title={t("pages.settings.sections.balancerWeight", { defaultValue: "Balancer auto-weight" })}
            hint={t("pages.settings.sections.balancerWeightDesc", {
              defaultValue: "How often pools set to weight by load or ping recompute member weights.",
            })}
            icon={Gauge}
            iconTone="info"
          >
            <Row
              label={t("pages.settings.balancerWeightIntervalSecs", { defaultValue: "Recompute interval (sec)" })}
              hint={t("pages.settings.balancerWeightIntervalSecsDesc", {
                defaultValue: "Only applies to balancer pools set to \"Auto: by node load\" or \"Auto: by ping\".",
              })}
            >
              <Input
                type="number"
                min={5}
                max={3600}
                className="max-w-[120px]"
                value={form.balancerWeightIntervalSecs}
                onChange={(e) => {
                  const v = parseInt(e.target.value, 10);
                  patch(
                    "balancerWeightIntervalSecs",
                    Number.isFinite(v) ? Math.min(3600, Math.max(5, v)) : 30,
                  );
                }}
              />
            </Row>
          </SettingsSection>
          <SettingsSection
            title={t("pages.settings.sections.adminRestart")}
            hint={t("pages.settings.restartPanelDesc")}
            icon={Power}
            iconTone="warning"
          >
            <Row label={t("pages.settings.actions")}>
              <Button type="button" variant="secondary" className="!gap-2" onClick={() => setRestartOpen(true)}>
                <Power size={16} />
                {t("pages.settings.restartPanel")}
              </Button>
            </Row>
          </SettingsSection>
        </SettingsGrid>
      ) : null}

      {activeTab === "security" ? (
        <SettingsGrid>
        {me?.mfaGated ? (
          <div className="lg:col-span-2">
            <AlertBanner
              type="warning"
              title={t("rbac.mfaRequiredBanner", {
                defaultValue: "Two-factor authentication is required for your account. Set up an authenticator app or a security key below to continue.",
              })}
            />
          </div>
        ) : null}
        <SettingsSection
          title={t("pages.settings.security.twoFactorSection")}
          hint={t("pages.settings.security.twoFactorPersonalHint", {
            defaultValue: "Two-factor authentication protects your own account only; every user sets up their own.",
          })}
          icon={Shield}
          iconTone="danger"
          full
        >
          {me?.twoFactor ? (
            <>
              <Row label={t("pages.settings.security.twoFactorEnable")}>
                <p className="text-sm text-[var(--fg-muted)]">
                  {t("pages.settings.security.twoFactorEnabledHint")}
                </p>
              </Row>
              <Row label={t("pages.settings.security.twoFactorDisable")}>
                <Button
                  type="button"
                  variant="secondary"
                  onClick={() => {
                    setTwoFactorDisableCode("");
                    setTwoFactorDisableOpen(true);
                  }}
                >
                  {t("pages.settings.security.twoFactorDisable")}
                </Button>
              </Row>
            </>
          ) : (
            <Row label={t("pages.settings.security.twoFactorEnable")} hint={t("pages.settings.security.twoFactorEnableDesc")}>
              <Button
                type="button"
                variant="primary"
                onClick={() => {
                  setTwoFactorCodeInput("");
                  setTwoFactorModalOpen(true);
                  void (async () => {
                    setTwoFactorBusy(true);
                    setTwoFactorQrB64("");
                    setTwoFactorSecret("");
                    const r = await postJson<{ qrPngBase64: string; secret: string }>(
                      panel("setting/twoFactor/begin"),
                      {},
                    );
                    setTwoFactorBusy(false);
                    if (r.success && r.obj && typeof r.obj === "object") {
                      const o = r.obj as { qrPngBase64?: string; secret?: string };
                      setTwoFactorQrB64(o.qrPngBase64 ?? "");
                      setTwoFactorSecret(o.secret ?? "");
                    } else {
                      toast.error(r.msg || t("pages.settings.security.twoFactorBeginError"));
                      setTwoFactorModalOpen(false);
                    }
                  })();
                }}
              >
                {t("pages.settings.security.twoFactorSetupButton")}
              </Button>
            </Row>
          )}
        </SettingsSection>

        <SettingsSection
          title={t("pages.settings.security.loginProtect", { defaultValue: "Sign-in protection" })}
          icon={Shield}
          iconTone="danger"
          full
          requires="settings:security"
        >
          <Row
            label={t("pages.settings.security.loginProtectEnable", { defaultValue: "Ban after failed sign-ins" })}
            hint={t("pages.settings.security.loginProtectEnableDesc", {
              defaultValue:
                "An address that fails to sign in too many times is banned for a set time: even the right password is refused meanwhile. Bans are kept in memory and are lifted by a panel restart.",
            })}
          >
            <Switch
              checked={form.loginProtectEnable}
              onChange={(v) => patch("loginProtectEnable", v)}
              ariaLabel={t("pages.settings.security.loginProtectEnable", { defaultValue: "Ban after failed sign-ins" })}
            />
          </Row>
          {form.loginProtectEnable ? (
            <>
              <Row
                label={t("pages.settings.security.loginMaxFails", { defaultValue: "Failed attempts before the ban" })}
                hint={t("pages.settings.security.loginMaxFailsDesc", {
                  defaultValue: "Counted per address and account (3–100). An address is also banned at six times this many failures across any accounts.",
                })}
              >
                <Input
                  type="number"
                  min={3}
                  max={100}
                  className="max-w-[120px]"
                  value={form.loginMaxFails}
                  onChange={(e) => {
                    const v = parseInt(e.target.value, 10);
                    patch("loginMaxFails", Number.isFinite(v) ? Math.min(100, Math.max(3, v)) : 6);
                  }}
                />
              </Row>
              <Row
                label={t("pages.settings.security.loginFailWindow", { defaultValue: "Count failures within" })}
                hint={t("pages.settings.security.loginFailWindowDesc", { defaultValue: "From 1 minute to 24 hours." })}
              >
                <DurationInput seconds={form.loginFailWindowSec} min={60} max={86400} onChange={(v) => patch("loginFailWindowSec", v)} />
              </Row>
              <Row
                label={t("pages.settings.security.loginBanDuration", { defaultValue: "Ban duration" })}
                hint={t("pages.settings.security.loginBanDurationDesc", {
                  defaultValue: "From 10 seconds to 30 days. An account is never banned from every address at once, only the address that guessed.",
                })}
              >
                <DurationInput seconds={form.loginBanSec} min={10} max={2592000} onChange={(v) => patch("loginBanSec", v)} />
              </Row>
            </>
          ) : null}
        </SettingsSection>

        <SettingsSection
          title={t("pages.settings.security.tgTwoFactor", { defaultValue: "Telegram 2FA" })}
          icon={Shield}
          iconTone="danger"
          full
          requires="settings:security"
        >
          <Row
            label={t("pages.settings.security.twoFactorTelegram")}
            hint={t("pages.settings.security.twoFactorTelegramDesc")}
          >
            <Switch
              checked={form.twoFactorTelegram}
              onChange={(v) => patch("twoFactorTelegram", v)}
              ariaLabel={t("pages.settings.security.twoFactorTelegram")}
            />
          </Row>
          <Row
            label={t("pages.settings.security.tgTwoFactor", { defaultValue: "Telegram 2FA" })}
            hint={
              form.tgBotEnable && form.tgBotToken.trim() && form.tgBotChatId.trim()
                ? t("pages.settings.security.tgTwoFactorDesc", {
                    defaultValue:
                      "On login, a one-time code is sent to the admin chat via the Telegram bot; enter it in the panel. A new code can be requested after 60 seconds.",
                  })
                : t("pages.settings.security.tgTwoFactorNeedBot", {
                    defaultValue: "Enable the Telegram bot and set its token and admin chat ID first (Telegram tab).",
                  })
            }
          >
            <Switch
              checked={form.tgTwoFactorEnable}
              disabled={
                !form.tgTwoFactorEnable &&
                !(form.tgBotEnable && form.tgBotToken.trim() && form.tgBotChatId.trim())
              }
              onChange={(v) => patch("tgTwoFactorEnable", v)}
              ariaLabel={t("pages.settings.security.tgTwoFactor", { defaultValue: "Telegram 2FA" })}
            />
          </Row>
        </SettingsSection>

        <SettingsSection
          title={t("rbac.keys.section", { defaultValue: "Security keys and recovery" })}
          hint={t("rbac.keys.sectionHint", { defaultValue: "Passkeys, hardware keys and one-time recovery codes for your own account." })}
          icon={KeyRound}
          iconTone="warning"
          full
        >
          <SecurityMethods totpOn={!!me?.twoFactor} onChanged={() => void reloadMe()} />
        </SettingsSection>

        <SettingsSection
          title={t("rbac.sso.linkedSection", { defaultValue: "Single sign-on accounts" })}
          hint={t("rbac.sso.linkedHint", { defaultValue: "Link your account at a sign-in provider to enter with it. Your role stays the one you have." })}
          icon={KeyRound}
          iconTone="accent"
          full
        >
          <LinkedAccounts />
        </SettingsSection>

        <SettingsSection
          title={t("pages.settings.security.apiTokenSection")}
          hint={t("pages.settings.security.apiTokenHint")}
          icon={KeyRound}
          iconTone="warning"
          full
        >
          <Row
            label={t("pages.settings.security.apiTokenName")}
            hint={t("pages.settings.security.apiTokenNamePlaceholder")}
          >
            <div className="flex max-w-2xl flex-col gap-2 sm:flex-row sm:items-end">
              <Input
                value={newApiTokenName}
                onChange={(e) => setNewApiTokenName(e.target.value)}
                placeholder={t("pages.settings.security.apiTokenNamePlaceholder")}
                autoComplete="off"
                className="min-w-0 flex-1"
              />
              <Button
                type="button"
                variant="primary"
                loading={apiTokenCreating}
                onClick={() => {
                  void (async () => {
                    setApiTokenCreating(true);
                    const r = await postJson<{ token: string; id: number; name: string }>(
                      panel("api/tokens/create"),
                      { name: newApiTokenName.trim() },
                      true,
                    );
                    setApiTokenCreating(false);
                    if (r.success && r.obj && typeof r.obj === "object") {
                      const o = r.obj as { token?: string };
                      if (o.token) {
                        setApiTokenModalValue(o.token);
                        setApiTokenModalOpen(true);
                      }
                      setNewApiTokenName("");
                      await loadApiTokens();
                    } else {
                      toast.error(r.msg || t("pages.settings.security.apiTokenCreateError"));
                    }
                  })();
                }}
              >
                {t("pages.settings.security.apiTokenCreate")}
              </Button>
            </div>
          </Row>
          {apiTokensLoading ? (
            <div className="flex justify-center px-4 py-10">
              <Spinner size={32} />
            </div>
          ) : apiTokens.length === 0 ? (
            <p className="px-4 py-3 text-sm leading-relaxed text-[var(--fg-muted)]">
              {t("pages.settings.security.apiTokenNoTokens")}
            </p>
          ) : (
            <div className="px-4 pb-4 pt-1 sm:pt-0">
              <div className="overflow-x-auto rounded-xl border border-[var(--border)] bg-[var(--bg-elevated)] shadow-sm">
                <table className="w-full min-w-[28rem] border-collapse text-left text-sm">
                  <thead>
                    <tr className="border-b border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_4%,transparent)] text-xs text-[var(--fg-muted)]">
                      <th className="px-4 py-3 pr-3 font-medium">{t("pages.settings.security.apiTokenName")}</th>
                      <th className="px-3 py-3 font-medium whitespace-nowrap">
                        {t("pages.settings.security.apiTokenCreatedAt")}
                      </th>
                      <th className="px-3 py-3 font-medium whitespace-nowrap">
                        {t("pages.settings.security.apiTokenLastUsed")}
                      </th>
                      <th className="w-0 min-w-0 px-3 py-3 pr-4 text-right font-medium" />
                    </tr>
                  </thead>
                  <tbody>
                    {apiTokens.map((row) => (
                      <tr
                        key={row.id}
                        className="border-b border-[var(--border)]/70 transition-colors last:border-0 hover:bg-[color-mix(in_oklab,var(--accent)_6%,transparent)]"
                      >
                        <td className="px-4 py-3 pr-3 align-middle text-[var(--fg)]">
                          <span className="font-medium">{row.name || "—"}</span>
                        </td>
                        <td className="px-3 py-3 text-[var(--fg-muted)] tabular-nums">
                          {row.createdAt
                            ? new Date(row.createdAt * 1000).toLocaleString(i18n.language)
                            : "—"}
                        </td>
                        <td className="px-3 py-3 text-[var(--fg-muted)] tabular-nums">
                          {row.lastUsedAt != null && row.lastUsedAt > 0
                            ? new Date(row.lastUsedAt * 1000).toLocaleString(i18n.language)
                            : "—"}
                        </td>
                        <td className="whitespace-nowrap px-3 py-2.5 pr-4 text-right align-middle">
                          <Button
                            type="button"
                            variant="secondary"
                            onClick={() => {
                              setApiTokenRevokeId(row.id);
                              setApiTokenRevokeOpen(true);
                            }}
                          >
                            {t("pages.settings.security.apiTokenRevoke")}
                          </Button>
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </SettingsSection>
          <SettingsSection
            title={t("pages.settings.security.sessionsTitle", { defaultValue: "Sessions" })}
            hint={t("pages.settings.security.sessionsHint", {
              defaultValue: "Where your account is signed in. End a session to sign that browser out.",
            })}
            icon={MonitorSmartphone}
            iconTone="accent"
            full
          >
            <Row label={t("pages.settings.sessionMaxAge")} hint={t("pages.settings.sessionMaxAgeDesc")}>
              <Input
                type="number"
                value={form.sessionMaxAge}
                onChange={(e) => patch("sessionMaxAge", parseInt(e.target.value, 10) || 0)}
              />
            </Row>
            {loginSessionsLoading && loginSessions.length === 0 ? (
              <div className="flex justify-center px-4 py-8">
                <Spinner size={28} />
              </div>
            ) : (
              <div className="px-4 pb-4 pt-1 sm:pt-0">
                <div className="overflow-x-auto rounded-xl border border-[var(--border)] bg-[var(--bg-elevated)] shadow-sm">
                  <table className="w-full min-w-[40rem] border-collapse text-left text-sm">
                    <thead>
                      <tr className="border-b border-[var(--border)] bg-[color-mix(in_oklab,var(--fg)_4%,transparent)] text-xs text-[var(--fg-muted)]">
                        <th className="px-3 py-2.5 font-medium">
                          {t("pages.settings.security.sessionsDevice", { defaultValue: "Device" })}
                        </th>
                        <th className="px-3 py-2.5 font-medium">IP</th>
                        <th className="px-3 py-2.5 font-medium">
                          {t("pages.settings.security.sessionsLocation", { defaultValue: "Location" })}
                        </th>
                        <th className="px-3 py-2.5 font-medium">
                          {t("pages.settings.security.sessionsLastSeen", { defaultValue: "Last activity" })}
                        </th>
                        <th className="px-3 py-2.5" />
                      </tr>
                    </thead>
                    <tbody>
                      {loginSessions.map((row) => (
                        <tr key={row.id} className="border-b border-[var(--border)] last:border-b-0 align-top">
                          <td className="px-3 py-2.5">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-medium text-[var(--fg)]">{row.device}</span>
                              {row.current ? (
                                <span className="rounded bg-emerald-500/15 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700 dark:text-emerald-300">
                                  {t("pages.settings.security.sessionsCurrent", { defaultValue: "This device" })}
                                </span>
                              ) : null}
                            </div>
                            <div
                              className="mt-0.5 max-w-[22rem] truncate text-[11px] text-[var(--fg-subtle)]"
                              title={row.userAgent}
                            >
                              {row.userAgent || "—"}
                            </div>
                          </td>
                          <td className="px-3 py-2.5 font-mono text-xs text-[var(--fg-muted)]">{row.ip || "—"}</td>
                          <td className="px-3 py-2.5 text-[var(--fg-muted)]">{row.location || "—"}</td>
                          <td className="whitespace-nowrap px-3 py-2.5 text-[var(--fg-muted)] tabular-nums">
                            {new Date(row.lastSeenAt * 1000).toLocaleString(i18n.language)}
                          </td>
                          <td className="whitespace-nowrap px-3 py-2 text-right">
                            {row.current ? null : (
                              <Button type="button" variant="secondary" onClick={() => setSessionRevokeTarget(row)}>
                                {t("pages.settings.security.sessionsEnd", { defaultValue: "End session" })}
                              </Button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
                <div className="mt-3 flex flex-wrap gap-2">
                  <Button type="button" variant="secondary" onClick={() => void loadLoginSessions()}>
                    {t("pages.settings.security.sessionsRefresh", { defaultValue: "Refresh" })}
                  </Button>
                  {loginSessions.some((r) => !r.current) ? (
                    <Button type="button" variant="secondary" onClick={() => setSessionRevokeTarget("others")}>
                      {t("pages.settings.security.sessionsEndOthers", { defaultValue: "End all other sessions" })}
                    </Button>
                  ) : null}
                </div>
              </div>
            )}
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.adminCredentials")}
            icon={UserCog}
            iconTone="danger"
          >
            <Row label={t("pages.settings.oldUsername")}>
              <Input
                value={account.oldUsername}
                onChange={(e) => setAccount((a) => ({ ...a, oldUsername: e.target.value }))}
                autoComplete="username"
              />
            </Row>
            <Row label={t("pages.settings.currentPassword")}>
              <Input
                type="password"
                value={account.oldPassword}
                onChange={(e) => setAccount((a) => ({ ...a, oldPassword: e.target.value }))}
                autoComplete="current-password"
              />
            </Row>
            <Row label={t("pages.settings.newUsername")}>
              <Input
                value={account.newUsername}
                onChange={(e) => setAccount((a) => ({ ...a, newUsername: e.target.value }))}
                autoComplete="off"
              />
            </Row>
            <Row label={t("pages.settings.newPassword")}>
              <Input
                type="password"
                value={account.newPassword}
                onChange={(e) => setAccount((a) => ({ ...a, newPassword: e.target.value }))}
                autoComplete="new-password"
              />
            </Row>
            <Row label={t("pages.settings.actions")}>
              <Button type="button" variant="primary" onClick={() => void saveAccount()} className="!gap-2">
                <Save size={16} />
                {t("update")}
              </Button>
            </Row>
          </SettingsSection>
        </SettingsGrid>
      ) : null}

      {activeTab === "telegram" ? (
        <SettingsGrid>
          <SettingsSection
            title={t("pages.settings.sections.telegramConnection")}
            icon={Send}
            iconTone="info"
          >
            <Row label={t("pages.settings.telegramBotEnable")} hint={t("pages.settings.telegramBotEnableDesc")}>
              <Switch
                checked={form.tgBotEnable}
                onChange={(v) => patch("tgBotEnable", v)}
                ariaLabel={t("pages.settings.telegramBotEnable")}
              />
            </Row>
            <Row label={t("pages.settings.telegramToken")} hint={t("pages.settings.telegramTokenDesc")}>
              <Input value={form.tgBotToken} onChange={(e) => patch("tgBotToken", e.target.value)} autoComplete="off" />
            </Row>
            <Row label={t("pages.settings.telegramProxy")} hint={t("pages.settings.telegramProxyDesc")}>
              <Input value={form.tgBotProxy} onChange={(e) => patch("tgBotProxy", e.target.value)} />
            </Row>
            <Row label={t("pages.settings.telegramAPIServer")} hint={t("pages.settings.telegramAPIServerDesc")}>
              <Input value={form.tgBotAPIServer} onChange={(e) => patch("tgBotAPIServer", e.target.value)} />
            </Row>
          </SettingsSection>
          <SettingsSection
            title={t("pages.settings.sections.telegramNotifications")}
            icon={Bell}
            iconTone="warning"
          >
            <Row label={t("pages.settings.telegramChatId")} hint={t("pages.settings.telegramChatIdDesc")}>
              <Input value={form.tgBotChatId} onChange={(e) => patch("tgBotChatId", e.target.value)} />
            </Row>
            <Row label={t("pages.settings.telegramNotifyTime")} hint={t("pages.settings.telegramNotifyTimeDesc")}>
              <TgRunTimeField value={form.tgRunTime} onChange={(v) => patch("tgRunTime", v)} t={t} />
            </Row>
            <Row label={t("pages.settings.tgNotifyBackup")} hint={t("pages.settings.tgNotifyBackupDesc")}>
              <Switch
                checked={form.tgBotBackup}
                onChange={(v) => patch("tgBotBackup", v)}
                ariaLabel={t("pages.settings.tgNotifyBackup")}
              />
            </Row>
            <Row label={t("pages.settings.tgNotifyLogin")} hint={t("pages.settings.tgNotifyLoginDesc")}>
              <Switch
                checked={form.tgBotLoginNotify}
                onChange={(v) => patch("tgBotLoginNotify", v)}
                ariaLabel={t("pages.settings.tgNotifyLogin")}
              />
            </Row>
            <Row label={t("pages.settings.tgNotifyNodeCore")} hint={t("pages.settings.tgNotifyNodeCoreDesc")}>
              <Switch
                checked={form.tgBotNodeCoreNotify}
                onChange={(v) => patch("tgBotNodeCoreNotify", v)}
                ariaLabel={t("pages.settings.tgNotifyNodeCore")}
              />
            </Row>
            <Row label={t("pages.settings.tgNotifyCpu")} hint={t("pages.settings.tgNotifyCpuDesc")}>
              <Input
                type="number"
                value={form.tgCpu}
                onChange={(e) => patch("tgCpu", parseInt(e.target.value, 10) || 0)}
              />
            </Row>
            <Row label={t("pages.settings.telegramBotLanguage")}>
              <SelectNative value={form.tgLang} onChange={(e) => patch("tgLang", e.target.value)}>
                {!TG_BOT_LANGUAGE_OPTIONS.some((lang) => lang.value === form.tgLang) ? (
                  <option value={form.tgLang}>{form.tgLang}</option>
                ) : null}
                {TG_BOT_LANGUAGE_OPTIONS.map((lang) => (
                  <option key={lang.value} value={lang.value}>
                    {lang.label}
                  </option>
                ))}
              </SelectNative>
            </Row>
          </SettingsSection>
        </SettingsGrid>
      ) : null}

      {activeTab === "subscription" ? (
        <SettingsGrid>
          <SettingsSection
            title={t("pages.settings.sections.subOverview")}
            hint={envHint}
            icon={Link2}
            iconTone="accent"
          >
            <Row label={t("pages.settings.subEnable")} hint={t("pages.settings.subEnableDesc")} helpKey="settings.subEnable">
              <Switch
                checked={form.subEnable}
                onChange={(v) => patch("subEnable", v)}
                ariaLabel={t("pages.settings.subEnable")}
              />
            </Row>
            <Row label={t("pages.settings.subJsonEnable")}>
              <Switch
                checked={form.subJsonEnable}
                onChange={(v) => patch("subJsonEnable", v)}
                ariaLabel={t("pages.settings.subJsonEnable")}
              />
            </Row>
            <Row label={t("pages.settings.subListen")} hint={t("pages.settings.subListenDesc")} helpKey="settings.subListen">
              <Input value={form.subListen} onChange={(e) => patch("subListen", e.target.value)} />
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.subUriTitles")}
            icon={Type}
            iconTone="neutral"
          >
            <SectionAlert>
              <AlertBanner
                type="info"
                title={t("pages.settings.envOnlyNetworkTitle")}
                description={t("pages.settings.envOnlyNetworkDesc")}
              />
            </SectionAlert>
            <Row label={t("pages.settings.subURI")} hint={t("pages.settings.subURIDesc")} helpKey="settings.subUri">
              <Input
                value={form.subURI}
                onChange={(e) => patch("subURI", e.target.value)}
                placeholder={t("pages.settings.subURIPlaceholder")}
              />
            </Row>
            <Row
              label={t("pages.settings.subPageURI")}
              hint={t("pages.settings.subPageURIDesc")}
            >
              <Input
                value={form.subPageURI}
                onChange={(e) => patch("subPageURI", e.target.value)}
                placeholder={t("pages.settings.subPageURIPlaceholder")}
              />
            </Row>
            <Row label={t("pages.settings.subJsonPath")} hint={t("pages.settings.subJsonPathDesc")}>
              <Input value={form.subJsonPath} onChange={(e) => patch("subJsonPath", e.target.value)} placeholder="/json/" />
            </Row>
            <Row label={t("pages.settings.subJsonURI")} hint={t("pages.settings.subJsonURIDesc")}>
              <Input
                value={form.subJsonURI}
                onChange={(e) => patch("subJsonURI", e.target.value)}
                placeholder={t("pages.settings.subJsonURIPlaceholder")}
              />
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.subExternalTraffic")}
            icon={Webhook}
            iconTone="warning"
          >
            <Row label={t("pages.settings.externalTrafficInformEnable")} hint={t("pages.settings.externalTrafficInformEnableDesc")}>
              <Switch
                checked={form.externalTrafficInformEnable}
                onChange={(v) => patch("externalTrafficInformEnable", v)}
                ariaLabel={t("pages.settings.externalTrafficInformEnable")}
              />
            </Row>
            <Row label={t("pages.settings.externalTrafficInformURI")} hint={t("pages.settings.externalTrafficInformURIDesc")}>
              <Input value={form.externalTrafficInformURI} onChange={(e) => patch("externalTrafficInformURI", e.target.value)} />
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.subProvider")}
            icon={Tags}
            iconTone="accent"
          >
            <Row label={t("pages.settings.subProviderID")} hint={t("pages.settings.subProviderIDDesc")} helpKey="settings.subProviderId">
              <Input value={form.subProviderID} onChange={(e) => patch("subProviderID", e.target.value)} />
            </Row>
            <Row label={t("pages.settings.subProviderIDMethod")} hint={t("pages.settings.subProviderIDMethodDesc")}>
              <SelectNative
                value={form.subProviderIDMethod}
                onChange={(e) => patch("subProviderIDMethod", e.target.value)}
              >
                <option value="url">{t("pages.settings.subProviderIDMethodUrl")}</option>
                <option value="header">{t("pages.settings.subProviderIDMethodHeader")}</option>
                <option value="body">{t("pages.settings.subProviderIDMethodBody")}</option>
                <option value="none">{t("pages.settings.subProviderIDMethodNone")}</option>
              </SelectNative>
            </Row>
          </SettingsSection>

          <SettingsSection
            title={t("pages.settings.sections.subpageBuilder")}
            hint={t("pages.settings.sections.subpageBuilderHint")}
            icon={Palette}
            iconTone="accent"
            full
          >
            <div className="px-4 py-4">
              <SubscriptionBuilder />
            </div>
          </SettingsSection>
        </SettingsGrid>
      ) : null}

      {activeTab === "grafana" ? (
        <SettingsGrid>
          <SettingsSection
            title={t("pages.settings.sections.grafanaEndpoints")}
            hint={t("pages.settings.grafanaIntegrationEnabledDesc")}
            icon={BarChart3}
            iconTone="info"
          >
            <Row label={t("pages.settings.grafanaEnable")} hint={t("pages.settings.grafanaEnableDesc")}>
              <Switch
                checked={form.grafanaEnable}
                onChange={(v) => patch("grafanaEnable", v)}
                ariaLabel={t("pages.settings.grafanaEnable")}
              />
            </Row>
            <Row label={t("pages.settings.grafanaLokiUrl")} hint={t("pages.settings.grafanaLokiUrlDesc")}>
              <Input value={form.grafanaLokiUrl} onChange={(e) => patch("grafanaLokiUrl", e.target.value)} />
            </Row>
            <Row
              label={t("pages.settings.grafanaVictoriaMetricsUrl")}
              hint={t("pages.settings.grafanaVictoriaMetricsUrlDesc")}
            >
              <Input
                value={form.grafanaVictoriaMetricsUrl}
                onChange={(e) => patch("grafanaVictoriaMetricsUrl", e.target.value)}
              />
            </Row>
          </SettingsSection>
          <SettingsSection
            title={t("pages.settings.sections.grafanaExport")}
            icon={Download}
            iconTone="success"
          >
            <Row label={t("pages.settings.grafanaMetricsEndpoint")} hint={t("pages.settings.grafanaMetricsEndpointDesc")}>
              <code className="text-xs break-all text-[var(--fg-muted)]">{p("panel/metrics")}</code>
            </Row>
            <Row label={t("pages.settings.grafanaDashboard")} hint={t("pages.settings.grafanaDashboardDesc")}>
              <Button type="button" variant="secondary" className="!gap-2" onClick={downloadGrafana}>
                <Download size={16} />
                {t("download")}
              </Button>
            </Row>
          </SettingsSection>
        </SettingsGrid>
      ) : null}
    </>
  );

  return (
    <PageScaffold compact>
      <PageHeader
        title={t("menu.settings")}
        eyebrow={activeTabLabel}
        description={t("pages.settings.infoDesc")}
        icon={SettingsGearIcon}
        iconTone="neutral"
        actions={
          tabReadOnly ? null : (
            <div className="flex flex-wrap items-center gap-2">
              <Button variant="secondary" onClick={revert} disabled={!dirty} className="!gap-2">
                <RotateCcw size={16} />
                {t("reset")}
              </Button>
              <Button variant="primary" onClick={() => void save()} loading={saving} disabled={!dirty || saveBlocked} className="!gap-2">
                <Save size={16} />
                {t("pages.settings.save")}
              </Button>
            </div>
          )
        }
      />

      {hasConflicts ? (
        <div role="alert" className="mb-4 space-y-2 rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-2 text-sm text-[var(--fg)]">
          <p>
            {i18n.language.startsWith("ru")
              ? "Эти поля также изменились на сервере. Примите серверные значения и при необходимости внесите правки заново. Остальные правки сохранятся."
              : "These fields also changed on the server. Accept the server values and edit again if needed. Other draft changes will be kept."}
          </p>
          <p className="break-all font-mono">{draft?.conflicts.join(", ")}</p>
          <Button variant="secondary" onClick={() => setDraft((current) => current && acceptServerChanges(current))}>
            {i18n.language.startsWith("ru") ? "Принять значения сервера" : "Accept server values"}
          </Button>
        </div>
      ) : dirty ? (
        <div className="mb-4 rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-2 text-sm text-[var(--fg)]">
          {t("pages.settings.unsavedHint")}
        </div>
      ) : null}

      <div className="min-w-0">
        {tabNav}
        <div
          className="min-w-0"
          role="tabpanel"
          id={`settings-panel-${activeTab}`}
          aria-labelledby={`settings-tab-${activeTab}`}
        >
          {tabReadOnly && activeTab !== "security" ? (
            <>
              <p className="mb-3 rounded-xl border border-[var(--border)] bg-[var(--surface)] px-4 py-2 text-sm text-[var(--fg-muted)]">
                {t("rbac.readOnlyTab", { defaultValue: "Read-only: your role can view these settings but not change them." })}
              </p>
              <fieldset disabled className="m-0 min-w-0 border-0 p-0">
                {panelBody}
              </fieldset>
            </>
          ) : (
            panelBody
          )}
        </div>
      </div>

      <ConfirmDialog
        open={restartOpen}
        title={t("pages.settings.restartPanel")}
        description={t("pages.settings.restartPanelDesc")}
        confirmLabel={t("confirm")}
        cancelLabel={t("cancel")}
        danger
        loading={restartLoading}
        onCancel={() => setRestartOpen(false)}
        onConfirm={doRestart}
      />

      <ConfirmDialog
        open={multiConfirmOpen}
        title={t("pages.settings.multiNodeMode")}
        description={t("pages.settings.enableMultiNodeModeConfirm")}
        confirmLabel={t("confirm")}
        cancelLabel={t("cancel")}
        onCancel={() => setMultiConfirmOpen(false)}
        onConfirm={() => {
          patch("multiNodeMode", true);
          setMultiConfirmOpen(false);
        }}
      />

      <Modal
        open={twoFactorModalOpen}
        onClose={() => {
          if (!twoFactorSubmitting) {
            void postJson(panel("setting/twoFactor/cancel"), {});
            setTwoFactorModalOpen(false);
            setTwoFactorQrB64("");
            setTwoFactorSecret("");
            setTwoFactorCodeInput("");
          }
        }}
        title={t("pages.settings.security.twoFactorModalSetTitle")}
        width={440}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="secondary"
              disabled={twoFactorSubmitting || twoFactorBusy}
              onClick={() => {
                void postJson(panel("setting/twoFactor/cancel"), {});
                setTwoFactorModalOpen(false);
                setTwoFactorQrB64("");
                setTwoFactorSecret("");
                setTwoFactorCodeInput("");
              }}
            >
              {t("cancel")}
            </Button>
            <Button
              type="button"
              variant="primary"
              loading={twoFactorSubmitting}
              disabled={twoFactorBusy || !twoFactorSecret}
              onClick={() => {
                void (async () => {
                  setTwoFactorSubmitting(true);
                  const r = await postJson(
                    panel("setting/twoFactor/complete"),
                    { code: twoFactorCodeInput.trim() },
                    true,
                  );
                  setTwoFactorSubmitting(false);
                  if (r.success) {
                    toast.success(r.msg || t("pages.settings.security.twoFactorModalSetSuccess"));
                    setTwoFactorModalOpen(false);
                    setTwoFactorQrB64("");
                    setTwoFactorSecret("");
                    setTwoFactorCodeInput("");
                    const codes = (r.obj as { recoveryCodes?: string[] } | undefined)?.recoveryCodes;
                    if (codes?.length) setRecoveryCodes(codes);
                    await reloadMe();
                    await load();
                  } else {
                    toast.error(r.msg || t("pages.settings.security.twoFactorModalError"));
                  }
                })();
              }}
            >
              {t("confirm")}
            </Button>
          </div>
        }
      >
        <div className={`space-y-4 px-5 py-4 ${twoFactorBusy ? "pointer-events-none opacity-60" : ""}`}>
          <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.security.twoFactorModalSteps")}</p>
          {twoFactorBusy ? (
            <div className="flex justify-center py-8">
              <Spinner size={36} />
            </div>
          ) : (
            <>
              <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.security.twoFactorModalFirstStep")}</p>
              {twoFactorQrB64 ? (
                <div className="flex justify-center">
                  {/* eslint-disable-next-line @next/next/no-img-element */}
                  <img
                    src={`data:image/png;base64,${twoFactorQrB64}`}
                    width={200}
                    height={200}
                    alt=""
                    className="rounded-lg border border-[var(--border)] bg-white p-1"
                  />
                </div>
              ) : null}
              {twoFactorSecret ? (
                <div>
                  <label className="mb-1.5 block text-xs font-medium text-[var(--fg-muted)]">
                    {t("pages.settings.security.twoFactor")}
                  </label>
                  <Input value={twoFactorSecret} readOnly className="font-mono text-sm" />
                </div>
              ) : null}
              <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.security.twoFactorModalSecondStep")}</p>
              <Input
                value={twoFactorCodeInput}
                onChange={(e) => setTwoFactorCodeInput(e.target.value)}
                autoComplete="one-time-code"
                placeholder={t("twoFactorCode")}
                inputMode="numeric"
              />
            </>
          )}
        </div>
      </Modal>

      {recoveryCodes ? <RecoveryCodesModal codes={recoveryCodes} onClose={() => setRecoveryCodes(null)} /> : null}

      <Modal
        open={twoFactorDisableOpen}
        onClose={() => {
          if (!twoFactorDisableLoading) setTwoFactorDisableOpen(false);
        }}
        title={t("pages.settings.security.twoFactorModalDeleteTitle")}
        width={420}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="secondary"
              disabled={twoFactorDisableLoading}
              onClick={() => setTwoFactorDisableOpen(false)}
            >
              {t("cancel")}
            </Button>
            <Button
              type="button"
              variant="danger"
              loading={twoFactorDisableLoading}
              disabled={!twoFactorDisableCode.trim()}
              onClick={() => {
                void (async () => {
                  setTwoFactorDisableLoading(true);
                  const r = await postJson(panel("setting/twoFactor/disable"), { code: twoFactorDisableCode.trim() }, true);
                  setTwoFactorDisableLoading(false);
                  if (r.success) {
                    setTwoFactorDisableOpen(false);
                    toast.success(r.msg || t("pages.settings.security.twoFactorModalDeleteSuccess"));
                    await reloadMe();
                    await load();
                  } else {
                    toast.error(r.msg || t("pages.settings.security.twoFactorModalError"));
                  }
                })();
              }}
            >
              {t("pages.settings.security.twoFactorDisable")}
            </Button>
          </div>
        }
      >
        <div className="space-y-3 px-5 py-4">
          <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.security.twoFactorDisableConfirm")}</p>
          <Input
            value={twoFactorDisableCode}
            onChange={(e) => setTwoFactorDisableCode(e.target.value)}
            autoComplete="one-time-code"
            placeholder={t("twoFactorCode")}
            inputMode="numeric"
          />
        </div>
      </Modal>

      <Modal
        open={apiTokenModalOpen}
        onClose={() => {
          setApiTokenModalOpen(false);
          setApiTokenModalValue("");
        }}
        title={t("pages.settings.security.apiTokenModalTitle")}
        width={480}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <Button
              type="button"
              variant="primary"
              onClick={() => {
                if (!apiTokenModalValue) {
                  return;
                }
                void copyTextToClipboard(apiTokenModalValue)
                  .then(() => {
                    toast.success(t("copySuccess"));
                  })
                  .catch(() => {
                    toast.error(t("fail"));
                  });
              }}
            >
              {t("copy")}
            </Button>
            <Button
              type="button"
              variant="secondary"
              onClick={() => {
                setApiTokenModalOpen(false);
                setApiTokenModalValue("");
              }}
            >
              {t("close")}
            </Button>
          </div>
        }
      >
        <div className="space-y-3 px-5 py-4">
          <p className="text-sm text-[var(--fg-muted)]">{t("pages.settings.security.apiTokenModalHint")}</p>
          <Input value={apiTokenModalValue} readOnly className="font-mono text-xs" />
        </div>
      </Modal>

      <Modal
        open={secretPathsResult != null}
        onClose={() => setSecretPathsResult(null)}
        title={t("pages.settings.secretPathsModalTitle")}
        width={520}
        footer={
          <Button type="button" variant="secondary" onClick={() => setSecretPathsResult(null)}>
            {t("close")}
          </Button>
        }
      >
        {secretPathsResult ? (
          <div className="space-y-4 px-5 py-4 text-sm">
            <p className="text-[var(--fg-muted)]">{t("pages.settings.secretPathsModalHint")}</p>
            <div>
              <div className="mb-1 text-xs font-medium text-[var(--fg-muted)]">
                {t("pages.settings.secretPathsPanelLoginUrl")}
              </div>
              <code className="block break-all rounded-lg border border-[var(--border)] bg-[var(--bg-muted)]/40 px-3 py-2 font-mono text-xs">
                {typeof window !== "undefined"
                  ? `${window.location.origin}${secretPathsResult.webBasePath}`
                  : secretPathsResult.webBasePath}
              </code>
            </div>
            <div>
              <div className="mb-1 text-xs font-medium text-[var(--fg-muted)]">
                {t("pages.settings.secretPathsSubPrefix")}
              </div>
              <code className="block break-all rounded-lg border border-[var(--border)] bg-[var(--bg-muted)]/40 px-3 py-2 font-mono text-xs">
                {secretPathsResult.subPath}
              </code>
            </div>
            <AlertBanner
              type="warning"
              title={t("pages.settings.secretPathsRestartTitle")}
              description={t("pages.settings.secretPathsRestartDesc")}
            />
          </div>
        ) : null}
      </Modal>

      <ConfirmDialog
        open={sessionRevokeTarget !== null}
        title={
          sessionRevokeTarget === "others"
            ? t("pages.settings.security.sessionsEndOthers", { defaultValue: "End all other sessions" })
            : t("pages.settings.security.sessionsEnd", { defaultValue: "End session" })
        }
        description={t("pages.settings.security.sessionsConfirmEnd", {
          defaultValue: "The selected browser will be signed out and must log in again.",
        })}
        confirmLabel={t("pages.settings.security.sessionsEnd", { defaultValue: "End session" })}
        cancelLabel={t("cancel")}
        danger
        loading={sessionRevoking}
        onCancel={() => setSessionRevokeTarget(null)}
        onConfirm={() => {
          void (async () => {
            const target = sessionRevokeTarget;
            if (target === null) return;
            setSessionRevoking(true);
            const r =
              target === "others"
                ? await postJson(panel("setting/sessions/revokeOthers"))
                : await postJson(panel("setting/sessions/revoke"), { id: target.id }, true);
            setSessionRevoking(false);
            setSessionRevokeTarget(null);
            if (r.success) {
              toast.success(r.msg || t("success"));
              await loadLoginSessions();
            } else {
              toast.error(r.msg || t("fail"));
            }
          })();
        }}
      />

      <ConfirmDialog
        open={apiTokenRevokeOpen}
        title={t("pages.settings.security.apiTokenRevoke")}
        description={t("pages.settings.security.apiTokenConfirmRevoke")}
        confirmLabel={t("pages.settings.security.apiTokenRevoke")}
        cancelLabel={t("cancel")}
        danger
        loading={apiTokenRevoking}
        onCancel={() => {
          setApiTokenRevokeOpen(false);
          setApiTokenRevokeId(null);
        }}
        onConfirm={() => {
          void (async () => {
            if (apiTokenRevokeId == null) return;
            setApiTokenRevoking(true);
            const r = await postJson(panel("api/tokens/revoke"), { id: apiTokenRevokeId }, true);
            setApiTokenRevoking(false);
            setApiTokenRevokeOpen(false);
            setApiTokenRevokeId(null);
            if (r.success) {
              toast.success(r.msg || t("success"));
              await loadApiTokens();
            } else {
              toast.error(r.msg || t("pages.settings.security.apiTokenRevokeError"));
            }
          })();
        }}
      />
    </PageScaffold>
  );
}
