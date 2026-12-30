# SharX Panel API Documentation

HTTP reference for SharX 2.18.0. Use the documentation bundled with your installed build when integrating a different version. The examples below cover common workflows and selected administrative operations.

---

## Table of Contents

- [Notes](#notes)
- [Base URL Configuration](#base-url-configuration)
- [Authentication](#authentication)
- [API Tokens (Bearer JWT)](#api-tokens-bearer-jwt)
- [Standard Response Format](#standard-response-format)
- [1. Login & Session](#1-login--session)
- [2. Inbounds API](#2-inbounds-api)
- [3. Server API](#3-server-api)
- [4. Settings](#4-settings)
- [5. Migration](#5-migration)
- [6. Xray Settings](#6-xray-settings)
- [7. Outbounds API](#7-outbounds-api)
- [8. Xray Core Configuration Profiles](#8-xray-core-configuration-profiles)
- [9. Nodes (Multi-Node Mode)](#9-nodes-multi-node-mode)
- [10. Clients](#10-clients)
- [11. Client Groups](#11-client-groups)
- [12. Client HWID](#12-client-hwid)
- [13. Hosts](#13-hosts)
- [14. Node Push API](#14-node-push-api)
- [15. Subscription Server](#15-subscription-server)
- [16. WebSocket](#16-websocket)
- [17. Backup Endpoint](#17-backup-endpoint)
- [18. API Documentation](#18-api-documentation)
- [19. Worker Node HTTP API](#19-worker-node-http-api)
- [20. Public Panel API](#20-public-panel-api)
- [21. DB Inspector](#21-db-inspector)
- [22. Prometheus Metrics](#22-prometheus-metrics)
- [23. Balancers](#23-balancers)
- [24. Bundles and bundle hosts](#24-bundles-and-bundle-hosts)
- [25. Access, identity and audit](#25-access-identity-and-audit)
- [26. Monitoring and revision history](#26-monitoring-and-revision-history)
- [27. Mesh and relays](#27-mesh-and-relays)

---

## Notes

- Most unsafe operations (POST/PUT/PATCH/DELETE) include mock/example payloads—adjust to your deployment.
- Safe methods (GET/HEAD/OPTIONS) may have saved examples from live responses.
- Replace path variables (e.g., `{id}`, `{email}`, `{clientId}`, `{count}`, `{bucket}`) before sending.
- Some endpoints are hardcoded with localhost in examples; adapt `HOST`/`PORT`/`WEBBASEPATH` for your environment.
- Expected success responses are typically `200 OK` unless otherwise documented.
- Use a panel session or a supported bearer token. Worker and public endpoints have separate authentication rules. Check HTTP status and the JSON `success` flag where present.
- **Bundle scheme:** client access and the subscription are defined by *bundles of hosts* (see [24. Bundles](#24-bundles-and-bundle-hosts)). `inboundIds` on the client endpoints keeps working through a personal auto bundle, so existing integrations are not affected.

---

## Base URL Configuration

```
BASE_URL = http://{HOST}:{PORT}{WEBBASEPATH}
```

Default configuration:
- `HOST`: `localhost` or your server IP
- `PORT`: `2053` (default panel port)
- `WEBBASEPATH`: `/` (can be customized in settings)

Example: `http://192.168.1.100:2053/`

---

## Authentication

For interactive access, send the session cookie issued after completed sign-in. For supported integrations use a bearer token owned by an account with the appropriate role.

### Session Cookie
- Cookie name: `sharx` (or custom based on configuration)
- Obtained via: `POST /login`
- Expires: Based on `sessionMaxAge` setting (default: 60 minutes)

### Unauthenticated Access
- The authenticated `/panel/api` group can return `404 Not Found` to an unauthenticated caller. Other panel JSON requests can return `401 Unauthorized`. Missing permissions can produce HTTP 403.
- HTML pages redirect to login page

### API Tokens (Bearer JWT)

In addition to session cookies, the panel supports long-lived API tokens (JWT) for automation and external integrations.

**How to get token in UI:**
- Open **Panel settings → Security → API tokens**
- Create a token (name is optional)
- Copy it immediately (full JWT is shown only once)

**Bearer auth format:**

```http
Authorization: Bearer <JWT>
```

**Important behavior:**
- If both cookie session and `Authorization: Bearer` are present, cookie session takes precedence.
- Token is linked to your panel user.
- Revoked tokens stop working immediately.

**Token management endpoints** (require regular logged-in session cookie):

#### GET `/panel/api/tokens/list`

Returns active tokens for current user (without JWT values).

```bash
curl -X GET "http://localhost:2053/panel/api/tokens/list" \
  -b cookies.txt
```

#### POST `/panel/api/tokens/create`

Creates a new token and returns JWT value once.

```bash
curl -X POST "http://localhost:2053/panel/api/tokens/create" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"name":"CI token"}'
```

Example response:

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "token": "<JWT_SHOWN_ONCE>",
    "id": 12,
    "name": "CI token"
  }
}
```

#### POST `/panel/api/tokens/revoke`

Revokes token by id.

```bash
curl -X POST "http://localhost:2053/panel/api/tokens/revoke" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"id":12}'
```

**Testing API with Bearer only (no cookies):**

```bash
curl -X GET "https://localhost:2053/panel/api/inbounds/list" \
  -H "Authorization: Bearer <YOUR_TEST_TOKEN>"
```

Use your current test endpoint:
- `https://localhost:2053`

For security, do not commit real JWT tokens to repository docs. Store them in local shell variables or secret manager:

```bash
export SHARX_API_URL="https://localhost:2053"
export SHARX_API_TOKEN="<YOUR_TEST_TOKEN>"
curl -X GET "$SHARX_API_URL/panel/api/inbounds/list" \
  -H "Authorization: Bearer $SHARX_API_TOKEN"
```

---

## Standard Response Format

All API responses follow this JSON structure:

```json
{
  "success": true,
  "msg": "Operation successful",
  "obj": { /* response data */ }
}
```

| Field | Type | Description |
|-------|------|-------------|
| `success` | boolean | `true` if operation succeeded, `false` otherwise |
| `msg` | string | Human-readable message (may be localized) |
| `obj` | any | Response data (object, array, string, or null) |

### Error Response Example

```json
{
  "success": false,
  "msg": "Something went wrong: invalid parameter",
  "obj": null
}
```

---

## 1. Login & Session

### POST `/login`

Authenticate a user and create a session. HTTP 200 alone does not confirm sign-in.

If `success` is false and `obj.needTwoFactor` is true, keep the same cookie jar and complete the challenge. Inspect `obj.totp`, `obj.telegramSent`, `obj.recovery` and optional `obj.webauthn`. For TOTP, repeat the login with the username, password and `twoFactorCode` as a string so leading zeros survive. Use the interactive browser flow for a security key. Do not retry incomplete logins in a loop.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `username` | string | Yes | Username |
| `password` | string | Yes | Password |
| `twoFactorCode` | string | No | 2FA code if enabled |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/login" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -d "username=admin&password=admin" \
  -c cookies.txt
```

**Success Response:**

```json
{
  "success": true,
  "msg": "Login successful"
}
```

**Error Response:**

```json
{
  "success": false,
  "msg": "Wrong username or password"
}
```

---

### GET `/logout`

Logout and clear session.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/logout" \
  -b cookies.txt
```

**Response:** Redirects to login page (302)

---

### POST `/getTwoFactorEnable`

Check if two-factor authentication is enabled.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/getTwoFactorEnable" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": true
}
```

---

## 2. Inbounds API

Base path: `/panel/api/inbounds`

> **Compatibility note (important):**
> In this section, parameters named `email` refer to the Xray client key stored in inbound `settings.clients[].email`.
> After `v1.3.9`, this value usually matches panel client `name` (`client_entities.name`).
> Panel client CRUD endpoints are documented in section **10. Clients** and use `name`.

### GET `/panel/api/inbounds/list`

Get all inbounds for the logged-in user.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/inbounds/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "up": 1234567890,
      "down": 9876543210,
      "total": 107374182400,
      "remark": "My VLESS Inbound",
      "enable": true,
      "expiryTime": 0,
      "listen": "",
      "port": 443,
      "protocol": "vless",
      "settings": "{\"clients\":[...],\"decryption\":\"none\",\"fallbacks\":[]}",
      "streamSettings": "{\"network\":\"tcp\",\"security\":\"tls\",...}",
      "tag": "inbound-443",
      "sniffing": "{\"enabled\":true,\"destOverride\":[\"http\",\"tls\"]}",
      "clientStats": [
        {
          "id": 1,
          "inboundId": 1,
          "enable": true,
          "email": "user1@example.com",
          "up": 123456,
          "down": 654321,
          "expiryTime": 1735689600000,
          "total": 10737418240
        }
      ]
    }
  ]
}
```

---

### GET `/panel/api/inbounds/get/{id}`

Get a specific inbound by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/inbounds/get/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "id": 1,
    "up": 1234567890,
    "down": 9876543210,
    "total": 107374182400,
    "remark": "My VLESS Inbound",
    "enable": true,
    "expiryTime": 0,
    "listen": "",
    "port": 443,
    "protocol": "vless",
    "settings": "...",
    "streamSettings": "...",
    "tag": "inbound-443",
    "sniffing": "...",
    "clientStats": [...]
  }
}
```

---

### GET `/panel/api/inbounds/getClientTraffics/{email}`

Get client traffic statistics by Xray client key (`settings.clients[].email`).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/inbounds/getClientTraffics/user1@example.com" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "id": 1,
    "inboundId": 1,
    "enable": true,
    "email": "user1@example.com",
    "up": 123456789,
    "down": 987654321,
    "expiryTime": 1735689600000,
    "total": 107374182400
  }
}
```

---

### GET `/panel/api/inbounds/getClientTrafficsById/{id}`

Get client traffic statistics by client traffic ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | string | Client traffic ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/inbounds/getClientTrafficsById/1" \
  -b cookies.txt
```

---

### POST `/panel/api/inbounds/add`

Create a new inbound.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `up` | integer | No | Initial upload bytes (default: 0) |
| `down` | integer | No | Initial download bytes (default: 0) |
| `total` | integer | No | Total traffic limit in bytes (0 = unlimited) |
| `remark` | string | No | Human-readable name |
| `enable` | boolean | No | Enable inbound (default: true) |
| `expiryTime` | integer | No | Expiration timestamp in ms (0 = never) |
| `listen` | string | No | Listen IP (empty = all interfaces) |
| `port` | integer | Yes | Port number |
| `protocol` | string | Yes | Protocol: `vmess`, `vless`, `trojan`, `shadowsocks`, `http`, `mixed`, `wireguard`, `telemt`, … |
| `settings` | string | Yes | JSON string with protocol settings |
| `streamSettings` | string | Yes | JSON string with stream settings |
| `sniffing` | string | No | JSON string with sniffing settings |
| `nodeIds` | array | No | Node IDs to assign (multi-node mode) |
| `nodeBindings` | array | No | Same as `nodeIds` with per-node subscription overrides: `[{nodeId, publishedAddress, publishedPort, includeInSubscription, subscriptionRemarkSuffix, serverDescription}]`. Takes precedence over `nodeIds`. |

On `update`, **an explicit empty list** (`"nodeIds": []` or `"nodeBindings": []`) removes the inbound from every node: the assignment is deleted and the inbound is taken off the nodes that carried it. Omit both fields to leave the assignment unchanged. (An empty `nodeBindings` together with `nodeIds` is ignored in favour of `nodeIds`.)

**Example Request (VLESS + Reality):**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "remark": "VLESS-Reality",
    "enable": true,
    "expiryTime": 0,
    "listen": "",
    "port": 443,
    "protocol": "vless",
    "settings": "{\"clients\":[{\"id\":\"xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx\",\"flow\":\"xtls-rprx-vision\",\"email\":\"user1\",\"limitIp\":0,\"totalGB\":0,\"expiryTime\":0,\"enable\":true}],\"decryption\":\"none\",\"fallbacks\":[]}",
    "streamSettings": "{\"network\":\"tcp\",\"security\":\"reality\",\"realitySettings\":{\"show\":false,\"dest\":\"www.google.com:443\",\"xver\":0,\"serverNames\":[\"www.google.com\"],\"privateKey\":\"...\",\"shortIds\":[\"...\"]}}",
    "sniffing": "{\"enabled\":true,\"destOverride\":[\"http\",\"tls\",\"quic\"]}"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Inbound created successfully",
  "obj": {
    "id": 2,
    "remark": "VLESS-Reality",
    "port": 443,
    "protocol": "vless",
    ...
  }
}
```

---

### POST `/panel/api/inbounds/del/{id}`

Delete an inbound.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID to delete |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/del/2" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Inbound deleted successfully",
  "obj": 2
}
```

---

### POST `/panel/api/inbounds/update/{id}`

Update an existing inbound.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID to update |

**Request Body:** Same as `add` endpoint. Only provided fields will be updated (each field is applied only when its key is present in the JSON body, so omit a field to leave it unchanged rather than sending its zero value).

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "remark": "Updated Name",
    "enable": false
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Inbound updated successfully",
  "obj": { ... }
}
```

---

### POST `/panel/api/inbounds/clientIps/{email}`

Get IP addresses associated with a client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/clientIps/user1@example.com" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": "192.168.1.100,10.0.0.50"
}
```

Or if no records:

```json
{
  "success": true,
  "msg": "",
  "obj": "No IP Record"
}
```

---

### POST `/panel/api/inbounds/clearClientIps/{email}`

Clear IP address records for a client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/clearClientIps/user1@example.com" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "IP logs cleared successfully"
}
```

---

### POST `/panel/api/inbounds/addClient`

Add a new client to an existing inbound.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `id` | integer | Yes | Inbound ID |
| `settings` | string | Yes | JSON string with client settings |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/addClient" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "id": 1,
    "settings": "{\"clients\":[{\"id\":\"new-uuid-here\",\"flow\":\"xtls-rprx-vision\",\"email\":\"newuser@example.com\",\"limitIp\":2,\"totalGB\":10737418240,\"expiryTime\":1735689600000,\"enable\":true,\"tgId\":\"\",\"subId\":\"random-sub-id\"}]}"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Client added successfully"
}
```

---

### POST `/panel/api/inbounds/{id}/delClient/{clientId}`

Delete a client from an inbound by client ID (UUID).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |
| `clientId` | string | Client UUID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/1/delClient/xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Client deleted successfully"
}
```

---

### POST `/panel/api/inbounds/{id}/delClientByEmail/{email}`

Delete a client from an inbound by email.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/1/delClientByEmail/user1@example.com" \
  -b cookies.txt
```

---

### POST `/panel/api/inbounds/updateClient/{clientId}`

Update a client's configuration.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `clientId` | string | Client UUID |

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `id` | integer | Yes | Inbound ID |
| `settings` | string | Yes | JSON string with updated client settings |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/updateClient/xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "id": 1,
    "settings": "{\"clients\":[{\"id\":\"xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx\",\"flow\":\"xtls-rprx-vision\",\"email\":\"user1@example.com\",\"limitIp\":5,\"totalGB\":53687091200,\"expiryTime\":1767225600000,\"enable\":true}]}"
  }'
```

---

### POST `/panel/api/inbounds/{id}/resetClientTraffic/{email}`

Reset traffic counter for a specific client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/1/resetClientTraffic/user1@example.com" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Client traffic reset successfully"
}
```

---

### POST `/panel/api/inbounds/resetAllTraffics`

Reset traffic counters for all inbounds and clients.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/resetAllTraffics" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "All traffic reset successfully"
}
```

---

### POST `/panel/api/inbounds/resetAllClientTraffics/{id}`

Reset traffic counters for all clients in a specific inbound.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/resetAllClientTraffics/1" \
  -b cookies.txt
```

---

### POST `/panel/api/inbounds/delDepletedClients/{id}`

Delete clients who have exhausted their traffic limits.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Inbound ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/delDepletedClients/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Depleted clients deleted successfully"
}
```

---

### POST `/panel/api/inbounds/import`

Import an inbound configuration.

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `data` | string | Yes | JSON string with full inbound configuration |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/import" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d 'data={"remark":"Imported","port":8443,"protocol":"vless",...}'
```

---

### POST `/panel/api/inbounds/onlines`

Get list of currently online clients.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/onlines" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": ["user1@example.com", "user2@example.com"]
}
```

---

### POST `/panel/api/inbounds/lastOnline`

Get last online timestamps for all clients.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/lastOnline" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "user1@example.com": 1704067200000,
    "user2@example.com": 1704153600000
  }
}
```

---

### POST `/panel/api/inbounds/updateClientTraffic/{email}`

Update traffic statistics for a client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `email` | string | Xray client key (`settings.clients[].email`, usually equals panel client `name`) |

**Request Body** (JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `upload` | integer | Yes | Upload bytes to add |
| `download` | integer | Yes | Download bytes to add |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/updateClientTraffic/user1@example.com" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"upload": 1000000, "download": 5000000}'
```

---

### POST `/panel/api/inbounds/previewXray`

Preview the Xray core inbound JSON as it would appear in the generated worker config (not the panel save payload). Request body matches `add` / `update` (inbound fields plus optional `wireguard` / `amneziawg` sidecar forms).

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/inbounds/previewXray" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d @inbound-draft.json
```

**Response (`obj`):** Xray inbound object (`listen`, `port`, `tag`, `protocol`, `settings`, `streamSettings`, `sniffing`, …).

---

### POST `/panel/api/inbounds/previewTelemt`

Preview Telemt `config.toml` for a `telemt` protocol inbound. Same request shape as `previewXray`; returns TOML text in `obj`.

---

### GET `/panel/api/inbounds/telemtParams`

Catalog of every documented Telemt `config.toml` key (generated from Telemt's `CONFIG_PARAMS` reference by `scripts/gen_telemt_catalog.py`). `obj` is an array of `{ section, key, type, default, hot, desc, valid, kind, options?, min?, max?, managed, container, array }`. Keys with `managed: true` are generated by SharX itself and cannot be set through `settings.telemt.params`.

---

### GET `/panel/api/inbounds/telemtDcStatus`

Telegram datacenter availability as seen by every running Telemt instance (panel-local in standalone mode, per worker node in multi-node mode; workers expose `GET /api/v1/telemt-dc-status`). `obj` is `[{ kind: "panel"|"node", nodeId, name, error?, instances: [{ inboundId, tag, remark, port, available, reason?, meEnabled, upstreams?: { configured, healthy, unhealthy }, dcs: [{ dc, state: "up"|"degraded"|"down"|"unknown", rttMs?, endpoints, availableEndpoints, aliveWriters, requiredWriters, coveragePct, load, ipPreference?, source: "me"|"upstream" }], updatedAt }] }]`. Built from Telemt's `/v1/stats/dcs` and `/v1/runtime/upstream_quality`. Additive optional fields (absent on older nodes): per source `latencyMs`, `fetchedAt`, `stale` (last known data served because the live fetch failed; `error` says why); per instance `detail`, `snapshotAt`, `writers`, `pool`, `meQuality`, and `upstreams.{direct,socks4,socks5,shadowsocks,connectAttempts,connectSuccess,connectFail,items[]}`; per DC `availablePct`, `floorMin/Target/Max`, `floorCapped`, `endpointList[]`, `upstreamRttMs`, `upstreamReachable/Unreachable`, `slowConnectFails`, `refillInflight`. Responses are cached server-side for ~4 s; each worker node is queried in parallel with an 8 s timeout.

---

### POST `/panel/api/inbounds/previewAmneziaWg`

Preview AmneziaWG sidecar configuration for a draft inbound. Same request shape as `previewXray`.

---

### POST `/panel/api/inbounds/generateSelfSignedTls`

Generate a self-signed TLS certificate for the inbound form.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `domain` | string | Yes | CN / SAN domain |
| `days` | integer | No | Validity in days (default panel default) |

**Response (`obj`):** `{ "certPem", "keyPem" }`.

---

### POST `/panel/api/inbounds/computeTlsPin`

Compute TLS certificate pin hash from PEM or uploaded cert material (used for REALITY / pinning fields in the UI).

**Request Body (JSON):** `{ "certPem": "-----BEGIN CERTIFICATE-----..." }` or multipart file field per panel form.

**Response (`obj`):** `{ "pin": "sha256/..." }`.

---

## 3. Server API

Base path: `/panel/api/server`

### GET `/panel/api/server/status`

Get current server status including CPU, memory, disk usage, and Xray status.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/status" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "cpu": 15.5,
    "cpuCores": 4,
    "cpuSpeedMhz": 2400,
    "mem": {
      "current": 2147483648,
      "total": 8589934592
    },
    "swap": {
      "current": 0,
      "total": 2147483648
    },
    "disk": {
      "current": 53687091200,
      "total": 107374182400
    },
    "xray": {
      "state": "running",
      "errorMsg": "",
      "version": "24.12.18"
    },
    "uptime": 86400,
    "loads": [0.5, 0.3, 0.2],
    "tcpCount": 150,
    "udpCount": 25,
    "netIO": {
      "up": 1234567890,
      "down": 9876543210
    },
    "netTraffic": {
      "sent": 12345678900,
      "recv": 98765432100
    },
    "publicIP": {
      "ipv4": "203.0.113.1",
      "ipv6": "2001:db8::1"
    },
    "appStats": {
      "threads": 20,
      "mem": 104857600,
      "uptime": 86000
    }
  }
}
```

---

### GET `/panel/api/server/cpuHistory/{bucket}`

Get aggregated CPU usage history for the panel host plus each worker node (when **multi-node mode** is enabled and the panel has collected samples). Each series is bucket-averaged; point timestamps are UNIX seconds (`t`).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `bucket` | integer | Aggregation interval in seconds. Allowed: `2`, `30`, `60`, `120`, `180`, `300` |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/cpuHistory/60" \
  -b cookies.txt
```

**Response (`obj`):**

```json
{
  "series": [
    {
      "key": "panel",
      "name": "Panel",
      "points": [{ "t": 1704067200, "cpu": 12.5 }]
    },
    {
      "key": "node-3",
      "nodeId": 3,
      "name": "edge-ams-1",
      "points": [{ "t": 1704067200, "cpu": 22.1 }]
    }
  ]
}
```

---

### GET `/panel/api/server/memHistory/{bucket}`

Same as CPU history but **host memory usage percent** (0–100) per bucket. Point field is `mem`.

**Allowed `bucket` values:** `2`, `30`, `60`, `120`, `180`, `300`.

---

### GET `/panel/api/server/diskHistory/{bucket}`

Disk usage history for the panel host and worker nodes. Path parameter `bucket` uses the same allowed values as `cpuHistory/{bucket}`.

---

### GET `/panel/api/server/getTelemtVersion`

Installed Telemt version on the **panel host** (standalone mode).

---

### GET `/panel/api/server/metrics`

Returns Prometheus text metrics (`text/plain`) for the panel. Same collector as [`GET /panel/metrics`](#get-panelmetrics) but requires session cookie or Bearer token.

---

### GET `/panel/api/server/updater`

Docker image updater status (Watchtower / panel self-update integration).

---

### GET `/panel/api/server/updater/plan`

Planned docker update steps (panel + workers) before triggering an update.

---

### POST `/panel/api/server/updater/job/start`

Start the server-side Docker update job (the panel's own "Update containers" flow since v1.7.26). Runs on the server and survives the panel container being recreated mid-update by a shared Watchtower — the UI (`GET updater/job` below) just polls it; a broken connection while polling is not an error. Idempotent: calling it again while a job is already running returns that job's id instead of starting a second one.

**Response (`obj`):** `{ "id": "<job id>" }`.

```json
{ "success": true, "msg": "", "obj": { "id": "a1b2c3d4" } }
```

---

### GET `/panel/api/server/updater/job`

Poll the current (or last) Docker update job's progress.

**Response (`obj`):** a `DockerUpdateJob`:

```json
{
  "id": "a1b2c3d4",
  "state": "running",
  "phase": "workers",
  "multiNode": true,
  "startedAt": 1735689600000,
  "updatedAt": 1735689630000,
  "finishedAt": 0,
  "panel": {
    "status": "pending",
    "versionBefore": "1.7.28",
    "versionAfter": "",
    "triggeredAt": 0
  },
  "nodes": [
    {
      "id": 1,
      "name": "FI-1",
      "enable": true,
      "colocated": false,
      "status": "updated",
      "versionBefore": "1.7.28",
      "versionAfter": "1.7.29",
      "triggeredAt": 1735689610000,
      "sawOffline": true
    }
  ]
}
```

- `state`: `running` | `done` | `failed`.
- `phase`: `prep` | `workers` | `local` | `finish` | `panel`. Remote workers update in parallel first, then nodes co-located with the panel's host (sharing its Watchtower) one at a time, then the panel itself last — that order is what guarantees a shared-Watchtower panel restart never races with a worker still updating.
- Each node/panel `status`: `pending` | `triggering` | `restarting` | `updated` | `uptodate` | `error` | `skipped`.

---

### POST `/panel/api/server/stopTelemtService`

Stop Telemt on the panel host (standalone).

---

### POST `/panel/api/server/restartTelemtService`

Restart Telemt on the panel host (standalone).

---

### POST `/panel/api/server/installTelemt/{version}`

Install or switch Telemt version on the panel host. Path parameter: release tag or version string understood by the Telemt installer.

---

### POST `/panel/api/server/installTelemtOnNodes/{version}`

Install Telemt on **all** worker nodes (multi-node mode).

---

### POST `/panel/api/server/downloadGeofileByUrl/{fileName}`

Start asynchronous geofile download from URL. Returns a task id for polling.

**Path Parameters:** `fileName` — e.g. `geoip.dat`, `geosite.dat`.

---

### GET `/panel/api/server/downloadGeofileTask/{taskID}`

Poll status of an async geofile download started by `downloadGeofileByUrl`.

---

### GET `/panel/api/server/logs/unified/{count}`

Unified logs from panel and nodes (structured entries).

**Path Parameters:** `count` — max entries to return.

---

### GET `/panel/api/server/logs/stream`

Server-Sent Events stream of live logs.

**Query Parameters:**

| Parameter | Default | Description |
|-----------|---------|-------------|
| `level` | `debug` | Minimum level: `debug`, `info`, `warn`, `error` |
| `source` | `all` | `panel`, `xray`, `node`, or `all` |

**Example:**

```bash
curl -N "http://localhost:2053/panel/api/server/logs/stream?level=info&source=all" \
  -b cookies.txt
```

---

### POST `/panel/api/server/updater/workers/prep`

Prepare worker nodes before a coordinated docker update.

---

### POST `/panel/api/server/updater/workers/trigger`

Trigger docker update on worker nodes.

---

### POST `/panel/api/server/updater/workers/finish`

Finalize worker docker update flow after images were pulled/restarted.

---

### POST `/panel/api/server/updater/panel/trigger`

Trigger docker update for the **panel** container only.

---

### POST `/panel/api/server/updater/trigger`

Trigger combined panel + workers docker update (UI “Update” modal flow).

---

### GET `/panel/api/server/getXrayVersion`

Get available Xray versions for installation.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getXrayVersion" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": ["24.12.18", "24.11.30", "24.11.21", "24.10.31"]
}
```

---

### GET `/panel/api/server/getConfigJson`

Get the current Xray configuration as JSON.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getConfigJson" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "log": {...},
    "api": {...},
    "inbounds": [...],
    "outbounds": [...],
    "routing": {...}
  }
}
```

---

### GET `/panel/api/server/getDb`

Download the database backup file.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getDb" \
  -b cookies.txt \
  -o sharx-db-backup.sql
```

**Response:** Binary SQL file download with headers:
- `Content-Type: application/sql`
- `Content-Disposition: attachment; filename=sharx-db-backup.sql`

---

### GET `/panel/api/server/getNewUUID`

Generate a new UUID.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getNewUUID" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": "550e8400-e29b-41d4-a716-446655440000"
}
```

---

### GET `/panel/api/server/getNewX25519Cert`

Generate a new X25519 key pair for Reality protocol.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getNewX25519Cert" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "privateKey": "base64-encoded-private-key",
    "publicKey": "base64-encoded-public-key"
  }
}
```

---

### GET `/panel/api/server/getNewmldsa65`

Generate a new ML-DSA-65 (Dilithium) key pair.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getNewmldsa65" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "privateKey": "base64-encoded-private-key",
    "publicKey": "base64-encoded-public-key"
  }
}
```

---

### GET `/panel/api/server/getNewmlkem768`

Generate a new ML-KEM-768 key pair.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getNewmlkem768" \
  -b cookies.txt
```

---

### GET `/panel/api/server/getNewVlessEnc`

Generate a new VLESS encryption key.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/server/getNewVlessEnc" \
  -b cookies.txt
```

---

### POST `/panel/api/server/stopXrayService`

Stop the Xray service.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/stopXrayService" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Xray stopped successfully"
}
```

---

### POST `/panel/api/server/restartXrayService`

Restart the Xray service.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/restartXrayService" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Xray restarted successfully"
}
```

---

### POST `/panel/api/server/installXray/{version}`

Install a specific Xray version.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `version` | string | Xray version to install (e.g., `24.12.18`) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/installXray/24.12.18" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Xray version switched successfully"
}
```

---

### POST `/panel/api/server/installXrayOnNodes/{version}`

Install Xray version on selected nodes (multi-node mode).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `version` | string | Xray version to install |

**Request Body** (JSON or form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `nodeIds` | array | Yes | Array of node IDs |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/installXrayOnNodes/24.12.18" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"nodeIds": [1, 2, 3]}'
```

---

### POST `/panel/api/server/updateGeofile`

Update all geo files (geoip.dat, geosite.dat).

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/updateGeofile" \
  -b cookies.txt
```

---

### POST `/panel/api/server/updateGeofile/{fileName}`

Update a specific geo file.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `fileName` | string | File name: `geoip.dat` or `geosite.dat` |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/updateGeofile/geoip.dat" \
  -b cookies.txt
```

---

### POST `/panel/api/server/uploadGeofile/{fileName}`

Upload a custom geofile (`geoip.dat` or `geosite.dat`) with local backup and optional propagation to enabled nodes in multi-node mode.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `fileName` | string | Allowed values: `geoip.dat`, `geosite.dat` |

**Request Body** (`multipart/form-data`):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `file` | file | Yes | `.dat` geofile content |

**Response Object (`obj`) fields:**

| Field | Type | Description |
|-------|------|-------------|
| `fileName` | string | Processed file name |
| `localOk` | boolean | Local panel apply status |
| `nodeSuccess` | string[] | List of successful node updates |
| `nodeErrors` | string[] | List of node update errors |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/uploadGeofile/geoip.dat" \
  -b cookies.txt \
  -F "file=@./geoip.dat"
```

---

### POST `/panel/api/server/rollbackGeofile/{fileName}`

Rollback a custom geofile from its `.bak` backup and optionally rollback on enabled nodes in multi-node mode.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `fileName` | string | Allowed values: `geoip.dat`, `geosite.dat` |

**Response Object (`obj`) fields:**

| Field | Type | Description |
|-------|------|-------------|
| `fileName` | string | Processed file name |
| `localOk` | boolean | Local panel rollback status |
| `nodeSuccess` | string[] | List of successful node rollbacks |
| `nodeErrors` | string[] | List of node rollback errors |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/rollbackGeofile/geosite.dat" \
  -b cookies.txt
```

---

### GET `/panel/api/server/geofileAssets/{fileName}`

List stored geofile assets for a specific type (`geoip.dat` or `geosite.dat`).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `fileName` | string | `geoip.dat` or `geosite.dat` |

---

### POST `/panel/api/server/geofileAssets/upload/{fileName}`

Upload a geofile into storage library (does not apply automatically).

**Request Body** (`multipart/form-data`):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `file` | file | Yes | `.dat` geofile content |
| `displayName` | string | No | Friendly display name |

---

### POST `/panel/api/server/geofileAssets/download/{fileName}`

Download a geofile from URL directly into storage library (does not apply automatically).

**Request Body** (JSON or form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `url` | string | Yes | Source URL |
| `displayName` | string | No | Friendly display name |

---

### POST `/panel/api/server/geofileAssets/apply/{id}`

Apply a stored geofile asset by ID to local panel and enabled nodes (same behavior as regular geofile apply), and mark it as active for its type.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Geofile asset ID |

---

### POST `/panel/api/server/geofileAssets/delete/{id}`

Delete a stored geofile asset from storage.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Geofile asset ID |

---

### POST `/panel/api/server/logs/{count}`

Get application logs.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `count` | integer | Number of log lines to retrieve |

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `level` | string | No | Log level filter: `debug`, `info`, `warning`, `error` |
| `syslog` | string | No | Include system logs: `true` or `false` |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/logs/100" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "level=info&syslog=false"
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    "2024-01-01 12:00:00 INFO - Server started",
    "2024-01-01 12:00:01 INFO - Xray started successfully"
  ]
}
```

---

### POST `/panel/api/server/xraylogs/{count}`

Get Xray access logs with filtering options.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `count` | integer | Number of log entries to retrieve |

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `filter` | string | No | Text filter for logs |
| `showDirect` | string | No | Show direct traffic: `true`/`false` |
| `showBlocked` | string | No | Show blocked traffic: `true`/`false` |
| `showProxy` | string | No | Show proxied traffic: `true`/`false` |
| `nodeId` | string | No | Filter by node ID (multi-node mode) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/xraylogs/100" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "showDirect=true&showBlocked=true&showProxy=true"
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "DateTime": "2024-01-01T12:00:00Z",
      "FromAddress": "192.168.1.100:54321",
      "ToAddress": "google.com:443",
      "Inbound": "inbound-443",
      "Outbound": "direct",
      "Email": "user1@example.com",
      "Event": 0
    }
  ]
}
```

Event types: `0` = Direct, `1` = Blocked, `2` = Proxied

---

### POST `/panel/api/server/importDB`

Import a database file.

**Request Body** (multipart/form-data):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `db` | file | Yes | Database file to import |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/importDB" \
  -b cookies.txt \
  -F "db=@/path/to/backup.db"
```

**Response:**

```json
{
  "success": true,
  "msg": "Database imported successfully"
}
```

---

### POST `/panel/api/server/getNewEchCert`

Generate a new ECH (Encrypted Client Hello) certificate.

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `sni` | string | Yes | Server Name Indication |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/api/server/getNewEchCert" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "sni=example.com"
```

---

## 4. Settings

Base path: `/panel/setting`

### POST `/panel/setting/all`

Get all panel settings.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/all" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "webListen": "",
    "webDomain": "",
    "webPort": 2053,
    "webCertFile": "",
    "webKeyFile": "",
    "webBasePath": "/",
    "sessionMaxAge": 60,
    "pageSize": 50,
    "expireDiff": 0,
    "trafficDiff": 0,
    "remarkModel": "",
    "datepicker": "gregorian",
    "tgBotEnable": false,
    "tgBotToken": "",
    "tgBotProxy": "",
    "tgBotAPIServer": "",
    "tgBotChatId": "",
    "tgRunTime": "@daily",
    "tgBotBackup": false,
    "tgBotLoginNotify": false,
    "tgCpu": 80,
    "tgLang": "en-US",
    "timeLocation": "UTC",
    "twoFactorEnable": false,
    "subEnable": true,
    "subJsonEnable": true,
    "subTitle": "SharX",
    "subListen": "",
    "subPort": 2096,
    "subPath": "/sub/",
    "subDomain": "",
    "subUpdates": 12,
    "subEncrypt": true,
    "subShowInfo": true,
    "subJsonPath": "/json/",
    "multiNodeMode": false,
    "hwidMode": "client_header"
  }
}
```

---

### POST `/panel/setting/defaultSettings`

Get default settings for initial setup.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/defaultSettings" \
  -b cookies.txt
```

---

### POST `/panel/setting/update`

Update panel settings.

**Request Body** (form-urlencoded or JSON): Any fields from the settings object.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/update" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "webPort": 2053,
    "sessionMaxAge": 120,
    "tgBotEnable": true,
    "tgBotToken": "your-bot-token",
    "tgBotChatId": "123456789"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Settings updated successfully"
}
```

---

### POST `/panel/setting/updateUser`

Update current user's username and password.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `oldUsername` | string | Yes | Current username |
| `oldPassword` | string | Yes | Current password |
| `newUsername` | string | Yes | New username |
| `newPassword` | string | Yes | New password |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/updateUser" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "oldUsername": "admin",
    "oldPassword": "oldpassword",
    "newUsername": "admin",
    "newPassword": "newSecurePassword123"
  }'
```

---

### POST `/panel/setting/restartPanel`

Restart the panel service (takes effect after 3 seconds).

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/restartPanel" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Panel restart initiated"
}
```

---

### GET `/panel/setting/getDefaultJsonConfig`

Get the default Xray configuration template.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/setting/getDefaultJsonConfig" \
  -b cookies.txt
```

---

### GET `/panel/setting/grafana/dashboard`

Download bundled Grafana dashboard JSON (for Prometheus metrics scraped from `/panel/metrics`).

**Response:** JSON file attachment.

---

### GET `/panel/setting/secretPathsMeta`

Read-only metadata for secret URL path settings: env-locked fields and current `webBasePath` / `subPath` values.

---

### POST `/panel/setting/generateSecretPaths`

Generate a random secret prefix for panel and/or subscription URLs.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `target` | string | Yes | `web` — panel prefix only; `sub` — subscription prefix only |

**Response (`obj`):** `{ "webBasePath", "subPath", "requiresRestart": true, "target" }`.

---

### POST `/panel/setting/saveSecretPaths`

Save manually edited secret URL paths.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `webBasePath` | string | Yes | Panel URL prefix (e.g. `/s3cr3t/`) |
| `subPath` | string | No | Subscription path prefix |

**Response (`obj`):** `{ "webBasePath", "subPath", "requiresRestart": true }`. Panel restart required.

---

### POST `/panel/setting/subscriptionPageConfig/list`

List saved subscription page builder themes/configs.

---

### POST `/panel/setting/subscriptionPageConfig/get`

Get one subscription page config by UUID.

**Request Body (JSON):** `{ "uuid": "<config-uuid>" }`.

---

### POST `/panel/setting/subscriptionPageConfig/save`

Create or update a subscription page config (public page at `/panel/sub/?id=`).

**Request Body (JSON):** config object with `uuid`, `name`, `config` (builder JSON).

---

### POST `/panel/setting/twoFactor/begin`

Start TOTP 2FA setup for the logged-in admin.

**Response (`obj`):** `{ "secret", "provisioningUri", "qrPngBase64" }`.

---

### POST `/panel/setting/twoFactor/complete`

Confirm TOTP code and enable 2FA.

**Request Body (JSON):** `{ "code": "123456" }`.

---

### POST `/panel/setting/twoFactor/cancel`

Cancel pending 2FA setup.

---

### POST `/panel/setting/ui/get`

Get a per-admin UI preference.

**Request Body (JSON):** `{ "key": "panelTheme" }`.

**Response (`obj`):** `{ "key", "value" }`.

---

### POST `/panel/setting/ui/set`

Set a per-admin UI preference.

**Request Body (JSON):** `{ "key": "panelLang", "value": "ru" }`.

---

## 5. Migration

Base path: `/panel/setting/migration`

### POST `/panel/setting/migration/preview`

Preview migration data from an SQLite database file.

**Request Body** (multipart/form-data):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `file` | file | Yes | SQLite database file (max 100MB) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/migration/preview" \
  -b cookies.txt \
  -F "file=@/path/to/x-ui.db"
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "users": 5,
    "inbounds": 10,
    "clientStats": 50,
    "settings": 25
  }
}
```

---

### POST `/panel/setting/migration/execute`

Execute migration from SQLite to PostgreSQL.

**Request Body** (multipart/form-data):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `file` | file | Yes | SQLite database file (max 100MB) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/setting/migration/execute" \
  -b cookies.txt \
  -F "file=@/path/to/x-ui.db"
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "success": true,
    "migratedUsers": 5,
    "migratedInbounds": 10,
    "migratedClientStats": 50,
    "warnings": []
  }
}
```

---

## 6. Xray Settings

Base path: `/panel/xray`

### GET `/panel/xray/getDefaultJsonConfig`

Get default Xray configuration.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/xray/getDefaultJsonConfig" \
  -b cookies.txt
```

---

### GET `/panel/xray/getOutboundsTraffic`

Get traffic statistics for all outbounds.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/xray/getOutboundsTraffic" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "tag": "direct",
      "up": 123456789,
      "down": 987654321,
      "total": 1111111110
    },
    {
      "id": 2,
      "tag": "blocked",
      "up": 0,
      "down": 1234567,
      "total": 1234567
    }
  ]
}
```

---

### GET `/panel/xray/getXrayResult`

Get the current Xray service status/result.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/xray/getXrayResult" \
  -b cookies.txt
```

---

### POST `/panel/xray/`

Get Xray settings template and inbound tags.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray/" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": "{ \"xraySetting\": {...}, \"inboundTags\": [\"inbound-443\", \"inbound-80\"] }"
}
```

---

### POST `/panel/xray/warp/{action}`

Manage Cloudflare WARP integration.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `action` | string | Action: `data`, `del`, `config`, `reg`, `license` |

**Actions:**

- `data` - Get WARP data
- `del` - Delete WARP configuration
- `config` - Get WARP config
- `reg` - Register WARP (requires `privateKey` and `publicKey` in body)
- `license` - Set WARP license (requires `license` in body)

**Example Request (Register WARP):**

```bash
curl -X POST "http://localhost:2053/panel/xray/warp/reg" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "privateKey=xxx&publicKey=yyy"
```

---

### POST `/panel/xray/update`

Update Xray settings.

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `xraySetting` | string | Yes | Full Xray configuration JSON string |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray/update" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "xraySetting={...}"
```

---

### POST `/panel/xray/resetOutboundsTraffic`

Reset traffic statistics for an outbound.

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `tag` | string | Yes | Outbound tag to reset |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray/resetOutboundsTraffic" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "tag=direct"
```

---

### POST `/panel/xray/getFullConfig`

Get the full Xray configuration JSON.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray/getFullConfig" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "log": {...},
    "api": {...},
    "inbounds": [...],
    "outbounds": [...],
    "routing": {...}
  }
}
```

---

### POST `/panel/xray/resetToDefault`

Reset Xray settings to default template configuration.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray/resetToDefault" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Xray settings reset to default successfully"
}
```

---

## 7. Outbounds API

Base path: `/panel/outbound`

Outbounds are used to configure Xray outbound connections (direct, blocked, proxy, etc.).

### GET `/panel/outbound/list`

Get all outbounds for the logged-in user.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/outbound/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "remark": "Direct",
      "enable": true,
      "protocol": "freedom",
      "settings": "{\"domainStrategy\":\"UseIP\"}",
      "streamSettings": "",
      "tag": "direct",
      "proxySettings": "",
      "sendThrough": "",
      "mux": "",
      "coreConfigProfileId": null,
      "nodeIds": [],
      "createdAt": 1703980800,
      "updatedAt": 1704067200
    }
  ]
}
```

---

### GET `/panel/outbound/get/{id}`

Get a specific outbound by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Outbound ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/outbound/get/1" \
  -b cookies.txt
```

---

### POST `/panel/outbound/add`

Create a new outbound configuration.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `remark` | string | No | Human-readable name |
| `enable` | boolean | No | Enable outbound (default: true) |
| `protocol` | string | Yes | Protocol: `freedom`, `blackhole`, `dns`, `socks`, `http`, `shadowsocks`, `vmess`, `vless`, `trojan`, `wireguard` |
| `settings` | string | Yes | JSON string with protocol settings |
| `streamSettings` | string | No | JSON string with stream settings |
| `tag` | string | Yes | Outbound tag (unique identifier) |
| `proxySettings` | string | No | JSON string with proxy settings |
| `sendThrough` | string | No | Send through interface |
| `mux` | string | No | Mux settings JSON |
| `coreConfigProfileId` | integer | No | Xray core config profile ID |
| `nodeIds` | array | No | Node IDs to assign (multi-node mode) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/outbound/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "remark": "Direct",
    "enable": true,
    "protocol": "freedom",
    "settings": "{\"domainStrategy\":\"UseIP\"}",
    "tag": "direct"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Outbound added successfully",
  "obj": {
    "id": 1,
    "remark": "Direct",
    "protocol": "freedom",
    "tag": "direct",
    ...
  }
}
```

---

### POST `/panel/outbound/update/{id}`

Update an existing outbound.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Outbound ID |

**Request Body:** Same as `add` endpoint. Only provided fields will be updated.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/outbound/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "enable": false,
    "remark": "Updated Direct"
  }'
```

---

### POST `/panel/outbound/del/{id}`

Delete an outbound.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Outbound ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/outbound/del/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Outbound deleted successfully"
}
```

---

## 8. Xray Core Configuration Profiles

Base path: `/panel/xray-core-config-profile`

Xray Core Configuration Profiles allow you to manage reusable Xray core configurations for nodes in multi-node mode. Each profile contains a complete Xray configuration JSON that can be assigned to one or more nodes.

### GET `/panel/xray-core-config-profile/list`

Get all profiles for the logged-in user. Automatically creates a default profile if none exists.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/xray-core-config-profile/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "name": "Default Profile",
      "description": "Default Xray configuration profile",
      "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
      "isDefault": true,
      "nodeIds": [1, 2],
      "createdAt": 1703980800,
      "updatedAt": 1704067200
    },
    {
      "id": 2,
      "userId": 1,
      "name": "Custom Profile",
      "description": "Custom routing configuration",
      "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
      "isDefault": false,
      "nodeIds": [3],
      "createdAt": 1703980800,
      "updatedAt": 1704067200
    }
  ]
}
```

---

### GET `/panel/xray-core-config-profile/get/{id}`

Get a specific profile by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/xray-core-config-profile/get/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "id": 1,
    "userId": 1,
    "name": "Default Profile",
    "description": "Default Xray configuration profile",
    "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
    "isDefault": true,
    "nodeIds": [1, 2],
    "createdAt": 1703980800,
    "updatedAt": 1704067200
  }
}
```

---

### POST `/panel/xray-core-config-profile/add`

Create a new profile.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Profile name |
| `description` | string | No | Profile description |
| `configJson` | string | Yes | Full Xray configuration JSON string |
| `isDefault` | boolean | No | Set as default profile (default: false) |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "Custom Profile",
    "description": "Custom routing configuration",
    "configJson": "{\"log\":{\"loglevel\":\"warning\"},\"routing\":{...},\"outbounds\":[...]}",
    "isDefault": false
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Profile added successfully",
  "obj": {
    "id": 2,
    "userId": 1,
    "name": "Custom Profile",
    "description": "Custom routing configuration",
    "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
    "isDefault": false,
    "createdAt": 1703980800,
    "updatedAt": 1703980800
  }
}
```

---

### POST `/panel/xray-core-config-profile/update/{id}`

Update an existing profile.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Request Body** (form-urlencoded or JSON): Same as `add` endpoint. Only provided fields will be updated.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/update/2" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "Updated Profile Name",
    "description": "Updated description"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Profile updated successfully",
  "obj": {
    "id": 2,
    "userId": 1,
    "name": "Updated Profile Name",
    "description": "Updated description",
    "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
    "isDefault": false,
    "updatedAt": 1704067200
  }
}
```

---

### POST `/panel/xray-core-config-profile/del/{id}`

Delete a profile. The default profile cannot be deleted.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/del/2" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Profile deleted successfully",
  "obj": 2
}
```

---

### POST `/panel/xray-core-config-profile/set-default/{id}`

Set a profile as the default profile for the logged-in user.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/set-default/2" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Profile set as default successfully"
}
```

