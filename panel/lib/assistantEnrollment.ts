import { linkP } from "@/lib/paths";
import { followAssistantPage } from "./assistantNavigation";

export type NodeEnrollmentDraft = { name?: string; address?: string };
export const nodeEnrollmentEvent = "sharx:assistant-node-enrollment";

function storageKey(userId: number) {
  return `sharx:node-enrollment:${linkP("panel/nodes")}:${userId}`;
}

export function openNodeEnrollment(userId: number, draft: NodeEnrollmentDraft) {
  try {
    sessionStorage.setItem(storageKey(userId), JSON.stringify({
      draft: { name: draft.name, address: draft.address },
      expires: Date.now() + 30000,
    }));
  } catch {
    // When storage is unavailable, the operator can still open the native wizard.
  }
  if (window.location.pathname.replace(/\/$/, "") === linkP("panel/nodes").replace(/\/$/, "")) {
    window.dispatchEvent(new CustomEvent(nodeEnrollmentEvent, { detail: userId }));
  } else {
    followAssistantPage("panel/nodes");
  }
}

export function takeNodeEnrollment(userId: number): NodeEnrollmentDraft | null {
  try {
    const key = storageKey(userId);
    const raw = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    if (!raw) return null;
    const saved = JSON.parse(raw);
    if (!(saved.expires > Date.now()) || !saved.draft || typeof saved.draft !== "object") return null;
    const { name, address } = saved.draft;
    // Only copy public wizard fields. The handoff cannot submit the form or select SSH.
    return {
      name: typeof name === "string" && name.length <= 50 ? name : undefined,
      address: typeof address === "string" && address.length <= 300 ? address : undefined,
    };
  } catch {
    return null;
  }
}

// URL.port drops explicit :80/:443. Keep the port the operator actually supplied.
export function nodeEnrollmentFields(draft: NodeEnrollmentDraft) {
  const name = draft.name ?? "";
  const parts = /^(https?):\/\/(\[[a-f\d:]+\]|[a-z\d][a-z\d.-]*):(\d{1,5})$/i.exec(draft.address ?? "");
  if (!parts || Number(parts[3]) < 1 || Number(parts[3]) > 65535) return { name };
  return { name, host: parts[2], port: parts[3], useTls: parts[1] === "https" };
}
