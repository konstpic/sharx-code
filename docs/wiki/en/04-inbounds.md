# 4. Inbounds

[← Web Interface](./03-web-interface.md) | [Contents](./README.md) | [Nodes →](./05-nodes.md)

## Start with a community template

Open **Inbounds → Templates** and import a template. Review protocol, port, transport and TLS in the form. Keys are generated automatically. Assign workers in Multi-Node mode. Save and check core status, then publish the host via a [bundle](./13-bundles.md).

To publish a template, prepare a sanitized copy and review its saved version before using **Share**. Complete core configurations use a [separate gallery](./18-xray.md).

## Include XHTTP request headers in client links

Enter request headers under XHTTP. Set **Host** separately. Enable the option to include request headers in XHTTP links. Xray JSON subscriptions already contain those headers. Subscribers can see the values. Exclude cookies, keys and private tokens.

Refresh a test subscription and inspect the imported settings in the intended app. If headers appear in JSON but disappear when importing the link, check that client’s XHTTP support.

## What Is an Inbound

An **inbound** is a listener on the server that accepts incoming connections from client applications. Each inbound defines:

- **protocol** (VLESS, VMess, Trojan, etc.);
- **listening port**;
- **transport** (TCP, WebSocket, gRPC, REALITY, etc.);
- **TLS / REALITY** — encryption and masquerading;
- **authentication parameters** (UUID, password, flow).

End-user credentials (UUID, passwords) are stored in **clients**, not in the inbound. One inbound serves many clients.

### How clients receive an inbound

Inbound → worker or panel placement → host → bundle → client. Test each step with [First subscription and troubleshooting](./19-checks.md).

## Inbound List

The **Inbounds** page (`/panel/inbounds/`) shows a table of all inbounds:

| Column | Description |
|--------|-------------|
| ID | Identifier |
| Remark | Inbound name |
| Protocol | VLESS, VMess, etc. |
| Port | Listening port |
| Traffic ↑/↓ | Total traffic |
| Clients | Number of assigned clients |
| Status | Enabled / disabled |

Filters, sorting, and table/tile view toggle are available.

## Creating an Inbound

Click **Add inbound** — a step-by-step wizard opens.

### Step 1. Basic Parameters

| Field | Description |
|-------|-------------|
| **Remark** | Inbound name (for convenience) |
| **Protocol** | Choose from list (see below) |
| **Port** | Listening port (randomly generated, can be changed) |
| **Listen** | IP address (`0.0.0.0` — all interfaces) |
| **Enable** | Inbound activity |
| **Traffic reset** | Periodic counter reset: never / hour / day / week / month |

### Step 2. Transport (Stream / Transport)

Settings depend on the protocol. For Xray protocols:

| Parameter | Options |
|-----------|---------|
| **Network** | `tcp`, `ws`, `grpc`, `quic`, `xhttp`, `httpupgrade`, `kcp`, `h2` |
| **Security** | `none`, `tls`, `reality` |

#### TCP

Basic transport. Additionally: HTTP masquerading (header type).

#### WebSocket (ws)

| Field | Description |
|-------|-------------|
| Path | WebSocket path (e.g. `/ws`) |
| Host | Host header |

#### gRPC

| Field | Description |
|-------|-------------|
| Service Name | gRPC service name |
| Multi Mode | Multiplexing mode |

#### REALITY

| Field | Description |
|-------|-------------|
| Dest | Target address for masquerading (e.g. `www.google.com:443`) |
| Server Names | SNI names |
| Private Key / Public Key | REALITY keys |
| Short IDs | Short identifiers |

#### TLS

| Field | Description |
|-------|-------------|
| Certificate | Path to cert or Let's Encrypt |
| SNI | Server Name Indication |
| ALPN | `h2`, `http/1.1` |
| Fingerprint | TLS fingerprint (chrome, firefox, etc.) |

> TLS and REALITY parameters must match what your CDN or firewall allows.

### Step 3. Authentication

Depends on protocol:

