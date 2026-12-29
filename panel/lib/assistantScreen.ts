import { stripBasePath } from "./paths";

const pageIds = new Set(
  "dashboard diagnostics network-map inbounds clients clients/statistics hosts bundles groups nodes nodes/balancers nodes/geography nodes/statistics nodes/mesh outbounds xray xray/geo xray-core-config-profiles settings/general settings/security settings/telegram settings/subscription settings/grafana access db-inspector api-docs sub".split(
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

// Canonical static captions are used for semantic matching and to recognize
// which short, structured state is safe to include in a screen observation.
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
    create: ["pages.hosts.addHost", "pages.bundleHosts.add"],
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

const nativeSelector =
  'button,input,textarea,select,a[href],[role="tab"],[role="button"],[role="switch"],[role="checkbox"],[role="radio"],[role="menuitem"],[role="option"],[role="menuitemradio"],[role="menuitemcheckbox"]';
const protectedZone =
  '.monaco-editor,[contenteditable="true"],[data-assistant-manual="true"]';
const protectedField =
  /password|passphrase|secret|ssh|credential|private|token|keyfile|api.?key|auth.?key|public.?key|encryption|sql|monaco|\braw(?:config|json)?\b|json|yaml|shell|command|\bscript(?:s|editor|code)?\b|certificate|pairing|authmode|recovery|totp|webhook|url|endpoint|payment|rbac|login|cookie|session|basepath|subscriptionlink|п[аa]рол|секрет|токен|закрытый ключ/i;
const dangerousAction =
  /delet|remov|wipe|erase|purge|destroy|revoke|drop|reset|factory|clearall|clearlog|restart|stop|shutdown|deploy|install|execut|migrat|terminat|payment|billing|role|permission|privilege|grant|import|restore|download|upload|export|clipboard|paste|publish|(?:^|\.)copy|geoapply|telemetry|удал|сброс|останов|перезапуск|плат[её]ж|восстанов|установ|полномоч|привилег|команд/i;
const commitKey =
  /(?:^|\.)(?:save|create|confirm|submit|apply|update|saveChanges|createBtn|saveBtn)$/i;
const navigationKey =
  /(?:^|\.)(?:back|close|cancel|search|filter|expand|collapse|info|sectionAbout|open|edit|add|next|prev|previous|details|view|show)$/i;
const namedValueKey =
  /(?:^|\.)(?:(?:group|client|profile|host|pool|bundle|outbound|balancer|inbound|rule|display|field)?(?:Name|Tag)|id)$/i;
const technical = /^[a-z][A-Za-z0-9._-]{0,40}$/;
const sourceToken = /^(?:[a-f\d]{16,}|[A-Za-z0-9_-]{20,}|\d{9,})$/;
const encoder = new TextEncoder();
const controlLimit = 40;

type NativeControl = HTMLElement;
type Kind = "button" | "field" | "select" | "toggle" | "manual";
type Entry = {
  element: NativeControl;
  label: string;
  kind: Kind;
  editor?: EditorAction;
  dismissIntro?: boolean;
  choices: string[];
  terminal: boolean;
  auto: boolean;
  type: string;
  context?: string;
  value?: string;
  checked?: boolean;
  // Only used for equality on this device. Never serialize an element or its row identity.
  identity?: string;
};
type Observation = {
  control: number;
  type: string;
  label: string;
  context?: string;
  value?: string;
  checked?: boolean;
  options?: string[];
  auto: boolean;
};
export type AssistantCapture = {
  page: string;
  root: Element | null;
  location: string;
  query?: string;
  entries: Entry[];
  screen: {
    page: string;
    pages: string[];
    controls: string[];
    observations: Observation[];
    totalControls: number;
    dialog?: string;
  };
};
export type AssistantFieldReceipt = {
  page: string;
  root: Element | null;
  entry: Entry;
  value: string;
};
type Labels = ReturnType<typeof assistantLabels>;

function visible(element: HTMLElement) {
  if (
    element.closest('[hidden],[inert],[aria-hidden="true"]') ||
    !element.getClientRects().length
  )
    return false;
  const style = window.getComputedStyle(element);
  return (
    style.visibility !== "hidden" &&
    style.visibility !== "collapse" &&
    style.display !== "none"
  );
}

// Framer portals keep their exiting panels mounted briefly. Browser hit testing
// distinguishes the active native surface from controls behind an overlay.
function hasPointerTarget(element: HTMLElement) {
  const box = element.getBoundingClientRect();
  const left = Math.max(0, box.left),
    top = Math.max(0, box.top);
  const right = Math.min(window.innerWidth, box.right),
    bottom = Math.min(window.innerHeight, box.bottom);
  if (right <= left || bottom <= top) return false;
  const x = (left + right) / 2;
  for (const y of [
    (top + bottom) / 2,
    top + Math.min(3, (bottom - top) / 2),
    bottom - Math.min(3, (bottom - top) / 2),
  ]) {
    // The operator owns the assistant dock and can request an action underneath it.
    const hit = document
      .elementsFromPoint(x, y)
      .find((node) => !node.closest("[data-assistant-dock]"));
    if (
      hit &&
      (element.contains(hit) ||
        (element as HTMLInputElement).labels?.[0]?.contains(hit))
    )
      return true;
  }
  return false;
}

function nativeRoot() {
  const dialogs = Array.from(
    document.querySelectorAll<HTMLElement>(
      '[role="dialog"],[role="alertdialog"]',
    ),
  ).filter((d) => !d.closest("[data-assistant-dock]") && visible(d));
  // Native portaled pickers sit outside main (including those opened by a dialog).
  const popup = Array.from(
    document.querySelectorAll<HTMLElement>(
      "body > [role=menu],body > [role=listbox]",
    ),
  )
    .filter((menu) => !menu.closest("[data-assistant-dock]") && visible(menu))
    .at(-1);
  const dialog = dialogs.at(-1);
  if (popup && (!dialog || popup === dialog || hasPointerTarget(popup)))
    return popup;
  return dialog ?? document.querySelector<HTMLElement>("main");
}

function knownText(
  labels: Labels,
  ...candidates: (string | null | undefined)[]
) {
  for (const raw of candidates) {
    const text = raw
      ?.trim()
      .replace(/\s*\*$/, "")
      .trim();
    if (text && labels.has(text)) return text;
  }
  return "";
}

function labelledBy(element: Element) {
  return (element.getAttribute("aria-labelledby") ?? "")
    .trim()
    .split(/\s+/)
    .map((id) => (id ? (document.getElementById(id)?.textContent ?? "") : ""))
    .join(" ")
    .trim();
}

function safeName(value: string) {
  return (
    value.length > 0 &&
    value.length <= 56 &&
    /^[\p{L}\p{M}\p{N} #_.·-]+$/u.test(value) &&
    !value.split(/[ .·]/).some((s) => sourceToken.test(s)) &&
    !/\b[\da-f]{8}-[\da-f]{4}-/i.test(value)
  );
}

function semanticLabel(el: HTMLElement, labels: Labels) {
  const wrappingLabel = el.closest("label");
  const fieldLabel =
    el
      .closest("[data-assistant-label]")
      ?.getAttribute("data-assistant-label") ?? "";
  const native = el as HTMLInputElement;
  const label = native.labels?.[0] ?? wrappingLabel;
  const role = el.getAttribute("role");
  const isButton =
    el.tagName === "BUTTON" ||
    el.tagName === "A" ||
    role === "tab" ||
    role === "button";
  const accessible = [
    el.getAttribute("aria-label"),
    labelledBy(el),
    el.getAttribute("title"),
  ];
  const known = knownText(
    labels,
    ...accessible,
    ...(isButton ? [el.textContent] : []),
    label?.querySelector("span")?.textContent,
    label?.textContent,
    el.previousElementSibling?.matches("label")
      ? el.previousElementSibling.textContent
      : null,
    fieldLabel,
    el.getAttribute("placeholder"),
  );
  if (known) return known;
  const optionName = el.getAttribute("data-assistant-option-name");
  if (role === "option" && optionName && safeName(optionName))
    return optionName;
  // A native Xray field/tab may display a literal config key or protocol in every locale.
  // Never take an unknown button's arbitrary inner text, an input value, or arbitrary page prose.
  const technicalLabels = [fieldLabel, ...accessible, el.getAttribute("name")];
  if (role === "tab" || role === "menuitem")
    technicalLabels.push(el.textContent?.trim() ?? null);
  return (
    technicalLabels.find(
      (s) => s && technical.test(s) && !sourceToken.test(s),
    ) ?? ""
  );
}

function headingContext(el: HTMLElement, labels: Labels) {
  const box = el.closest("fieldset,[role=tabpanel],[role=group],section");
  return box
    ? knownText(
        labels,
        box.getAttribute("aria-label"),
        labelledBy(box),
        box.querySelector(
          ":scope > legend,:scope > h2,:scope > h3,:scope > header h2,:scope > header h3",
        )?.textContent,
      )
    : "";
}

function rowContext(el: HTMLElement, labels: Labels) {
  const card = el.closest<HTMLElement>("[data-assistant-row-id]");
  if (card) {
    const name = card.getAttribute("data-assistant-row-name") ?? "";
    return {
      row: card,
      identity: card.getAttribute("data-assistant-row-id") ?? "",
      context: safeName(name) ? name : "",
    };
  }
  const row = el.closest("tr,[role=row]");
  if (!row) return {};
  const cells = Array.from(
    row.querySelectorAll(
      ":scope > td,:scope > th,:scope > [role=cell],:scope > [role=rowheader]",
    ),
  );
  const headers = Array.from(
    row
      .closest("table,[role=table]")
      ?.querySelectorAll("thead tr:last-child > th,[role=columnheader]") ?? [],
  );
  const identityIndex = headers.findIndex((h) =>
    (labels.get(h.textContent?.trim() ?? "") ?? []).some((key) =>
      namedValueKey.test(key),
    ),
  );
  const text = cells[identityIndex]?.textContent?.trim() ?? "";
  // The fingerprint also catches virtualized tables reusing a DOM node for a different object.
  return {
    row,
    identity: row.getAttribute("data-id") ?? cells[0]?.textContent ?? "",
    context: text && safeName(text) ? text : "",
  };
}

function inputType(el: HTMLElement) {
  const role = el.getAttribute("role");
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement)
    return el.type;
  if (el instanceof HTMLSelectElement) return "select";
  if (role === "menuitemradio") return "radio";
  if (
    role === "menuitemcheckbox" ||
    (role === "option" &&
      el.closest('[role="listbox"][aria-multiselectable="true"]'))
  )
    return "checkbox";
  if (role) return role;
  if (el.hasAttribute("aria-pressed")) return "pressed";
  return el.tagName === "A" ? "link" : "button";
}

const fieldTypes = new Set([
  "text",
  "search",
  "number",
  "range",
  "date",
  "datetime-local",
  "time",
  "month",
  "week",
  "color",
  "email",
  "tel",
  "textarea",
]);
const numericTypes = new Set([
  "number",
  "range",
  "date",
  "datetime-local",
  "month",
  "time",
  "week",
  "color",
]);

function checkedState(el: HTMLElement) {
  if (
    el instanceof HTMLInputElement &&
    (el.type === "checkbox" || el.type === "radio")
  )
    return el.checked;
  for (const attr of [
    "aria-checked",
    "aria-pressed",
    "aria-selected",
    "aria-expanded",
  ]) {
    const v = el.getAttribute(attr);
    if (v === "true" || v === "false") return v === "true";
  }
}

function internalLink(element: HTMLElement, pages: string[]) {
  const anchor = element.closest("a[href]") as HTMLAnchorElement | null;
  if (!anchor) return false;
  try {
    const dest = new URL(anchor.href, window.location.href);
    return (
      dest.origin === window.location.origin &&
      !dest.username &&
      !dest.password &&
      !dest.search &&
      !dest.hash &&
      !anchor.hasAttribute("download") &&
      (!anchor.target || anchor.target === "_self") &&
      pages.includes(assistantPage(dest.pathname))
    );
  } catch {
    return false;
  }
}

function tokens(text: string) {
  return text
    .toLowerCase()
    .replace(/ё/g, "е")
    .split(/[^\p{L}\p{M}\p{N}]+/u)
    .filter(Boolean);
}

function score(haystack: string, terms: string[]) {
  const words = tokens(haystack);
  return terms.reduce(
    (sum, term) =>
      sum +
      (words.includes(term)
        ? 5
        : term.length >= 3 && words.some((w) => w.startsWith(term.slice(0, 5)))
          ? 2
          : 0),
    0,
  );
}

function controlDescription(entry: Entry) {
  const action = entry.dismissIntro
    ? "dismiss-intro"
    : (entry.editor ?? entry.kind);
  const prefix = action + " · " + entry.label;
  const context = entry.context ? " · " + entry.context : "";
  return encoder.encode(prefix + context).length <= 240
    ? prefix + context
    : prefix;
}

const addressKey =
  /(?:^|\.)(?:(?:host|dns|listen|bind|server|remote|local|inbound|outbound|ob)?(?:address|domain|hostname|ip)|(?:dns|server)?nameServer|domainName|serverName|listen)$/i;
const enumKey =
  /(?:^|\.)(?:(?:ob|field|inbound|outbound)?(?:network|transport|protocol)|transportMode|(?:dns|query|domain|target)Strategy)$/i;
const configEnum =
  /^(?:tcp|udp|raw|ws|websocket|grpc|http|http2|httpupgrade|kcp|quic|xhttp|splithttp|h2|h3|masque|vless|vmess|trojan|shadowsocks|wireguard|freedom|blackhole|socks|dns|tls|reality|auto|none|packet-up|stream-up|stream-one|asis|ipifnonmatch|ipondemand|(?:use|force)(?:ip|ipv4|ipv6|ipv4v6|ipv6v4))$/i;

function addressValue(value: string) {
  // A single DNS hostname or IP (optionally with its CIDR prefix). URL credentials,
  // query strings, paths, long opaque labels and arbitrary prose do not qualify.
  if (!value || value.length > 253) return false;
  const [host, prefix, extra] = value.split("/");
  if (
    extra !== undefined ||
    (prefix !== undefined && !/^\d{1,3}$/.test(prefix))
  )
    return false;
  if (host.includes(":")) {
    if (
      !/^[\da-f:.]+$/i.test(host) ||
      (prefix !== undefined && Number(prefix) > 128)
    )
      return false;
    try {
      return new URL("http://[" + host + "]").hostname.startsWith("[");
    } catch {
      return false;
    }
  }
  if (/^[\d.]+$/.test(host)) {
    const octets = host.split(".");
    return (
      octets.length === 4 &&
      octets.every((n) => /^(?:0|[1-9]\d{0,2})$/.test(n) && Number(n) <= 255) &&
      (prefix === undefined || Number(prefix) <= 32)
    );
  }
  if (prefix !== undefined) return false;
  const dns = host.replace(/\.$/, "").split(".");
  return (
    (host === "localhost" ||
      (dns.length > 1 && /^[a-z]{2,24}$/i.test(dns[dns.length - 1]))) &&
    dns.every(
      (label) =>
        label.length <= 63 &&
        /^[a-z\d](?:[a-z\d-]*[a-z\d])?$/i.test(label) &&
        !sourceToken.test(label),
    )
  );
}

function readValue(
  el: HTMLElement,
  type: string,
  keys: string[],
  choices: string[],
  safeConfig: boolean,
  labels: Labels,
) {
  if (el instanceof HTMLSelectElement) {
    const selected = el.selectedOptions[0]?.label.trim();
    return selected && choices.includes(selected) ? selected : undefined;
  }
  if (!(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement))
    return;
  if (numericTypes.has(type)) return el.value;
  if (safeConfig && type === "text") {
    if (
      keys.some((key) => addressKey.test(key)) &&
      (el.value === "" || addressValue(el.value))
    )
      return el.value;
    if (
      keys.some((key) => enumKey.test(key)) &&
      (configEnum.test(el.value) ||
        (el.value.length <= 56 && labels.has(el.value)))
    )
      return el.value;
  }
  if (
    keys.some((key) => namedValueKey.test(key)) &&
    (el.value === "" || safeName(el.value))
  )
    return el.value;
}

function describe(entry: Entry, i: number): Observation {
  return {
    control: i + 1,
    type: entry.type,
    label: entry.label,
    context: entry.context,
    checked: entry.checked,
    value: entry.value,
    options: entry.choices.length ? entry.choices : undefined,
    auto: entry.auto,
  };
}

export function captureAssistantScreen(
  pages: readonly string[],
  labels: Labels,
  query = "",
): AssistantCapture {
  const page = assistantPage(window.location.pathname);
  const root = nativeRoot();
  const available = assistantPages(pages);
  const terms = tokens(query).slice(0, 40);
  const entries: Entry[] = [];
  let dialogTitle: string | undefined;
  if (root && page && available.includes(page)) {
    const dialog = root.matches('[role="dialog"],[role="alertdialog"]');
    if (dialog)
      dialogTitle =
        knownText(labels, root.getAttribute("aria-label"), labelledBy(root)) ||
        undefined;
    const elements = Array.from(
      root.querySelectorAll<HTMLElement>(nativeSelector),
    ).filter(
      (el) =>
        visible(el) &&
        window.getComputedStyle(el).pointerEvents !== "none" &&
        !el.matches(":disabled") &&
        !el.closest('[aria-disabled="true"],[data-assistant-dock]'),
    );
    const controls = elements.map((element) => {
      const label = semanticLabel(element, labels);
      const keys = labels.get(label) ?? [label];
      const field =
        element
          .closest("[data-assistant-label]")
          ?.getAttribute("data-assistant-label") ?? "";
      const heading = headingContext(element, labels);
      // Many unrelated settings share a translation ("Port", "Name", "Save").
      // A caption on a normal form must not inherit e.g. the SSH meaning of a
      // different form. Sensitive types, surrounding sections and DOM attributes
      // remain authoritative even when their caption is generic.
      const keysFor = (text: string) => {
        const aliases = labels.get(text) ?? [];
        return aliases.every(
          (k) => protectedField.test(k) || dangerousAction.test(k),
        )
          ? [text, ...aliases]
          : [text];
      };
      const semantics = [
        ...keysFor(label),
        element.id,
        element.getAttribute("name"),
        element.getAttribute("autocomplete"),
        ...keysFor(field),
        ...keysFor(heading),
        ...keysFor(dialogTitle ?? ""),
      ].join(" ");
      const type = inputType(element);
      const sensitive =
        protectedField.test(semantics.replace(/([a-z])([A-Z])/g, "$1 $2")) ||
        protectedField.test(semantics) ||
        type === "password" ||
        type === "file" ||
        type === "url" ||
        !!element.closest(protectedZone);
      return { element, label, keys, heading, semantics, type, sensitive };
    });
    const sensitiveForms = new Set<Element>();
    for (const c of controls) {
      if (c.sensitive && !["button", "tab", "link", "submit"].includes(c.type))
        sensitiveForms.add(c.element.closest("form") ?? root);
    }
    for (const editor of root.querySelectorAll<HTMLElement>(
      '.monaco-editor,[contenteditable="true"]',
    )) {
      if (visible(editor)) sensitiveForms.add(editor.closest("form") ?? root);
    }
    for (const {
      element,
      label,
      keys,
      heading,
      semantics,
      type,
      sensitive,
    } of controls) {
      if (!label || type === "hidden") continue;
      const { row, identity, context: rowName } = rowContext(element, labels);
      const rowField = element
        .closest("[data-assistant-label]")
        ?.getAttribute("data-assistant-label");
      const context =
        [
          rowName,
          heading,
          rowField && rowField !== label && knownText(labels, rowField),
        ]
          .filter(Boolean)
          .join(" · ") || undefined;
      const button = element.tagName === "BUTTON" && type === "button";
      const annotatedEditor = element.getAttribute("data-assistant-editor");
      const openEditor =
        !dialog && button
          ? annotatedEditor === "open-create" || annotatedEditor === "open-edit"
            ? annotatedEditor
            : assistantEditorAction(page, keys)
          : undefined;
      const dismissIntro =
        dialog &&
        root.getAttribute("data-assistant-intro") === "true" &&
        button &&
        element.getAttribute("data-assistant-dismiss-intro") === "true";
      const submit =
        !openEditor &&
        !dismissIntro &&
        (keys.some((k) => commitKey.test(k)) ||
          element.matches('button[type="submit"],input[type="submit"]'));
      const navigation =
        type === "tab" ||
        type === "link" ||
        !!openEditor ||
        dismissIntro ||
        keys.some((k) => navigationKey.test(k));
      const guardedPage = [
        "access",
        "db-inspector",
        "settings/security",
        "api-docs",
      ].includes(page);
      const guardedForm =
        (dialog && !dialogTitle) ||
        sensitiveForms.has(element.closest("form") ?? root);
      const protectedAction =
        sensitive ||
        dangerousAction.test(semantics) ||
        (guardedPage && !navigation && type !== "search") ||
        (submit && (guardedForm || guardedPage)) ||
        (element.closest("a") && !internalLink(element, available));
      let kind: Kind = "manual";
      let choices: string[] = [];
      if (!protectedAction) {
        if (
          type === "select" &&
          element instanceof HTMLSelectElement &&
          !element.multiple
        ) {
          const options = Array.from(element.options)
            .filter((o) => !o.disabled)
            .map((o) => o.label.trim());
          if (options.length && new Set(options).size === options.length) {
            // Untrusted option values stay inside the browser. The planner selects by visible label.
            const candidates = options.filter(
              (o) => labels.has(o) || safeName(o),
            );
            const selected = element.selectedOptions[0]?.label.trim();
            choices = candidates
              .sort(
                (a, b) =>
                  score(b, terms) - score(a, terms) ||
                  Number(b === selected) - Number(a === selected),
              )
              .slice(0, 20);
            if (choices.length) kind = "select";
          }
        } else if (["checkbox", "radio", "switch", "pressed"].includes(type)) {
          kind = "toggle";
          choices = type === "radio" ? ["true"] : ["true", "false"];
        } else if (
          fieldTypes.has(type) &&
          !(element as HTMLInputElement).readOnly
        ) {
          kind = "field";
        } else if (
          ["button", "tab", "link", "submit", "menuitem", "option"].includes(
            type,
          )
        )
          kind = "button";
      }
      const terminal =
        !openEditor &&
        !dismissIntro &&
        (!!submit || keys.some((k) => ["close", "cancel", "back"].includes(k)));
      const auto =
        kind !== "manual" &&
        (!row || !!rowName) &&
        (kind !== "button" ||
          navigation ||
          (submit &&
            !guardedForm &&
            !guardedPage &&
            (dialog || !!element.closest("form"))));
      const entry: Entry = {
        element,
        label,
        kind,
        choices,
        terminal,
        type,
        context,
        identity,
        auto,
        editor: kind === "button" ? openEditor : undefined,
        dismissIntro: kind === "button" && dismissIntro,
      };
      if (!sensitive && !guardedPage) {
        entry.checked = checkedState(element);
        entry.value = readValue(
          element,
          type,
          keys,
          choices,
          !guardedForm,
          labels,
        );
      }
      if (encoder.encode(controlDescription(entry)).length <= 240)
        entries.push(entry);
    }
  }
  // An ordinal allows explicit inspection of repeated controls. Auto mode requires meaningful scope.
  const counts = new Map<string, number>(),
    ordinals = new Map<string, number>();
  for (const e of entries) {
    const key = controlDescription(e);
    counts.set(key, (counts.get(key) ?? 0) + 1);
  }
  for (const e of entries) {
    const key = controlDescription(e);
    if ((counts.get(key) ?? 0) > 1) {
      const n = (ordinals.get(key) ?? 0) + 1;
      ordinals.set(key, n);
      e.context = [e.context, "#" + n].filter(Boolean).join(" · ");
      e.auto = false;
    }
  }
  const ranked = entries.map((entry, i) => ({
    entry,
    i,
    relevance:
      (entry.dismissIntro ? 500 : 0) +
      score(
        [
          entry.label,
          ...(labels.get(entry.label) ?? []),
          entry.context,
          ...entry.choices,
        ].join(" "),
        terms,
      ),
  }));
  ranked.sort((a, b) => b.relevance - a.relevance || a.i - b.i);
  const bounded = ranked.slice(0, controlLimit).map((x) => x.entry);
  return {
    page,
    root,
    location: window.location.href,
    query,
    entries: bounded,
    screen: {
      page,
      pages: available,
      dialog: dialogTitle,
      controls: bounded.map(controlDescription),
      observations: bounded.map(describe),
      totalControls: entries.length,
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
      e.identity === selected.identity &&
      e.terminal === selected.terminal &&
      e.kind === selected.kind &&
      e.auto === selected.auto &&
      e.type === selected.type &&
      e.checked === selected.checked &&
      e.value === selected.value &&
      e.context === selected.context &&
      e.choices.join("\n") === selected.choices.join("\n") &&
      controlDescription(e) === controlDescription(selected),
  );
}

function ordinaryFieldText(value: string) {
  return (
    value.length <= 160 &&
    /^[\p{L}\p{M}\p{N} №#_.,:;+!?()/@'"’«»–—-]+$/u.test(value) &&
    !value.includes("://") &&
    !value.startsWith("//")
  );
}

export function assistantFieldValue(value: string, goal: string) {
  if (value === "")
    return /очист|сотри|убери значени|\b(clear|empty|blank)\b/i.test(goal);
  return ordinaryFieldText(value) && goal.toLocaleLowerCase().includes(value.toLocaleLowerCase());
}

export function assistantReviewableFieldValue(entry: Entry, value: string, goal: string) {
  if (entry.kind !== "field") return false;
  if (entry.type === "text" || entry.type === "textarea") {
    return ordinaryFieldText(value) &&
      /придумай|сочини|сформулируй|подбери|сгенерируй|на сво[йеё] усмотрение|\b(?:generate|invent|compose|suggest)\b/i.test(goal);
  }
  if (
    !numericTypes.has(entry.type) ||
    !(entry.element instanceof HTMLInputElement) ||
    !value ||
    value.length > 40
  )
    return false;
  const check = entry.element.cloneNode() as HTMLInputElement;
  check.value = value;
  return check.value === value && check.validity.valid;
}

export function applyAssistantControl(
  entry: Entry,
  value: string,
  goal: string,
  reviewed = false,
): boolean {
  const el = entry.element;
  if (
    !el.isConnected ||
    !visible(el) ||
    el.matches(":disabled") ||
    el.closest("[aria-disabled=true],[data-assistant-manual=true]")
  )
    return false;
  if (
    !nativeRoot()?.contains(el) ||
    window.getComputedStyle(el).pointerEvents === "none"
  )
    return false;
  el.scrollIntoView({
    block: "center",
    inline: "nearest",
    behavior: "instant",
  });
  if (!hasPointerTarget(el)) return false;
  if (entry.kind === "button" && !value) {
    el.click();
    return true;
  }
  if (entry.kind === "toggle" && entry.choices.includes(value)) {
    if (checkedState(el) !== (value === "true")) el.click();
    return true;
  }
  if (
    entry.kind === "select" &&
    el instanceof HTMLSelectElement &&
    entry.choices.includes(value)
  ) {
    const options = Array.from(el.options).filter(
      (o) => o.label.trim() === value && !o.disabled,
    );
    if (options.length !== 1) return false;
    el.selectedIndex = options[0].index;
    el.dispatchEvent(new Event("change", { bubbles: true }));
    return true;
  }
  if (
    entry.kind !== "field" ||
    !(
      assistantFieldValue(value, goal) ||
      (reviewed && assistantReviewableFieldValue(entry, value, goal))
    ) ||
    !(el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) ||
    el.readOnly ||
    (el.maxLength >= 0 && value.length > el.maxLength)
  )
    return false;
  const check = el.cloneNode() as HTMLInputElement | HTMLTextAreaElement;
  check.value = value;
  if (check.value !== value || !check.validity.valid) return false;
  const prototype =
    el instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const setter = Object.getOwnPropertyDescriptor(prototype, "value")?.set;
  if (!setter) return false;
  el.scrollIntoView({ block: "nearest", behavior: "instant" });
  setter.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
  return true;
}

// Reobserve after the native event and React's update. A button click alone never proves a save.
export function verifyAssistantControl(
  entry: Entry,
  value: string,
  now: AssistantCapture,
): boolean {
  const fresh = now.entries.find(
    (e) =>
      e.element === entry.element &&
      e.kind === entry.kind &&
      e.identity === entry.identity &&
      (e.label === entry.label || (e.kind === "toggle" && !!e.element.id)) &&
      e.context === entry.context,
  );
  if (!fresh) return false;
  if (fresh.kind === "toggle") return fresh.checked === (value === "true");
  if (fresh.kind === "select") return fresh.value === value;
  return (
    fresh.kind === "field" &&
    (fresh.element instanceof HTMLInputElement ||
      fresh.element instanceof HTMLTextAreaElement) &&
    fresh.element.value === value
  );
}

// Report that an edit survived only while the same field and value are still present.
// Keep free text in the browser. The server receives its current control number.
export function verifiedAssistantControlNumber(
  receipt: AssistantFieldReceipt | null,
  screen: AssistantCapture,
): number | undefined {
  if (
    !receipt ||
    !screen.screen.dialog ||
    receipt.page !== screen.page ||
    receipt.root !== screen.root ||
    !verifyAssistantControl(receipt.entry, receipt.value, screen)
  )
    return;
  return screen.entries.findIndex((e) => e.element === receipt.entry.element) + 1;
}
