import { afterEach, expect, it, vi } from "vitest";
import {
  assistantEditorAction,
  captureAssistantScreen,
  assistantFieldValue,
  assistantLabels,
  applyAssistantControl,
  verifyAssistantControl,
  verifiedAssistantControlNumber,
  assistantPage,
  assistantPages,
  assistantPath,
  sameAssistantControl,
  type AssistantCapture,
} from "./assistantScreen";

afterEach(() => vi.unstubAllGlobals());

it("resolves native paths below the configured panel prefix and never accepts arbitrary URLs", () => {
  vi.stubGlobal("window", { __SHARX_BASE_PATH__: "/private" });
  expect(assistantPage("/private/panel/")).toBe("dashboard");
  expect(assistantPage("/private/panel/settings/")).toBe("settings/general");
  expect(assistantPage("/private/panel/nodes/balancers/")).toBe(
    "nodes/balancers",
  );
  expect(
    assistantPages([
      "groups",
      "groups",
      "https://example.com",
      "../logout",
      "panel/nodes",
    ]),
  ).toEqual(["groups"]);
  expect(assistantPath("dashboard")).toBe("panel");
  expect(assistantPath("settings/general")).toBe("panel/settings/general");
  expect(assistantPath("settings/general?redirect=//example.com")).toBeNull();
});

it("uses static translations, omitting interpolated strings, markup and the dock itself", () => {
  const values = assistantLabels([
    {
      create: "Create",
      "pages.groups.addGroup": "Create group",
      name: "Group {{name}}",
      link: "<a>Example</a>",
      "assistant.title": "Assistant",
    },
  ]);
  expect([...values.keys()]).toEqual(["Create", "Create group"]);
});

it("fills only ordinary values that can be traced to the original request", () => {
  expect(assistantFieldValue("Офис №1", "Офис №1")).toBe(true);
  expect(assistantFieldValue("Офис-2", "Назови группу Офис-2")).toBe(true);
  expect(assistantFieldValue("25", "поставь 25")).toBe(true);
  expect(assistantFieldValue("SomeoneElse", "назови Офис")).toBe(false);
  expect(
    assistantFieldValue("https://example.com", "https://example.com"),
  ).toBe(false);
  expect(assistantFieldValue("a\nb", "a\nb")).toBe(false);
});

it("binds by the original native element, modal and location rather than reusing a result index", () => {
  const root = {} as Element;
  const element = {} as HTMLButtonElement;
  const make = (): AssistantCapture => ({
    page: "groups",
    location: "https://example.test/panel/groups/",
    root,
    entries: [
      {
        element,
        kind: "button",
        choices: [],
        label: "Create group",
        type: "button",
        auto: true,
        terminal: false,
      },
    ],
    screen: {
      page: "groups",
      pages: ["groups"],
      controls: ["button · Create group"],
      totalControls: 1,
      observations: [],
    },
  });
  const first = make();
  const next = make();
  next.entries.unshift({
    ...next.entries[0],
    element: {} as HTMLButtonElement,
    label: "Search",
  });
  expect(sameAssistantControl(first, next, 1)).toBe(true);
  next.entries[1].kind = "manual";
  expect(sameAssistantControl(first, next, 1)).toBe(false);
  expect(
    sameAssistantControl(first, { ...make(), root: {} as Element }, 1),
  ).toBe(false);
  expect(
    sameAssistantControl(
      first,
      { ...make(), location: first.location + "?id=2" },
      1,
    ),
  ).toBe(false);
  expect(sameAssistantControl(first, make(), 3)).toBe(false);
});

it("distinguishes opening a known editor from saving it or adding an outbound draft", () => {
  expect(assistantEditorAction("groups", ["pages.groups.addGroup"])).toBe(
    "open-create",
  );
  expect(assistantEditorAction("groups", ["pages.groups.editGroup"])).toBe(
    "open-edit",
  );
  expect(assistantEditorAction("groups", ["create"])).toBeUndefined();
  expect(
    assistantEditorAction("groups", ["pages.nodes.addNode"]),
  ).toBeUndefined();
  expect(
    assistantEditorAction("xray", ["pages.xray.outbound.add"]),
  ).toBeUndefined();
});