| Protocol | Parameters |
|----------|------------|
| **VLESS** | Flow (xtls-rprx-vision, etc.), Decryption |
| **VMess** | Security (auto, aes-128-gcm, chacha20-poly1305, none) |
| **Trojan** | Password (set at client level) |
| **Shadowsocks** | Encryption method (aes-256-gcm, chacha20-poly1305, 2022-blake3, etc.) |
| **Hysteria 2** | Obfuscation (salamander), password |
| **WireGuard** | Secret Key, Peers |
| **AmneziaWG** | Sidecar parameters (Jc, Jmin, Jmax, S1, S2, H, etc.) |
| **Telemt (MTProto)** | MTProto proxy parameters (no Xray streamSettings) |

### Step 4. Sniffing

Enable detection of incoming traffic protocol:

- HTTP, TLS, QUIC, FakedNS
- Route Only / Metadata Only

### Step 5. Nodes (Multi-Node Only)

When Multi-Node mode is enabled:

1. Select **nodes** where this inbound will run.
2. For each assignment configure:
   - **Include in subscription** — whether to show in client subscription;
   - **Published address/port** — what the client sees (may differ from node address);
   - **Remark suffix** — addition to the name in the subscription.

## Protocols — Quick Reference

### VLESS

Modern Xray protocol. Supports XTLS Vision, REALITY. Recommended for new deployments.

**Typical setup:** VLESS + TCP + REALITY or VLESS + WS + TLS.

### VMess

Classic V2Ray protocol. Wide client support.

**Typical setup:** VMess + WS + TLS.

### Trojan

Masquerades as ordinary HTTPS traffic. Requires a valid TLS certificate.

### Shadowsocks

Lightweight proxy protocol. Supports 2022-blake3 methods.

### Mixed

SOCKS5 + HTTP proxy on one port.

### Hysteria 2

UDP protocol with high throughput. Supports salamander obfuscation.

### WireGuard

VPN via WireGuard inside Xray. UDP transport, no TCP/WebSocket.

Per-client traffic counters need **Xray 26.6.27 or newer** (older cores count only the whole inbound; the panel then attributes it to the client only when the inbound has exactly one client). The images ship a suitable core; update Xray on nodes you manage yourself.

**Private destinations.** Since Xray 26.6 the `freedom` outbound blocks connections from `vless`, `vmess`, `trojan`, `shadowsocks`, `hysteria` and `wireguard` inbounds to private, loopback and LAN addresses (`10.0.0.0/8`, `192.168.0.0/16`, `127.0.0.0/8`, ...). This protects the node's own network; clients of a WireGuard VPN that must reach a LAN behind the node need an explicit allow. Turn on **Allow clients to reach private networks** (Xray configuration or a core profile → General). It opens `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16` and `fc00::/7` and keeps loopback and `169.254.0.0/16` blocked. Two things are changed together: a routing rule that sends those ranges to `direct` is placed before the rule that blackholes `geoip:private` (the default template has it), and the `direct` outbound gets an allow rule. The outbound rule alone would change nothing, because routing blocks private addresses first. The outbound part written by hand:

```json
{ "tag": "direct", "protocol": "freedom",
  "settings": { "finalRules": [ { "action": "allow", "ip": ["192.168.0.0/16"] } ] } }
```

Allow only the ranges that are really needed.

### AmneziaWG

Modified WireGuard (Amnezia sidecar). Configuration is delivered as `.conf` for AmneziaVPN.

### Telemt (MTProto)

Telegram proxy. Runs as a sidecar, does not use Xray streamSettings.

**All Telemt Parameters.** The inbound editor lists every documented Telemt `config.toml` key (catalog generated from Telemt's `CONFIG_PARAMS` by `scripts/gen_telemt_catalog.py`; covers the 3.5.18 reference and the released WEB fields carrier_method, conveyor and vhosts.decoy.resolve, keys newer than the node's Telemt are marked `Telemt ≥ X` and not sent to old nodes). Closed-set string keys are drop-downs. Multi-value keys such as `[web] carriers` are chip multi-selects with explicit states: *Default* (key not written), *Disabled (false)* and one or more selected values. For `carriers` the selection order is the try-order (shown as 1, 2, …); the fixed `carrier` value is appended by Telemt as the last fallback, so it is not ignored. Duplicates, unknown values and an empty array are rejected on save.

