# Application

An Application describes what to deploy in your [Cluster](cluster.md), which version to use and how to configure it.

Once you’ve approved its [Registry](registry.md) with `chomage`, you can deploy, update or remove an ordinary Application by pushing changes to `main`. The Registry can also authorize [runtime access](#additional-runtime-access) for its charts.

## Example

The [`welcome` application](../../../applications/http/chart/) serves a message at `/message.txt`.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package:
    registry: chomage
    name: charts/http
  version: 1.0.0
  values:
    message: Hello from Git
```

To change the message, edit `spec.values.message` and push the change to `main`.

## [Spec](../../../applications/core/crds/applications.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `package.registry` | string | Yes | Name of the Registry. |
| `package.name` | string | Yes | Chart path relative to the Registry’s repository prefix. |
| `version` | string | Yes | Exact version such as `1.0.0` or `1.2.0-rc.1`. |
| `digest` | string | For Chomage, individually approved runtime access and private upstream definitions | OCI manifest digest, `sha256:` followed by 64 lowercase hexadecimal digits. |
| `values` | object | No | Helm values that override chart defaults. |
| `values.machine` | string | No | Name of a [Machine](machine.md). The chart determines whether this affects scheduling. |
| `namespace` | string | No | Namespace group. If omitted, Chomage uses `default` unless the Application requires isolation. Use `isolated` for a dedicated namespace. |

Helm uses the Application’s name for the release. Application and group names can contain up to 48 characters.

### Versions and updates

Use `spec.version` to choose a release. If you also pin a digest, changing the version alone won’t deploy a different chart.

An [UpdatePolicy](../updater/update-policy.md) can keep the version and digest up to date in Git.

### The Chomage platform

The Application named `chomage` selects the [Chomage release](../../cli/update-chomage.md). Set `package.name` to `releases/chomage`, specify both the version and digest, and omit `namespace` and `values`.

## Chart requirements

Choose a Helm chart that can run in a single namespace under the Restricted Pod Security standard without granting itself permissions or managing cluster-wide resources.

## Resources supplied by an Application

Applications can extend Chomage with new kinds of resources.

For example, an HTTP application could introduce an `HTTPMessage` resource that lets you publish messages directly from your Git repository.

```yaml
apiVersion: http.example.org/v1alpha1
kind: HTTPMessage
metadata:
  name: greeting
spec:
  message: Hello from Git
```

You can declare these resources alongside the Application that provides them, just like any other Chomage resource.

If you publish your own Helm chart, put each resource definition in a separate `crds/*.yaml` file at the root of your chart.

Use a group you control. A single-label group under `chomage.dev` requires [explicit Registry delegation](registry.md#delegating-an-api-group) to this package. The chart must provide namespaced CRDs with one served storage version and no conversion webhook. Isolated providers automatically receive read and status access to their resources. The chart can request isolation with `chomage.dev/isolated: 'true'` on its OCI manifest, or you can set `spec.namespace` to `isolated`. Offline validation reports deferred checks when no schema is available. Local schemas never authorize installation or access.

Choose a delegated package before installing it. A deployed release cannot switch into or out of a delegated package in place. Flux retains the CRDs after uninstall. [Review ownership and recovery](registry.md#withdrawal-and-reinstallation) before replacing the provider.

## Application isolation

By default, Applications share a Kubernetes namespace and can access one another’s [credentials and storage](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation).

Set `spec.namespace` to the same group name, such as `monitoring`, to group related Applications together. Use `isolated` to give an Application its own namespace. Only isolated Applications can receive [editor permissions](../editor/permission.md).

Leave `spec.namespace` unset to let Chomage isolate an Application when its chart requests runtime reads, supplies upstream CRDs, requires a credential image or declares `chomage.dev/isolated: 'true'` on its OCI manifest. An explicit group, including `default`, conflicts with these requirements.

Chomage never moves an installed Application automatically. If an update requires a different namespace, plan a new installation and data migration.

## Additional runtime access

An isolated Application can request read access to declarations outside its own API. For example, a chart that needs to read Machines can include this annotation in its `Chart.yaml`.

```yaml
annotations:
  chomage.dev/runtime-rules: '[{"apiGroups":["chomage.dev"],"resources":["machines"],"verbs":["get","list","watch"]}]'
```

If the Registry declares `spec.runtimeRules`, Chomage grants the chart’s requested reads automatically when they fall within the approved rules. If the chart needs more access, expand the Registry’s rules and run `chomage` to approve the change.

If the Registry omits `spec.runtimeRules`, approve runtime access for the individual Application. Set `spec.namespace` to `isolated` and pin the chart by digest before requesting approval. Once Helm has deployed that digest, run `chomage --plan`. Check the package, exact rules and ServiceAccount. Run `chomage` and approve the grant on your terminal. An interrupted grant needs fresh approval. With no requested rules the ordinary provider permissions stay unchanged.

The annotation and `spec.runtimeRules` use native [Kubernetes PolicyRules](https://kubernetes.io/docs/reference/access-authn-authz/rbac/). Each allows up to 32 rules, 16 KiB of JSON and 2,048 combinations of resource, verb and name. An unrestricted name counts once. The Registry’s admission index is limited to 32 KiB.

Use one explicit API group per rule, plural declaration resources and only `get`, `list` and `watch`. You can restrict a rule to particular `resourceNames`. For restricted lists and watches, include the matching name field selector. An external resource needs a verified provider and an established definition. Chomage rejects Keys, Secrets, wildcards, subresources and writes. A patch permission could also alter a spec. Kubernetes RBAC alone cannot constrain a patch to a finalizer or a write to a particular parent's children.

The grant applies to the UID-specific account in the isolated Application namespace. **Trust the entire chart and its values** because its installer can run multiple Pods under this account. The grant targets `chomage-apps` only. It confers no editor access, decryption or client credentials. An Application must be able to start and report missing permissions before approval.

For individually approved runtime access, run `chomage` when changing the release or its values to revoke the previous binding and allow the change. Review the new request after Helm reconciles and run `chomage` again. A release held for withdrawal can report `ReleaseRejected`. Run `chomage` after uninstalling to remove obsolete rights. A recreated Application has a new account and needs new approval.

## Private upstream definitions

An isolated chart can bundle an upstream controller and request the API it needs. Pin the chart digest and [review its upstream definitions](../../../integrations/flux/delivery/upstream.md) with `chomage`. The definitions remain after uninstall. Approving them grants no workload or instance sync access.

## Status

`Ready=True` means the declared release is deployed and its resource definitions are in sync. If an update is blocked, the previous release can continue serving. [Check the reason](../../cli/diagnose.md#an-application-still-serves-the-old-release) on the `Ready` condition to find out why.
