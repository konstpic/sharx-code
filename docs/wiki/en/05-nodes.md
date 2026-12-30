# 5. Nodes

[← Inbounds](./04-inbounds.md) | [Contents](./README.md) | [Hosts →](./06-hosts.md)

## Network Map

Open **Network Map** below Overview. Hover over a card to highlight connections. Click a group to expand it. To isolate one branch, select an object from the list or click its card and choose **Route**. Click **Whole network** to return to the overview.

Each host can link to one or more inbounds. The map shows the host’s assigned node or pool when configured. Drag cards to rearrange the map. Reset restores the default layout and zoom.

Moving dots show the direction of traffic using changes in byte counters. Dashed lines show configured connections without a measured rate. An inbound assigned to multiple nodes does not distribute its total across those nodes. The chart keeps up to a minute of samples while open. Pause freezes the view. Wait for two samples after resuming.

Clients mode shows per-node totals and lets you select a single client. It requires read access to both nodes and clients. The map falls back to polling if the WebSocket disconnects.

### Reading the map

Select a node in **Topology** to open **Traffic**. The stacked columns show bytes per interval for the entire node. Choose a period from 15 minutes to 90 days. Hover over a column for the upload and download totals. Grey marks a missing measurement. An empty interval with a measurement means zero bytes. The latest interval can still grow.

The address strip lists the most recent API probe with its timestamp, interface addresses reported by the worker and, for a selected pool, the backends and TCP latency reported by the balancer. These measurements do not identify a client's IP or prove which connection carried a packet. Opening the map does not start a new IP probe.

**Mesh links** shows directional probe RTT and packet loss. Read the path in the last column separately, since a direct probe can fail while transit remains available. Filter by a node to include links where it acts as transit. Click a linked node to focus its branch. **Route changes** keeps the last 100 observed transit changes in the controller's data directory. A missing agent report starts a new baseline. A direct route can still be unhealthy. Older controllers leave the history empty.

**Capacity** requires both dashboard and node read permissions. Select a row's node to inspect its branch. The map shows online nodes with recent health checks, ordered by severity. It refreshes the estimates every 30 seconds. The warnings appear on the map only.

- Usage of 80% triggers a warning and 95% is critical. An early warning also appears when the disk or a non-resetting quota may fill within 24 hours, or the link within 5 minutes.
- The quota estimate uses the last five minutes of traffic. It projects up to 30 days assuming no reset. A scheduled reset day is shown next to the limit.
- Disk growth uses at least ten minutes of recent measurements and projects up to seven days. The link estimate uses combined receive and transmit rates against the configured bandwidth and requires at least five samples while the map is open.
- A dash means no supported measurement or configured limit. The map hides disk and link estimates when too few samples are available or the growth trend is unreliable. The quota estimate uses the five-minute average even when traffic fluctuates.

## What Is a Node

A **node** is a remote server with a SharX worker and Xray that processes client traffic. The panel manages nodes centrally: sends configuration, checks status, collects statistics.

Nodes are used only in **Multi-Node** mode.

## Enabling Multi-Node Mode

1. Open **Panel Settings → “Panel & general”** and find the **“Nodes and network”** section.
2. Enable the **Multi-Node mode** toggle.
3. Save settings.

After enabling:

- Xray **does not start** on the panel server;
- configurations are **sent** to worker nodes;
- inbounds **must be assigned** to nodes;
- subscriptions are built from **hosts**: every node with an inbound gets a "Node" host (before 2.0 node addresses were added when the subscription was assembled).

The sidebar **Nodes** section appears with subsections: Node management, Statistics, Geography, **Balancers** (see [Balancers](./14-balancers.md)).

## Adding a Node

**Nodes** page (`/panel/nodes/`) → **Add node**.

The wizard has three steps.

### Step 1. New Node

| Field | Description |
|-------|-------------|
| **Node name** | Unique name (can include country flag 🇩🇪🇺🇸) |
| **Address / URL** | Node server IP or domain |
| **Port** | Worker API port (default **8080**) |
| **TLS** | Use HTTPS for API |
| **Traffic limit (GB)** | 0 = unlimited |

### Step 2. Registration

Two sub-steps:

#### 2.1. Register in Panel

Click **Create node record** (or similar button on the sub-step).

