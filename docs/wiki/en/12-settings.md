# 12. Panel Settings

[← HWID and Limits](./11-hwid-and-limits.md) | [Contents](./README.md)

The **Panel Settings** section (`/panel/settings/`) has five tabs: “Panel & general”, “Security”, “Telegram”, “Subscription & JSON”, “Grafana” (the same menu also has the “DB Inspector” page).

> Accurate for panel v1.10 (checked against the source code). The exact names and location of every setting are in the UI map used by the assistant bot.

---

## Panel & general

Tab sections: “Interface”, “Secret URL paths” (domain, port, certificate/key paths, panel and subscription URL prefixes), “Thresholds and display”, “Logging”, “Nodes and network” (**“Multi-Node Mode”**), “Client restrictions” (HWID, IP limit, restricting the subscription by client app), “Panel restart” (the “Restart Panel” button).

`/panel/settings/general/`

| Parameter | Description |
|-----------|-------------|
| **Domain name** | Public panel domain |
| **Port** | Web interface port (synced with `XUI_WEB_PORT`) |
| **Certificate / key path** | TLS for panel |
| **Subscription domain** | Domain for subscription links |
| **Subscription port** | Subscription service port (`XUI_SUB_PORT`) |
| **Subscription path** | URI path (`XUI_SUB_PATH`) |
| **Multi-Node mode** | Enable distributed architecture |
| **Panel language** | Interface language |
| **Theme** | Light / dark |
| **Timezone** | For date display |
| **Xray version** | Core version management |
| **Panel update** | Check and install updates |

### Multi-Node Mode

When enabled:

- Xray Core **does not run** locally on panel;
- configurations are **sent** to worker nodes;
- inbounds **must be assigned** to nodes;
- subscriptions use **node addresses**.

---

## Security

> The “Security” tab contains: 2FA/TOTP, API tokens, sessions and the “Change login & password” section. The HWID and IP-limit parameters in the table below are in the “Panel & general” tab → “Client restrictions” section.

`/panel/settings/security/`

| Parameter | Description |
|-----------|-------------|
| **Two-factor authentication (2FA)** | TOTP (Google Authenticator, etc.) |
| **API tokens** | Tokens for REST API access without cookie session |
| **HWID mode** | Off / x-hwid / legacy fingerprint |
| **IP limit control** | Global IP check enable |
| **IP check interval** | 5–600 seconds |
| **IP ban duration** | 0 = forever |
| **IP enforcement mode** | Drop / Block / Drop + Block |
| **Excess IP policy** | New / Old |
| **Fail2Ban** | Brute-force protection (via `XUI_ENABLE_FAIL2BAN`) |

### 2FA Setup

1. Enable 2FA.
2. Scan QR code in authenticator app.
3. Enter confirmation code.
4. Save backup codes.

### API Tokens

Open **Security → API tokens → Create token**. Copy the value once and store it in a secret manager. Tokens inherit the owner’s permissions. Revoke a token when the integration is retired. Send the following header

```
Authorization: Bearer <token>
```

---

## Telegram

`/panel/settings/telegram/`

| Parameter | Description |
|-----------|-------------|
| **Bot token** | Token from @BotFather |
| **Administrator ID** | Telegram ID for notifications |
| **Notifications** | Panel login, client changes, traffic |
| **Login via Telegram** | Password alternative (when configured) |
| **Client notifications** | By client Telegram ID |

---

## Subscription

`/panel/settings/subscription/`

Visual **subscription page builder**. Details: [Subscription page](./09-subscription-page.md).

Builder tabs:

- Branding
- Blocks
- Response rules
- App settings
- Client routing
- JSON templates
- Raw JSON
- Subscription remarks

---

## Grafana

`/panel/settings/grafana/`

Integration with external observability stack (Grafana, Loki, VictoriaMetrics **not included** in default compose).

| Parameter | Description |
|-----------|-------------|
| **Loki URL** | Log shipping |
| **VictoriaMetrics URL** | Metrics shipping |
| **Download dashboard** | Grafana JSON dashboard for import |

Built-in Prometheus metrics: `{basePath}panel/metrics` — restrict access at network or reverse proxy level.

---

## Change login & password

> “Change login & password” is in the “Security” tab; the “Restart Panel” button is in “Panel & general” → “Panel restart”.

### Administrator Credentials

| Field | Description |
|-------|-------------|
| **Current username** | For confirmation |
| **Current password** | For confirmation |
| **New username** | New login |
| **New password** | New password |

Create individual accounts for staff. See [Users and roles](./16-access.md).

Alternative ways to change credentials:

- CLI flags on startup: `-username`, `-password`;
- First run with empty DB: `admin` / `admin`.

### Restart Panel

**Restart panel** button — restart process without recreating container.

---

## DB Inspector

**Panel settings → DB Inspector** (`/panel/db-inspector/`) requires `system:database`. After the direct-access warning, administrators can view schemas and rows and create, edit or delete records. Use the normal entity editor for routine changes. Prepare a verified database backup before direct changes. Settings history cannot restore table rows.

## Xray (Separate Menu Section)

Not part of Settings, but closely related:

| Subsection | Description |
|------------|-------------|
| **Template** | Base Xray configuration JSON template |
| **Geo files** | Upload geoip.dat, geosite.dat |
| **Core profiles** | Assign different configurations to nodes |

