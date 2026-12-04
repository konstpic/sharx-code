"use client";

import { usePathname } from "next/navigation";
import { useEffect, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Spinner } from "@/components/ui";
import { getJson } from "@/lib/api";
import { linkP, panel } from "@/lib/paths";
import { useRbac } from "@/lib/rbac";

export default function NodesLayout({ children }: { children: ReactNode }) {
  const { t } = useTranslation();
  const { can, loading } = useRbac();
  const pathname = usePathname();
  const [mode, setMode] = useState<"loading" | "enabled" | "error">("loading");
  const destination = can("settings:read")
    ? linkP("panel/settings/general") + "#multi-node-mode"
    : linkP("panel/settings/security");

  useEffect(() => {
    if (loading) return;
    let revision = 0;
    const leave = () => {
      revision++;
      setMode("loading");
      window.location.replace(destination);
    };
    const check = async () => {
      const current = ++revision;
      try {
        const response = await getJson<{ multiNodeMode: boolean }>(panel("setting/deploymentMode"));
        if (current !== revision) return;
        if (!response.success || typeof response.obj?.multiNodeMode !== "boolean") {
          setMode("error");
        } else if (response.obj.multiNodeMode) {
          setMode("enabled");
        } else {
          leave();
        }
      } catch {
        if (current === revision) setMode("error");
      }
    };
    void check();
    window.addEventListener("sharx:multi-node-disabled", leave);
    window.addEventListener("focus", check);
    window.addEventListener("sharx:assistant-refresh", check);
    return () => {
      revision++;
      window.removeEventListener("sharx:multi-node-disabled", leave);
      window.removeEventListener("focus", check);
      window.removeEventListener("sharx:assistant-refresh", check);
    };
  }, [loading, destination, pathname]);

  if (mode === "enabled") return <>{children}</>;
  return (
    <div role="status" className="flex min-h-[40vh] items-center justify-center">
      {mode === "error" ? t("pages.settings.toasts.getSettings") : <Spinner />}
    </div>
  );
}
