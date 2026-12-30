# 3. Web Interface

[← Installation](./02-installation.md) | [Contents](./README.md) | [Inbounds →](./04-inbounds.md)

## Logging In

1. Open the panel URL in your browser (default `http://server:2053`).
2. Enter the administrator login and password.
3. If two-factor authentication (2FA) is enabled, enter the TOTP code or confirm via Telegram.

The session is stored in encrypted cookies — you don't need to re-enter the password until the session expires or you log out.

The sign-in screen greets you in the panel language. Use the language selector in the header to change it. The waves behind the form use the theme accent and stay still when your system requests reduced motion.

## Interface Layout

```
┌──────────────────────────────────────────────────────────────┐
│  SharX Panel          ★ GitHub  Telegram  Donate  v1.6.6   │
├────────────┬─────────────────────────────────────────────────┤
│            │                                                 │
│  Sidebar   │              Main area                          │
│  menu      │         (tables, forms, charts)               │
│            │                                                 │
│            │                                                 │
└────────────┴─────────────────────────────────────────────────┘
```

### Header

- **SharX Panel** name and version.
- Links: GitHub, Telegram, Donate.
- Update indicator (when a new version is available).

### Sidebar Menu

| Item | Route | Description |
|------|-------|-------------|
| **Overview** | `/panel/` | Personal dashboards and monitoring widgets |
| **Inbounds** | `/panel/inbounds/` | Inbound management |
| **Nodes** * | `/panel/nodes/` | Worker servers (Multi-Node only) |
| ↳ Management | `/panel/nodes/` | Node list and creation |
| ↳ Statistics | `/panel/nodes/statistics/` | Traffic per node |
| ↳ Geography | `/panel/nodes/geography/` | Location map |
| **Hosts** | `/panel/hosts/` | Public addresses for subscriptions (Multi-Node only) |
| **Clients** | `/panel/clients/` | End users |
| ↳ Management | `/panel/clients/` | List, create, edit |
| ↳ Statistics | `/panel/clients/statistics/` | Traffic per client |
| **Groups** | `/panel/groups/` | Client groups |
| **Settings** | `/panel/settings/general/` | Panel configuration |
| **Xray** | `/panel/xray/` | Core configuration template |
| ↳ Template | `/panel/xray/` | Base Xray JSON template |
| ↳ Geo files | `/panel/xray/geo/` | geoip.dat, geosite.dat |
| ↳ Core profiles | `/panel/xray-core-config-profiles/` | Configuration profiles |
| **API Docs** | `/panel/api-docs/` | REST API reference |
| **Logout** | `/logout/` | End session |

\* The **Nodes** section appears only when Multi-Node mode is enabled.

## Dashboard

Open **Overview** with `dashboard:read`. The first time you open it, choose **Use monitoring** to open a dashboard based on the **Network overview** preset or **Keep my layout** to stay on the current board. The panel saves each user's choice separately. Both options preserve existing boards and their settings.

- Switch boards using the tabs. If you have more than six boards, select one from the list.
- On a **Network overview** board, **My dashboards** opens the first board that uses a different preset or no preset, if there is one.
- On a regular board, select **Monitoring** to open your existing **Network overview** with all your edits or create one. If all 12 slots are full, free up a slot before adding a new board. The panel never deletes a board automatically.

On the first save in 2.18.0, the panel creates a personal copy of your dashboards. From then on, edits in an older tab or after downgrading to 2.17.9 stay in the older version. Returning to 2.18.0 opens the new copy.

### Customizing a dashboard

Select **Network overview** under **Presets**. The 12-column grid contains seven tiles. In multi-node mode with `nodes:read`, the top row shows node availability, online clients, traffic volume and API latency. Below it are a bandwidth chart, a network diagram and a server table.

On a single server or without `nodes:read`, the preset shows the panel host. The top row shows CPU load, online clients, disk usage and memory usage. Below it are network interface speeds, system information and resource charts for the current session.