class Part {
  isConnected = true;
  id = "";
  tagName = "BUTTON";
  context = "";
  card?: Record<string, string>;
  row = 0;
  pointer = "auto";
  attributes: Record<string, string> = {};
  constructor(public textContent = "") {}
  getAttribute(k: string) {
    return this.attributes[k] ?? null;
  }
  hasAttribute(k: string) {
    return k in this.attributes;
  }
  closest(s: string) {
    if (s === "[data-assistant-row-id]" && this.card) {
      return { getAttribute: (key: string) => this.card?.[key] ?? null };
    }
    return this.context && s === "[data-assistant-label]"
      ? { getAttribute: () => this.context }
      : null;
  }
  matches() {
    return false;
  }
  getClientRects() {
    return [1];
  }
  getBoundingClientRect() {
    return {
      left: 0,
      top: this.row * 10,
      right: 10,
      bottom: this.row * 10 + 10,
    };
  }
  contains(node: unknown) {
    return node === this;
  }
  click() {}
  scrollIntoView() {}
  dispatchEvent() {
    return true;
  }
}
class Input extends Part {
  tagName = "INPUT";
  maxLength = -1;
  validity = { valid: true };
  readOnly = false;
  checked = false;
  private stored = "";
  constructor(
    public type: string,
    value: string,
  ) {
    super();
    this.value = value;
  }
  set value(v: string) {
    this.stored = v;
  }
  get value() {
    return this.stored;
  }
  cloneNode() {
    return new Input(this.type, this.value);
  }
  click() {
    if (this.type === "radio") this.checked = true;
    else this.checked = !this.checked;
  }
}
class Select extends Part {
  tagName = "SELECT";
  selectedIndex = 0;
  multiple = false;
  constructor(
    public options: {
      index: number;
      label: string;
      value: string;
      disabled: boolean;
    }[],
  ) {
    super();
  }
  get selectedOptions() {
    return [this.options[this.selectedIndex]];
  }
}

function mount(id: string, elements: Part[], title = "", intro = false) {
  elements.forEach((element, i) => {
    element.row = i;
  });
  const root = {
    contains: (el: Part) => elements.includes(el),
    matches: () => !!title,
    closest: () => null,
    getClientRects: () => [1],
    getAttribute: (k: string) =>
      title && k === "aria-labelledby"
        ? "editor-title"
        : k === "data-assistant-intro" && intro
          ? "true"
          : null,
    querySelectorAll: (s: string) =>
      s.startsWith("button,input,textarea") ? elements : [],
  };
  vi.stubGlobal("window", {
    location: {
      pathname: "/panel/" + id + "/",
      href: "https://example.test/panel/" + id + "/",
      origin: "https://example.test",
    },
    innerWidth: 1024,
    innerHeight: 1024,
    getComputedStyle: (el: Part) => ({
      display: "block",
      visibility: "visible",
      pointerEvents: el.pointer,
    }),
  });
  vi.stubGlobal("document", {
    getElementById: (k: string) =>
      k === "editor-title" ? { textContent: title } : null,
    querySelectorAll: (s: string) =>
      s.startsWith('[role="dialog"]') && title ? [root] : [],
    querySelector: () => root,
    elementsFromPoint: (_x: number, y: number) => [
      elements[Math.floor(y / 10)],
    ],
  });
  vi.stubGlobal("HTMLInputElement", Input);
  vi.stubGlobal("HTMLSelectElement", Select);
  vi.stubGlobal("HTMLTextAreaElement", class {});
}

it("reports localized dialogs and distinguishes opening an editor from saving it", () => {
  const labels = assistantLabels([
    { "pages.groups.addGroup": "Добавить группу", create: "Создать" },
  ]);
  mount("groups", [new Part("Добавить группу")]);
  const closed = captureAssistantScreen(["groups"], labels);
  expect(closed.screen.dialog).toBeUndefined();
  expect(closed.screen.controls).toEqual(["open-create · Добавить группу"]);
  mount("groups", [new Part("Создать")], "Добавить группу");
  expect(captureAssistantScreen(["groups"], labels).screen).toMatchObject({
    dialog: "Добавить группу",
    controls: ["button · Создать"],
    observations: [{ control: 1, auto: true }],
  });
  mount("groups", [new Part("Создать")], "Private customer name");
  expect(captureAssistantScreen(["groups"], labels).screen.controls).toEqual([
    "manual · Создать",
  ]);
});

