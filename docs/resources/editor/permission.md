# Permission

A Permission gives an [Application](../core/application.md) access to Chomage resources in Git through the [editor](../../applications/editor.md). Applications have no editor access by default.

The Permission controller continuously checks whether the grant matches the declaration. Only the CLI can grant or revoke access. If you delete a Permission from Git, the grant remains in effect until you run `chomage`.

## Example

The `console` Application can read and edit the [network membership of `laptop`](../networking/network-member.md#example).

```yaml
apiVersion: editor.chomage.dev/v1
kind: Permission
metadata:
  name: edit-laptop
spec:
  application: console
  rules:
    - apiGroups: [networking.chomage.dev]
      resources: [networkmembers]
      resourceNames: [laptop]
      verbs: [get, patch]
```

If `console` changes the laptop’s address, the editor publishes the change to Git. You still run `chomage` to update the cluster machines.

## [Spec](../../../applications/editor/crds/permissions.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `application` | string | Yes | Name of an Application with `spec.namespace: isolated`. |
| `rules` | list of objects | Yes | One or more rules granting access through the editor. |

Grants apply to the Application’s [runtime identity](../core/application.md#workload-identity). If you delete and recreate the Application, run `chomage` to grant access to its new identity. Anyone who can change the code running as the Application can use its existing privileges.

### Rules

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `apiGroups` | list of strings | Yes | The API group of the resources in this rule, such as `[networking.chomage.dev]`. |
| `resources` | list of strings | Yes | Plural resource names such as `networkmembers` or `applications`. |
| `resourceNames` | list of strings | No | Restrict the rule to individual resources by name. Omit to cover all names. |
| `verbs` | list of strings | Yes | Any combination of `get`, `list`, `create`, `patch` and `delete`. |

A patch or deletion also requires `get`. A `list` rule cannot restrict names. Use `resources: ["*"]` only for reads across all base resource kinds in a distribution group. For [resources supplied by an Application](../core/application.md#resources-supplied-by-an-application), name each resource explicitly, for example `apiGroups: [http.example.org]` with `resources: [httpmessages]`.

Some changes require [additional permissions](../../../applications/editor/README.md#permissions). For example, editing an Application in a named group also requires the same write verb on `applications/namespace` for that group.

## Status

`Ready=True` means the grant matches this Permission. Other Permissions can give the same Application additional access.
