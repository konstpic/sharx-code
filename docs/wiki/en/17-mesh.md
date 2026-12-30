# 17. Mesh and relays

[← Users and roles](./16-access.md) | [Contents](./README.md) | [Xray profiles →](./18-xray.md)

## Choose a view

| Question | View |
|---|---|
| Which hosts and bundles lead to a client? | [Network Map](./05-nodes.md) |
| Where are the servers? | Nodes → Geography. Check coordinate source, age and the list of missing locations. Hiding a marker leaves the node running |
| Is the path between two nodes healthy? | Nodes → Mesh and relays → Topology |
| Which workers serve a pool? | [Balancers](./14-balancers.md) |

Mesh connects selected participants over a private WireGuard network. The controller runs in the panel, which stays outside the mesh. Use Multi-Node mode with an account outside an organization. Viewing requires `mesh:read`. Operations require the administrative permission `mesh:operate`.

## Entry A, exit B and intermediate node C

**Transit** changes the private route. When the direct link A → B fails, traffic may travel through C. The subscription address stays the same.

**Relay** changes the published endpoint. The app connects to a port on A, which forwards traffic to a service on B over the private network. Check both the path to B and the address received by the client.

## Bring the network online

1. Register [workers](./05-nodes.md) first. Check that the panel can reach them. Agent installation requires Linux with systemd and root or passwordless sudo.
2. Under **Nodes → Mesh and relays**, add a participant and select a role. Entry nodes accept relay connections and probe exits over HTTPS. Exits provide services. Either role can handle transit.
3. Retrieve the SSH host key. Compare the fingerprint with the provider console through a trusted channel. Stop on mismatch. Installation adds a panel SSH key and an agent that manages WireGuard.
4. Verify the external WireGuard endpoint and the private overlay address. Assigning a mesh role does not create an Xray inbound.
5. Use 3, 5 or 7 connected nodes for the first etcd cluster. Check the leader and quorum. Voting membership is independent of the entry or exit role.
6. Verify fresh measurements in both directions and successful HTTPS checks for the intended service. Test one route manually before enabling automation.

## Read the topology

- Green means both directions work. Yellow indicates asymmetric connectivity. Compare RTT and loss separately in each direction.
- Red means both directions failed. Gray means observations are missing or stale. Check the last report and the agent.
- Blue indicates reported transit. Motion represents reachability. Use traffic charts to measure volume.
- A learner catches up before becoming a voting member. Quorum requires a majority, for example two of three votes. A planned removal must leave at least three healthy voting members.

Cached routes may continue working during loss of quorum. Restore connectivity to the existing members before changing membership. Do not bootstrap again to recover quorum.

## Relay modes

| Mode | Effect |
|---|---|
| Direct | Restores the original endpoint when safe |
| Relay | Publishes selected exit services through an entry |
| Automatic | Follows global relay automation and repeated direct and private path checks |

Check the event log, inspect **Hosts** and refresh a test subscription. A manual host edit can prevent automatic restoration. Resolve the reported conflict before switching again.

Pool automation affects the selected pool and respects manual exclusions. An IP change requires a working agent and three fresh reports. The panel updates its worker records. DNS and operating system interfaces are managed separately.