[Xray profiles and geofiles](./18-xray.md)

---

## Environment Variables vs Web Settings

| Parameter | Where set |
|-----------|-----------|
| Panel and subscription ports | Env only (`XUI_WEB_PORT`, `XUI_SUB_PORT`) |
| SSL paths | Env or web settings |
| PostgreSQL password | Env only |
| Multi-Node, 2FA, Telegram | Web settings |
| Domain, theme, language | Web settings |

Full reference: `ENV_VARIABLES.md`.

---

## Initial Setup Checklist

```
☐ Change administrator password (Panel Settings → “Security” → “Change login & password”)
☐ Configure TLS and domain (Panel Settings → “Panel & general” → “Secret URL paths”)
☐ Configure subscription domain and port
☐ Enable 2FA (recommended)
☐ Create first inbound
☐ Create test client
☐ Design subscription page (Panel Settings → “Subscription & JSON”)
☐ Verify subscription link in browser and app
☐ (Optional) Enable Multi-Node and add nodes
☐ (Optional) Configure Telegram bot
☐ (Optional) Configure Grafana / metrics
```

---

[← Back to contents](./README.md)

## Panel assistant

An administrator can enable the assistant in General settings and select the bundled on-demand GGUF runtime or a Chat Completions provider. The model receives recent messages, a sample of panel records and the labels of controls on the current screen. Enter installation credentials directly in the native wizard.

Ask “Enable multi-node mode.” The preview shows the current and requested values and the number of enabled inbounds without a worker assignment. After confirmation the panel saves the change and reads the setting back. In standalone mode the nodes page takes administrators to settings and the API refuses registration. Existing worker records become visible again when multi-node mode is enabled.

The chat can change client expiry and access, assign groups, manage bundle membership, copy Xray profiles and operate cores on registered workers. “Show in form” focuses controls that need direct operator input.

Ask “What are the current logging settings?” to inspect the panel log level, rotation, Loki export and Xray logging. The report identifies the saved settings and the values it could read from running processes.

“Change the theme” shows the current theme and opens the theme picker. You can also ask for a specific preset, such as “Use the Midnight theme.” The choice applies to all panel users. After applying it, the assistant checks both the saved setting and the palette on the page.

**Agent mode** is on by default once the assistant is enabled. For example, ask “Open the new group form, enter ‘Office’ as the name and leave the draft without saving.” The assistant opens the relevant section, finds its labelled controls and checks the value in the form after entering it. When submitting a form, it reports the panel’s response. Use **Stop task** to stop further steps, or turn off Agent mode to review ordinary actions individually. Enter credentials and handle native confirmations directly in the panel.

For Xray routing, specify a profile or the panel template, the condition, destination and rule position. The assistant inspects the current rules and available targets before preparing a change. Saving a profile and applying it to a running core are distinct operations.

Use the existing dashboard builder from chat. Ask “Create a dashboard named Fleet using the monitoring template”, “List dashboards and tiles”, or “Arrange tiles on Fleet”. To move or resize a tile, specify its displayed name and grid coordinates or dimensions. The grid has 12 columns and starts at x=0, y=0. The assistant shows the proposed change and checks the signed-in user's saved layout after you apply it.

For one-request provisioning, prepare the worker with native panel pairing and open **Settings → General → AI assistant → Prepared worker**. Save its name, API origin with port, public host and published port. Select **Use deployment defaults** to restore the environment values. Deployment defaults are `XUI_ASSISTANT_WORKER_NAME`, `XUI_ASSISTANT_WORKER_API_URL`, `XUI_ASSISTANT_WORKER_PUBLIC_HOST` and `XUI_ASSISTANT_WORKER_PUBLIC_PORT`. Ask the assistant to enable multi-node mode, register that worker, create a VLESS REALITY inbound and host, assign the client and show their subscription. Review the proposed steps before running them.

With Grafana disabled, stage its collector from chat. For example, “Set Loki endpoint to http://127.0.0.1:3100/loki/api/v1/push” or “Clear Loki endpoint”. Use /api/v1/import/prometheus for VictoriaMetrics. The change saves the collector address after plan review. Integration activation is a separate setting.

Try “Create an empty role named On-call without permissions”, “In the database inspector, change group #1’s description to Night shift”, or “Show column filters in the client table”. Use the ID of an existing group in your panel. To edit only the Xray template, specify the rule condition, outbound tag and position, and ask to save the template without applying it to the core.

In multi-node mode, ask “Analyze Xray errors on node #1”. You can also name Telemt or AmneziaWG. The assistant reads up to 100 recent records from the selected worker’s shared log buffer on demand. The panel processes the raw lines locally and reports the channel, sample size, warnings, errors and known error signatures. Components configured to log to separate files or syslog may have no records in that buffer.

Ask “Why is tunnel #12 not working?” to check the inbound configuration, expiry, quota, worker placement and core status. Updated Linux workers check the configured tag and process socket ownership for supported Xray listeners. Telemt can provide Telegram DC and upstream health when its control API supplies them. For a supported client configuration, the assistant suggests a specific HTTPS probe command using an assigned client. After confirmation the panel starts a temporary client and checks for HTTP 204 through it. This measures the path from the panel at the time of the request.
