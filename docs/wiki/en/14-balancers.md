# 14. Balancers

[← Bundles](./13-bundles.md) | [Contents](./README.md)

## What a balancer is

A **balancer** is a separate server with **HAProxy** or **nginx (stream)** in front of your nodes. The client connects to the balancer's address, and the balancer forwards the connection to one of the nodes running the same inbound.

```
client ──► balancer:PORT ──(TCP/UDP passthrough)──► node:inbound port ──► Xray
```

Traffic is **not decrypted**, so Reality, TLS, VLESS, VMess, Trojan, Shadowsocks, Telemt and other protocols work unchanged; only the address in the client link differs.

What it gives you: one stable address for several nodes, automatic exclusion of a failed node, load spreading, hiding node IPs from clients.

The section is in the menu **Nodes → Balancers** (`/panel/nodes/balancers/`) and, like **Nodes**, is available in Multi-Node mode.

## Components

| Component | Description |
|-----------|-------------|
| **Agent** | A process on your server: receives the configuration from the panel, validates it with the engine (`haproxy -c` / `nginx -t`), swaps it atomically and reloads without dropping current connections. If validation fails the previous config keeps running and the error is visible in the panel. After a restart it brings up the last applied configuration by itself. |
| **Pool** | One inbound "put behind the balancer": port, distribution, health checks, PROXY protocol, members. |
| **Pool members** | The pool's nodes: weight, "backup", enabled or not. By default they are taken from the nodes assigned to the inbound ("Follow the inbound's nodes automatically"). |

## Engines

| | HAProxy | nginx (stream) |
|---|---------|----------------|
| TCP | yes | yes |
| UDP (Hysteria2, WireGuard, AmneziaWG) | no | yes |
| Health checks | active (TCP connect every 3 s) | passive (two failures in a row, 10 s pause) |
| Distribution | "Round robin", "Least connections", "By client IP (sticky)" | same |

A UDP inbound can only be put behind a balancer with the **nginx** engine — the panel checks this.

**UDP pools are always sticky by client address.** UDP tunnels (WireGuard, AmneziaWG, Hysteria2/QUIC) keep per-client state, so every datagram of a client must reach the same node. For UDP pools the agent renders `listen <port> udp reuseport` and `hash $remote_addr consistent` whatever algorithm is selected (round robin and least connections would pick a node per session, and without `reuseport` one client flow was split over all nginx workers and several nodes). A reload or a weight change moves only a small share of clients.

## Adding and installing

1. **Nodes → Balancers → Add balancer**: **Name**, **Public address (what clients connect to)**, **Engine**, optionally **Agent API address** (default `http://<public address>:8080`) and **Note**.
2. Press **Install on the server** and choose a method:
   - **Automatically over SSH.** Enter **SSH host**, **Port**, **User** and **Password** or **Private key**. Press **Check the server and install**. The panel reads the server's **SSH host key fingerprint** and asks you to confirm it ("Confirm the server's SSH host key"): compare it with the output of `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` on the server and press **Fingerprint matches, connect**. Without confirmation the connection is not opened. The panel then installs Docker (if missing), writes `docker-compose.yml` to `/opt/sharxbalancer`, starts the agent and pushes the configuration. Credentials are used once and are not stored.
   - **Manually (docker-compose).** The install window has a ready `docker-compose.yml` with your `SECRET_KEY`. Save it on the server and run `docker compose up -d`.
3. In the server firewall open the **agent port** (default **8080**) for the panel and the **pool ports** for clients. The agent runs in `network_mode: host`.

The panel-to-agent channel is protected by JWT with a shared secret but has **no TLS**: restrict the agent port to the panel's address.

## Pools

**Balancers** → on the card, **Put an inbound behind this balancer**:

| Field | Description |
|-------|-------------|
| **Inbound** | Which inbound is balanced (UDP: nginx only) |
| **Balancer port** | Port for clients; empty means "same as the inbound" |
| **Distribution** | Round robin / Least connections / By client IP |
| **What the client gets in the subscription** | Whether to show the balancer (see below) |
| **Nodes in the pool**, **Weight**, "backup" | Members; with "Follow the inbound's nodes automatically" the node set is maintained automatically |
| **Member weight** | How the weight of each node is decided: Manual, Auto: by node load, Auto: by ping (see below) |
| **Skip nodes that stop responding** | Health checks |
| **PROXY protocol** | Real client IP on the nodes (see "Limitations") |
| **Pool enabled** | Enables the pool |