---

### POST `/panel/xray-core-config-profile/reset-to-default/{id}`

Reset a profile to the default template configuration.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/reset-to-default/2" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Profile reset to default successfully",
  "obj": {
    "id": 2,
    "name": "Custom Profile",
    "description": "Custom routing configuration",
    "configJson": "{\"log\":{...},\"routing\":{...},\"outbounds\":[...]}",
    "isDefault": false
  }
}
```

---

### POST `/panel/xray-core-config-profile/assign-nodes/{id}`

Assign nodes to a profile. Each node may belong to at most one profile; assigning a node that is already on another profile removes the old mapping first. The default operation replaces the complete assignment set. To add nodes without dropping current assignments use `"mode":"add"`. Verify worker delivery after saving. Requires Multi-Node mode, `xray:update` and `nodes:update`.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Profile ID |

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `nodeIds` | array | Yes | Array of node IDs to assign to the profile. Empty array removes all assignments. |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/xray-core-config-profile/assign-nodes/2" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"nodeIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Nodes assigned successfully"
}
```

**Note:** If a node was assigned to another profile, it is unassigned from that profile and added to this one (no error).

---

## 9. Nodes (Multi-Node Mode)

Base path: `/panel/node`

### GET `/panel/node/list`

Get all nodes with their assigned inbounds.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/node/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "name": "Node-1",
      "address": "http://192.168.1.100:8080",
      "apiKey": "xxxxx",
      "status": "online",
      "lastCheck": 1704067200,
      "responseTime": 50,
      "useTls": false,
      "insecureTls": false,
      "createdAt": 1703980800,
      "updatedAt": 1704067200,
      "inbounds": [
        {"id": 1, "remark": "VLESS-443", "port": 443}
      ]
    }
  ]
}
```

---

### GET `/panel/node/get/{id}`

Get a specific node by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/node/get/1" \
  -b cookies.txt
```

