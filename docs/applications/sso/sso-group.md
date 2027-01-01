# SSOGroup CRD

`sso.chomage.dev/v1` · Namespaced · `ssogroups` · [API definition](../../../applications/sso/chart/templates/resources.yaml)

Grant application permissions to a Pocket ID group. [SSO](README.md)
manages groups only in `chomage-system`. Use a DNS subdomain name of
2–253 characters. Pocket ID adopts a matching group by name. Review
existing members first. **They can gain access as soon as the grant takes effect.**

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOGroup
metadata: {name: editors, namespace: chomage-system}
spec:
  displayName: Editors
  grants:
    - clientRef: {namespace: apps, name: reports}
      permissions: [read, write]
```

## Fields

| Field | Type | Constraints |
| --- | --- | --- |
| `spec.displayName` | string | Required, 2–50 characters. Changing this label keeps the group identity. |
| `spec.members` | object array | Optional. Omit for manual membership. An explicit list replaces the entire membership. |
| `spec.members[].username` | string | Required, nonempty Pocket ID username. The account must exist. |
| `spec.grants` | object array | Optional. Omission and `[]` both grant no permissions. |
| `spec.grants[].clientRef` | object | Required for each grant. References an [OIDCClient](oidc-client.md). |
| `spec.grants[].clientRef.namespace` | string | Required, nonempty application namespace. Cross-namespace grants are supported. |
| `spec.grants[].clientRef.name` | string | Required, nonempty client resource name. |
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
administrators edit the current membership again. For both workflows,
create two groups with the same grants. Pocket ID combines each user's
permissions across groups and removes duplicates. Applications decide
whether one permission implies another.

## Status and revocation

Check [resource status](README.md#read-resource-status). An unknown
username can prevent a group update. `UnresolvedGrant` means a client
or permission is missing or invalid. Valid entries still apply. A
matching client or permission added later can activate a pending grant.

Changing grants or managed members can temporarily interrupt new logins
for everyone using the affected client. Access resumes once all groups
that still grant permissions to that client and its permission mapping
are ready. For `WaitingForGroups`, check the referenced usernames and
correct missing accounts or remove them from the membership list.

For example, Alice belongs to Viewers (`read`) and Editors (`write`).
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
