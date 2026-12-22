import { afterEach, describe, expect, it, vi } from "vitest";
import { appLogoSrc, encodeAppLogo } from "./subscriptionAppIcons";
import { appButtonSchema, installationAppEntrySchema } from "./sharxSubpageConfig";
import { readApps, resolveNodeApps } from "./subLayout/apps";
import { safeUrl } from "./subLayout/template";

const logo = "data:image/webp;base64,UklGRg==";

describe("subscription app logos", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("scales without cropping, closes the decoded image and stores only the canvas output", async () => {
    const image = { width: 800, height: 400, close: vi.fn() };
    const drawImage = vi.fn();
    const canvas = { width: 0, height: 0, getContext: () => ({ drawImage }), toDataURL: () => logo };
    vi.stubGlobal("document", { createElement: () => canvas });
    vi.stubGlobal("createImageBitmap", async () => image);
    expect(await encodeAppLogo(new File(["example"], "app.png", { type: "image/png" }))).toBe(logo);
    expect(drawImage).toHaveBeenCalledWith(image, 0, 0, 128, 64);
    expect(image.close).toHaveBeenCalledOnce();
  });

  it("rejects oversized or unsupported input before decoding", async () => {
    const decode = vi.fn();
    vi.stubGlobal("createImageBitmap", decode);
    await expect(encodeAppLogo(new File(["<svg/>"], "icon.svg", { type: "image/svg+xml" }))).rejects.toThrow();
    await expect(encodeAppLogo(new File([new Uint8Array(2 ** 21 + 1)], "icon.png", { type: "image/png" }))).rejects.toThrow();
    expect(decode).not.toHaveBeenCalled();
  });

  it("permits embedded raster images only as logo sources, keeps URL icons", () => {
    for (const src of [logo, "https://example.org/i.svg", "/icons/icon.png"]) expect(appLogoSrc(src)).toBe(src);
    for (const src of ["javascript:alert(1)", "data:image/svg+xml;base64,AAAA", "data:text/html;base64,AAAA", logo + "A".repeat(100000)]) expect(appLogoSrc(src)).toBe("");
    expect(safeUrl(logo)).toBe("");
  });

  it("persists logos in guides, classic buttons and the designer's public buttons", () => {
    const entry = JSON.parse(JSON.stringify({ id: "my-app", app: "custom", label: "My app", iconUrl: logo, deepLinkTemplate: "my-app://add/{urlEncoded}" }));
    expect(installationAppEntrySchema.parse(entry).iconUrl).toBe(logo);
    expect(appButtonSchema.parse(entry).iconUrl).toBe(logo);
    const props = readApps({ apps: [entry] });
    const buttons = resolveNodeApps(props, { subscriptionUrl: "https://example.org/sub" }, [], []);
    expect(buttons.find((b) => b.label === "My app")?.iconUrl).toBe(logo);
  });
});