---

### POST `/panel/node/add`

Add a new node. By default the panel generates **pairing** (`authMode`: `pairing`): a `SECRET_KEY` value (base64 JSON with CA, JWT public key, node TLS cert/key). The autonomous worker uses env `SECRET_KEY` or `SHARX_NODE_SECRET_KEY`, serves HTTPS with **mandatory mTLS** on the host (default **8080**), and accepts API calls with **Bearer JWT (RS256)** signed by the panel. Set `legacyAuth: true` for the previous flow (panel-generated API key and `POST /api/v1/register` without JWT).

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Node name |
| `address` | string | Yes | Node API URL; you can store `http://` in the database — the panel still uses TLS for requests in pairing mode |
| `legacyAuth` | boolean | No | If true, legacy API-key registration only |
| `useTls` | boolean | No | Use HTTPS for API calls (legacy mode) |
| `certPath` | string | No | Path to CA certificate (for custom CA, legacy) |
| `keyPath` | string | No | Path to private key (legacy) |
| `insecureTls` | boolean | No | Skip certificate verification (legacy) |
| `trafficLimitGB` | float | No | Traffic limit for this node in GB (0 = unlimited) |
| `trafficResetDay` | integer | No | Day of month (1-31) to auto-reset this node's traffic counters; `0` = off. Checked once a day — if the month has fewer days than chosen (e.g. `31` in April), that month's reset is skipped rather than clamped (unlike the per-client `trafficResetDay` in section 10, which clamps to the month's last day) |

**Example Request (pairing, default):**

```bash
curl -X POST "http://localhost:2053/panel/node/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "Node-2",
    "address": "https://192.168.1.101:8443"
  }'
```

**Response (pairing):** `obj` includes node fields (e.g. `authMode`: `pairing`) and **`secretKey`** — the value to set on the worker. This is only returned at creation.

**Example Request (legacy):**

```bash
curl -X POST "http://localhost:2053/panel/node/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "Node-2",
    "address": "http://192.168.1.101:8080",
    "legacyAuth": true,
    "useTls": false
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Node added successfully",
  "obj": {
    "id": 2,
    "name": "Node-2",
    "address": "https://192.168.1.101:8443",
    "authMode": "pairing",
    "apiKey": "internal-placeholder-not-used-for-auth",
    "secretKey": "<base64-json-bundle>",
    "status": "unknown"
  }
}
```

---

### POST `/panel/node/ssh-provision`

Automatic (SSH) node install: the panel connects to a fresh server over SSH, installs Docker if missing, writes the node's `docker-compose.yml` (baked with the panel's pairing `SECRET_KEY`), and runs `docker compose up`. Mirrors what an admin would otherwise copy-paste by hand. Runs **before** any node record exists — the frontend calls `node/add` itself once this task succeeds and the node is confirmed reachable. Credentials are used once for this run and never persisted.

