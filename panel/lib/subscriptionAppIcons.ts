import { sanitizeFaviconUrl } from "./publicPageMeta";

/** Favicon URLs for subscription UI (Add to app, installation guide). */
export function appFaviconUrl(domain: string): string {
  const d = domain.replace(/^https?:\/\//, "").split("/")[0] ?? domain;
  return `https://www.google.com/s2/favicons?sz=64&domain=${encodeURIComponent(d)}`;
}

export const APP_LOGO_ACCEPT = "image/png,image/jpeg,image/webp";
const maxFileBytes = 2 * 1024 * 1024;
const maxLogoChars = 96 * 1024;

/** Restrict inline images to raster logos. This exception is only for img sources. */
export function appLogoSrc(raw?: string): string {
  const value = raw?.trim() ?? "";
  if (/^data:/i.test(value)) {
    return value.length <= maxLogoChars && /^data:image\/(png|jpeg|webp);base64,[A-Za-z0-9+/]+={0,2}$/i.test(value) ? value : "";
  }
  return sanitizeFaviconUrl(value);
}

/** Store only a small re-encoded image in the subscription config, never the source file. */
export async function encodeAppLogo(file: File): Promise<string> {
  if (!file.size || file.size > maxFileBytes || !APP_LOGO_ACCEPT.split(",").includes(file.type)) {
    throw new Error("Unsupported app logo");
  }
  const image = await createImageBitmap(file);
  try {
    const { width, height } = image;
    if (!width || !height || width * height > 16_777_216) throw new Error("Invalid logo dimensions");
    const scale = Math.min(1, 128 / Math.max(width, height));
    const canvas = document.createElement("canvas");
    canvas.width = Math.max(1, Math.round(width * scale));
    canvas.height = Math.max(1, Math.round(height * scale));
    const ctx = canvas.getContext("2d");
    if (!ctx) throw new Error("Unable to process logo");
    ctx.imageSmoothingQuality = "high";
    ctx.drawImage(image, 0, 0, canvas.width, canvas.height);
    const encoded = appLogoSrc(canvas.toDataURL("image/webp", 0.9));
    if (!encoded) throw new Error("Invalid logo");
    return encoded;
  } finally {
    image.close();
  }
}