---

## Step-by-Step Setup Examples

### Example 1: VLESS + REALITY (Recommended)

| Step | Parameter | Value |
|------|-----------|-------|
| 1. Basic | Protocol | VLESS |
| | Port | `443` |
| | Remark | `VLESS-REALITY` |
| 2. Transport | Network | tcp |
| | Security | reality |
| | Dest | `www.microsoft.com:443` |
| | Server Names | `www.microsoft.com` |
| | Short IDs | generate |
| 3. Authentication | Flow | `xtls-rprx-vision` (optional) |
| 5. Nodes | Select node | DE-Server |

Create a client with this inbound → subscription contains a string with REALITY parameters.

### Example 2: VLESS + WebSocket + TLS (Cloudflare CDN)

| Step | Parameter | Value |
|------|-----------|-------|
| 1. Basic | Protocol | VLESS |
| | Port on node | `10000` (local) |
| 2. Transport | Network | ws |
| | Path | `/ws` |
| | Security | none (TLS on CDN) |
| 5. Nodes | Node | EU-Server |

Then create a **host** → [Hosts](./06-hosts.md):

- Address: `cdn.example.com`, port `443`, mode **replace**
- HTTP Host: `cdn.example.com`, Path: `/ws`, Force TLS: **tls**

### Example 3: Shadowsocks 2022

| Step | Parameter | Value |
|------|-----------|-------|
| 1. Basic | Protocol | Shadowsocks |
| | Port | `8388` |
| 3. Authentication | Method | `2022-blake3-aes-256-gcm` |

Client password is generated at the client level.

### Example 4: AmneziaWG (Sidecar)

| Step | Parameter | Value |
|------|-----------|-------|
| 1. Basic | Protocol | AmneziaWG |
| 3. Authentication | Jc, Jmin, Jmax… | per Amnezia documentation |
| 5. Nodes | Node with AWG sidecar | select |

Client receives `.conf` for import into AmneziaVPN.

---

From the inbound row menu:

| Action | Description |
|--------|-------------|
| **Edit** | Change parameters |
| **Clone** | Copy settings (port and IP set anew) |
| **Reset traffic** | Zero the counter |
| **Clients** | List of clients on this inbound |
| **Export links** | Links for clients |
| **Delete** | Remove inbound |

## Single-Node vs Multi-Node

| | Single-node | Multi-Node |
|---|-------------|------------|
| Where Xray runs | On panel server | On remote nodes |
| Nodes step | Hidden | Required |
| Address in subscription | Panel address | Node (or host) address |

## Recommendations

1. **One protocol — one inbound** for different ports or transports.
2. **REALITY** — for bypassing blocks without your own domain.
3. **TLS + WS** — for CDN (Cloudflare, etc.).
4. **Match parameters** to client application capabilities.
5. With many inbounds, use **filters and sorting**.

## What's Next

- [Nodes](./05-nodes.md) — assign to workers
- [Hosts](./06-hosts.md) — public addresses for subscriptions (CDN)
- [Clients](./07-clients.md) — assign users

## VLESS post-quantum encryption

In a VLESS inbound the **Post-quantum encryption** block generates a key pair with `xray vlessenc`: **Decryption** (stored in the inbound, used by the server) and **Encryption** (the client value). Press **Generate**, pick the authentication (ML-KEM-768 is post-quantum, X25519 is not) and save.

- The client **Encryption** value is stored in the inbound settings and is added automatically to subscription links (`encryption=`) and JSON subscriptions; there is nothing to copy to clients manually.
- **Regenerate** asks for confirmation: already imported links and configs stop working until clients refresh the subscription.
- Advanced: connection method (`native` / `xorpub` / `random`, must match on both sides), ticket lifetime (`600s` = random 300-600 s, `0s` = 1-RTT only), 0-RTT on the client, optional padding (`probability-from-to`, e.g. `100-111-1111.75-0-111.50-0-3333`).
- Fallbacks cannot be combined with decryption (xray rejects it). The panel rejects a post-quantum Decryption without a client Encryption.
- If the panel host has no xray binary, keys are generated by the panel itself in the same format; values can also be pasted manually and are validated.