**Request Body** (JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `host` | string | Yes | SSH host — a bare IP/hostname, not a URL (no `http://` prefix) |
| `port` | integer | No | SSH port (default 22) |
| `username` | string | No | SSH username (default `root`) |
| `authMethod` | string | Yes | `"password"` or `"key"` |
| `password` | string | If `authMethod=password` | SSH password |
| `privateKey` | string | If `authMethod=key` | PEM-encoded private key |
| `privateKeyPassphrase` | string | No | Passphrase for an encrypted private key |
| `installDir` | string | No | Remote directory for `docker-compose.yml` (default `/opt/sharxnode`) |
| `watchtowerPort` | integer | No | Loopback port for the node's own Watchtower sidecar (default 8081) — override if that port is already taken on the target server |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/ssh-provision" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "host": "203.0.113.10",
    "port": 22,
    "username": "root",
    "authMethod": "password",
    "password": "..."
  }'
```

**Response (`obj`):** `{ "taskId": "<task id>" }` — poll it with `ssh-provision-status` below.

---

### GET `/panel/node/ssh-provision-status/{taskId}`

Poll progress of an automatic (SSH) node install started by `ssh-provision`.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `taskId` | string | Task id returned by `ssh-provision` |

**Response (`obj`):**

```json
{
  "id": "task-id",
  "nodeId": 0,
  "status": "running",
  "steps": [
    { "key": "connect", "status": "success" },
    { "key": "check_docker", "status": "success" },
    { "key": "install_docker", "status": "skipped" },
    { "key": "write_compose", "status": "running" },
    { "key": "compose_up", "status": "pending" }
  ],
  "createdAtMs": 1735689600000,
  "updatedAtMs": 1735689610000
}
```

`status` (task and each step): `pending` | `running` | `success` | `skipped` | `error` (task also has `running` | `success` | `error`). On failure, `error` holds the reason and the failing step's `detail` has more context.

---

### POST `/panel/node/update/{id}`

Update an existing node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Request Body:** Same as `add` endpoint. Only provided fields will be updated.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"name": "Updated-Node-Name"}'
```

---

### POST `/panel/node/del/{id}`

Delete a node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/del/1" \
  -b cookies.txt
```

---

### POST `/panel/node/check/{id}`

Check the health of a specific node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/check/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Node health check completed",
  "obj": {
    "id": 1,
    "status": "online",
    "responseTime": 45
  }
}
```

---

### POST `/panel/node/checkAll`

Check the health of all nodes.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/checkAll" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Health check initiated for all nodes"
}
```

---

### GET `/panel/node/status/{id}`

Get detailed status of a node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/node/status/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "status": "online",
    "xray": {
      "state": "running",
      "version": "24.12.18"
    },
    "cpu": 15.5,
    "mem": {
      "current": 1073741824,
      "total": 4294967296
    },
    "uptime": 86400
  }
}
```

---

### POST `/panel/node/reload/{id}`

Reload Xray configuration on a specific node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/reload/1" \
  -b cookies.txt
```

---

### POST `/panel/node/reloadAll`

Reload Xray configuration on all nodes.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/reloadAll" \
  -b cookies.txt
```

---

### POST `/panel/node/logs/{id}`

Get Xray logs from a specific node.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Request Body** (form-urlencoded):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `count` | string | No | Number of log entries (default: 100) |
| `filter` | string | No | Text filter |
| `showDirect` | string | No | Show direct traffic: `true`/`false` |
| `showBlocked` | string | No | Show blocked traffic: `true`/`false` |
| `showProxy` | string | No | Show proxied traffic: `true`/`false` |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/logs/1" \
  -H "Content-Type: application/x-www-form-urlencoded" \
  -b cookies.txt \
  -d "count=100&showDirect=true&showBlocked=true&showProxy=true"
```

---

### POST `/panel/node/check-connection`

Check if a node is reachable (no API key required, for pre-registration check).

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `address` | string | Yes | Node address to check |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/check-connection" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"address": "http://192.168.1.100:8080"}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Node is reachable (response time: 45 ms)",
  "obj": {
    "responseTime": 45
  }
}
```

---

### POST `/panel/node/resetTraffic/{id}`

Reset traffic statistics for a specific node immediately (one-off, admin-triggered — separate from the automatic `trafficResetDay` schedule set via `add`/`update` above).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Node ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/node/resetTraffic/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Node traffic reset successfully"
}
```

---

### GET `/panel/node/secret`

Return the current plain `SECRET_KEY` for node docker-compose (pairing auth secret). Requires session login.

**Response (`obj`):** `{ "secretKey": "<128-char-plain-secret>" }`.

---

### GET `/panel/node/geography`

Node map data: last known latitude/longitude per worker (from `push-geo`).

---

### GET `/panel/node/client-traffic-per-node`

Client traffic matrix aggregated per node (statistics / geography UI).

---

### POST `/panel/node/stopXray/{id}`

Stop Xray process on a worker node.

---

### POST `/panel/node/restartXray/{id}`

Restart Xray on a worker node.

---

### POST `/panel/node/stopTelemt/{id}`

Stop Telemt sidecar on a worker node.

---

### POST `/panel/node/restartTelemt/{id}`

Restart Telemt sidecar on a worker node.

---

### POST `/panel/node/stopAmneziaWg/{id}`

Stop AmneziaWG sidecar on a worker node.

---

### POST `/panel/node/restartAmneziaWg/{id}`

Restart AmneziaWG sidecar on a worker node.

---

## 10. Clients

Base path: `/panel/client`

Client entities are separate from inbound clients and can be assigned to multiple inbounds.
`GET /panel/client/list` and `GET /panel/client/get/{id}` return an extended card view (`ClientCardView`): base `ClientEntity` fields plus `activeHwidCount`, `inbounds`, subscription links, and `isOnline`.

### GET `/panel/client/list`

Get all clients for the current user.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/client/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "name": "user1@example.com",
      "uuid": "550e8400-e29b-41d4-a716-446655440000",
      "security": "auto",
      "password": "",
      "flow": "xtls-rprx-vision",
      "totalGB": 10.5,
      "expiryTime": 1735689600000,
      "enable": true,
      "status": "active",
      "tgId": 0,
      "subId": "random-sub-id",
      "comment": "Test user",
      "reset": 0,
      "trafficResetCadence": "monthly",
      "trafficResetDay": 1,
      "createdAt": 1703980800,
      "updatedAt": 1704067200,
      "inboundIds": [1, 2],
      "bundleIds": [3],
      "up": 123456789,
      "down": 987654321,
      "allTime": 1111111110,
      "lastOnline": 1704067200000,
      "hwidEnabled": false,
      "maxHwid": 1,
      "ipLimitEnabled": false,
      "maxIPs": 1,
      "groupId": 1,
      "announce": "",
      "activeHwidCount": 0,
      "inbounds": [
        {
          "id": 1,
          "remark": "Main VLESS",
          "protocol": "vless",
          "port": 443,
          "tag": "inbound-443"
        }
      ],
      "subscriptionUrl": "https://sub.example.com/sub/abc123",
      "subscriptionJsonUrl": "https://sub.example.com/json/abc123",
      "subscriptionPageUrl": "https://panel.example.com/panel/sub/?id=abc123",
      "isOnline": true
    }
  ]
}
```

**`bundleIds`** (list and get) are the client's named bundles in order; the client's personal auto bundle (from `inboundIds`) is not listed. It is `[]` when the bundle scheme is off. `inbounds` is the client's effective access: everything granted by its bundles plus its personal inbounds.

---

### GET `/panel/client/get/{id}`

Get a specific client by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/client/get/1" \
  -b cookies.txt
```

---

### POST `/panel/client/add`

Create a new client entity.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Client name (unique per user, immutable after creation). Must not contain spaces or other whitespace: the request is rejected with the suggested form (whitespace replaced by `_`). Stored lowercase |
| `uuid` | string | No | UUID for VMESS/VLESS (auto-generated if empty) |
| `security` | string | No | Security method |
| `password` | string | No | Password for Trojan/Shadowsocks |
| `flow` | string | No | Flow control for XTLS |
| `totalGB` | float | No | Traffic limit in GB (0 = unlimited) |
| `expiryTime` | integer | No | Expiration timestamp in ms (0 = never) |
| `enable` | boolean | No | Enable client (default: true) |
| `tgId` | integer | No | Telegram user ID |
| `subId` | string | No | Subscription ID |
| `comment` | string | No | Comment |
| `reset` | integer | No | Legacy relative reset period in days. Not wired to any automatic reset for client entities — kept only for backward-compatible data; use `trafficResetCadence` below for a working automatic reset |
| `trafficResetCadence` | string | No | Automatic, calendar-aligned traffic reset: `""` (off, default), `"daily"`, `"weekly"`, or `"monthly"`. Resets this client's `up`/`down`/`allTime` on its own schedule, independent of any inbound-level reset |
| `trafficResetDay` | integer | No | Cadence's calendar anchor. Ignored for `"daily"`. For `"weekly"`: day of week, `0`-`6` (`0`=Sunday). For `"monthly"`: day of month, `1`-`31` — if a month has fewer days than the chosen value (e.g. `31` in April, or `28`/`29` in February), the reset is **clamped to that month's last day** instead of skipped, so the client never gets an extra reset-free period |
| `hwidEnabled` | boolean | No | Enable HWID tracking |
| `maxHwid` | integer | No | Max HWID devices (0 = unlimited) |
| `ipLimitEnabled` | boolean | No | Enable concurrent unique source IP limit (default: false) |
| `maxIPs` | integer | No | Max concurrent unique source IPs when `ipLimitEnabled=true` (default: 1) |
| `inboundIds` | array | No | Array of inbound IDs to assign. With the bundle scheme active this sets the client's personal (auto) bundle; access from named bundles is kept. `null` = leave as is. Use `/panel/bundle/client/{id}/set` for named bundles. |
| `bundleIds` | array | No | Named bundle IDs of the client (bundle scheme only; error `bundles are not active` otherwise). On `update` the list **replaces** the client's named bundles (`[]` removes them all); omit the field to leave them as is. The personal auto bundle from `inboundIds` is never touched. |
| `groupId` | integer | No | Group ID to assign client to (null to remove from group) |
| `announce` | string | No | Custom announcement text for this client (max 200 chars, supports base64). Overrides subscription header announce setting if provided. |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "newuser@example.com",
    "uuid": "550e8400-e29b-41d4-a716-446655440000",
    "flow": "xtls-rprx-vision",
    "totalGB": 50,
    "expiryTime": 1767225600000,
    "enable": true,
    "inboundIds": [1, 2],
    "groupId": 1
  }'
```

---

### POST `/panel/client/update/{id}`

Update an existing client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client ID |

**Request Body:** Same as `add` endpoint. Only provided fields will be updated.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "totalGB": 100,
    "enable": true,
    "inboundIds": [1, 2, 3],
    "bundleIds": [3, 4],
    "groupId": 1,
    "announce": "Custom announcement for this client"
  }'
