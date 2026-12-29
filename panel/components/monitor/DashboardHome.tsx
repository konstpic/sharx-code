"use client";
import { useEffect, useRef, useState } from "react";
import dynamic from "next/dynamic";
import { useTranslation } from "react-i18next";
import { ChartSpline, LayoutGrid, Network, Server } from "lucide-react";
import {
  AlertBanner,
  Button,
  CheckboxField,
  Modal,
  Spinner,
  useToast,
} from "@/components/ui";
import { getUiPref, setUiPref } from "@/lib/uiPrefs";
import { useRbac } from "@/lib/rbac";
import {
  dashboardRequestEvent,
  type DashboardRequest,
} from "@/lib/assistantDashboardEvents";
import { Monitor } from "./Monitor";

function Loading() {
  return (
    <div
      data-dashboard-choice-pending
      className="grid min-h-[48vh] place-content-center"
    >
      <Spinner />
    </div>
  );
}
const Boards = dynamic(
  () => import("@/components/DashboardPage").then((m) => m.DashboardPage),
  { loading: Loading },
);
type View = "boards" | "monitor";

export function DashboardHome() {
  const { me } = useRbac();
  return me ? <Choice key={me.userId} /> : <Loading />;
}

function Choice() {
  const [view, setView] = useState<View | "loading" | "ask">("loading");
  const [busy, setBusy] = useState(false);
  const locked = useRef(false);
  const toast = useToast();
  const { t, i18n } = useTranslation();
  const ru = i18n.language.startsWith("ru");
  const tr = (r: string, en: string) => (ru ? r : en);
  useEffect(() => {
    let active = true;
    void getUiPref("dashboardView").then((value) => {
      if (active)
        setView(
          value === "" ? "ask" : value === "monitor" ? "monitor" : "boards",
        );
    });
    return () => {
      active = false;
    };
  }, []);
  useEffect(() => {
    if (view === "boards") return;
    const handle = (e: Event) =>
      (e as CustomEvent<DashboardRequest>).detail.accept({
        text: ru
          ? "Откройте «Мои дашборды» для работы с конструктором."
          : "Open My dashboards to edit boards.",
      });
    window.addEventListener(dashboardRequestEvent, handle);
    return () => window.removeEventListener(dashboardRequestEvent, handle);
  }, [view, ru]);
  async function choose(next: View) {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    const saved = await setUiPref("dashboardView", next);
    if (saved) setView(next);
    else {
      toast.error(
        tr(
          "Не удалось сохранить выбор главной страницы. Попробуйте ещё раз.",
          "Could not save your dashboard choice. Please try again.",
        ),
      );
      if (view === "ask" && next === "boards") setView("boards");
    }
    setBusy(false);
    locked.current = false;
  }
  if (view === "loading") return <Loading />;
  if (view === "ask")
    return (
      <Modal
        open
        onClose={() => void choose("boards")}
        assistantManual
        width={530}
        closable={!busy}
        closeOnEscape={!busy}
        title={tr(
          "Сделать мониторинг главным дашбордом?",
          "Make monitoring your main dashboard?",
        )}
        footer={
          <div className="flex flex-wrap justify-end gap-3">
            <Button
              autoFocus
              disabled={busy}
              onClick={() => void choose("boards")}
            >
              <LayoutGrid size={16} />
              {tr("Оставить мой макет", "Keep my layout")}
            </Button>
            <Button
              variant="primary"
              loading={busy}
              onClick={() => void choose("monitor")}
            >
              {tr("Включить мониторинг", "Use monitoring")}
            </Button>
          </div>
        }
      >
        <div className="space-y-4 text-sm leading-relaxed text-[var(--fg)]">
          <div
            className="flex items-center justify-center gap-3 rounded-xl border border-[var(--border)] bg-[var(--surface)] p-5 text-[var(--accent)]"
            aria-hidden
          >
            <ChartSpline size={36} />
            <div className="w-10 border-t border-dashed border-current" />
            <Network size={36} />
            <div className="w-10 border-t border-dashed border-current" />
            <Server size={36} />
          </div>
          <p>
            {tr(
              "На главной появятся графики трафика и нагрузки. Если у вас есть доступ к нодам, можно будет открыть сервер прямо со схемы сети.",
              "See traffic and resource charts on your home page. With node access, open any server directly from the network diagram.",
            )}
          </p>
          <p className="text-[var(--fg-muted)]">
            {tr(
              "Ваши макеты и настройки останутся в разделе «Мои дашборды». Вернуться к ним и конструктору можно в любой момент.",
              "Your layouts and settings stay in My dashboards. You can return to them and the builder at any time.",
            )}
          </p>
        </div>
      </Modal>
    );
  return (
    <>
      <SecurityNotice />
      {view === "boards" ? (
        <Boards onMonitor={() => void choose("monitor")} switching={busy} />
      ) : (
        <Monitor
          ru={ru}
          title={t("menu.monitor")}
          onBoards={() => void choose("boards")}
          switching={busy}
        />
      )}
    </>
  );
}

function SecurityNotice() {
  const { t } = useTranslation();
  const [showSec, setShowSec] = useState(false);
  const [dontSec, setDontSec] = useState(false);
  useEffect(() => {
    (async () => {
      const hidden = (await getUiPref("hideSecAlert")) === "true";
      if (hidden) return;
      if (window.location.protocol !== "https:") setShowSec(true);
    })();
  }, []);

  return (
    <div className="px-4 sm:px-6 lg:px-8">
      {" "}
      {showSec && (
        <AlertBanner
          type="error"
          title={t("secAlertTitle")}
          onClose={() => {
            if (dontSec) {
              void setUiPref("hideSecAlert", "true");
            }
            setShowSec(false);
          }}
          description={
            <div>
              {t("secAlertSsl")}
              <div className="mt-3">
                <CheckboxField
                  label={t("dontShowAgain")}
                  checked={dontSec}
                  onChange={(e) => setDontSec(e.target.checked)}
                />
              </div>
            </div>
          }
          className="mb-4"
        />
      )}
    </div>
  );
}
