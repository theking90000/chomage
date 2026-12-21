# Permission

A Permission grants one [Application](application.md) access to Git declarations through the [editor](../../applications/chomage/editor/README.md#permissions). No application gets access by default. Create the client with `spec.namespace: isolated` and add a separate Permission document anywhere in the instance.

For example, an existing Application named `console` can read and patch the declaration for a single peer with this grant.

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

## Rules

- `application` names a declared Application other than `Application/chomage`. Multiple Permissions for the same application add their rules together.
- `rules` requires at least one entry. Each entry requires `apiGroups: [editor.chomage.dev]`, a list of plural `resources` and a list of `verbs`. This group authorizes editor requests only.
- Use `get`, `list`, `create`, `patch` and `delete`. Patching or deleting also requires `get`. Optional `resourceNames` restricts individual operations to the listed names. Give `list` its own unrestricted rule if needed.
- Use `resources: ["*"]` alone for reads across base kinds. It excludes [sensitive subresources](../../applications/chomage/editor/README.md#permissions). Writes require explicit resource names.
- The plural for Permission is `permissions`. A caller with the appropriate verbs can propose grants or revocations in Git, including changes to its own declaration. The editor checks each request against **live** RBAC. A proposed grant cannot authorize another operation in the same transaction.

### Editing Applications

An Application edit needs the usual permission on `applications` by Application name. For named groups, grant the same write verb on `applications/namespace` by **logical group name**. For example, to edit an existing Application named `metrics` in the `monitoring` group, give its editor client these rules.

```yaml
rules:
  - apiGroups: [editor.chomage.dev]
    resources: [applications]
    resourceNames: [metrics]
    verbs: [get, patch]
  - apiGroups: [editor.chomage.dev]
    resources: [applications/namespace]
    resourceNames: [monitoring]
    verbs: [patch]
```

The default group needs only the base permission. The editor refuses changes to isolated clients. Edit those directly in trusted Git. The platform has its [own delegation](update-policy.md#platform-authority).

## Activation and removal

Flux applies each Permission alongside its Application. The operator compares the declared rules and subject with the live Role and RoleBinding. It can read these objects and update Permission status. Only bootstrap can change the grants.

1. Commit and push the declaration. Inspect it with `chomage kubectl -n chomage-apps describe permission edit-laptop`.
2. Review the committed rules and run `chomage --plan`. Run `chomage` to apply the change with master authority.
3. Bootstrap creates a Role and RoleBinding named `permission-edit-laptop` in `chomage-sync`. The binding selects `chomage-app-<Application UID>` in `chomage-app-console`. The operator checks again within 30 seconds.

Removing a rule or deleting the Permission in Git leaves the old access effective until bootstrap runs. The CLI inventories the managed Roles and bindings even after Flux deletes the Permission. Changing a grant leaves the Application, namespace, accounts and HelmRelease in place.

Kubernetes binds a ServiceAccount by namespace and name. The runtime account includes the live Application UID so a replacement cannot inherit access through a reused name. If the Application is deleted and recreated, review the new identity and run bootstrap again to restore its declared permissions.

**Trust the code running as this Application.** Someone who can change the chart, image or executable configuration can use its existing privileges. Review who may change its Application and Registry before granting access.

## Status

| Ready | Reason | Meaning |
| --- | --- | --- |
| `True` | `GrantReady` | The managed Role and RoleBinding match this declaration. Other grants can add permissions. |
| `False` | `BootstrapRequired` | A grant is missing. Review the plan and run bootstrap. |
| `False` | `GrantDrift` | A managed Role or RoleBinding differs. Review the plan and run bootstrap. |
| `False` | `OwnershipConflict` | Inspect ownership of the named RBAC object in `chomage-sync`. |
| `False` | `InvalidPermission`, `IsolationRequired` or `ApplicationMissing` | Correct the declaration or its reference. |
| `Unknown` | `GrantReadFailed` or `ApplicationReadFailed` | The operator will retry. Check read access if the error persists. |
| `Unknown` | `GrantTerminating` or `InvalidApplicationUID` | The grant is being removed or its subject cannot be verified. The operator will recheck. |

Check `status.observedGeneration` against `metadata.generation` before relying on the condition.

## Client chart

The [runtime ServiceAccount](application.md#workload-identity) has automatic token mounting disabled. Project a token with audience `chomage-editor` and follow the [HTTPS client instructions](../../applications/chomage/editor/README.md#access).
