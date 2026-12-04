import { stripBasePath } from "./paths";

const pageIds = new Set(
  "dashboard inbounds clients clients/statistics hosts bundles groups nodes nodes/balancers nodes/geography nodes/statistics nodes/mesh outbounds xray xray/geo xray-core-config-profiles settings/general settings/security settings/telegram settings/subscription settings/grafana access db-inspector api-docs sub".split(
    " ",
  ),
);

export function assistantPage(path: string) {
  const clean = stripBasePath(path);
  if (clean === "/panel") return "dashboard";
  if (clean === "/panel/settings") return "settings/general";
  if (!clean.startsWith("/panel/")) return "";
  const id = clean.slice("/panel/".length);
  return pageIds.has(id) ? id : "";
}

export function assistantPages(ids: readonly string[]) {
  return [...new Set(ids.filter((id) => pageIds.has(id)))];
}

export function assistantPath(id: string) {
  if (!pageIds.has(id)) return null;
  return id === "dashboard" ? "panel" : "panel/" + id;
}

type Bundle = Record<string, unknown>;

// Only labels supplied by the UI's translation catalog can cross the provider boundary.
// Dynamic names, node responses, input values, URLs, and text elsewhere on the page stay local.
export function assistantLabels(bundles: readonly Bundle[]) {
  const labels = new Map<string, string[]>();
  for (const bundle of bundles) {
    for (const [key, value] of Object.entries(bundle)) {
      if (
        typeof value !== "string" ||
        value.length > 78 ||
        /[\n\r{}<>]/.test(value)
      )
        continue;
      const label = value.trim();
      if (!label || key.startsWith("assistant.")) continue;
      const keys = labels.get(label) ?? [];
      if (!keys.includes(key)) keys.push(key);
      labels.set(label, keys);
    }
  }
  return labels;
}

const ordinaryPages = new Set([
  "groups",
  "bundles",
  "hosts",
  "clients",
  "inbounds",
  "nodes",
  "nodes/balancers",
  "xray-core-config-profiles",
]);
const navigationKey =
  /^(?:back|close|cancel|search|filter|expand|collapse|info|pages\.help\.sectionAbout)$/;
// These native buttons open editors. The separate Create/Save buttons in their dialogs
// remain ordinary controls and are never described to the planner as opening a form.
type EditorAction = "open-create" | "open-edit";
const editorKeys: Record<string, { create: string[]; edit: string[] }> = {
  groups: {
    create: ["pages.groups.addGroup"],
    edit: ["pages.groups.editGroup"],
  },
  bundles: {
    create: ["pages.bundles.add"],
    edit: ["pages.bundles.editTitle", "edit"],
  },
  hosts: {
    create: ["pages.hosts.addHost"],
    edit: ["pages.hosts.editHost", "edit"],
  },
  clients: {
    create: ["pages.clients.addClient"],
    edit: ["pages.clients.editClient"],
  },
  inbounds: {
    create: ["pages.inbounds.addInbound"],
    edit: ["pages.inbounds.editInbound"],
  },
  nodes: { create: ["pages.nodes.addNode"], edit: ["pages.nodes.editNode"] },
  "nodes/balancers": {
    create: ["pages.balancers.add", "pages.balancers.addPool"],
    edit: ["edit"],
  },
  access: {
    create: ["rbac.addUser", "rbac.addRole", "rbac.orgs.add"],
    edit: ["rbac.editUser", "rbac.orgs.edit"],
  },
  "xray-core-config-profiles": {
    create: ["pages.xrayCoreConfigProfiles.addProfile"],
    edit: ["pages.xrayCoreConfigProfiles.editProfile", "edit"],
  },
};