```

**Note:** The `announce` field allows setting a per-client announcement that overrides the subscription header announcement setting. If a client has an `announce` value, it will be used in the subscription response headers instead of the global subscription header `announce` setting. The field supports up to 200 characters and base64 encoding (prefixed with "base64:").

---

### POST `/panel/client/del/{id}`

Delete a client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/del/1" \
  -b cookies.txt
```

---

### POST `/panel/client/resetAllTraffics`

Reset traffic counters for all clients of the current user.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/resetAllTraffics" \
  -b cookies.txt
```

---

### POST `/panel/client/resetTraffic/{id}`

Reset traffic counter for a specific client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/resetTraffic/1" \
  -b cookies.txt
```

---

### POST `/panel/client/delDepletedClients`

Delete clients that have exhausted their traffic limits or expired.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/delDepletedClients" \
  -b cookies.txt
```

---

### POST `/panel/client/clearHwid/{id}`

Clear all HWIDs for a specific client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client entity ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/clearHwid/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "HWIDs cleared successfully"
}
```

---

### POST `/panel/client/clearAllHwids`

Clear all HWIDs for all clients of the current user.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/clearAllHwids" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Cleared 15 HWIDs successfully"
}
```

---

### POST `/panel/client/setHwidLimitAll`

Set HWID limit for all clients of the current user.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `maxHwid` | integer | Yes | Maximum number of allowed devices (0 = unlimited) |
| `enabled` | boolean | Yes | Whether HWID restriction is enabled |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/setHwidLimitAll" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"maxHwid": 3, "enabled": true}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Updated HWID limit for 10 clients"
}
```

---

### POST `/panel/client/bulk/resetTraffic`

Reset traffic counters for selected clients.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to reset traffic for |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/bulk/resetTraffic" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Traffic reset successfully"
}
```

---

### POST `/panel/client/bulk/clearHwid`

Clear HWIDs for selected clients.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to clear HWIDs for |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/bulk/clearHwid" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "HWIDs cleared successfully"
}
```

---

### POST `/panel/client/bulk/delete`

Delete selected clients.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to delete |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/bulk/delete" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients deleted successfully"
}
```

---

### POST `/panel/client/bulk/enable`

Enable or disable selected clients.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to enable/disable |
| `enable` | boolean | Yes | Whether to enable (true) or disable (false) clients |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/bulk/enable" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3], "enable": true}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients updated successfully"
}
```

---

### POST `/panel/client/bulk/setHwidLimit`

Set HWID limit for selected clients.

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to update |
| `maxHwid` | integer | Yes | Maximum number of allowed devices (0 = unlimited) |
| `enabled` | boolean | Yes | Whether HWID restriction is enabled |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/bulk/setHwidLimit" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3], "maxHwid": 3, "enabled": true}'
```

**Response:**

```json
{
  "success": true,
  "msg": "HWID limit set successfully"
}
```

---

### GET `/panel/client/sessions/{id}`

List **per-IP active sessions** for a client entity. Data comes from Xray stats (`user>>><email>>>online`) on the **local** Xray process (single-node mode) or from each **worker node** that has an inbound assigned to this client (multi-node mode). Requires `statsUserOnline` in the Xray policy for the core (the panel merges this into generated config). In panel API this identifier is returned as client `name`.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client entity ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/client/sessions/1" \
  -b cookies.txt
```

**Success Response (`obj`):**

```json
{
  "name": "user1@example.com",
  "blockedSessionIps": ["198.51.100.77"],
  "results": [
    {
      "nodeName": "Local",
      "nodeId": null,
      "sessions": [
        { "ip": "198.51.100.10", "lastSeen": 1714060800 }
      ],
      "dropAvailable": true,
      "error": ""
    },
    {
      "nodeName": "Node-1",
      "nodeId": 2,
      "sessions": [
        { "ip": "203.0.113.5", "lastSeen": 1714060900 }
      ],
      "dropAvailable": true,
      "error": ""
    }
  ]
}
```

| Field | Description |
|-------|-------------|
| `name` | Client name (internally used as Xray `email` user id for stats) |
| `blockedSessionIps` | Session IPs blocked for this client in panel rules |
| `results[]` | One block per target (local Xray or each worker) |
| `nodeId` | Worker DB id, or omitted/`null` for local |
| `nodeName` | Display name (e.g. `Local` or node name) |
| `sessions[]` | `ip` and `lastSeen` (Unix **seconds** from Xray) |
| `dropAvailable` | `true` if the host can run conntrack-based drop (Linux + `conntrack` binary + typically `CAP_NET_ADMIN`) |
| `error` | Non-empty if that target failed (e.g. node unreachable) |

---

### POST `/panel/client/sessions/drop/{id}`

**Forcibly tear down** established connections for this client using **conntrack** (same idea as “kick” in other panels): the server resolves current client IPs from Xray’s online map, then runs conntrack delete for those IPs (or only the IPs you pass).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Client entity ID |

**Request Body** (JSON, optional):

| Parameter | Type | Description |
|-----------|------|-------------|
| `ips` | string[] | If **empty or omitted**, drop **all** IPs currently in the user’s online map on each relevant host. If **set**, only those addresses are passed to conntrack on the relevant node(s). |

**Example (drop all sessions for this client):**

```bash
curl -X POST "http://localhost:2053/panel/client/sessions/drop/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{}'
```

**Example (drop only specific IPs):**

```bash
curl -X POST "http://localhost:2053/panel/client/sessions/drop/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"ips": ["198.51.100.10"]}'
```

**Success Response:**

```json
{
  "success": true,
  "msg": "Connections dropped"
}
```

**Operational notes:**

- Dropping uses the **`conntrack`** tool on Linux; the panel image includes `conntrack-tools`. The container usually needs **`cap_add: [NET_ADMIN]`** for deletes to take effect. Without it, the API may still return success for “no-op” or you may get an error string in `msg` depending on the path.
- Shared NAT: dropping by IP may affect other users behind the same public IP.
- In **multi-node** mode, the panel calls each relevant worker’s HTTP API (see [Worker Node HTTP API](#19-worker-node-http-api)).

---

### GET `/panel/client/links/{id}`

Per-inbound share links for a client (admin copy/QR). Returns one entry per assigned inbound.

**Path Parameters:** `id` — client entity ID.

**Response (`obj`):** array of `{ "inboundId", "remark", "protocol", "link", "wgConf?" }`. `wgConf` is wg-quick `[Interface]/[Peer]` for WireGuard / AmneziaWG.

**Example:**

```bash
curl -X GET "http://localhost:2053/panel/client/links/1" \
  -b cookies.txt
```

---

### POST `/panel/client/sessions/block/{id}`

Block or unblock a client session IP (subscription session blocklist).

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `ip` | string | Yes | Source IP to block/unblock |
| `blocked` | boolean | Yes | `true` to block, `false` to unblock |

---

### Mass Assignment to Group

To assign selected clients to a group, use the group assignment endpoint:

**POST `/panel/group/{id}/assignClients`**

This endpoint is documented in the [Client Groups](#11-client-groups) section. It allows assigning multiple clients to a group at once. If a client already belongs to another group, it will be moved to the new group.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/assignClients" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

To remove clients from their group, update each client individually with `groupId: null`:

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"groupId": null}'
```

---

## 11. Client Groups

Base path: `/panel/group`

Client groups allow organizing clients into groups for easier management and bulk operations.

### GET `/panel/group/list`

Get all groups for the current user.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/group/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "name": "Premium Users",
      "description": "Premium subscription clients",
      "clientCount": 5,
      "createdAt": 1703980800,
      "updatedAt": 1704067200
    }
  ]
}
```

---

### GET `/panel/group/get/{id}`

Get a specific group by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/group/get/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": {
    "id": 1,
    "userId": 1,
    "name": "Premium Users",
    "description": "Premium subscription clients",
    "clientCount": 5,
    "createdAt": 1703980800,
    "updatedAt": 1704067200
  }
}
```

---

### POST `/panel/group/add`

Create a new group.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Group name |
| `description` | string | No | Group description |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "Premium Users",
    "description": "Premium subscription clients"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Group created successfully",
  "obj": {
    "id": 1,
    "userId": 1,
    "name": "Premium Users",
    "description": "Premium subscription clients",
    "createdAt": 1703980800,
    "updatedAt": 1703980800
  }
}
```

---

### POST `/panel/group/update/{id}`

Update an existing group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Request Body:** Same as `add` endpoint. Only provided fields will be updated.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "VIP Users"
  }'
```

**Response:**

```json
{
  "success": true,
  "msg": "Group updated successfully",
  "obj": {
    "id": 1,
    "userId": 1,
    "name": "VIP Users",
    "description": "Premium subscription clients",
    "createdAt": 1703980800,
    "updatedAt": 1704067200
  }
}
```

---

### POST `/panel/group/del/{id}`

Delete a group. Clients in the group will remain but will have their `groupId` set to null.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/del/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Group deleted successfully"
}
```

---

### GET `/panel/group/{id}/clients`

Get all clients in a specific group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/group/1/clients" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "name": "user1@example.com",
      "uuid": "550e8400-e29b-41d4-a716-446655440000",
      "groupId": 1,
      "enable": true,
      "totalGB": 50,
      "expiryTime": 1735689600000
    }
  ]
}
```

---

### POST `/panel/group/{id}/assignClients`

Assign clients to a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to assign to the group |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/assignClients" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients assigned to group successfully"
}
```

---

### POST `/panel/group/{id}/removeClients`

Remove clients from their group (sets `groupId` to null).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID (not used, but required for route consistency) |

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientIds` | array | Yes | Array of client IDs to remove from their group |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/removeClients" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientIds": [1, 2, 3]}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients removed from group successfully"
}
```

---

### POST `/panel/group/{id}/bulk/resetTraffic`

Reset traffic counters for all clients in a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/bulk/resetTraffic" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Traffic reset successfully"
}
```

---

### POST `/panel/group/{id}/bulk/clearHwid`

Clear HWIDs for all clients in a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/bulk/clearHwid" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "HWIDs cleared successfully"
}
```

---

### POST `/panel/group/{id}/bulk/delete`

Delete all clients in a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/bulk/delete" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients deleted successfully"
}
```

---

### POST `/panel/group/{id}/bulk/enable`

Enable or disable all clients in a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `enable` | boolean | Yes | Whether to enable (true) or disable (false) clients |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/bulk/enable" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"enable": true}'
```

**Response:**

```json
{
  "success": true,
  "msg": "Clients updated successfully"
}
```

---

### POST `/panel/group/{id}/bulk/setHwidLimit`

Set HWID limit for all clients in a group.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Group ID |

**Request Body:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `maxHwid` | integer | Yes | Maximum number of allowed devices (0 = unlimited) |
| `enabled` | boolean | Yes | Whether HWID restriction is enabled |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/group/1/bulk/setHwidLimit" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"maxHwid": 3, "enabled": true}'
```

**Response:**

```json
{
  "success": true,
  "msg": "HWID limit set successfully"
}
```

---

### GET `/panel/group/{id}/effectiveSettings`

Resolved settings shared by all clients in the group. Fields omitted when values differ across clients (“mixed” state in UI).

**Response (`obj`):** `{ "clientCount", "inboundIdsConsistent", "expiryTime?", "totalGB?", "hwidEnabled?", "maxHwid?", "ipLimitEnabled?", "maxIPs?", "inboundIds?", "bundleIds?", "bundleIdsConsistent" }`. With the bundle scheme active, `bundleIds` are the named bundles shared by every client in the group and `bundleIdsConsistent` is `false` when they differ.

---

### POST `/panel/group/{id}/bulk/assignInbounds`

Assign inbounds to every client in the group.

> **Rejected while bundles are active** (`success: false`, "Inbounds are managed through bundles"): it would only change the clients' personal bundles while named bundles keep granting their inbounds. Use [`bulk/assignBundles`](#post-panelgroupidbulkassignbundles) instead.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `inboundIds` | integer[] | Yes | Inbound IDs |
| `mode` | string | No | `replace` (default) or `add` |

---

### POST `/panel/group/{id}/bulk/assignBundles`

Set the named bundles of every client in the group (bundle scheme). Personal auto bundles are kept.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `bundleIds` | integer[] | Yes | Bundle IDs |
| `mode` | string | No | `replace` (default) or `add` |

**Response (`obj`):** `{ "changedClients": 12 }`. Access changes are pushed to nodes in the background.

---

### POST `/panel/group/{id}/bulk/setExpiry`

Set expiry timestamp for all clients in the group.

**Request Body (JSON):** `{ "expiryTime": 1767225600000 }` (ms; `0` = never).

---

### POST `/panel/group/{id}/bulk/setTrafficLimit`

Set traffic limit (GB) for all clients in the group.

**Request Body (JSON):** `{ "totalGB": 50 }` (`0` = unlimited).

---

### POST `/panel/group/{id}/bulk/setIPLimit`

Set concurrent IP limit for all clients in the group.

**Request Body (JSON):** `{ "ipLimitEnabled": true, "maxIPs": 2 }`.

---

## 12. Client HWID

Base path: `/panel/client/hwid`

Hardware ID tracking for device management.

### GET `/panel/client/hwid/list/{clientId}`

Get all HWIDs registered for a client.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `clientId` | integer | Client ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/client/hwid/list/1" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "clientId": 1,
      "hwid": "device-hardware-id-hash",
      "deviceOs": "Android",
      "deviceModel": "Samsung Galaxy S21",
      "osVersion": "14",
      "firstSeenAt": 1703980800,
      "lastSeenAt": 1704067200,
      "firstSeenIp": "192.168.1.100",
      "isActive": true,
      "ipAddress": "192.168.1.100",
      "userAgent": "v2rayNG/1.8.0"
    }
  ]
}
```

---

### POST `/panel/client/hwid/add`

Manually add a HWID for a client.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientId` | integer | Yes | Client ID |
| `hwid` | string | Yes | Hardware ID |
| `deviceOs` | string | No | Device OS |
| `deviceModel` | string | No | Device model |
| `osVersion` | string | No | OS version |
| `ipAddress` | string | No | IP address |
| `userAgent` | string | No | User agent |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "clientId": 1,
    "hwid": "custom-device-id",
    "deviceOs": "iOS",
    "deviceModel": "iPhone 15"
  }'
```

---

### POST `/panel/client/hwid/del/{id}`

Remove a HWID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | HWID record ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/del/1" \
  -b cookies.txt
```

---

### POST `/panel/client/hwid/deactivate/{id}`

Deactivate a HWID (mark as inactive without deleting).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | HWID record ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/deactivate/1" \
  -b cookies.txt
```

---

### POST `/panel/client/hwid/check`

Check if a HWID is allowed for a client.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `clientId` | integer | Yes | Client ID |
| `hwid` | string | Yes | Hardware ID to check |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/check" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"clientId": 1, "hwid": "device-id-hash"}'
```

**Response:**

```json
{
  "success": true,
  "obj": {
    "allowed": true
  }
}
```

---

### POST `/panel/client/hwid/register`

Register a HWID from a client application.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `email` | string | Yes | Legacy request field: client name identifier (`ClientEntity.name`) |

**Required Headers:**

| Header | Required | Description |
|--------|----------|-------------|
| `x-hwid` | Yes | Hardware ID |
| `x-device-os` | No | Device operating system |
| `x-device-model` | No | Device model |
| `x-ver-os` | No | OS version |
| `User-Agent` | No | User agent string |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/register" \
  -H "Content-Type: application/json" \
  -H "x-hwid: device-hardware-id" \
  -H "x-device-os: Android" \
  -H "x-device-model: Pixel 8" \
  -H "x-ver-os: 14" \
  -b cookies.txt \
  -d '{"email": "user1@example.com"}'
```

---

### POST `/panel/client/hwid/fix-timestamps`