Select **Customize dashboard**. Under **Tile catalog → Monitoring**, you'll find ten widgets, including all seven preset tiles plus separate CPU, memory and disk usage charts. Add individual tiles to any board or insert the ready-made set. Metric charts also support **Smooth line** and **Smooth area**.

Drag the tiles into place and resize them. The panel saves each tile's position and size automatically. Wait for **Saved**, then select **Done**.

### Network monitoring

In Multi-Node mode, users with `nodes:read` see network-wide metrics. A client on several nodes counts once in the network total. Balancer links require `balancers:read`.

Select a node in the diagram or table to see its traffic, CPU, memory, disk usage and latency. The arrow beside the title returns to the network overview. Both views have a period selector that defaults to 24 hours.

| Period | Chart interval |
|---|---|
| 1 hour | 1 minute |
| 6 hours | 3 minutes |
| 24 hours | 10 minutes |
| 7 days | 1 hour |

The dashboard requests current metrics every 10 seconds, balancer links every 30 seconds and history once a minute. Select **Refresh · 10 s** to pause updates for monitoring tiles only. Other widgets on the same board continue to refresh. Select **Resume** to restart them. Choosing another node or period while paused loads the requested data once. The panel continues polling nodes in the background.

### Reading the metrics

- **Traffic** comes from per-minute node inbound counters in PostgreSQL. The current rate covers the last full minute. The chart shows the average rate for each interval. Coverage is the share of expected node minutes with measurements. When coverage is incomplete, totals include only observed data. Gaps indicate missing samples. Zero means the node reported no traffic.
- **Latency p95** is the time within which 95% of measured node API requests completed. The panel samples resource usage, latency, availability and online client counts from background polls once a minute. It keeps up to seven days and 250,000 samples across all nodes in process memory. Larger deployments may have a shorter history. These samples start accumulating again after a restart. Traffic history persists in PostgreSQL.
- **Panel host** appears on a single-server installation or without `nodes:read`. It shows host resource usage, Xray status and rates on the host's network interfaces. Charts hold up to 360 samples from the current session. Leaving monitoring or reloading the page clears them.

## Diagnostics

Open **Diagnostics** with `dashboard:read` and click **Refresh** for a fresh snapshot. Node, balancer and Mesh details require read access to each section. The time under the server name shows the last agent poll. The TCP result has its own timestamp. A manual probe requires read access and `nodes:diagnose` or `balancers:diagnose`, with a ten-second cooldown per target. An open TCP port shows reachability from the panel. Test a client session separately.

With `settings:read` the panel shows local panel and subscription certificate expiration dates and warns 30 days before expiry. Check TLS termination on external proxies separately.

**Updates** compares reported versions, standard Docker image versions and upstream releases. Opening Diagnostics checks the public GitHub API. The panel caches results for an hour or 15 minutes on failure. Refresh or reopen after expiry to check again. AmneziaWG-go uses tags. A dash means no runtime version was reported. See [host preparation](../../worker-rollout.md) before starting a staged worker update from the version menu.

### Settings history and selective restore

Open **Diagnostics → Settings history** with `dashboard:read`, `settings:read` and `audit:read`. The last 30 changes to the general settings form and its fields are retained with actor and time. Select a row to see its changes above and the differences between current values and the snapshot **before** that save below.

Restore also requires `settings:update` and `settings:security`. Select fields and confirm. Later changes to unrelated fields are unchecked by default. Restore creates its own revision. If another admin edited the settings in the meantime, refresh and review again. Changing addresses or ports may require restarting the panel.

Only field names are recorded for tokens, secret paths, MFA, headers, external URLs and arbitrary JSON. Manage environment overrides on the host. A snapshot excludes accounts, permissions, clients and infrastructure membership. Use a database backup to restore a whole installation.

### Xray history and restore

**Xray history** requires `dashboard:read`, `audit:read` and `xray:read`. Starting in 2.18.0 it retains up to 30 JSON changes per profile and template, with actor, timestamp and changed paths. The database stores complete versions including any secrets. Restrict access to history and backups. Removing a profile also removes its history.