The panel pushes the configuration to the agent and reconciles it every 15 seconds: node changes of the inbound, port changes, a disabled node are picked up automatically. Card buttons: **Refresh status**, **Push configuration**.

## Member weight: Manual, Auto: by node load, Auto: by ping

By default HAProxy/nginx just spread connections round-robin (or by the chosen algorithm) with every member weighted equally. **Member weight** on the pool form changes how the per-node weight is decided:

| Mode | Weight comes from | Node without data |
|------|--------------------|--------------------|
| **Manual** | The number you type into the **Weight** column for each node | — (you always set it) |
| **Auto: by node load** | The node's admin-set **Uplink bandwidth (Mbps)** (Nodes → edit) vs. its real reported throughput | Falls back to a low weight (1) instead of being excluded |
| **Auto: by ping** | TCP-connect latency the balancer agent itself measures to that node | An unreachable node, or one the agent hasn't reported yet, falls back to a low weight (1) |

**Auto: by node load** needs one extra setting per node: open **Nodes → edit node → Uplink bandwidth (Mbps)** and enter the node's real uplink capacity (0 = unknown). The node service samples its main network interface every 3 seconds and reports the current throughput to the panel; the panel turns `throughput / bandwidth` into a load percentage and weights nodes with more headroom higher. A node left at 0 Mbps is not excluded — it simply always gets the low fallback weight, so it still receives some traffic under this mode.

**Auto: by ping** needs nothing extra on the node side: the balancer agent already TCP-dials every pool member as part of its own health check, and now times that connection. Closer/faster nodes (lower latency to the balancer) get a higher weight automatically. This is the mode to reach for when "load" doesn't matter as much as physical/network distance from the balancer — e.g. clients are expected to connect through this particular balancer's region and you want it preferring the nearest node.

Both auto modes recompute on a shared timer, **Settings → General → Balancer auto-weight → Recompute interval (sec)** (default 30 s, minimum 5 s — one setting, applies to every pool set to an auto mode). Each recompute writes the new weight into the pool's member rows and re-pushes the configuration to the agent, so a `docker exec ... cat haproxy.cfg` on the balancer shows the current computed weights (`server sN <host>:<port> weight <N> ...`).

Switching a pool to **Manual** stops the recompute for that pool; the last computed (or your own) weights stay until you change them.

> Auto weighting only chooses *how much* traffic a healthy node gets — it does not replace health checks. A node that fails its health check is still dropped from rotation regardless of weight mode.

## Logs and diagnostics

**Balancers → balancer → Logs** (and **Nodes → node → Logs**) open the journal of that one entity, filterable by level, component and text. For a balancer the panel merges its own events (config pushes, agent reachability) with the agent's journal:

| Component | What you see |
|-----------|--------------|
| `config` | Config pushed / applied / rejected, spec hash, pools and members with weights, reload requests, drift re-applies |
| `engine` | HAProxy / nginx start, exit and restart, the engine's own notices and errors |
| `health` | Backend up/down with `members_up=x/y`, failover (`action=failover` or `action=none`), nginx upstream failures |
| `connection` | One line per closed connection or UDP session (client, backend, duration, bytes, termination result) with a connection id; recorded at **DEBUG** only, enable it in the Logs window while investigating |
| `system` | Interface drops/errors and conntrack table above 80 % |

Failed sessions (backend connect failure, abort, timeout) are always logged at WARN, and the counters are updated at any level. The card shows the counters: connections, errors, timeouts, backend failures, failovers, reloads, conntrack usage and NIC drops (`diag` in `GET /api/v1/status` of the agent). Agent endpoints: `GET /api/v1/logs`, `POST /api/v1/log-level`.

For nodes, the output of AmneziaWG and Telemt processes is now captured into the journal (component `amneziawg` / `telemt`) next to `xray`, `health`, `config` and the panel's own actions on the node.

Auto weights (`ping`/`load`) change a stored weight only when it moves by at least a quarter (and 2), so RTT jitter does not reload the engine every 30 seconds.

## Traffic graph