export function assistantEditorAction(
  page: string,
  keys: string[],
): EditorAction | undefined {
  const editors = editorKeys[page];
  if (!editors) return;
  if (keys.some((key) => editors.create.includes(key))) return "open-create";
  if (keys.some((key) => editors.edit.includes(key))) return "open-edit";
}
const ordinaryFormTitles = new Set([
  "pages.groups.addGroup",
  "pages.bundles.add",
  "pages.bundles.editTitle",
  "pages.hosts.addHost",
  "pages.hosts.editHost",
  "pages.xrayCoreConfigProfiles.addProfile",
  "pages.balancers.add",
  "pages.balancers.editTitle",
]);
const searchKey =
  /(?:^|\.)(?:search|searchPlaceholder|searchNodes|searchClients|filterTag|filterPort|nameFilter)$/i;
const fieldKey =
  /(?:^|\.)(?:name|groupName|groupDescription|enterGroupName|enterGroupDescription|clientName|hostName|bundleName|remark|description|descriptionField|comment|search|searchPlaceholder|filterPort|port|pageSize|limit|protocol|network)$/i;
const sensitiveKey =
  /password|secret|ssh|credential|private|token|keyfile|apikey|sql|monaco|jsoneditor|rawconfig|hostname|url|certificate|pairing|authmode|install|recovery/i;

type NativeControl =
  | HTMLButtonElement
  | HTMLInputElement
  | HTMLSelectElement
  | HTMLTextAreaElement;
type Kind = "button" | "field" | "select" | "toggle" | "manual";
type Entry = {
  element: NativeControl;
  label: string;
  kind: Kind;
  editor?: EditorAction;
  choices: string[];
  terminal: boolean;
};
export type AssistantCapture = {
  page: string;
  root: Element | null;
  location: string;
  entries: Entry[];
  screen: {
    page: string;
    pages: string[];
    controls: string[];
    dialog?: string;
  };
};
type Labels = ReturnType<typeof assistantLabels>;

function visible(element: HTMLElement) {
  if (
    element.closest('[hidden],[inert],[aria-hidden="true"]') ||
    !element.getClientRects().length
  )
    return false;
  const style = window.getComputedStyle(element);
  return style.visibility === "visible" && style.display !== "none";
}

function nativeRoot() {
  const dialogs = Array.from(
    document.querySelectorAll<HTMLElement>('[role="dialog"]'),
  ).filter((d) => !d.closest("[data-assistant-dock]") && visible(d));
  return dialogs.at(-1) ?? document.querySelector<HTMLElement>("main");
}

function knownLabel(element: NativeControl, labels: Labels) {
  const candidates = [
    element.getAttribute("aria-label"),
    element.getAttribute("title"),
  ];
  const labelledBy = element.getAttribute("aria-labelledby");
  if (labelledBy)
    candidates.push(document.getElementById(labelledBy)?.textContent ?? null);
  if (
    !(element instanceof HTMLButtonElement) &&
    element.previousElementSibling?.matches("label")
  ) {
    candidates.push(element.previousElementSibling.textContent);
  }
  const ownLabel = element.labels?.[0];
  if (ownLabel) {
    candidates.push(
      ownLabel.textContent,
      ownLabel.querySelector("span")?.textContent ?? null,
    );
    for (const child of ownLabel.childNodes) {
      if (child.nodeType === Node.TEXT_NODE) candidates.push(child.textContent);
    }
  }
  if (element instanceof HTMLButtonElement)
    candidates.push(element.textContent);
  else candidates.push(element.getAttribute("placeholder"));
  for (const candidate of candidates) {
    const text = candidate
      ?.trim()
      .replace(/\s*\*$/, "")
      .trim();
    if (text && labels.has(text)) return text;
  }
  return "";
}

function plainField(element: NativeControl, keys: string[]) {
  if (
    keys.some((key) => sensitiveKey.test(key)) ||
    !keys.some((key) => fieldKey.test(key) || searchKey.test(key))
  )
    return false;
  if (
    sensitiveKey.test(
      [element.id, element.name, element.getAttribute("autocomplete")].join(
        " ",
      ),
    )
  )
    return false;
  if (element instanceof HTMLSelectElement) return !element.multiple;
  if (element instanceof HTMLTextAreaElement) return !element.readOnly;
  return (
    element instanceof HTMLInputElement &&
    !element.readOnly &&
    ["text", "search", "number"].includes(element.type)
  );
}

