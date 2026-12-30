# 19. First subscription and troubleshooting

[← Xray profiles](./18-xray.md) | [Contents](./README.md)

## Test one connection end to end

Use one test node, one inbound and a test client. In standalone mode skip worker registration and use the panel host.

1. For remote servers enable Multi-Node mode under **Panel settings → General**. Add a worker under **Nodes**. Verify the SSH host fingerprint and wait for the [node](./05-nodes.md) to connect.
2. Create an inbound or import a community template. Review the settings, assign the worker and save. Check the core status.
3. In **Hosts**, find the host created for this placement. Check the public address and port. Add an address host for a separate domain or CDN. The management address may differ from the public endpoint.
4. Create a bundle named “Test”. Add just this host, enable delivery and save. Make sure the host is enabled and visible.
5. In **Clients**, add a client and select the bundle. You can also add existing clients from the saved bundle. Check expiry, quota and limits.
6. In **Panel settings → Subscription and JSON**, check that subscriptions are enabled and the URL is accessible from a phone. Copy the client’s personal URL and share it privately.
7. Import the subscription in the client app, refresh and check the name, address, port and connectivity. Inspect relationships on **Network Map**. Compare traffic counters before and after a test request.

## The subscription opens but the list is empty

| Check | What to do |
|---|---|
| Client status | Check expiry, quota, HWID, IP limits and the owner of the URL |
| Membership | Check the client's actual bundles and their hosts. Group membership alone grants no hosts |
| Publication | Check bundle and host switches, visibility, inbound state and protocol support |
| New location | Check automatic placement tracking or add the new host manually |
| Browser works but app fails | Check [response rules](./09-subscription-page.md), User-Agent, format and app support. Refresh the app |

**Revoking access** takes more than hiding an entry. Previously imported configurations may still work. Check every assigned bundle including integration-created auto bundles. Remove all paths to that inbound or disable the client to stop all access. Verify the result on the workers.

## An entry appears but cannot connect

- Compare the app endpoint with **Hosts**. Check placement and the core log on the worker.
- For a balancer, check for a healthy pool member for that inbound. For a relay, check the [published endpoint and exit health](./17-mesh.md).
- If only one device fails, compare app versions, formats and occupied HWID slots before resetting anything.

## Report a problem

Use **Report a bug on GitHub** in the header. Include panel and core versions, operating mode, page, steps, expected and actual behavior and time with timezone. Redact logs. Remove credentials, subscription URLs, QR codes, cookies, tokens, infrastructure addresses and client identifiers.