it("finds native setting rows beyond the first window, preserving zero/false and native select labels", () => {
  const settings = Array.from({ length: 53 }, (_, i) => {
    const el = new Input("number", "0");
    el.context = "Limit " + i;
    return el;
  });
  const flag = new Input("checkbox", "on");
  flag.context = "Show traffic";
  const choice = new Select([
    { index: 0, label: "Default", value: "0", disabled: false },
    { index: 1, label: "IPv6", value: "6", disabled: false },
  ]);
  choice.context = "Family";
  const labels = assistantLabels([
    Object.fromEntries([
      ...settings.map((el, i) => ["settings.limit" + i, el.context]),
      ["settings.showTraffic", "Show traffic"],
      ["settings.family", "Family"],
    ]),
  ]);
  mount("settings/general", [...settings, flag, choice]);
  const capture = (q: string) =>
    captureAssistantScreen(["settings/general"], labels, q);
  expect(capture("").screen.totalControls).toBe(55);
  expect(capture("limit 52").screen.observations[0]).toMatchObject({
    label: "Limit 52",
    value: "0",
    auto: true,
  });
  expect(capture("limit 52").screen.observations[0].checked).toBeUndefined();
  const flags = capture("traffic");
  expect(flags.screen.observations[0]).toMatchObject({
    label: "Show traffic",
    checked: false,
    auto: true,
  });
  expect(
    applyAssistantControl(flags.entries[0], "true", "Enable traffic"),
  ).toBe(true);
  expect(
    verifyAssistantControl(flags.entries[0], "true", capture("traffic")),
  ).toBe(true);
  expect(sameAssistantControl(flags, capture("traffic"), 1)).toBe(false);
  const family = capture("Family");
  expect(family.screen.observations[0]).toMatchObject({
    value: "Default",
    options: ["Default", "IPv6"],
  });
  expect(applyAssistantControl(family.entries[0], "IPv6", "Use IPv6")).toBe(
    true,
  );
  expect(
    verifyAssistantControl(family.entries[0], "IPv6", capture("Family")),
  ).toBe(true);
  expect(
    verifyAssistantControl(family.entries[0], "Default", capture("Family")),
  ).toBe(false);
});

it("omits protected values and free text, keeps permission gates, and marks ambiguous buttons for confirmation", () => {
  const secret = new Input("text", "sk-never-send-key");
  secret.context = "API token";
  const note = new Input("text", "never send arbitrary text");
  note.context = "Description";
  const name = new Input("text", "Office 2");
  name.context = "Name";
  const remove = new Part("Delete"),
    first = new Part("Info"),
    second = new Part("Info");
  const labels = assistantLabels([
    {
      apiToken: "API token",
      description: "Description",
      "pages.groups.name": "Name",
      delete: "Delete",
      info: "Info",
    },
  ]);
  mount("groups", [secret, note, name, remove, first, second]);
  const take = () => captureAssistantScreen(["groups"], labels);
  expect(JSON.stringify(take().screen)).not.toMatch(
    /never.send|arbitrary text/,
  );
  expect(take().screen.controls).toEqual([
    "manual · API token",
    "field · Description",
    "field · Name",
    "manual · Delete",
    "button · Info · #1",
    "button · Info · #2",
  ]);
  expect(take().screen.observations[2].value).toBe("Office 2");
  expect(take().screen.observations[5].auto).toBe(false);
  expect(captureAssistantScreen(["clients"], labels).entries).toHaveLength(0);
  expect(applyAssistantControl(take().entries[0], "password", "password")).toBe(
    false,
  );
  expect(
    applyAssistantControl(take().entries[2], "Office 3", "Rename to Office 3"),
  ).toBe(true);
  expect(verifyAssistantControl(take().entries[2], "Office 3", take())).toBe(
    true,
  );
});