function controlDescription(entry: Entry) {
  const options = entry.choices.length
    ? " (" + entry.choices.join(" / ") + ")"
    : "";
  return (entry.editor ?? entry.kind) + " · " + entry.label + options;
}

export function captureAssistantScreen(
  pages: readonly string[],
  labels: Labels,
): AssistantCapture {
  const page = assistantPage(window.location.pathname);
  const root = nativeRoot();
  const available = assistantPages(pages);
  const entries: Entry[] = [];
  let dialogTitle: string | undefined;
  if (root && page && available.includes(page)) {
    const elements = root.querySelectorAll<NativeControl>(
      "button,input,textarea,select",
    );
    const dialog = root.matches('[role="dialog"]');
    // A native modal containing code, credentials or uploads is handed back intact.
    // Generic "Save" buttons have no stable target outside explicitly identified native forms.
    if (dialog) {
      const byId = root.getAttribute("aria-labelledby");
      const titles = [
        root.getAttribute("aria-label"),
        byId && document.getElementById(byId)?.textContent,
      ];
      dialogTitle = titles
        .map((title) => title?.trim())
        .find((title) => !!title && labels.has(title));
    }
    const formKeys = dialogTitle ? labels.get(dialogTitle)! : [];
    const editableForm =
      ordinaryPages.has(page) &&
      formKeys.some((key) => ordinaryFormTitles.has(key));
    const containsSecretEditor = Array.from(
      root.querySelectorAll<HTMLElement>(
        'input[type="password"],input[type="file"],.monaco-editor,[contenteditable="true"]',
      ),
    ).some(visible);
    for (const element of elements) {
      if (
        !visible(element) ||
        element.matches(":disabled") ||
        element.closest('[aria-disabled="true"],[data-assistant-dock]')
      )
        continue;
      if (element instanceof HTMLInputElement && element.type === "hidden")
        continue;
      const label = knownLabel(element, labels);
      if (!label) continue;
      const keys = labels.get(label)!;
      let kind: Kind = "manual";
      let editor: EditorAction | undefined;
      let choices: string[] = [];
      let terminal = false;
      if (element instanceof HTMLButtonElement) {
        const submit =
          editableForm &&
          keys.some((key) =>
            ["create", "confirm", "save", "update"].includes(key),
          );
        const tab =
          element.getAttribute("role") === "tab" &&
          !!element.closest('[role="tablist"]');
        const openEditor = !dialog
          ? assistantEditorAction(page, keys)
          : undefined;
        const xrayControl =
          !dialog &&
          page === "xray" &&
          keys.some((key) =>
            ["pages.xray.openCoreProfiles", "pages.xray.outbound.add"].includes(
              key,
            ),
          );
        const navigation =
          tab ||
          openEditor ||
          xrayControl ||
          (keys.some((key) => navigationKey.test(key)) &&
            !element.closest('tr,[role="row"]'));
        if (
          !containsSecretEditor &&
          editableForm &&
          element.getAttribute("role") === "switch"
        ) {
          kind = "toggle";
          choices = ["true", "false"];
        }
        if (
          (navigation || (!containsSecretEditor && submit)) &&
          !element.closest("a")
        ) {
          kind = "button";
          editor = openEditor;
          terminal =
            submit ||
            keys.some((key) => ["close", "cancel", "back"].includes(key));
        }
      } else if (
        (keys.some((key) => searchKey.test(key)) ||
          (ordinaryPages.has(page) && !containsSecretEditor)) &&
        plainField(element, keys)
      ) {
        if (element instanceof HTMLSelectElement) {
          choices = Array.from(element.options)
            .filter((o) => !o.disabled)
            .map((o) => o.label.trim());
          if (
            choices.length &&
            choices.length <= 6 &&
            choices.every((c) => labels.has(c)) &&
            new Set(choices).size === choices.length
          )
            kind = "select";
          else choices = [];
        } else {
          kind = "field";
        }
      }
      entries.push({ element, kind, label, editor, choices, terminal });
    }
  }
  // An indistinguishable per-row Edit button could refer to a different customer after sorting.
  const seen = new Map<string, number>();
  for (const e of entries) seen.set(e.label, (seen.get(e.label) ?? 0) + 1);
  const unique = entries.filter(
    (e) =>
      seen.get(e.label) === 1 &&
      new TextEncoder().encode(controlDescription(e)).length <= 240,
  );
  const bounded = [
    ...unique.filter((e) => e.kind !== "manual"),
    ...unique.filter((e) => e.kind === "manual"),
  ].slice(0, 40);
  return {
    page,
    root,
    location: window.location.href,
    entries: bounded,
    screen: {
      page,
      pages: available,
      dialog: dialogTitle,
      controls: bounded.map(controlDescription),
    },
  };
}

