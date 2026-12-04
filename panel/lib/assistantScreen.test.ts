import { afterEach, expect, it, vi } from "vitest";
import {
  assistantEditorAction,
  captureAssistantScreen,
  assistantFieldValue,
  assistantLabels,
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
        terminal: false,
      },
    ],
    screen: {
      page: "groups",
      pages: ["groups"],
      controls: ["button · Create group"],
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

it("reports the observed localized dialog and keeps its submit button distinct from its opener", () => {
  class Button {
    constructor(public textContent: string) {}
    closest() {
      return null;
    }
    matches() {
      return false;
    }
    getAttribute() {
      return null;
    }
    getClientRects() {
      return [1];
    }
  }
  let dialog = false;
  let title = "Добавить группу";
  let buttons = [new Button("Добавить группу")];
  const root = {
    matches: () => dialog,
    closest: () => null,
    getAttribute: (attr: string) => attr === "aria-labelledby" ? "editor-title" : null,
    getClientRects: () => [1],
    querySelectorAll: (selector: string) =>
      selector === "button,input,textarea,select" ? buttons : [],
  };
  vi.stubGlobal("window", {
    location: { pathname: "/panel/groups/", href: "/panel/groups/" },
    getComputedStyle: () => ({ visibility: "visible", display: "block" }),
  });
  vi.stubGlobal("document", {
    getElementById: (id: string) => id === "editor-title" ? { textContent: title } : null,
    querySelectorAll: () => (dialog ? [root] : []),
    querySelector: () => root,
  });
  vi.stubGlobal("HTMLButtonElement", Button);
  vi.stubGlobal("HTMLInputElement", class {});
  const labels = assistantLabels([
    { "pages.groups.addGroup": "Добавить группу", create: "Создать" },
  ]);
  const capture = () => captureAssistantScreen(["groups"], labels);
  const closed = capture();
  expect(closed.screen.dialog).toBeUndefined();
  expect(closed.screen.controls).toEqual(["open-create · Добавить группу"]);
  expect(closed.entries[0].kind).toBe("button");
  dialog = true;
  buttons = [new Button("Создать")];
  expect(capture().screen).toMatchObject({
    dialog: "Добавить группу",
    controls: ["button · Создать"],
  });
  title = "Private customer name";
  expect(capture().screen.dialog).toBeUndefined();
  expect(capture().screen.controls).toEqual(["manual · Создать"]);
});