Fix all HWID records with incorrect timestamps (migration utility).

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/client/hwid/fix-timestamps" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "Fixed timestamps for 15 HWID records",
  "obj": {
    "fixedCount": 15
  }
}
```

---

### POST `/panel/client/hwid/block/{id}`

Admin block/unblock a HWID device row (sets `blocked_at` without deleting the record).

**Path Parameters:** `id` — HWID record ID.

**Request Body (JSON):** `{ "blocked": true }`.

---

## 13. Hosts

Base path: `/panel/host`

Hosts are used to override node addresses when generating subscription links (multi-node / CDN scenarios). Optional **`subscription*`** fields further override TLS and transport parameters in generated client URIs **only for rows whose address comes from this host** (the CDN/host line). Rows built from node addresses (when using `prepend` / `append`) keep the inbound’s TLS and transport parameters unless you change the inbound itself. When external proxies are configured, those rows use the same host overrides if this host is mapped to the inbound.

> **Bundle scheme.** Once bundles are active, hosts are bound to exactly one inbound and grouped into bundles; use [`/panel/bundle/hosts`](#24-bundles-and-bundle-hosts) to manage them. The endpoints below work on **legacy** hosts (many inbounds, apply mode) that existed before the conversion; new integrations should use the bundle API.

### GET `/panel/host/list`

Get all hosts for the current user.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/host/list" \
  -b cookies.txt
```

**Response:**

```json
{
  "success": true,
  "msg": "",
  "obj": [
    {
      "id": 1,
      "userId": 1,
      "name": "CDN Host",
      "address": "cdn.example.com",
      "port": 443,
      "protocol": "",
      "remark": "Cloudflare CDN",
      "enable": true,
      "createdAt": 1703980800,
      "updatedAt": 1704067200,
      "inboundIds": [1, 2]
    }
  ]
}
```

---

### GET `/panel/host/get/{id}`

Get a specific host by ID.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Host ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/host/get/1" \
  -b cookies.txt
```

---

### POST `/panel/host/add`

Create a new host.

**Request Body** (form-urlencoded or JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `name` | string | Yes | Host name |
| `address` | string | Yes | Host address (IP or domain) |
| `port` | integer | No | Port (0 = use inbound port) |
| `protocol` | string | No | Protocol override |
| `remark` | string | No | Description |
| `enable` | boolean | No | Enable host (default: true) |
| `subscriptionApplyMode` | string | No | How addresses combine with nodes: `replace`, `prepend`, `append` (default `replace`) |
| `subscriptionSni` | string | No | Override `sni` on host/external-proxy subscription rows (not on prepend/append node rows) |
| `subscriptionHttpHost` | string | No | Override HTTP `host` / gRPC `authority` on host/external-proxy rows where applicable |
| `subscriptionPath` | string | No | Override `path` / gRPC `serviceName` on host/external-proxy rows |
| `subscriptionAlpn` | string | No | Comma-separated ALPN on host/external-proxy rows |
| `subscriptionFingerprint` | string | No | Override TLS fingerprint (`fp`) on host/external-proxy rows |
| `subscriptionAllowInsecure` | boolean \| null | No | On host/external-proxy rows: `null` = use inbound; `true`/`false` to force |
| `inboundIds` | array | No | Array of inbound IDs |

For **subscription bindings** (per-node rows in the subscription), see the endpoint below.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/host/add" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{
    "name": "CDN Host",
    "address": "cdn.example.com",
    "port": 443,
    "remark": "Cloudflare CDN endpoint",
    "enable": true,
    "inboundIds": [1, 2]
  }'
```

---

### POST `/panel/host/update/{id}`

Update an existing host.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Host ID |

**Request Body:** Same as `add` endpoint.

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/host/update/1" \
  -H "Content-Type: application/json" \
  -b cookies.txt \
  -d '{"address": "new-cdn.example.com"}'
```

---

### POST `/panel/host/subscription-bindings/{id}`

Updates subscription-facing fields (`published_address`, `published_port`, `include_in_subscription`, `subscription_remark_suffix`, ordering) on **inbound↔node** mappings for inbounds currently assigned to this host.

**Request Body** (JSON):

```json
{
  "inbounds": [
    {
      "inboundId": 1,
      "nodeBindings": [
        {
          "nodeId": 2,
          "publishedAddress": "",
          "publishedPort": 0,
          "includeInSubscription": true,
          "subscriptionRemarkSuffix": ""
        }
      ]
    }
  ]
}
```

Items with empty `nodeBindings` are ignored.

---

### POST `/panel/host/del/{id}`

Delete a host.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `id` | integer | Host ID |

**Example Request:**

```bash
curl -X POST "http://localhost:2053/panel/host/del/1" \
  -b cookies.txt
