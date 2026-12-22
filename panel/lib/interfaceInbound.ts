import { MASQUE_DEFAULT_PATH, describeMasqueIssue, isIpPrefix, validateMasqueInbound } from "./xrayMasque";

export function isInterfaceInbound(p: string): p is "masque" | "tun" {
  return p === "masque" || p === "tun";
}

function objectFromJson(text: string) {
  try {
    const value = JSON.parse(text);
    if (value && typeof value === "object" && !Array.isArray(value)) return value;
  } catch { /* An empty field uses the protocol defaults. */ }
  return {};
}

export function interfaceForm(protocol: string, settings = "", stream = "") {
  const s = objectFromJson(settings);
  const transport = objectFromJson(stream);
  const cert = transport.tlsSettings?.certificates?.[0];
  const tun = protocol === "tun";
  const prefixes = tun ? s.gateway : s.address;
  return {
    settings, stream,
    prefixes: String(Array.isArray(prefixes) ? prefixes.join(", ") : tun ? "10.78.0.1/30" : "10.77.0.1/24"),
    mtu: String(s.mtu ?? (tun ? 1500 : 1280)),
    path: String(transport.masqueSettings?.path ?? MASQUE_DEFAULT_PATH),
    cert: String(cert?.certificateFile ?? ""),
    key: String(cert?.keyFile ?? ""),
  };
}

export function buildInterfaceInbound(protocol: "masque" | "tun", f: ReturnType<typeof interfaceForm>) {
  const prefixes = f.prefixes.split(",").map(s => s.trim());
  const mtu = Number(f.mtu);
  if (!prefixes.every(isIpPrefix)) return { error: "CIDR (IPv4 / IPv6)" };
  if (!Number.isInteger(mtu) || mtu < 1280 || mtu > 65535) return { error: "MTU 1280–65535" };
  const settings = objectFromJson(f.settings);
  delete settings.clients;
  delete settings.users;
  if (protocol === "tun") {
    return { settings: JSON.stringify({ ...settings, gateway: prefixes, mtu }), stream: "{}" };
  }
  if (!f.cert.trim() || !f.key.trim()) return { error: "MASQUE requires TLS certificate and key file paths" };
  const stream = objectFromJson(f.stream);
  const tls = stream.tlsSettings ?? {};
  const certificates = [...(tls.certificates ?? [])];
  certificates[0] = { ...certificates[0], certificateFile: f.cert.trim(), keyFile: f.key.trim() };
  const streamSettings = {
    ...stream, network: "masque", security: "tls",
    tlsSettings: { ...tls, alpn: ["h3"], certificates },
    masqueSettings: { ...stream.masqueSettings, path: f.path.trim() || MASQUE_DEFAULT_PATH },
  };
  const server = { ...settings, address: prefixes, mtu };
  const issue = validateMasqueInbound({ settings: server, streamSettings })[0];
  if (issue) return { error: describeMasqueIssue(issue) };
  return { settings: JSON.stringify(server), stream: JSON.stringify(streamSettings) };
}
