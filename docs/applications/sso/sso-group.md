# SSOGroup CRD

`sso.chomage.dev/v1` · Namespaced · `ssogroups` · [API definition](../../../applications/sso/chart/templates/resources.yaml)

Grant application permissions to a Pocket ID group. [SSO](README.md)
manages groups only in `chomage-system`. Use a DNS subdomain name of
2–253 characters. Pocket ID adopts a group matching `metadata.name`
(`editors` below). Review existing members before applying grants.

**Existing members can gain access immediately.** Updates may briefly
interrupt new logins for the affected client. Deleting the declaration
also deletes the adopted group and its manually maintained memberships.

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: editors, namespace: chomage-system}
spec:
  displayName: Editors
  grants:
    - client: reports
      permissions: [read, write]
```

## Choose the client

Use the identifier published by the application, such as `client: grafana`.
You can publish the group before the application. Once SSO discovers the
[OIDCClient](oidc-client.md) with that `spec.identifier`, it applies matching
permissions without another change to the group.

**Only use logical names when you trust client publishers across the cluster.**
No owner reserves an identifier. A different application declaring the
same identifier after the original disappears can receive its grants.
If two valid clients declare it simultaneously, neither receives grants
through that identifier. Remove stale grants before reusing a name.

List direct and discovered clients, then inspect the intended client's
`spec.permissions` and `Ready` condition. SSO matches valid client
declarations even while Pocket ID is provisioning them.

```sh
kubectl get oidcclients.sso.chomage.dev -A -o custom-columns='IDENTIFIER:.spec.identifier,NAMESPACE:.metadata.namespace,NAME:.metadata.name'
kubectl -n apps get oidcclient reports -o yaml
```

To bind a grant to a Kubernetes namespace and name, use the existing
`clientRef` form instead. This also works for clients without an identifier.
The following entry under `spec.grants` targets only `apps/reports`.

```yaml
- clientRef: {namespace: apps, name: reports}
  permissions: [read, write]
```

Choose exactly one form per entry. A logical grant and an explicit grant
can both target the same client. Their permissions combine without duplicates.

## Fields

| Field | Type | Constraints |
| --- | --- | --- |
| `spec.displayName` | string | Required, 2–50 characters. Changing this label keeps the group identity. |
| `spec.members` | object array | Optional. Omit for manual membership. An explicit list replaces the entire membership. |
| `spec.members[].username` | string | Required, nonempty Pocket ID username. The account must exist. |
| `spec.grants` | object array | Optional. Omission and `[]` both grant no permissions. |
| `spec.grants[].client` | string | Logical identifier, matching `^[a-z][a-z0-9_-]{0,62}$`. Use without `clientRef`. |
| `spec.grants[].clientRef` | object | Required if `client` is absent. References an [OIDCClient](oidc-client.md). |
| `spec.grants[].clientRef.namespace` | string | Required with `clientRef`, nonempty application namespace. Cross-namespace grants are supported. |
| `spec.grants[].clientRef.name` | string | Required with `clientRef`, nonempty client resource name. |
| `spec.grants[].permissions` | string array | Required, at least one declared permission. Each matches `^[a-z][a-z0-9_-]{0,62}$`. |

## Choose who manages membership

With the example above, add people in Pocket ID. To manage membership
in Git, add this fragment under `spec` after creating
[Alice's account](sso-user.md). **This removes all other members.**

```yaml
members:
  - username: alice
```

Use `members: []` to empty the group. Remove the field to let Pocket ID
administrators edit the current membership again. If you need both
workflows, create two groups with the same grants. Pocket ID combines each user's
permissions across groups and removes duplicates. Applications decide
whether one permission implies another.

## Status and revocation

The `Reason` column shows group readiness and `Grants` shows grant resolution.
Inspect both conditions for the [current generation](README.md#read-resource-status).
The condition message lists up to ten issues.

```sh
kubectl -n chomage-system get ssogroups
kubectl -n chomage-system get ssogroup editors -o yaml
```

`Ready` describes the Pocket ID group. An unknown username can prevent a
group update. `GrantsResolved` checks the declared clients and permissions
independently. It does not confirm delivery to Pocket ID. Check the
client’s own readiness and verify a fresh login too.

| `GrantsResolved` reason | Meaning |
| --- | --- |
| `Resolved` | True. All references match, or no grants were requested. |
| `ClientNotFound` | False. No valid client matches. Check the identifier or explicit reference, or install the application later. |
| `AmbiguousClient` | False. Multiple valid clients advertise the same identifier. Give them distinct identifiers or use an explicit reference. |
| `UnknownPermission` | False. The application does not declare this permission. Correct it or wait for the application to add it. |
| `MultipleIssues` | False. See the condition’s `message` for the different issues. |

For example, if Reports removes `write` but keeps `read`, Editors keeps
`read`. The group can report `Ready=True` and `GrantsResolved=False`.
An unresolved grant does not block unrelated clients or groups.

Changing grants or managed members can temporarily interrupt new logins
for everyone using the affected client. Access resumes once all groups
that still grant permissions to that client and its permission mapping
are ready. For `WaitingForGroups` on the OIDCClient, check the referenced usernames and
correct missing accounts or remove them from the membership list.

## Revoking one of several grants

In a different setup, Alice belongs to Viewers (`read`) and Editors (`write`).
Remove the Editors grant for Reports. Even if Editors cannot synchronize
because of an unknown member, the updated Reports policy ignores its old
permissions. After Reports is ready again, sign in as Alice and verify
that she can read but cannot edit. If Editors still grants another
permission to Reports, Reports waits for Editors to synchronize too.

Removing the last applicable grant blocks new sign-ins after reconciliation.
Previously issued tokens and sessions can outlive the change. Revoke them
separately when immediate removal is necessary.

Deleting SSOGroup deletes the managed group, including manually maintained
memberships. The individual accounts remain.