it("identifies each host card by its name and rejects a row reused for a different host", () => {
  const first = new Part("Edit");
  first.card = { "data-assistant-row-id": "1", "data-assistant-row-name": "Solo Reality · Solo Worker" };
  const second = new Part("Edit");
  second.card = { "data-assistant-row-id": "4", "data-assistant-row-name": "QA Fleet Host" };
  mount("hosts", [first, second]);
  const take = () => captureAssistantScreen(["hosts"], assistantLabels([{ edit: "Edit" }]));
  const before = take();
  expect(before.screen.controls).toEqual(["open-edit · Edit · Solo Reality · Solo Worker", "open-edit · Edit · QA Fleet Host"]);
  expect(before.screen.observations.map((o) => o.auto)).toEqual([true, true]);
  second.card["data-assistant-row-id"] = "5";
  expect(sameAssistantControl(before, take(), 2)).toBe(false);
  second.card["data-assistant-row-name"] = "token=abc";
  expect(take().screen.controls.join(" ")).not.toContain("token=abc");
});

it("selects a native radio and checks the resulting value, never treating a button click as proof of saving", () => {
  const radio = new Input("radio", "tcp");
  radio.attributes["aria-label"] = "TCP";
  mount("xray", [radio, new Part("Save")], "Routing");
  const take = () =>
    captureAssistantScreen(
      ["xray"],
      assistantLabels([{ transport: "TCP", save: "Save", routing: "Routing" }]),
    );
  const before = take();
  expect(before.entries[0].choices).toEqual(["true"]);
  expect(applyAssistantControl(before.entries[0], "true", "Select TCP")).toBe(
    true,
  );
  expect(verifyAssistantControl(before.entries[0], "true", take())).toBe(true);
  expect(verifyAssistantControl(before.entries[1], "", take())).toBe(false);
});

it("requires a reviewed proposal before filling a derived duration", () => {
  const seconds = new Input("number", "0");
  seconds.context = "Timeout";
  mount("settings/general", [seconds]);
  const captured = captureAssistantScreen(
    ["settings/general"],
    assistantLabels([{ timeout: "Timeout" }]),
  );
  expect(applyAssistantControl(captured.entries[0], "3600", "на час")).toBe(
    false,
  );
  expect(
    applyAssistantControl(captured.entries[0], "3600", "на час", true),
  ).toBe(true);
  expect(seconds.value).toBe("3600");
});

it("previews an explicitly requested suggestion before entering it in a normal text field", () => {
  const name = new Input("text", "");
  name.context = "Name";
  mount("groups", [name], "Add group");
  const { entries } = captureAssistantScreen(["groups"], assistantLabels([{ name: "Name", add: "Add group" }]));
  const goal = "Придумай название для новой группы";
  expect(applyAssistantControl(entries[0], "Вечерняя смена", goal)).toBe(false);
  expect(applyAssistantControl(entries[0], "Вечерняя смена", goal, true)).toBe(true);
  expect(applyAssistantControl(entries[0], "Другой офис", "Назови Север", true)).toBe(false);
});

it("does not mistake the normal Save or Port caption for another form's SSH or RBAC control", () => {
  const field = new Input("number", "443");
  field.context = "Порт";
  const labels = assistantLabels([
    {
      "pages.groups.addGroup": "Добавить группу",
      save: "Сохранить",
      "rbac.save": "Сохранить",
      "pages.inbounds.port": "Порт",
      "pages.balancers.sshPort": "Порт",
    },
  ]);
  mount("groups", [field, new Part("Сохранить")], "Добавить группу");
  expect(captureAssistantScreen(["groups"], labels).screen.controls).toEqual([
    "field · Порт",
    "button · Сохранить",
  ]);
});

