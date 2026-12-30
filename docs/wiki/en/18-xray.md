# 18. Xray template, profiles and geofiles

[← Mesh and relays](./17-mesh.md) | [Contents](./README.md) | [Subscription checks →](./19-checks.md)

## Choose the right editor

| Task | Where to go |
|---|---|
| Change shared routing, DNS or outbounds | Xray configuration → Template |
| Give selected workers different settings | Xray configuration → Core configuration profiles |
| Inspect assembled configuration | Template → Final JSON |
| Update geoip and geosite data | Xray configuration → Geofiles |
| Change the address clients see | [Hosts](./06-hosts.md), then verify the [bundle](./13-bundles.md) |

The inbound editor offers inbound templates. **Templates** in the Xray editor opens the core configuration gallery.

## Review a community template

1. Record your current version before opening **Templates**. Import loads a configuration into the editor.
2. Check external DNS servers, outbound destinations and rule order. Verify that every referenced tag exists. Compare with your [routing requirements](./10-routing.md).
3. Review the affected services before saving and applying. Check the core state, logs and a test request. Final JSON may contain keys and client data. Keep it out of public issues.
4. To share a template, prepare a sanitized copy and review the saved version. **Share** publishes saved data. Remove private addresses, tokens and keys.

## Test a profile on one node

Profiles require Multi-Node mode. Use `xray:read` for viewing and `xray:update` for editing. Assignment also requires `nodes:update`.

1. Record the test node’s previous profile or note that it used the default.
2. Create and name a separate profile. Check the JSON before saving. Leave the existing default in place.
3. Choose **Assign nodes** and review the entire selection. A node belongs to at most one profile. Assigning it to a new profile removes the previous mapping.
4. Check worker connectivity and Xray status. If the worker was offline, verify delivery separately after it reconnects.
5. Add other nodes while retaining the current selection. To reverse a move, restore the original assignment.

Setting a default selects the fallback for nodes without an explicit assignment. Resetting a profile loads default settings. To undo a specific JSON edit, use **Diagnostics → Xray history**. [Restoring a revision](./03-web-interface.md#diagnostics) preserves current assignments and the profile name.

## Geofile updates

Routing rules use `geoip.dat` and `geosite.dat`. Node locations appear under **Nodes → Geography**.

1. Open **Geofiles** and note the active version. Viewing requires `xray:read`. File operations require `xray:operate`.
2. Wait for the upload to storage to finish. Select and apply the stored version. Check the active file and its automatic update setting.
3. Check the Xray log and test both a matching destination and one that should use the normal route.
4. If behavior changed just after updating a file, check whether rollback is available for that type. JSON history restores rules. Geofile contents have their own rollback.