The **Traffic** button on the balancer card opens a live graph: speed "To clients" and "From clients", connections, breakdown by pool. The agent samples the data every 2 seconds, the last hour of history is kept in the agent, the panel database is not loaded. nginx has no per-port counters, so an estimate is shown (half of the server's network traffic).

## How a balancer appears in the subscription (2.0 model)

If a pool has subscription output enabled, the panel creates a "Balancer" (`pool`) host; it appears in **Hosts** by itself. A client gets it only if the host is **included in a bundle** ([Bundles](./13-bundles.md)). The order of entries in the subscription is the order of hosts in the bundle:

| You want | Put in the bundle |
|----------|-------------------|
| Balancer first, then direct nodes as a fallback | the balancer host, then node hosts |
| Direct nodes, balancer last | node hosts, then the balancer host |
| Balancer only | only the balancer host (node addresses are hidden; if the balancer is down there is no route) |
| Balancer works but is not in the subscription | a pool without subscription output ("Do not show the balancer") or the host is not in any bundle |

Several balancers per inbound are supported.

> **Before 2.0** the output mode ("balancer, then direct", "direct, then balancer", "balancer only") was chosen on the pool and defined the order by itself. In 2.0 the bundle sets the order; on upgrade the old pool modes are recalculated into the order of hosts in bundles, and the conversion verifies that subscriptions did not change. The pool form still has the mode choice; rely on the bundle for the order in the subscription.

### Failover mode for the JSON subscription (Xray)

The pool mode **Failover JSON (balancer + direct nodes)** gives a client with a JSON subscription (Xray, Happ and other Xray-JSON clients) one profile that switches from the balancer to direct nodes by itself:

- the balancer stays the primary outbound (`proxy`);
- the pool's visible nodes are added as reserve outbounds `reserve-1-end`, `reserve-2-end`, …;
- a chain of loopback outbounds `chain-2…` and `routing.balancers` (`se-auto` → `se-chain-2` → …) moves traffic to the next reserve when the previous one is unavailable;
- `burstObservatory` probes `proxy` and every reserve (default: `HEAD https://www.gstatic.com/generate_204`, interval 60s, timeout 10s).

**Share links.** Each failover pool contributes one balancer link. Bundles omit separate placement links for its reserve nodes and preserve the order of other hosts.

**External proxies.** With `externalProxy` configured, the JSON subscription lists the external proxies in their configured order, followed by separate profiles for the selected failover pools. Each proxy’s TLS settings apply only to its own profile. Regular links continue to use the external proxies.

**What goes into the JSON.** Only pools whose hosts are part of the client's plan: in the bundle scheme the bundle's balancer host (a bundle with only a custom host and no pool host never gets a failover profile — the assigned host is kept); without bundles, the inbound's pools as in the regular subscription assembly. The pool's row in the plan expands **in place**: other plan entries (a custom host, `prepend`/`append`/`replace` pools, node hosts in the bundle) keep their own profiles and order.

**Which nodes become reserves.** Only nodes visible to the client in the active subscription mode:

- bundle scheme — pool members whose node host (`placement`) is part of the client's bundle; the address and port come from that host;
- legacy assembly — pool members whose node binding has "include in subscription" set (`include_in_subscription = true`); the published address/port from the binding, otherwise the node address and the inbound port.

**Hiding a reserve.** Without bundles, clear `include_in_subscription` on the node binding. With bundles, hide or remove the placement host from every enabled bundle that delivers it to the client. A customized host can stay enabled when you clear the binding flag. Check the client’s effective host list after editing. If no eligible members remain, the JSON profile contains just the balancer, without a reserve chain or observatory.

**Reserve tags.** Reserves are tagged `reserve-N-end`, not `reserve-N`: Xray selects outbounds by tag prefix, so the selector `reserve-1` also matched `reserve-10` (with ten reserves traffic was split between the first and the tenth). The `-end` terminator keeps every selector unambiguous for any member count.

**Protocols.** The mode is available only for protocols the JSON subscription builder can emit an outbound for: VMess, VLESS, Trojan, Shadowsocks, Masque, Mixed, Hysteria, Hysteria2. For WireGuard, AmneziaWG, Telemt, Tun, HTTP and Tunnel the panel does not offer the option and the balancer service rejects saving a pool with this mode.

**PROXY protocol.** A direct client cannot send the header required by an inbound with `acceptProxyProtocol` enabled. Choose balancer-only mode for that listener. If the requirement changes after a failover pool was saved, refreshed subscriptions omit its reserve chain.

**Changing the health check.** Open **Balancers → JSON Failover probe**. These settings apply to all failover pools. Viewing them requires `settings:read` and saving them also requires `settings:update`. Clients run the check after refreshing their subscription. The URL is visible to subscribers, so keep secrets out of it.

By default the client sends HEAD to `https://www.gstatic.com/generate_204` every `60s` with a `10s` timeout. You can use your own HTTP(S) endpoint that responds with 204. Omit credentials and URL fragments. Use positive durations with units such as `1m30s` and `8s`. Clear a field to restore its default.

For automation, use `GET panel/setting/failover-probe` and `POST panel/setting/failover-probe` relative to the panel base path. The JSON fields are `destination`, `interval` and `timeout`. Send just the changed fields, for example `{"timeout":"8s"}`. An empty string resets one field. An invalid value rejects the entire change. Check `success` and inspect `burstObservatory.pingConfig` in a profile with reserves after refreshing the subscription.

### IPv4 / IPv6: agent address, pool backend and checks

**Panel → agent address.** The balancer form accepts an optional **IPv6 agent API address** (`http://[2a12:...]:8080`) and the **Panel → agent address** switch chooses the family the panel uses to call the agent API (config apply, status, metrics, logs): **Auto (main address)**, **IPv4** (the primary address) or **IPv6** (the IPv6 API address is required). The public address clients connect to does not change.

**IPv4/IPv6 check.** Running a check requires `balancers:read` and `balancers:diagnose`. The **Check IPv4/IPv6** button in the balancer form probes the agent API over both families (A/AAAA records of the host or the given IP literals, TCP connect to the API port, latency); the result is stored on the balancer. The agent reports its server interface addresses (IPv4 and IPv6) in `GET /api/v1/status` (key `interfaces`); the panel shows them as **Server IPv4** / **Server IPv6**.

**Pool backend: IPv4 or IPv6.** The **Balancer → node address** switch in the pool form selects the address family the balancer uses to reach the pool members:

- **Auto (node address)** — the existing behaviour: the node address (or Mesh / per-member override);
- **IPv4** — the panel uses the IPv4 literal or an A record for the host. If neither is available, it keeps the original host.
- **IPv6** — the panel first tries the node’s primary host (an IPv6 literal or an AAAA record), then the host from its IPv6 API URL. If neither provides IPv6, the original host stays in use.

A per-member address override takes priority and resolves on its own, without falling back to the node’s IPv6 API URL. Otherwise, when the node and balancer share a Mesh address, the balancer uses the overlay directly. Selecting IPv6 leaves an IPv4 Mesh route in place.

**Client listener.** New and existing pools listen on IPv4 by default. To accept clients over both families, update the balancer agent to 2.18.0 or later and refresh its status. In the pool form choose **Client listener → IPv4 + IPv6**. The engine adds a separate IPv6 socket on the same port for TCP with HAProxy or TCP and UDP with nginx. Check that the host has a routable IPv6 address, the IPv6 firewall allows the port and the balancer hostname’s A and AAAA records point to the right server. The panel leaves DNS unchanged.

The agent API, backend and client listener families are independent. In the pool API, `frontendIpVersion` accepts `ipv4` or `dual`. When editing a pool, omitting `frontendIpVersion` or `backendIpVersion` preserves its current value. The agent checks TCP locally over both families. Verify public reachability and UDP delivery from a client device. Switch pools back to IPv4 before downgrading the agent.

## Limitations

- **Client IP.** Without PROXY protocol the nodes see the balancer's address: IP limits, sessions and geography on the nodes show it. PROXY protocol is enabled on the pool, but the inbound must accept it (`acceptProxyProtocol`); direct connections to that port then stop working. Use it with the "balancer only" setup.
- **Health.** The L4 check only sees "the port accepts connections". A node with a hung Xray and an open port stays in rotation.
- **Single point of failure.** One balancer is one entry point. Keep direct node hosts after the balancer host in the bundle, or use two balancers.
- **No TLS termination.** WebSocket/gRPC behind a CDN that needs TLS on the balancer is not supported: use an [address host](./06-hosts.md) and the CDN.
- The panel-to-agent channel has no TLS (see above).

## What's Next

- [Hosts](./06-hosts.md), [Bundles](./13-bundles.md)
- [Nodes](./05-nodes.md)

---

[← Back to contents](./README.md)