Restore additionally requires `xray:update`. Review the second comparison against the live configuration. Restore reverts to the version **before** the selected change and leaves node assignments, name and default flag intact. The panel sends a restored profile to assigned nodes. Restart Xray separately to apply a template. Restore creates its own history entry. On conflict, refresh and compare again.

## Settings (Tabs)

| Tab | Contents |
|-----|----------|
| **General** | Domain, ports, TLS, Multi-Node mode, theme, language |
| **Security** | 2FA (TOTP), API tokens, HWID mode |
| **Telegram** | Bot for notifications and login |
| **Subscription** | Subscription page builder |
| **Grafana** | Loki, VictoriaMetrics, dashboard integration |
| **Administrator** | Change login/password, restart panel |

## Section Help

On **Inbounds**, **Nodes**, **Clients**, and **Hosts** pages, the header has a **?** (help) button — a brief description of the section and main actions.

## Language and Theme

Choose your language on the sign-in screen or under **Settings → Panel & general**.

Open **Settings → Panel & general → Panel theme** to choose a palette. Viewing requires `settings:read`. Changing the theme also requires `settings:update`. Organization-scoped accounts cannot change the shared theme. If two-factor authentication is required, set it up first. The selected theme applies to all users and the sign-in screen. **Mandarin** is a separate dark theme with orange and amber accents. Charts follow the selected palette. The subscription page has its own appearance settings.

## Public Subscription Page

Separate route `/panel/sub/?id=<subId>` — page for end users without the panel sidebar. Opens when following a subscription link from a browser.

## API Docs

Built-in REST API viewer (`/panel/api-docs/`) — endpoint descriptions for automation and integrations. Full documentation: `web/docs/API.md`.

## DB Inspector

**Settings → DB Inspector** (`/panel/db-inspector/`) — PostgreSQL table viewer for debugging. Not intended for everyday use.

## Typical Workflow

```
1. Dashboard       → check system status
2. Inbounds        → create/configure inbound
3. Clients         → add user, assign inbound
4. Panel Settings → “Subscription & JSON” → design subscription page
5. Give client the subscription link
```

For multi-node:

```
1. Settings → enable Multi-Node
2. Nodes → add workers
3. Inbounds → create inbound → assign nodes
4. Hosts → configure CDN/domains for subscriptions
5. Clients → create and assign inbounds
6. Panel Settings → “Subscription & JSON” → design page
```

## Dashboard widget: Telegram DC availability (Telemt)

The **Telemt DC** widget shows how every running Telemt (MTProto) instance reaches the Telegram datacenters. It appears only when at least one Telemt inbound is running (on the panel host in standalone mode, or on worker nodes in multi-node mode).

**How data is collected.** The browser polls `GET /panel/api/inbounds/telemtDcStatus` (default every 15 s; 5/15/30/60 s selectable, remembered in the browser). The panel asks each Telemt instance's local control API (`/v1/stats/dcs`, `/v1/runtime/upstream_quality`, `/v1/runtime/me_pool_state`, `/v1/runtime/me_quality`); in multi-node mode each node agent does this locally and the panel fans out to all nodes in parallel with an 8 s per-node timeout. Results are cached for a few seconds, so several open dashboards do not multiply the load. If a node stops answering, its last known data is shown for up to 10 minutes, marked as stale, together with the error; other nodes are not affected. Charts and "since" timers are built in the browser from successive polls (about 40 points per DC, kept for the browser session).

**States.**

| State | Meaning |
|-------|---------|
| available (up) | Endpoints are reachable and the required Middle-End writers are alive (or, without ME, upstream probes reach the DC). |
| degraded | Fewer writers alive than required, or fewer than 50% of the DC's endpoints reachable. Capacity is reduced but traffic still flows. |
| unavailable (down) | No reachable endpoint, no alive writer, or every healthy upstream reports the DC unreachable. |
| unknown | Telemt has no data for this DC yet. |

State is always shown with an icon and text, not only colour.

