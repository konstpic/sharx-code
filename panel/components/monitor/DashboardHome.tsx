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
import { activateMonitor } from "@/lib/dashboardOptIn";
import { readWorkspace } from "@/lib/dashboardWorkspaceIO";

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
      if (active) setView(value === "" ? "ask" : "boards");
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
          ? "Сначала выберите макет главной страницы."
          : "First choose a dashboard layout.",
      });
    window.addEventListener(dashboardRequestEvent, handle);
    return () => window.removeEventListener(dashboardRequestEvent, handle);
  }, [view, ru]);
  async function choose(next: View) {
    if (locked.current) return;
    locked.current = true;
    setBusy(true);
    try {
      if (next === "monitor") {
        const current = await readWorkspace();
        const updated = activateMonitor(
          current,
          t("pages.builder.presets.name_monitor"),
        );
        if (!updated) {
          toast.error(
            tr(
              "Уже есть 12 дашбордов. Освободите место в конструкторе, чтобы добавить новый.",
              "You have 12 dashboards. Free up a slot in the builder first.",
            ),
          );
          return;
        }
        if (
          updated !== current &&
          !(await setUiPref("dashboardWorkspace", JSON.stringify(updated)))
        )
          throw new Error();
      }
      // The active board is already committed. A failed prompt marker
      // must not offer to keep a previous board that is no longer active.
      if (!(await setUiPref("dashboardView", next))) {
        toast.error(
          tr(
            "Дашборд открыт. При следующем входе панель может снова спросить о выборе макета.",
            "Dashboard opened. You may be asked to choose a layout again next time.",
          ),
        );
      }
      setView("boards");
    } catch {
      toast.error(
        tr(
          "Не удалось сохранить выбор главной страницы. Попробуйте ещё раз.",
          "Could not save your dashboard choice. Please try again.",
        ),
      );
      if (next === "boards") setView("boards");
    } finally {
      setBusy(false);
      locked.current = false;
    }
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
              "Добавим макет «Обзор сети» с графиками трафика и нагрузки. В конструкторе вы сможете перемещать плитки, менять их размер и вид графиков.",
              "Add a Network overview layout with traffic and resource charts. Move and resize tiles and choose chart styles in the builder.",
            )}
          </p>
          <p className="text-[var(--fg-muted)]">
            {tr(
              "Ваши макеты и настройки сохранятся. Переключаться между дашбордами можно прямо на главной.",
              "Your layouts and settings are kept. Switch between dashboards on your home page.",
            )}
          </p>
        </div>
      </Modal>
    );
  return (
    <>
      <SecurityNotice />
      <Boards />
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
