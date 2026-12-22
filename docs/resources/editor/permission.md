# Permission

A Permission lets you choose which resources an [isolated Application](../core/application.md#application-isolation) can read or change in Git through the [editor](../../applications/editor.md). Applications have no editor access by default.

Run `chomage` to grant access. If you change or delete a Permission in Git, the previous grant remains in effect until you run `chomage` again.

## Example

This Permission lets `console` read and edit the [network membership of `laptop`](../networking/network-member.md#example). It gives `console` no access to other network members.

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

Anyone who can change the code running as the Application can use its permissions.

If you delete an Application and recreate it with the same name, it does not inherit the previous Application’s permissions. Run `chomage` to grant access again.

### Rules

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `apiGroups` | list of strings | Yes | The API group of the resources in this rule, such as `[networking.chomage.dev]`. |
| `resources` | list of strings | Yes | Plural resource names such as `networkmembers` or `applications`. |
| `resourceNames` | list of strings | No | Restrict the rule to individual resources by name. Omit to cover all names. |
| `verbs` | list of strings | Yes | Any combination of `get`, `list`, `create`, `patch` and `delete`. |

To allow `patch` or `delete`, also grant `get`. To allow `list`, omit `resourceNames`.

Use `resources: ["*"]` only for reads across all base resource kinds in a distribution group. For [resources supplied by an Application](../core/application.md#resources-supplied-by-an-application), name each resource explicitly, for example `apiGroups: [http.example.org]` with `resources: [httpmessages]`.

Some changes require [additional permissions](../../../applications/editor/README.md#permissions). For example, editing an Application in a named group also requires the same write verb on `applications/namespace` for that group.

## Status

`Ready=True` means the grant matches this Permission. Other Permissions can give the same Application additional access.