The panel:
1. Creates a database record.
2. Generates **SECRET_KEY** — base64 JSON bundle (TLS, mTLS, JWT).
3. Shows ready **`docker-compose.yml`**:

```yaml
# fragment — real values are substituted automatically
services:
  sharx-node:
    environment:
      PANEL_URL: https://panel.example.com
      SECRET_KEY: eyJ...base64...
```

**Actions:**
1. Click **Copy** on the compose block.
2. Do not edit `SECRET_KEY` manually.

#### 2.2. Connect Node

On the **node server** (separate VPS):

```bash
# 1. Prepare directory
mkdir -p ~/sharx-node && cd ~/sharx-node

# 2. Create compose file
nano docker-compose.yml
# Paste copied content, save (Ctrl+O, Enter, Ctrl+X)

# 3. Start
docker compose up -d --build

# 4. Check logs
docker compose logs -f
```

**Node server requirements:**
- Linux with Docker;
- inbound ports open (443, 10000, etc.);
- `/dev/net/tun` (for VPN protocols);
- outbound access to panel `PANEL_URL`.

Return to the panel → click **Check** (health-check).

**Success:** status **online**, Xray — **Running**.

**Offline error:**
- panel cannot reach node at `address:8080`;
- incorrect `SECRET_KEY`;
- firewall blocks node API port (8080) from panel IP.

### Step 3. Xray Profile for Node

Optionally assign an **Xray core config profile** for this node:

- **Skip** — use default profile;
- **Assign and close** — bind selected profile.

## Installing a Node over SSH

When installing a node or a [balancer](./14-balancers.md) over SSH the panel first reads the server's **SSH host key fingerprint** and asks you to confirm it ("Confirm the server's SSH host key" → **Fingerprint matches, connect**). Compare it with the output of `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server. Without a confirmed fingerprint the connection is rejected (before 2.0 any key was accepted). For the API: call `POST /panel/node/ssh-hostkey` first, then pass `hostKeyFingerprint` to `POST /panel/node/ssh-provision`.

## Manual Node Deployment

Typical node `docker-compose.yml` contains:

```yaml
environment:
  SECRET_KEY: <base64 bundle from panel>
  PANEL_URL: https://panel.example.com
  NODE_ADDRESS: <public IP if auto-detection doesn't work>
```

- `network_mode: host` — recommended;
- volumes: `cert/`, `data/`, `logs/`;
- Telemt and AmneziaWG sidecars if needed.

Details: `node/README.md`.

## Node Authentication

| Mode | Description |
|------|-------------|
| **Pairing (recommended)** | mTLS + JWT via `SECRET_KEY`. Secure exchange. |
| **Legacy** | Static API key (deprecated, for compatibility). |

In pairing mode, separate manual TLS setup on the node is **not required** — everything is set by the `SECRET_KEY` bundle.

## Node List

Table / tiles with information:

| Field | Description |
|-------|-------------|
| **Status** | `online` / `offline` / `unknown` — API availability |
| **Xray** | Running / Stopped / Error — core state on node |
| **Telemt** | MTProto sidecar state |
| **AmneziaWG** | AmneziaWG sidecar state |
| **Traffic** | Upload / download |
| **Inbounds** | Assigned connections |
| **Profiles** | Core configuration profiles |

## Node Actions

| Action | Description |
|--------|-------------|
| **Check** | API health-check |
| **Reload config** | Push configuration to node |
| **Stop / Start Xray** | Core management |
| **Stop / Start Telemt** | MTProto sidecar management |
| **Stop / Start AmneziaWG** | AWG sidecar management |
| **Edit** | Change name, address, limits |
| **Disable** | Temporarily stop sync (without deletion) |
| **Delete** | Remove node from panel |

## IPv4 / IPv6: checks and switching

A node can have two API addresses: the primary **Node address** (e.g. `http://1.2.3.4:8080`) and an optional **IPv6 API address** (`http://[2a12:...]:8080`) in the edit form. The **Panel → node address** switch selects which one the panel uses to call the node API (health check, config push, stats):

- **Auto (main address)** — the primary address is used (default behaviour);
- **IPv4** — the primary address;
- **IPv6** — the IPv6 API address; when the IPv6 field is empty, the panel falls back to the primary address (the selection does not guarantee IPv6 is used).

The address clients see in subscriptions does not change — it is still the primary node address (or the host from the binding).

