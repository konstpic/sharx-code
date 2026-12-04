import { panel } from "@/lib/paths";
import { postJson } from "@/lib/api";
import { type SharxSubpageConfigV2 } from "@/lib/sharxSubpageConfig";
import { isPristineDefault, wowDoc } from "@/lib/subLayout/wow";
import type { LayoutDoc } from "@/lib/subLayout/types";
import { insertNode, newNode, normalizeDoc } from "@/lib/subLayout/tree";

export function subscriptionDesignerDocument(config: SharxSubpageConfigV2): LayoutDoc {
  const raw = (config as { layout?: unknown }).layout;
  return (raw ? normalizeDoc(raw) : null) ?? {
    ...wowDoc(typeof document === "undefined" ? "en" : document.documentElement.lang),
    enabled: isPristineDefault(config),
  };
}

export async function saveSubscriptionText(uuid: string, original: string, config: SharxSubpageConfigV2, text: string) {
  const document = subscriptionDesignerDocument(config);
  const root = document.nodes[document.root];
  const node = newNode("text", { props: { text } });
  const layout = insertNode(document, root.id, root.children?.length ?? 0, node);
  const stored = JSON.parse(original);
  const base = stored.schemaVersion === "sharx-v2" ? stored : { ...stored, ...config };
  const result = await postJson(panel("setting/subscriptionPageConfig/save"), {
    uuid,
    previousConfig: original,
    // Preserve unrecognized settings; the reviewed change affects only the layout.
    configJson: JSON.stringify({ ...base, layout }),
  }, true);
  if (!result.success) throw new Error(result.msg);
  const saved = await postJson<{ configJson: string }>(panel("setting/subscriptionPageConfig/get"), { uuid });
  if (!saved.success) throw new Error(saved.msg);
  const readback = normalizeDoc(JSON.parse(saved.obj.configJson).layout);
  if (readback?.nodes[node.id]?.props.text !== text || !readback.nodes[readback.root].children?.includes(node.id)) {
    throw new Error("Could not verify the saved subscription page text");
  }
  return saved.obj.configJson;
}
