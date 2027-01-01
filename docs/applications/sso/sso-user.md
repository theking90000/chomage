# SSOUser CRD

`sso.chomage.dev/v1` · Namespaced · `ssousers` · [API definition](../../../applications/sso/chart/templates/resources.yaml)

Use [SSO](README.md) to maintain an ordinary Pocket ID account from Git.
For an account fully managed in the UI, omit this resource. Only resources
in `chomage-system` take effect. Use a Kubernetes DNS subdomain name.

The [Package administrator](README.md#enroll-the-administrator) has a
separate PocketIDUser. Reserve the name `bootstrap-admin` and that
account's username and email. A conflict reports `AdminConflict`.
Check each ordinary user's username and email
against existing accounts before publishing. A match by username, then
email, can bring that account under management, overwrite profile fields,
enable it and remove administrator privileges. Keep administrators outside
this API. People with repository access can read the profile.

```yaml
apiVersion: sso.chomage.dev/v1
kind: SSOUser
metadata: {name: alice, namespace: chomage-system}
spec:
  username: alice
  email: alice@example.com
  firstName: Alice
  lastName: Example
```

## Fields

| Field | Type | Constraints |
| --- | --- | --- |
| `spec.username` | string | Required, nonempty. Use a unique Pocket ID username up to 50 characters. |
| `spec.email` | string | Required email address. Use an address the account holder controls. |
| `spec.firstName` | string | Optional, up to 50 characters in Pocket ID. Defaults to the username when empty or omitted. |
| `spec.lastName` | string | Optional, up to 50 characters in Pocket ID. Empty or omitted leaves no family name by default. |

## Enrollment and removal

Wait for [resource status](README.md#read-resource-status) to report
`Ready`. This confirms profile synchronization. The user still needs
to enroll a passkey. Issue a one-time sign-in link in Pocket ID and
deliver it privately. Assign the account to an [SSOGroup](sso-group.md)
to authorize application access. Verify a fresh sign-in.

Update the declaration to change a managed profile. Manual edits can
be reverted and a deleted account can be recreated. Review every
username-based membership when renaming a user.

**Deleting SSOUser retains the account in Pocket ID.** For offboarding,
withdraw group access, remove the declaration, then disable or delete the
account in Pocket ID and revoke active sessions. Verify that sign-in fails.