```

---

## 14. Node Push API

Base path: `/panel/api/node`

Worker → panel callbacks use **HMAC authentication**, not session cookies. Sign the **raw JSON body** with the panel pairing outbound key and send:

```http
X-Sharx-Signature: v1=<hex-hmac-sha256>
```

The panel resolves the worker by **`nodeId`** (preferred, assigned on first pull/apply) or falls back to **`nodeAddress`**.

### POST `/panel/api/node/push-logs`

Receive structured logs from a worker.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `nodeId` | integer | No | Panel-assigned node id (preferred) |
| `nodeAddress` | string | Conditional | Worker address when `nodeId` unknown |
| `entries` | array | Yes | Array of log entries (`level`, `msg`, `ts`, `source`, `channel`, …) |

**Example Request:**

```bash
BODY='{"nodeId":7,"entries":[{"ts":"2026/01/01 12:00:00","level":"info","msg":"started"}]}'
SIG=$(printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$HMAC_KEY" | awk '{print $2}')
curl -X POST "http://localhost:2053/panel/api/node/push-logs" \
  -H "Content-Type: application/json" \
  -H "X-Sharx-Signature: v1=$SIG" \
  -d "$BODY"
```

**Response:** `{ "message": "Logs received" }`.

---

### POST `/panel/api/node/push-geo`

Worker pushes approximate coordinates for the node map.

**Request Body (JSON):**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `nodeId` | integer | No | Panel-assigned node id |
| `nodeAddress` | string | Conditional | Worker address |
| `lat` | number | Yes | Latitude (−90…90) |
| `lng` | number | Yes | Longitude (−180…180) |
| `source` | string | No | e.g. `geoip`, `manual` |
| `ip` | string | No | Source IP used for lookup |

Same `X-Sharx-Signature: v1=…` header as `push-logs`.

---

### POST `/panel/api/node/pull-xray-config`

HMAC-authenticated pull for worker nodes (no session cookie). Use the same `X-Sharx-Signature: v1=<hex>` header as `push-logs` / `push-geo`.

**Request Body** (JSON):

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `nodeId` | integer | No | Panel-assigned node id, persisted by the worker after the first successful pull/apply. When present, the panel resolves the node by `nodeId` and ignores `nodeAddress` collisions. |
| `nodeAddress` | string | Conditional | Worker's reachable address. Required when `nodeId` is not yet known (first contact / legacy workers). |

**Response Body** (JSON):

| Field | Type | Description |
|-------|------|-------------|
| `config` | object | Xray JSON for this node. |
| `telemt` | array | Telemt MTProto sidecars: `{ "inboundId", "tag", "toml" }`. Telemt inbounds never appear inside `config.inbounds`. |
| `nodeId` | integer | Panel-assigned node id. The worker MUST persist this and echo it back in subsequent `pull-xray-config`, `push-logs`, and `push-geo` requests so the panel can identify the source unambiguously when `SECRET_KEY` is shared across workers. |
| `coreProfileHash` | string | Optional SHA-256 of the panel core profile used to build `config`. |
| `configSha256` | string | Optional SHA-256 of the exact `config` bytes. |

### Worker: POST `/api/v1/apply-config`

Request body matches the pull response: **`config`** (Xray) plus optional **`telemt`**, and includes **`nodeId`** (panel-assigned identifier the worker must persist) and **`panelUrl`**. If **`telemt` is omitted**, Telemt state on the node is left unchanged. **`telemt: []`** clears Telemt processes for that apply.

---

## 15. Subscription Server

The subscription server runs on a separate port (default: 2096) and provides subscription links for proxy clients.

Subscriptions may include **`tg://proxy?...`** lines for Telemt inbounds; secrets come from **`client_inbound_mappings.telemt_secret`**. Inbound `settings` use a nested **`telemt`** object ([shape](#telemt-inbound-settings-shape-json)).

**XHTTP in share links.** For `xhttp` inbounds, `vless://`, `trojan://` and `ss://` links carry the client-relevant `xhttpSettings` in the `extra` query parameter (JSON): `xPaddingBytes`; with `xPaddingObfsMode` also `xPaddingKey`, `xPaddingHeader`, `xPaddingPlacement`, `xPaddingMethod`; and, when set on the inbound, `uplinkHTTPMethod`, `sessionPlacement`, `sessionKey`, `seqPlacement`, `seqKey`, `uplinkDataPlacement`, `uplinkDataKey`, `uplinkChunkSize`. Empty fields are omitted. VMess links carry the same fields in the base64 JSON.

### GET `/{subPath}/{subId}`

Get subscription links in text format.

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `subPath` | string | Subscription path (default: `/sub/`) |
| `subId` | string | Client subscription ID |

**Query Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `html` | string | Set to `1` to get HTML page |
| `view` | string | Set to `html` to get HTML page |

**Request Headers (Optional, for HWID registration):**

| Header | Description |
|--------|-------------|
| `x-hwid` | Hardware ID |
| `x-device-os` | Device OS |
| `x-device-model` | Device model |
| `x-ver-os` | OS version |

**Example Request:**

```bash
curl -X GET "http://localhost:2096/sub/abcd1234" \
  -H "x-hwid: device-id"
```

**Response Headers:**

| Header | Description |
|--------|-------------|
| `Subscription-Userinfo` | Traffic info: `upload=X; download=Y; total=Z; expire=T` |
| `Profile-Update-Interval` | Update interval in hours |
| `Profile-Title` | Base64-encoded profile title |
| `X-Subscription-ID` | Subscription ID |

**Text Response:**

```
vless://uuid@host:port?type=tcp&security=reality&...#Remark
vmess://base64-encoded-config
trojan://password@host:port?...#Remark
tg://proxy?server=HOST&port=PORT&secret=eeHEX…|ddHEX…|HEX32#Remark
```

**HTML Response (with `?html=1`):** Renders an information page with QR codes and subscription details.

---

### GET `/{subJsonPath}/{subId}`

Get subscription in JSON format (for sing-box, clash-meta, etc.).

**Path Parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `subJsonPath` | string | JSON subscription path (default: `/json/`) |
| `subId` | string | Client subscription ID |

**Example Request:**

```bash
curl -X GET "http://localhost:2096/json/abcd1234"
```

**Response:** JSON configuration for the proxy client (format depends on client type).

---

## 16. WebSocket

Real-time updates via WebSocket connection.

### WS `/ws`

Connect to WebSocket for real-time updates.

**Authentication:** Requires valid session cookie.

**Example Connection (JavaScript):**

```javascript
const ws = new WebSocket('ws://localhost:2053/ws');

ws.onmessage = function(event) {
  const data = JSON.parse(event.data);
  console.log('Message type:', data.type);
  console.log('Data:', data.data);
};
```

**Message Types:**

| Type | Description |
|------|-------------|
| `status` | Server status update |
| `inbounds` | Inbounds list update |
| `nodes` | Nodes list update |
| `xray_state` | Xray service state change |
| `notification` | System notification |

**Example Message:**

```json
{
  "type": "status",
  "data": {
    "cpu": 15.5,
    "mem": {"current": 2147483648, "total": 8589934592},
    "xray": {"state": "running", "version": "24.12.18"}
  }
}
```

---

## 17. Backup Endpoint

### GET `/panel/api/backuptotgbot`

Trigger a backup to Telegram bot admins.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/backuptotgbot" \
  -b cookies.txt
```

---

## 18. API Documentation

### GET `/panel/api/api-docs/markdown`

Get API documentation in Markdown format.

**Example Request:**

```bash
curl -X GET "http://localhost:2053/panel/api/api-docs/markdown" \
  -b cookies.txt
```

**Response:** Returns the API documentation as Markdown text.

---

## 19. Worker Node HTTP API

The **autonomous worker** (sharx-node) exposes a REST API on its listen port (default **8080**), typically over **HTTPS + mTLS** with **JWT** (`Authorization: Bearer …`) when using pairing (`SECRET_KEY`). This is **not** under `/panel/`; the panel calls these URLs using each node’s stored `address` and auth from [Nodes (Multi-Node Mode)](#9-nodes-multi-node-mode).

Use these endpoints for automation or debugging. For a unified UX, prefer the panel **GET/POST** `/panel/client/sessions/...` routes documented under [Clients (section 10)](#10-clients).

### GET `/api/v1/user-online-sessions`

Returns online IP map for one client **email** from Xray gRPC `GetStatsOnlineIpList` (counter name `user>>><email>>>online`).

**Query parameters:**

| Parameter | Type | Description |
|-----------|------|-------------|
| `email` | string | **Required.** Client email as in Xray.inbound. |
| `reset` | boolean | Optional. `true` to reset the online map when reading (default `false`). |

**Example:**

```bash
curl -s "https://NODE:8080/api/v1/user-online-sessions?email=user1%40example.com" \
  -H "Authorization: Bearer <JWT>"
```

**Response (`200 OK`):**

```json
{
  "email": "user1@example.com",
  "sessions": [
    { "ip": "198.51.100.10", "lastSeen": 1714060800 }
  ],
  "dropAvailable": true
}
```

| Field | Description |
|-------|-------------|
| `dropAvailable` | Whether conntrack-based drop is available on this process (Linux + `conntrack` on `PATH`). |

**Errors:** `503` with `code: "XRAY_NOT_READY"` if Xray is not running; `400` if `email` is missing.

---

### POST `/api/v1/drop-connections`

Deletes **kernel** (conntrack) flows for the given **email(s)**: resolves IPs from the user online map (with reset, same as remna-style “kick by user”).

**Request body (JSON):**

| Field | Type | Description |
|-------|------|-------------|
| `email` | string | Optional. One email. |
| `emails` | string[] | Optional. Several emails. At least one of `email` / `emails` is required. |

**Example:**

```bash
curl -s -X POST "https://NODE:8080/api/v1/drop-connections" \
  -H "Authorization: Bearer <JWT>" \
  -H "Content-Type: application/json" \
  -d '{"emails":["user1@example.com"]}'
```

**Response:** `{ "ok": true }` on success.

**Errors:** `503` if conntrack is not available; `500` on failure.

---

### POST `/api/v1/drop-ips`

Deletes **kernel** flows matching the given **IP addresses** (conntrack delete for each IP as source or destination).

**Request body (JSON):**

| Field | Type | Description |
|-------|------|-------------|
| `ips` | string[] | **Required.** IPv4/IPv6 addresses. |

**Example:**

```bash
curl -s -X POST "https://NODE:8080/api/v1/drop-ips" \
  -H "Authorization: Bearer <JWT>" \
  -H "Content-Type: application/json" \
  -d '{"ips":["198.51.100.10"]}'
```

**Response:** `{ "ok": true }` on success.

**Deployment:** Install `conntrack-tools` in the image and grant **`CAP_NET_ADMIN`** to the node container if drops must work; see comments in `node/docker-compose.yml`. Bridge vs `network_mode: host` affects which network namespace conntrack sees; use the same namespace as the Xray process for reliable kicks.

---

## 20. Public Panel API

Base path: `/panel/api/public`

Unauthenticated JSON used by the first-party subscription page (`/panel/sub/?id=`). Rate-limited per client IP (~120 req/min).

### GET `/panel/api/public/subscription`

Subscription page payload for a client.

**Query Parameters:**

| Parameter | Type | Required | Description |
|-----------|------|----------|-------------|
| `id` | string | Yes | Client `subId` |

**Response (`obj`):** `{ "config", "configUuid", "subscriptionUrl", "subscriptionJsonUrl", "subscriptionPageUrl?", "links", "mtProtoLinks", "happEncryptedUrl?", "v2raytunEncryptedUrl?", "user": { … } }`.

**Example:**

```bash
curl "http://localhost:2053/panel/api/public/subscription?id=abcd1234"
```

---

### GET `/panel/api/public/appMeta`

Public panel theme/language metadata for the subscription page shell.

**Response (`obj`):** `{ "panelLang", "panelTheme", … }`.

---

## 21. DB Inspector

Base path: `/panel/db`

Session-authenticated database introspection (admin UI **DB Inspector**). Destructive writes affect live data — use with care.

### GET `/panel/db/tables`

List accessible tables with estimated row counts.

---

### GET `/panel/db/tables/{table}/schema`

Column metadata and primary key for a table.

---

### GET `/panel/db/tables/{table}/rows`

Paginated table rows.

**Query Parameters:** `page`, `pageSize`, `sort`, `order`, `search` (column-specific filters per UI).

---

### POST `/panel/db/tables/{table}/rows`

Insert a row. Body: JSON object keyed by column name.

---

### POST `/panel/db/tables/{table}/rows/{pk}`

Update row by primary key value. Body: partial column map.

---

### POST `/panel/db/tables/{table}/rows/{pk}/delete`

Delete row by primary key value.

---

## 22. Prometheus Metrics

### GET `/panel/metrics`

Prometheus text exposition format (`text/plain; version=0.0.4`). **No session required** — intended for Prometheus/Grafana scrape jobs.

When a secret `webBasePath` is configured, scrape URL becomes `{webBasePath}panel/metrics`.

**Example scrape config:**

```yaml
- job_name: sharx
  metrics_path: /panel/metrics
  static_configs:
    - targets: ['panel-host:2053']
```

**Note:** `GET /panel/api/server/metrics` returns the same metric set but requires authentication (session or Bearer token).

---

## 23. Balancers

Base path: `/panel/balancer`

Edge load balancers (HAProxy or nginx) in front of nodes. A balancer has an agent (`balancer/`, see `balancer/README.md`) that the panel configures and polls. A **pool** publishes one inbound on the balancer's address and spreads connections over the nodes that carry that inbound. Pools feed the bundle scheme: every pool with `subEnabled` produces a `pool` host (see [24. Bundles](#24-bundles-and-bundle-hosts)).

Balancers appear in the panel under **Nodes** and are not part of the bundle screens; only the hosts they generate are.

| Method | Path | Body | Description |
|---|---|---|---|
| GET | `/panel/balancer/list` | | Balancers with pools, members and the last agent status (`live`). |
| POST | `/panel/balancer/add` | `{name, address, apiAddress?, engine, remark?}` | Create. `engine`: `haproxy` or `nginx`. |
| POST | `/panel/balancer/update/{id}` | same | Update (pushes the configuration). |
| POST | `/panel/balancer/del/{id}` | | Delete (pools cascade). |
| POST | `/panel/balancer/enable/{id}` | `{enable}` | Turn on or off. |
| POST | `/panel/balancer/reorder` | `{ids:[...]}` | Manual order. |
| POST | `/panel/balancer/pool/save` | see below | Create or update a pool. |
| POST | `/panel/balancer/pool/del/{id}` | | Remove a pool. |
| POST | `/panel/balancer/apply/{id}` | | Push the configuration now. |
| POST | `/panel/balancer/refresh/{id}` | | Poll the agent now. |
| GET | `/panel/balancer/metrics/{id}?since=` | | Traffic history from the agent: cumulative counters sampled every 2 s (last hour). |
| POST | `/panel/balancer/ssh-install/{id}` | `{host, port, username, authMethod, password/privateKey, hostKeyFingerprint}` | Install the agent over SSH. Confirm the fingerprint first with `POST /panel/node/ssh-hostkey`; poll `GET /panel/node/ssh-provision-status/{taskId}`. |

**Pool body (`pool/save`):**

| Field | Type | Description |
|---|---|---|
| `id` | integer | Omit to create. |
| `balancerId` | integer | Owning balancer. |
| `inboundId` | integer | Inbound the pool publishes. |
| `listenPort` | integer | Public port; `0` = the inbound's port. |
| `algorithm` | string | Balancing algorithm: `roundrobin`, `leastconn` or `source`. |
| `healthCheck` | boolean | Health-check the members. |
| `proxyProtocol` | boolean | Send PROXY protocol to the members. |
| `subEnabled` | boolean | Produce a subscription host for the pool. |
| `subMode` | string | `replace`, `prepend` (default) or `append`. Applies to the legacy scheme; in the bundle scheme the pool host is placed by the bundles. |
| `autoMembers` | boolean | Track nodes that carry the inbound. |
| `enable` | boolean | |
| `members` | array | `{nodeId, weight, backup, enable, addressOverride?, portOverride?}` |

**Bundle scheme.** With `subEnabled` the pool gets one host of kind `pool` (address = balancer address, port = `listenPort` or the inbound port). It is managed automatically: it follows the pool and is added to bundles that follow placements; editing it in the panel marks it `customized`, and `POST /panel/bundle/hosts/reset/{id}` makes it follow the pool again.

---

## 24. Bundles and bundle hosts

Base path: `/panel/bundle`

### Concepts

* **Host** — one entry of a client's subscription bound to **exactly one inbound**, with an address, a port and optional TLS overrides. Kinds:

  | `kind` | What it is | Managed by |
  |---|---|---|
  | `placement` | The inbound on one node (`nodeId`). | Sync from the inbound's node placements. |
  | `pool` | The inbound behind a balancer pool (`poolId`). | Sync from the balancer pool. |
  | `local` | An inbound served by the panel itself; the address is resolved per request. | Sync. |
  | `address` | Free address: a domain, CDN or alternative IP for an inbound. | You (`hosts/add`). |
  | `legacy` | A pre-bundle host (many inbounds, apply mode). Kept for the old scheme; not shown by `/panel/bundle/hosts`. | — |

  `source` records provenance (`manual`, `placement`, `pool`, `legacy`); `customized: true` means an operator edited a managed host and the sync no longer overwrites it.
* **Bundle** — an ordered set of hosts. A client in a bundle receives those hosts in the subscription and gets **access to the inbounds** of those hosts. Per bundle host, `hidden: true` removes it from the subscription while access stays. `enable` on the bundle or host affects delivery only; access counts every host of an enabled bundle. `followPlacements: true` appends new managed hosts (a new node placement, a new pool) automatically.
* **Access** is materialized into `client_inbound_mappings` (still the read model for Xray, Telemt, WireGuard and traffic). Any change to bundles, members or hosts recomputes it for the affected clients and pushes the diff to nodes in the background; the `changedClients` count in responses is the number of clients whose access changed.
* **Auto bundles** (`auto: true`) are the compatibility layer: `inboundIds` on `POST /panel/client/add|update` still works and sets the client's personal auto bundle. Named bundles the client belongs to are unaffected. `inboundIds: null` leaves access as is.
* **Conversion.** On upgrade an existing installation is converted automatically: backup tables (`*_pre_bundles`), shadow hosts and bundles, a per-client comparison of the rendered subscription (random Reality parameters `spx`, `sni`, `sid` are masked), and only then the scheme switches on. If verification fails, the shadow data is removed and the legacy scheme stays. There is **no switch back** in the product. See `docs/architecture/bundles.md`.

While the bundle scheme is active, the subscription is built from the client's enabled bundles in order (each bundle's hosts in order, hidden and disabled hosts and disabled inbounds skipped, de-duplicated by host id).

### Bundles

| Method | Path | Body | Description |
|---|---|---|---|
| GET | `/panel/bundle/list` | | Bundles with hosts (`hosts[].host`) and `clientCount`. |
| GET | `/panel/bundle/get/{id}` | | One bundle. |
| POST | `/panel/bundle/add` | `{name, description, enable, followPlacements, hostRefs:[{hostId, hidden}]}` | Create. `hostRefs` order is the host order. Returns the bundle. |
| POST | `/panel/bundle/update/{id}` | same (`hostRefs` omitted = keep the hosts) | Update; members' access is recomputed and pushed. Returns `{changedClients}`. |
| POST | `/panel/bundle/del/{id}` | | Delete; members lose what only this bundle granted. Returns `{changedClients}`. |
| POST | `/panel/bundle/members/add` | `{bundleId, clientIds}` | Add clients to a bundle. Returns `{changedClients}`. |
| POST | `/panel/bundle/members/remove` | `{bundleId, clientIds}` | Remove clients. Returns `{changedClients}`. |
| GET | `/panel/bundle/members/{id}` | | Clients in a bundle: `[{id, name, subId, enable}]`. |
| POST | `/panel/bundle/client/{clientId}/set` | `{bundleIds}` | Replace the client's **named** bundles (auto bundle ids in the list are ignored, the personal auto bundle from `inboundIds` is kept). Returns `{inboundIds}`, the resulting access order. Same effect as `bundleIds` on `client/update`. |
| GET | `/panel/bundle/client/{clientId}` | | All of a client's bundle ids in order, **including** its personal auto bundle. For the named bundles only use `bundleIds` of `GET /panel/client/get/{id}`. |

**Bundle object:**

```json
{
  "id": 3, "userId": 1, "name": "Europe", "description": "", "enable": true,
  "auto": false, "autoKey": "", "followPlacements": true, "sortOrder": 0,
  "createdAt": 0, "updatedAt": 0, "clientCount": 12,
  "hosts": [ { "id": 7, "bundleId": 3, "hostId": 21, "sortOrder": 0, "hidden": false, "host": { "id": 21, "kind": "placement", "name": "DE-1", "address": "de1.example.com", "port": 443, "inboundId": 5, "nodeId": 2 } } ]
}
```

**Example:**

```bash
curl -X POST "http://localhost:2053/panel/bundle/add" -H "Content-Type: application/json" -b cookies.txt \
  -d '{"name":"Europe","enable":true,"followPlacements":false,"hostRefs":[{"hostId":21,"hidden":false},{"hostId":22,"hidden":true}]}'
```

### Bundle-scheme hosts

| Method | Path | Body | Description |
|---|---|---|---|
| GET | `/panel/bundle/hosts` | | Every host except `legacy`: the host plus `inboundRemark`, `nodeName`, `poolName`, `bundleIds`, `bundleNames`. |
| POST | `/panel/bundle/hosts/add` | `{inboundId, name, address, port, remark, enable, remarkSuffix, serverDescription, subscriptionSni, subscriptionHttpHost, subscriptionPath, subscriptionAlpn, subscriptionFingerprint, subscriptionAllowInsecure, subscriptionSecurity}` | Add an `address` host bound to one inbound. `name` and `address` are required; `port: 0` uses the inbound port. It is appended to the bundles that follow placements and already cover the inbound. |
| POST | `/panel/bundle/hosts/update/{id}` | same without `inboundId` | Edit. A managed host (`placement`, `pool`, `local`) becomes `customized`. |
| POST | `/panel/bundle/hosts/reset/{id}` | | Make a managed host follow its node or pool again (clears `customized`). |
| POST | `/panel/bundle/hosts/del/{id}` | | Delete an `address` host. Bundles that held it lose it; access derived only from it is recomputed. Managed hosts cannot be deleted (the call fails with "managed hosts follow their placement"): disable them with `hosts/update` (`enable: false`); they disappear with their node placement or pool. |

`remarkSuffix` and `serverDescription` apply to the link of every host kind except `local` (the suffix is appended to the server name; the description goes into `#name?serverDescription=<base64>` for INCY and Happ, up to 30 characters; VMess links have no such fragment).

Subscription overrides (`subscription*`) apply to the link built from this host: empty = inherit from the inbound's stream settings; `subscriptionSecurity`: `""` | `tls` | `none`; `subscriptionAllowInsecure`: `null` = inherit.

### Conversion state

| Method | Path | Description |
|---|---|---|
| GET | `/panel/bundle/state` | `{enabled, report}`: whether the bundle scheme is active and the last conversion report (`status` `converted` or `failed`, `clients`, `bundles`, `hosts`, `verified`, `mismatches[]`, `error`). |
| POST | `/panel/bundle/convert` | Run the verified conversion now (used to retry after a failed run). Returns the report; on failure `success: false` with the report in `obj`. |

### Related endpoints in other sections

* Clients: `bundleIds` on `add`/`update`/`get`/`list` are the named bundles; `inboundIds` on add/update sets the personal auto bundle (see [10. Clients](#10-clients)).
* Groups: `POST /panel/group/{id}/bulk/assignBundles`; `bulk/assignInbounds` is rejected while bundles are active (see [11. Client Groups](#11-client-groups)).
* Legacy hosts (`/panel/host/*`): see [13. Hosts](#13-hosts).

---

## 25. Access, identity and audit

Paths below include the panel route. Prepend the configured base path once. The server checks both permissions and the scope of the requested object. A permission to edit users does not grant authority over every account.

### GET `/panel/rbac/me`

Returns the current principal in `obj`. Inspect `userId`, `roleId`, `roleName`, `super`, `orgId`, `scoped`, `mfaRequired`, `mfaEnrolled` and `mfaGated`. A scoped account is limited to its organization's client groups and clients. Complete required MFA enrollment before calling protected routes.

### GET `/panel/rbac/permissions`

Permission groups for the role editor (`roles:read`).

### GET `/panel/rbac/assignable-roles`

Roles the caller can grant. Requires `users:create` or `users:update`. Use these IDs when provisioning operators.

### GET `/panel/rbac/users`

List panel accounts with `users:read`. These are separate from VPN clients.

### POST `/panel/rbac/users`

Create an account with `users:create`. Send JSON with `username`, `password`, `roleId` and optional `enabled`. For a scoped account, keep it disabled until the intended organization has been applied and verified.

### POST `/panel/rbac/users/{id}/update`

Requires `users:update`. Supply only the intended changes, for example `{"orgId":7}`. Use `clearOrg` only when deliberately lifting the restriction. Administrator roles cannot be scoped to an organization.

### GET `/panel/rbac/roles`

List roles with `roles:read`. Check whether a role is manageable before attempting an edit.

### POST `/panel/rbac/roles`

Create a role with `roles:create`. Fields include `name`, `description`, `permissions` and `requireMfa`. Start with the minimum permissions required for the task.

### GET `/panel/rbac/orgs`

List organizations with `orgs:read`. Group assignment is a separate operation requiring both `groups:update` and `orgs:update`. Moving a group changes which operators see its clients.

### GET `/panel/rbac/audit`

Requires `audit:read`. Filter by `action`, `targetType` and `result`. Use `limit` and pass the last event ID as `before` for older records. Check the result of an event before assuming a change was committed.

```http
GET /panel/rbac/audit?limit=25&before=500 HTTP/1.1
Host: panel.example.org
Authorization: Bearer <JWT>
```

### GET `/panel/auth/providers`

SSO provider configuration for the admin interface. Requires `auth:read`. Public login options use `/auth/providers` instead.

### GET `/panel/auth/rules`

Provider role mapping rules (`auth:read`). Provider-managed roles are resolved again at sign-in.

### GET `/panel/auth/methods`

Administrative sign-in method settings (`auth:read`). The public sign-in page uses `/auth/methods`.

### GET `/panel/auth/mail`

Mail configuration status (`auth:read`). Sending a test message via `POST /panel/auth/mail/test` requires `auth:manage` and delivers real mail.

### GET `/panel/auth/my-identities`

List the caller's linked external identities. Administrative identity management uses `/panel/auth/identities`.

## 26. Monitoring and revision history

The Diagnostics page requires `dashboard:read`. Individual HTTP calls below have their own permission checks. History responses can contain private information. Do not log full bodies.

### GET `/panel/api/server/dashboardMetrics`

Dashboard data (`dashboard:read`). Node, balancer and audit sections depend on additional permissions. Treat unavailable sections separately from zero values.

### GET `/panel/api/server/monitorHistory`

Requires `dashboard:read` and `nodes:read`. Query `hours` accepts `1`, `6`, `24` (default) or `168`. Optional `nodeId` must be a positive integer. Invalid parameters return HTTP 400. A missing node can return HTTP 404.

```http
GET /panel/api/server/monitorHistory?hours=6&nodeId=3 HTTP/1.1
Host: panel.example.org
Authorization: Bearer <JWT>
```

### GET `/panel/client/traffic-history/{id}`

Client traffic (`clients:read`). Use a positive client ID. The default window is 60 minutes. Accepted `minutes` values are 15, 60, 360, 1440, 10080, 43200 and 129600. To select an absolute interval, supply both `from` and `to` in Unix milliseconds, in increasing order and at most 366 days apart.

### GET `/panel/node/traffic-history/{id}`

Worker traffic (`nodes:read`). Same window parameters as client traffic. Use the node ID, not the inbound or placement ID.

### GET `/panel/api/server/core-releases`

Release information for core software (`dashboard:read`). A newer upstream version does not imply it is installed.

### GET `/panel/api/server/certificates`

TLS certificate status (`settings:read`). Check `service` and `state` before reading an optional `expires` value.

### GET `/panel/setting/history`

Panel setting revisions (`settings:read` and `audit:read`). Use a returned revision ID for detail. This is a history of selected settings, not a database backup.

### GET `/panel/setting/history/{id}`

Same permissions as the list. Review `before`, `after`, `current`, `fields` and `currentHash`. Sensitive changes can be recorded by name only. The restore target is the state **before** the selected edit.

### POST `/panel/setting/history/{id}/restore`

Also requires `settings:update` and `settings:security`. Send JSON with the fresh 64-character `currentHash` from the detail response and a non-empty `fields` array of up to 150 restorable names. Review later edits to those fields first. On HTTP 409, fetch the detail again and repeat the comparison before deciding whether to submit a new request.

### GET `/panel/xray/history`

List visible Xray template and profile revisions (`xray:read` and `audit:read`). Optional `before` is a non-negative revision cursor. A profile revision identifies its `profileId`.

### GET `/panel/xray/history/{id}`

Same permissions as the list. Compare `previous`, `replacement` and `current`. Configuration JSON may contain credentials. Retain the accompanying `currentHash` only for the reviewed operation.

### POST `/panel/xray/history/{id}/restore`

Also requires `xray:update`. Send JSON containing the fresh `currentHash`. This restores the previous configuration as a whole. It preserves current profile assignments, name and default flag. Check worker delivery separately. For the global template, schedule the required Xray restart. On HTTP 409 stop and review the current revision.

## 27. Mesh and relays

These routes require Multi-Node mode and an account outside organization scope. Viewing requires `mesh:read`. Changes and SSH probes require the administrative permission `mesh:operate`.

### GET `/panel/mesh/status`

Read controller status. Distinguish stale observations, directional link failures and etcd quorum. A working private route does not establish that a public host was changed.

### GET `/panel/mesh/probe-presets`

List available probe presets. Select a target representative of the exit service.

### POST `/panel/mesh/ssh-hostkey`

Fetch a registered worker's SSH host key. Send `{"nodeId":3,"port":22}` with the appropriate worker ID and SSH port. Verify `obj.fingerprint` and `obj.keyType` against an independent trusted source before enrollment.

### POST `/panel/mesh/settings`

Save mesh configuration. Omitted values can inherit stored settings. Check the returned effective configuration before enabling automation.

### POST `/panel/mesh/action/{action}`

The controller accepts `enroll`, `bootstrap`, `remove`, `etcd`, `flags`, `relay`, `probe` and `pin`. Each action has its own JSON payload. Unknown action names return HTTP 404. Membership and relay operations affect live infrastructure. After an interrupted operation inspect status and the controller log before retrying.

---

## Appendix: Data Models

### Inbound

```json
{
  "id": 1,
  "up": 0,
  "down": 0,
  "total": 0,
  "allTime": 0,
  "remark": "string",
  "enable": true,
  "expiryTime": 0,
  "trafficReset": "never",
  "lastTrafficResetTime": 0,
  "listen": "",
  "port": 443,
  "protocol": "vless",
  "settings": "JSON string",
  "streamSettings": "JSON string",
  "tag": "inbound-443",
  "sniffing": "JSON string",
  "nodeIds": [1, 2],
  "clientStats": []
}
```

### ClientEntity

```json
{
  "id": 1,
  "userId": 1,
  "name": "string",
  "uuid": "UUID string",
  "security": "auto",
  "password": "",
  "flow": "xtls-rprx-vision",
  "totalGB": 0,
  "expiryTime": 0,
  "enable": true,
  "status": "active",
  "tgId": 0,
  "subId": "string",
  "comment": "",
  "reset": 0,
  "trafficResetCadence": "",
  "trafficResetDay": 0,
  "createdAt": 0,
  "updatedAt": 0,
  "inboundIds": [],
  "up": 0,
  "down": 0,
  "allTime": 0,
  "lastOnline": 0,
  "upSpeed": 0,
  "downSpeed": 0,
  "hwidEnabled": false,
  "maxHwid": 1,
  "ipLimitEnabled": false,
  "maxIPs": 1,
  "groupId": null,
  "announce": ""
}
```

`upSpeed`/`downSpeed` (bits per second) are live, not persisted: computed from a sliding window of recent traffic ticks and merged into the response at read time, so they are 0/absent once a client has been idle for a few seconds. See `trafficResetCadence`/`trafficResetDay` in section 10 (`POST /panel/client/add`) for the automatic reset schedule; `reset` is a legacy unused field.

### Node

```json
{
  "id": 1,
  "name": "string",
  "address": "http://host:port",
  "apiKey": "string",
  "status": "online",
  "lastCheck": 0,
  "responseTime": 0,
  "useTls": false,
  "certPath": "",
  "keyPath": "",
  "insecureTls": false,
  "trafficLimitGB": 0,
  "trafficResetDay": 0,
  "createdAt": 0,
  "updatedAt": 0
}
```

### Host

```json
{
  "id": 1,
  "userId": 1,
  "name": "string",
  "address": "string",
  "port": 0,
  "protocol": "",
  "remark": "",
  "enable": true,
  "kind": "address",
  "inboundId": 5,
  "nodeId": null,
  "poolId": null,
  "source": "manual",
  "customized": true,
  "remarkSuffix": "",
  "serverDescription": "",
  "subscriptionSni": "",
  "subscriptionHttpHost": "",
  "subscriptionPath": "",
  "subscriptionAlpn": "",
  "subscriptionFingerprint": "",
  "subscriptionAllowInsecure": null,
  "subscriptionSecurity": "",
  "sortOrder": 0,
  "createdAt": 0,
  "updatedAt": 0,
  "inboundIds": []
}
```

`kind`: `legacy` | `address` | `placement` | `pool` | `local`; `source`: `manual` | `placement` | `pool` | `legacy`. `inboundIds` is filled for legacy hosts only; other kinds use `inboundId`.

### Bundle

```json
{
  "id": 3, "userId": 1, "name": "string", "description": "", "enable": true,
  "auto": false, "autoKey": "", "followPlacements": false, "sortOrder": 0,
  "createdAt": 0, "updatedAt": 0, "clientCount": 0,
  "hosts": [ { "id": 1, "bundleId": 3, "hostId": 21, "sortOrder": 0, "hidden": false, "host": { } } ]
}
```

### Balancer

```json
{
  "id": 1, "name": "string", "address": "lb.example.com", "apiAddress": "http://1.2.3.4:8080",
  "remark": "", "engine": "haproxy", "enable": true,
  "status": "online", "lastCheck": 0, "responseTime": 0, "agentVersion": "", "engineVersion": "",
  "configHash": "", "appliedHash": "", "lastAppliedAt": 0, "lastError": "",
  "sortOrder": 0, "createdAt": 0, "updatedAt": 0,
  "pools": [ {
    "id": 1, "balancerId": 1, "inboundId": 5, "listenPort": 443, "algorithm": "roundrobin",
    "proxyProtocol": false, "healthCheck": true, "subEnabled": true, "subMode": "prepend",
    "autoMembers": true, "enable": true, "transport": "tcp",
    "members": [ { "id": 1, "poolId": 1, "nodeId": 2, "weight": 1, "backup": false, "enable": true, "addressOverride": "", "portOverride": 0 } ]
  } ]
}
```

### ClientHWID

```json
{
  "id": 1,
  "clientId": 1,
  "hwid": "string",
  "deviceOs": "string",
  "deviceModel": "string",
  "osVersion": "string",
  "firstSeenAt": 0,
  "lastSeenAt": 0,
  "firstSeenIp": "string",
  "isActive": true,
  "ipAddress": "string",
  "userAgent": "string",
  "blockedAt": null,
  "blockReason": ""
}
```

### XrayCoreConfigProfile

```json
{
  "id": 1,
  "userId": 1,
  "name": "string",
  "description": "string",
  "configJson": "string",
  "isDefault": true,
  "nodeIds": [1, 2],
  "createdAt": 0,
  "updatedAt": 0
}
```

---

## Protocol Reference

### Supported Protocols

| Protocol | Description |
|----------|-------------|
| `vmess` | VMess protocol |
| `vless` | VLESS protocol |
| `trojan` | Trojan protocol |
| `shadowsocks` | Shadowsocks protocol |
| `http` | HTTP proxy |
| `mixed` | Mixed HTTP/SOCKS proxy |
| `wireguard` | WireGuard protocol |
| `telemt` | MTProto (Telemt); separate from Xray — see [Node Pull](#post-panelapinodepull-xray-config) |

### Telemt inbound `settings` shape (JSON)

Panel and API store Telemt options inside `settings` as:

```json
{
  "telemt": {
    "useMiddleProxy": true,
    "logLevel": "normal",
    "adTag": "00000000000000000000000000000000",
    "fastMode": true,
    "me2dcFallback": true,
    "me2dcFast": false,
    "middleProxyNatIp": "203.0.113.1",
    "tgConnect": 10,
    "modes": { "classic": false, "secure": false, "tls": true },
    "links": { "show": "*", "publicHost": "", "publicPort": 0 },
    "network": { "ipv4": true, "ipv6": true, "prefer": 4 },
    "timeouts": {
      "clientHandshake": 15,
      "clientKeepalive": 60,
      "clientAck": 300,
      "clientFirstByteIdleSecs": 5
    },
    "censorship": {
      "tlsDomain": "example.com",
      "mask": true,
      "tlsEmulation": true,
      "tlsFrontDir": "tlsfront",
      "maskHost": "example.com",
      "maskPort": 443,
      "unknownSniAction": "mask"
    },
    "access": {
      "ignoreTimeSkew": false,
      "userMaxUniqueIpsGlobalEach": 0,
      "userMaxTcpConnsGlobalEach": 0
    },
    "metricsPort": 9090,
    "apiEnabled": false,
    "apiListen": "127.0.0.1:9091",
    "proxyProtocol": false,
    "web": {
      "enabled": false,
      "vhostHost": "proxy.example.com",
      "frontPort": 443,
      "backendPort": 0,
      "externalTerminator": false,
      "decoyMode": "http_upstream",
      "decoyUpstream": "http://127.0.0.1:80",
      "decoyDirectory": "",
      "decoyIndex": "",
      "profileSecretMode": "dd"
    }
  }
}
```

Optional keys may be omitted; the panel only writes non-empty / explicitly set values into generated `config.toml` (Telemt defaults apply otherwise).

**`telemt.web`** carries Telegram-Desktop-over-HTTPS ("WEB" transport, since v1.7.28). SharX runs its own TLS front (`node/telemtweb.Manager`, ACME-managed cert) that terminates the public connection and reverse-proxies to Telemt's private listener — no external NGINX/HAProxy needed by default.

| Key | Type | Description |
|-----|------|--------------|
| `enabled` | boolean | Turn WEB transport on for this inbound |
| `vhostHost` | string | Public FQDN clients connect to (lowercase); its DNS A/AAAA record must already point at this node/panel before enabling |
| `frontPort` | integer | Port the built-in front listens on for **every** WEB inbound sharing this node/panel (they must all agree). Default `443`. Change it only when something else owns 443 (see `externalTerminator`) |
| `backendPort` | integer | Private loopback port of Telemt's own `[[server.listeners]]` that the front (or an external terminator) reverse-proxies to. `0`/omitted = `28100 + inbound id`. Must be unique per inbound, 1024-65535 |
| `externalTerminator` | boolean | `true`: the built-in front is **not** started and does not take `frontPort` — an operator-managed nginx (or an Xray Reality fallback → nginx chain) must terminate TLS on the public port and reverse-proxy to `127.0.0.1:backendPort` itself. Use when `frontPort`/443 is already owned by Xray or nginx |
| `decoyMode` | string | `"http_upstream"` (reverse-proxy to a real site) or `"static_directory"` — fallback for unauthenticated/invalid WEB traffic |
| `decoyUpstream` | string | `http://` origin on loopback/private IP (when `decoyMode="http_upstream"`) |
| `decoyDirectory` / `decoyIndex` | string | Static site root / index file (when `decoyMode="static_directory"`) |
| `profileSecretMode` | string | `"plain"` or `"dd"` (Telegram Desktop secret representation) for generated client profiles |

Note: Telemt itself requires `[[web.vhosts]].public_addr` to be a literal address on port **443** — the panel always renders it that way regardless of `frontPort`, so a non-default `frontPort` (e.g. behind `externalTerminator`) does not break Telemt's own validation.

**`telemt.params`** (object, optional) sets any other documented `config.toml` key: `{ "general.me_pool_drain_ttl_secs": 90, "censorship.mask_shape_hardening": true, "web.vhosts.base_path": "telegram/web" }` — keys are `section.key` from the catalog (`GET /panel/api/inbounds/telemtParams`), values are validated against the catalog type. Keys the typed form already emits win over `params`; SharX-managed keys are rejected. `web.*` keys apply only when WEB is enabled; `web.vhosts.*` / `web.vhosts.profiles.*` apply to every vhost / profile. `web.vhosts.base_path` also changes the generated `tg://webproxy` link (`server=host%2Fpath`, `secret=base64url(0x70‖secret)`). **`telemt.upstreams`** (array, optional) becomes `[[upstreams]]` (`type` = `direct`|`socks4`|`socks5`|`shadowsocks` plus the documented per-upstream keys).

`links.publicHost` / `links.publicPort` are optional; per-node **published** address/port from inbound node bindings usually override them when building node TOML and subscription `tg://proxy` links. Client secrets are **not** in `settings`; they live on `client_inbound_mappings.telemt_secret`. Per-client Telemt AD tags (32 hex, optional) live on `client_inbound_mappings.telemt_ad_tag` and are exposed on the client API as `telemtAdTags` (`inboundId` string → tag). The inbound-level `adTag` is the global fallback when a mapping has no per-client tag. Optional `censorship.sni` is accepted as an alias for `censorship.tlsDomain` (Fake-TLS / SNI host in [Telemt `config.toml`](https://github.com/telemt/telemt/blob/main/config.toml)). Subscription `tg://proxy` links use lowercase **hex** in `secret` (`ee…` / `dd…` prefixes for TLS / secure modes), not base64.

### Flow Types (VLESS)

| Flow | Description |
|------|-------------|
| `xtls-rprx-vision` | XTLS Vision flow (recommended) |
| (empty) | No flow control |

### Security Types

| Security | Description |
|----------|-------------|
| `reality` | Reality security (recommended) |
| `tls` | Standard TLS |
| `none` | No encryption |

### Network Types

| Network | Description |
|---------|-------------|
| `tcp` | Raw TCP |
| `ws` | WebSocket |
| `grpc` | gRPC |
| `http` | HTTP/2 |
| `quic` | QUIC |
| `kcp` | mKCP |

---

*Documentation generated for SharX panel. For more information, see the project repository.*
