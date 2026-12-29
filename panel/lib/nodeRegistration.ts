import type { AxiosError } from "axios";
import { postJson } from "@/lib/api";
import { panel } from "@/lib/paths";

// A node ID already exists here. Handle verification failures locally so a
// rejected request can never be mistaken for a failed node/add operation.
export async function verifyRegisteredNode(nodeId: number, wait: (ms: number) => Promise<void>) {
  const path = panel(`node/check/${nodeId}`);
  for (let attempt = 0; ; attempt++) {
    try {
      return await postJson(path, {}, true);
    } catch (error) {
      const response = (error as AxiosError<{ msg?: string }> | undefined)?.response;
      const delay = Number(response?.headers?.["retry-after"] ?? 10);
      // The panel sends a delay in seconds. Retry once, keeping the wizard
      // busy. A repeated refusal leaves a manual retry for the same node.
      if (attempt === 0 && response?.status === 429 && delay >= 0 && delay <= 60) {
        await wait(delay * 1000);
        continue;
      }
      return { success: false, msg: response?.data?.msg };
    }
  }
}
