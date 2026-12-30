# 16. Users, roles and organizations

[← Security](./15-security-hardening.md) | [Contents](./README.md) | [Mesh and relays →](./17-mesh.md)

Create a **user** for a staff member who signs in to the panel. Create a [client](./07-clients.md) for someone who needs a subscription in an app. Granting panel access is separate from sharing a subscription.

## Give an operator access to diagnostics

1. Open **Users & roles → Roles** and add a role named “On call”. Start with an empty permission set.
2. Grant `dashboard:read`. Add `nodes:read` for node charts and `balancers:read` for balancer data.
3. Check what else this operator needs. Viewing certificate expiry requires `settings:read`. Settings history also requires `audit:read`. These permissions grant access to other settings and audit data too.
4. Save the role, open **Users**, create an individual account and assign the role. If MFA is mandatory the operator must complete enrollment.
5. Keep your original session open. In a separate browser profile, sign in as the operator. Check the visible cards under **Diagnostics** and confirm that unwanted actions are absent.

You can only assign roles available to your account. Some permissions, including authentication management and direct database access, are reserved for administrators. Move people to another role before deleting their current one.

## Limit an operator to one organization

A role controls actions. An organization restricts an account to its groups and their clients and blocks access to shared infrastructure.

1. In **Users & roles**, select **Organizations**. Viewing the tab requires `orgs:read`, creating an organization requires `orgs:create`.
2. Assign the appropriate [client groups](./08-groups.md). Listing groups requires `groups:read`. Assignment requires both `groups:update` and `orgs:update`. Clients follow their group.
3. Create a role that permits the required client and group actions. Edit the staff account under **Users** and select its organization. An administrator cannot be restricted to an organization.
4. Check a client in the assigned group and one outside it. The operator should see only the former. Unassigned groups are outside the operator’s scope.

If the list is empty, check role permissions, the account’s organization and group ownership. Moving a client between groups changes visibility. Bundles determine inbound access separately. Reassign all groups and accounts before deleting an organization. Clearing a user's organization expands the reach of their role.

## Sign-in options

| Task | Where to go | Check |
|---|---|---|
| Protect your own account | Panel settings → Security | TOTP, security keys, recovery codes and active sessions |
| Connect an identity provider | Users & roles → Single sign-on | Callback URL, account linking and source of role assignments |
| Enable email sign-in, registration or password reset | Users & roles → Sign-in methods | Save SMTP settings and verify delivery of the test email |
| Connect an integration | Panel settings → Security → API tokens | Minimize the owner's permissions. Copy the token at creation |

Viewing provider and method settings requires `auth:read`. Changes require `auth:manage`. Register the callback URL shown by the panel with your provider. If the provider controls roles, rules are evaluated on every sign-in. Test accounts both inside and outside the intended group and keep a working local administrator login.

Enter all six TOTP digits including leading zeros. If forwarding is enabled, login codes are sent to **administrator chats** in Telegram. Check who can read those chats. Never attach login codes, magic links or tokens to issues.

## Investigate a change

Open **Users & roles → Audit log** with `audit:read`. Pause **Live** to keep events in place. Check timestamp, actor, action and result. A denial records an attempted action. For before and after values, open the appropriate [diagnostics history](./03-web-interface.md#diagnostics) for panel settings or Xray.