**Fields.** RTT is the Middle-End round-trip time (or the best upstream connect latency when ME has no value); *Endpoints* are reachable/total ME endpoints; *ME writers* are alive/required writer connections and *Coverage* is their ratio; *Sessions* are client sessions bound to the DC; *IP family* is IPv4/IPv6/both/unreachable as seen by upstream probes; *Source* tells whether the state comes from the Middle-End pool or from upstream probes. DC ids: `DC1`-`DC5` are the main datacenters, `DCn media` (negative ids in Telemt) are media datacenters, `DC203 CDN` is the CDN cluster. Expanding a DC also shows the writer floor (min/target/max), endpoints with their writer counts, refills in progress and upstream reachability; the instance details show the ME writer pool, reconnect/route-drop counters and each upstream route's health.

**Layout adapts to the tile size.** A small tile shows one summary line and coloured DC dots; a medium tile shows chips per DC; a large tile shows a table with RTT sparklines. The tile scrolls internally.

**Working with it.** The header shows overall health (all up / N degraded / N down), counts by panel and node, the age of the last update with a freshness indicator, a refresh button, pause/resume, the poll interval, an opt-in browser notification when a DC goes from up to down, and buttons to copy a diagnostic summary (text or JSON) for support. Filters: problems only, node, search by tag/remark/node name; sort by problems, RTT or sessions; group by node or by DC. DCs whose state changed since the previous poll flash briefly, and the **Events** list keeps the last 20 transitions.

**Unavailable instances** show a reason code with a hint: `api_disabled` (enable `server.api.enabled` in the Telemt parameters), `feature_disabled` (set `server.api.minimal_runtime_enabled = true`), `unreachable` (check that the API listen address is enabled, the inbound is running and its log is clean), `source_unavailable` (Telemt has no snapshot yet; wait after a restart).

## What's Next

- [Inbounds](./04-inbounds.md)
- [Clients](./07-clients.md)
- [Hosts](./06-hosts.md)


## Custom dashboard panels: available metrics

Custom panels (metric kind) pick their data from a searchable catalogue, grouped as Panel resources, Network, Clients, Nodes (aggregates), Node: <name>, Balancers (aggregates), Balancer: <name>, Telemt, Traffic, Database and Panel process. Saved panels reference metrics by id, so ids never change.

- **Aggregates.** `nodes.*` and `balancers.*` combine every enabled node or balancer: `nodes.cpu.avg|max|min`, `nodes.mem.avg|max`, `nodes.disk.avg|max`, `nodes.latency.avg|max`, `nodes.traffic.up|down|total`, `nodes.rate.up|down` (bytes/s over the last 5 minutes), `nodes.clients.online`, `nodes.offline`, `balancers.connections`, `balancers.healthy`, `balancers.pools.unhealthy` (backends reported down), `balancers.rate.in|out`, `balancers.errors`, `balancers.failovers` and more.
- **Per entity.** Every node and balancer is selectable by name: `node:<id>:cpu`, `node:<id>:traffic.down`, `node:<id>:status`, `balancer:<id>:connections`, `balancer:<id>:healthy`. The label is "<name> · <metric>". If the node or balancer is deleted (or you lose access), the panel shows "no data" and the editor lists the metric as unavailable instead of failing.
- **Panel counters.** `stats.clients.*`, `stats.inbounds.*`, `traffic.up|down|total`, `traffic.rate.up|down`, `audit.events24h|failed24h` (the audit counters need `audit:read`).
- **Source.** `GET /panel/api/server/dashboardMetrics` (permission `dashboard:read`; node data additionally needs `nodes:read`, balancer data `balancers:read`). It is cached for about 8 seconds on the server, uses grouped queries only and never contacts nodes or agents: values come from the last health check and resource poll. An offline node or balancer returns null for live values (CPU, connections, ...) while traffic totals stay.
- **Units and levels.** Values are formatted by unit (bytes, bytes/s, percent, ms, count, duration, status). Metrics carry default warn/critical levels as metadata (CPU 70/90 %, memory and disk 80/90 %, latency 150/500 ms, healthy backends below 99/50 %).
- **Templates.** "Nodes overview" (one card per node: status, CPU, memory, traffic, clients online) and "Balancers overview" (status, connections, healthy backends, throughput, errors).
