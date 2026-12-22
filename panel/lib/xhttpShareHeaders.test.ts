import { expect, it } from "vitest";
import { buildStreamSettingsFromForm, defaultStreamForm, parseStreamSettingsToForm } from "./inboundDefaults";

it("keeps XHTTP header export opt-in through edits", () => {
  const form = defaultStreamForm();
  form.network = "xhttp";
  form.xhttpHeaders = [{ name: "X-Demo", value: "test" }];
  expect(JSON.parse(buildStreamSettingsFromForm(form, "vless")).xhttpSettings.shareHeaders).toBeUndefined();
  form.xhttpShareHeaders = true;
  const edited = parseStreamSettingsToForm(buildStreamSettingsFromForm(form, "vless"), "vless");
  expect(edited.xhttpShareHeaders).toBe(true);
  expect(edited.xhttpHeaders).toEqual(form.xhttpHeaders);
});
