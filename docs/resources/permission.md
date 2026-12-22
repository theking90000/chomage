# Permission

A Permission defines which resources an [Application](application.md) can read or change in Git through the [Chomage editor](../../applications/chomage/editor/README.md#access). Applications have no editor access by default.

The Chomage operator continuously checks whether the live grant matches the declaration. Run `chomage` to apply or revoke the grant. If you delete the Permission from Git, access remains in effect until the CLI withdraws it.

## Example

This Permission allows the Application named `console` to read and edit the [NetworkMember named `laptop`](network-member.md#example).

```yaml
apiVersion: chomage.dev/v1
kind: Permission
metadata:
  name: edit-laptop
spec:
  application: console
  rules:
    - apiGroups: [editor.chomage.dev]
      resources: [networkmembers]
      resourceNames: [laptop]
      verbs: [get, patch]
```

If `console` changes the laptop’s address, the editor publishes the change to Git. You still run `chomage` to update the cluster machines.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `application` | string | Yes | Name of an Application with `spec.namespace: isolated`. |
| `rules` | list of objects | Yes | One or more rules granting access through the editor. |

Grants apply to the Application’s [runtime identity](application.md#workload-identity). If you delete and recreate the Application, run `chomage` to grant access to its new identity. Anyone who can change the code running as the Application can use its existing privileges.

### Rules

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `apiGroups` | list of strings | Yes | `[editor.chomage.dev]` |
| `resources` | list of strings | Yes | Plural resource names such as `networkmembers` or `applications`. |
| `resourceNames` | list of strings | No | Restrict the rule to individual resources by name. Omit to cover all names. |
| `verbs` | list of strings | Yes | Any combination of `get`, `list`, `create`, `patch` and `delete`. |

Permissions for the same Application are cumulative. A patch or deletion also requires `get`. A `list` rule cannot restrict names. Use `resources: ["*"]` only for reads across all base resource kinds.

Some changes require [additional permissions](../../applications/chomage/editor/README.md#permissions). For example, editing an Application in a named group also requires the same write verb on `applications/namespace` for that group.

## Status

`Ready=True` means the Role and RoleBinding for this Permission match the declaration. If the grant is missing or has changed, review `chomage --plan` and run `chomage` to reconcile it.
