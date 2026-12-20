# Permission

A Permission grants one [Application](application.md) access to Git declarations through the [editor](../../applications/chomage/editor/README.md#permissions). No application gets access by default. Keep the Application unchanged and add a separate YAML document anywhere in the instance.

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

- `application` names a declared Application outside the reserved platform releases. Multiple Permissions for the same application add their rules together.
- `rules` requires at least one entry. Each entry requires `apiGroups: [editor.chomage.dev]`, a list of plural `resources` and a list of `verbs`. This group authorizes editor requests only.
- Use `get`, `list`, `create`, `patch` and `delete`. Patching or deleting also requires `get`. Optional `resourceNames` restricts individual operations to the listed names. Give `list` its own unrestricted rule if needed.
- Use `resources: ["*"]` alone for reads across base kinds. It excludes [sensitive subresources](../../applications/chomage/editor/README.md#permissions). Writes require explicit resource names.
- The plural for Permission is `permissions`. A caller with the appropriate verbs can propose grants or revocations in Git, including changes to its own declaration. The editor checks each request against **live** RBAC. A proposed grant cannot authorize another operation in the same transaction.

## Activation and removal

Review the committed rules, client chart, values and registry before running `chomage --plan` and then `chomage`. The latter runs with master authority. A Git push alone neither activates nor revokes access. Permission has no CRD. The instance sync excludes it, and the operator has no permission to manage RBAC.

Bootstrap excludes the selected Application from ordinary delivery and deploys its chart in `chomage-app-<application>`. It resolves the exact chart version to an OCI digest on each run. Use immutable chart versions and pinned container images. All code in this release shares the trust of the grant. Changes to this Application also require bootstrap. Inspect the example with `chomage kubectl -n chomage-app-console get role,rolebinding,ocirepository,helmrelease`.

To revoke access, remove the relevant rules or Permission and run bootstrap. Removing the last Permission withdraws the binding, uninstalls the isolated release and returns any remaining Application to ordinary delivery. The namespace stays in place to protect unrelated data. Adding or removing the first or last grant changes the release namespace. Plan for downtime and handle any application data separately.

## Client chart

Bootstrap assigns the `chomage-client` ServiceAccount to Deployments, StatefulSets and DaemonSets. Automatic token mounting is disabled. The chart must project a token with audience `chomage-editor` and follow the [HTTPS client instructions](../../applications/chomage/editor/README.md#access). The workload must be able to become ready before the binding exists. Bootstrap checks Flux readiness at the approved digest before granting access.