export function sameAssistantControl(
  before: AssistantCapture,
  now: AssistantCapture,
  index: number,
) {
  const selected = before.entries[index - 1];
  if (
    !selected ||
    before.root !== now.root ||
    before.page !== now.page ||
    before.screen.dialog !== now.screen.dialog ||
    before.location !== now.location
  )
    return false;
  return now.entries.some(
    (e) =>
      e.element === selected.element &&
      e.terminal === selected.terminal &&
      controlDescription(e) === controlDescription(selected),
  );
}

export function assistantFieldValue(value: string, goal: string) {
  // Plain text entered by the operator. This flow has no code, URL or credential input.
  return (
    value.length > 0 &&
    value.length <= 120 &&
    /^[\p{L}\p{M}\p{N} №#_.,+()@-]+$/u.test(value) &&
    goal.toLocaleLowerCase().includes(value.toLocaleLowerCase())
  );
}

export function applyAssistantControl(
  entry: Entry,
  value: string,
  goal: string,
): boolean {
  const element = entry.element;
  if (!element.isConnected || !visible(element) || element.matches(":disabled"))
    return false;
  if (
    entry.kind === "button" &&
    element instanceof HTMLButtonElement &&
    !value
  ) {
    element.scrollIntoView({ block: "nearest", behavior: "instant" });
    element.click();
    return true;
  }
  if (
    entry.kind === "toggle" &&
    element instanceof HTMLButtonElement &&
    entry.choices.includes(value)
  ) {
    if (element.getAttribute("aria-checked") !== value) element.click();
    return true;
  }
  if (
    entry.kind === "select" &&
    element instanceof HTMLSelectElement &&
    entry.choices.includes(value)
  ) {
    const option = Array.from(element.options).find(
      (item) => item.label.trim() === value && !item.disabled,
    );
    if (!option) return false;
    element.value = option.value;
    element.dispatchEvent(new Event("change", { bubbles: true }));
    return element.value === option.value;
  }
  if (
    entry.kind !== "field" ||
    !assistantFieldValue(value, goal) ||
    !(
      element instanceof HTMLInputElement ||
      element instanceof HTMLTextAreaElement
    )
  )
    return false;
  if (element.maxLength >= 0 && value.length > element.maxLength) return false;
  if (element instanceof HTMLInputElement && element.type === "number") {
    const check = element.cloneNode() as HTMLInputElement;
    check.value = value;
    if (check.value !== value || !check.validity.valid) return false;
  }
  const prototype =
    element instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
  if (!setter) return false;
  element.scrollIntoView({ block: "nearest", behavior: "instant" });
  setter.call(element, value);
  element.dispatchEvent(new Event("input", { bubbles: true }));
  return element.value === value;
}