**IPv4/IPv6 check.** Requires `nodes:read` and `nodes:diagnose`. The **Check IPv4/IPv6** button in the node form probes the node API over both families: it resolves the A/AAAA records of the host (or uses the IP literals given), TCP-connects to the API port and measures the latency. The result is stored on the node and shown next to the address in the node list as **IPv4 ✓/✗** and **IPv6 ✓/✗** badges; the form shows the dialed address and latency or the error text.

**Server interface addresses.** The node worker reports its interface addresses (IPv4 and IPv6, excluding loopback and link-local) in `GET /api/v1/status` (key `interfaces`); the panel shows them in the node form as **Server IPv4** / **Server IPv6**. The values are bare IP literals, while the IPv6 API address field expects a URL: when copying one, add the scheme, square brackets and the API port — e.g. `http://[2001:db8::1]:8080`.

## Assigning Inbounds to Nodes

When creating or editing an **inbound**, on the **Nodes** step:

1. Select one or more nodes.
2. For each assignment configure:
   - **Include in subscription** — show endpoint in client subscription;
   - **Published address** — address the client sees;
   - **Published port** — port in subscription;
   - **Remark suffix** — addition to server name in subscription.

One inbound can be assigned to **multiple nodes**. For each assignment the panel creates a "Node" host itself (edit address, port, suffix and description in **Hosts**); the client gets it in the subscription if the host is in one of the client's [bundles](./13-bundles.md). If the bundle has auto-add enabled, the host of a new node is appended to the bundle automatically.

An empty node list when editing an inbound detaches the inbound from all nodes. When a node is deleted its hosts are removed, but clients keep their access.

## Statistics and Geography

Compare traffic on the dashboard and in node traffic history. Open **Nodes → Geography** (`/panel/nodes/geography/`) for coordinates and their source. For private paths see [Mesh and relays](./17-mesh.md).

## Node Traffic Limit

The **Traffic limit (GB)** field on a node limits total traffic through that node. Value `0` — unlimited.

## Uplink Bandwidth (Load-Based Balancing)

The **Uplink bandwidth (Mbps)** field tells the panel this node's real network capacity so a balancer pool with **Member weight → Auto: by node load** can weight it correctly (see [Balancers → Member weight](./14-balancers.md#member-weight-manual-auto-by-node-load-auto-by-ping)). Value `0` — unknown; the node still works normally and can still be used with manual weights or "Auto: by ping", it just always gets a low fallback weight under load mode instead of being weighted by real usage.

## Troubleshooting

| Problem | Solution |
|---------|----------|
| Node offline | Check container is running; API port reachable from panel; firewall |
| Pairing error | Ensure `SECRET_KEY` and `PANEL_URL` copied from panel unchanged |
| Xray won't start | Check logs on node; ensure inbounds are assigned |
| Panel can't reach node | With HTTPS panel — CA trust on node; check `NODE_ADDRESS` |

## Full Cycle: Panel to Working Node

```
1. Panel Settings → “Panel & general” → “Nodes and network” → enable “Multi-Node Mode”
2. Nodes → Add node → fill name and address
3. Registration step → copy docker-compose.yml
4. On node server: docker compose up -d --build
5. In panel: Check → status online
6. Inbounds → create inbound → Nodes step → select this node
7. Hosts → check the node host; (optional) add an address host for your own domain
8. Bundles → create a bundle with the needed hosts
9. Clients → create client → pick the bundle
10. Verify subscription in client application
```

## Node statistics, geography and Mesh in chat

In multi-node mode, “Show node statistics” returns recorded upload, download and all-time counters across the fleet. “Show node geography” returns the number of nodes with coordinates and whether the panel has a saved map position. These summaries use the same worker records as the statistics and geography pages.

“Show Mesh status” returns the controller state and probe settings. To change the interval, ask “Set the Mesh probe interval to 60 seconds”. Valid intervals run from 15 to 300 seconds. When you run the plan, the assistant checks the previously observed value, saves through the native Mesh service and reads back the interval.

## What's Next

- [Hosts](./06-hosts.md) — public addresses and CDN for subscriptions
- [Inbounds](./04-inbounds.md) — assign inbounds to nodes
- [Bundles](./13-bundles.md), [Balancers](./14-balancers.md)
- [Clients](./07-clients.md)