it("dismisses a real section introduction before inspecting the requested native draft", () => {
  const goal =
    "Открой форму добавления группы и заполни поле названия значением «Проверка агента». Не сохраняй.";
  const labels = assistantLabels([
    {
      close: "Закрыть",
      "pages.help.scenes.player.replay": "Заново",
      "menu.groups": "Группы",
      "pages.groups.addGroup": "Добавить группу",
      "pages.groups.groupName": "Название группы",
      create: "Создать",
    },
  ]);
  const close = new Part("Закрыть");
  close.attributes["data-assistant-dismiss-intro"] = "true";
  const replay = new Part("Заново");
  mount("groups", [replay, close], "Группы", true);
  const take = () => captureAssistantScreen(["groups"], labels, goal);
  const intro = take();
  expect(intro.screen.controls[0]).toBe("dismiss-intro · Закрыть");
  expect(intro.entries[0]).toMatchObject({
    kind: "button",
    terminal: false,
    auto: true,
  });
  expect(applyAssistantControl(intro.entries[0], "", goal)).toBe(true);
  const opener = new Part("Добавить группу");
  opener.attributes["data-assistant-editor"] = "open-create";
  mount("groups", [opener]);
  const ready = take();
  expect(ready.screen.controls).toEqual(["open-create · Добавить группу"]);
  expect(ready.entries[0]).toMatchObject({
    kind: "button",
    terminal: false,
    auto: true,
  });
  const field = new Input("text", "");
  field.context = "Название группы";
  mount("groups", [close, field, new Part("Создать")], "Добавить группу");
  expect(applyAssistantControl(ready.entries[0], "", goal)).toBe(false); // The background button is covered now.
  const draft = take();
  const entry = draft.entries.find((e) => e.label === "Название группы")!;
  expect(applyAssistantControl(entry, "Проверка агента", goal)).toBe(true);
  expect(verifyAssistantControl(entry, "Проверка агента", take())).toBe(true);
  const receipt = {
    root: draft.root,
    page: draft.page,
    entry,
    value: "Проверка агента",
  };
  expect(verifiedAssistantControlNumber(receipt, take())).toBe(
    take().entries.findIndex((e) => e.element === entry.element) + 1,
  );
  field.value = "Другое значение";
  expect(verifiedAssistantControlNumber(receipt, take())).toBeUndefined();
  expect(draft.entries.find((e) => e.label === "Создать")?.terminal).toBe(true);
  expect(draft.entries.find((e) => e.label === "Закрыть")?.terminal).toBe(true);
  expect(draft.screen.controls.join(" ")).not.toContain("dismiss-intro");
});

it("respects pointer suppression and gives a marked form opener priority over an ambiguous Create label", () => {
  const labels = assistantLabels([{ create: "Создать", cancel: "Отмена" }]);
  const open = new Part("Создать");
  open.attributes["data-assistant-editor"] = "open-create";
  const blocked = new Part("Отмена");
  blocked.pointer = "none";
  mount("groups", [open, blocked]);
  const snapshot = captureAssistantScreen(["groups"], labels);
  expect(snapshot.screen.controls).toEqual(["open-create · Создать"]);
  expect(snapshot.entries[0]).toMatchObject({
    kind: "button",
    auto: true,
    terminal: false,
  });
  open.pointer = "none";
  expect(
    applyAssistantControl(snapshot.entries[0], "", "Открой редактор"),
  ).toBe(false);
});

it("reports actual domain, IP, and transport settings only under the matching native field semantics", () => {
  const values = [
    ["Domain", "example.org"],
    ["Address", "2001:db8::1/128"],
    ["DNS", "192.0.2.0/24"],
    ["Transport", "grpc"],
    ["Strategy", "Использовать IPv6"],
    ["Host", "https://example.org/path?key=private"],
    ["Listen", "s3cr3tlongABCDEFGHIJKLMNOPQRSTUVWXYZ.example.org"],
    ["Description", "example.org"],
    ["Bind", "not an address"],
  ];
  const fields = values.map(([caption, value]) => {
    const el = new Input("text", value);
    el.context = caption;
    return el;
  });
  mount("xray", fields);
  const labels = assistantLabels([
    {
      domain: "Domain",
      address: "Address",
      dnsAddress: "DNS",
      transport: "Transport",
      domainStrategy: "Strategy",
      ipv6Choice: "Использовать IPv6",
      hostname: "Host",
      listen: "Listen",
      description: "Description",
      bindAddress: "Bind",
    },
  ]);
  const states = captureAssistantScreen(["xray"], labels).screen.observations;
  expect(states.map((state) => state.value)).toEqual([
    "example.org",
    "2001:db8::1/128",
    "192.0.2.0/24",
    "grpc",
    "Использовать IPv6",
    undefined,
    undefined,
    undefined,
    undefined,
  ]);
  const password = new Input("password", "hidden");
  mount("xray", [...fields, password], "Strategy");
  expect(
    captureAssistantScreen(["xray"], labels).screen.observations[0].value,
  ).toBeUndefined();
});
