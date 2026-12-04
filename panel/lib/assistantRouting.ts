type RoutingStep = { tool: string; [key: string]: unknown };
type T = (key: string, options?: Record<string, unknown>) => string;
export const routingEditorEvent = "sharx:assistant-routing";
type RoutingEditor = { scope: "template" | "profile"; profileId?: number };

export function assistantRoutingTarget(
  step: RoutingStep,
): RoutingEditor | undefined {
  if (step.tool !== "add_routing_rule") return;
  if (step.routingScope === "template") return { scope: "template" };
  if (
    step.routingScope === "profile" &&
    typeof step.profileId === "number" &&
    Number.isSafeInteger(step.profileId) &&
    step.profileId > 0
  )
    return { scope: "profile", profileId: step.profileId };
}

export function routingPage(target: RoutingEditor) {
  return target.scope === "profile" ? "xray-core-config-profiles" : "xray";
}

export function routingPreview(step: RoutingStep, t: T) {
  const target = assistantRoutingTarget(step);
  if (!target) return [];
  const lines = [
    target.scope === "profile"
      ? t("assistant.routing.profile", { id: target.profileId })
      : t("assistant.routing.template"),
    t("assistant.routing.position", { position: step.position }),
  ];
  for (const field of ["domains", "ips", "protocols"]) {
    if (Array.isArray(step[field]) && step[field].length)
      lines.push(
        t("assistant.routing." + field, { values: step[field].join(", ") }),
      );
  }
  if (step.outboundTag)
    lines.push(t("assistant.routing.outbound", { tag: step.outboundTag }));
  if (step.balancerTag)
    lines.push(t("assistant.routing.balancer", { tag: step.balancerTag }));
  return [
    ...lines,
    t(
      step.apply === true
        ? "assistant.routing.apply"
        : "assistant.routing.save",
    ),
  ];
}

export function routingResult(detail: string, t: T) {
  try {
    const result = JSON.parse(detail);
    if (
      !result ||
      result.saved !== true ||
      !Number.isSafeInteger(result.position) ||
      result.position < 1
    )
      return detail;
    const saved = t("assistant.routing.saved", { position: result.position });
    const statuses = [
      "not_requested",
      "local_verified",
      "local_started",
      "workers_acknowledged",
      "no_assigned_workers",
    ];
    if (!statuses.includes(result.applyStatus)) return saved;
    if (
      result.applyStatus === "workers_acknowledged" &&
      (!Number.isSafeInteger(result.workers) || result.workers < 1)
    )
      return saved;
    return (
      saved +
      " " +
      t("assistant.routing." + result.applyStatus, { workers: result.workers })
    );
  } catch {
    const partial = /^Routing rule saved at position (\d+)\. ([\s\S]+)$/.exec(
      detail,
    );
    return partial
      ? t("assistant.routing.saved", { position: Number(partial[1]) }) +
          " " +
          partial[2]
      : detail;
  }
}

export function showRoutingEditor(target: RoutingEditor, refresh = false) {
  window.dispatchEvent(
    new CustomEvent(routingEditorEvent, { detail: { ...target, refresh } }),
  );
}
export type RoutingEditorEvent = CustomEvent<
  RoutingEditor & { refresh: boolean }
>;
