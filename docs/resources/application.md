# Application

An Application selects a package version and supplies values for its Helm release.

`metadata.name` names the HelmRelease and the Helm release. It must be unique among Applications and at most 48 characters long. The name `chomage` is reserved for selecting the [platform bundle](../gitops.md#platform-updates).

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.package` | object | Yes | OCI package location. |
| `spec.package.registry` | string | Yes | Name of the [Registry](registry.md) that supplies the repository prefix and optional pull credential. |
| `spec.package.name` | string | Yes | Path relative to that prefix, including any subdirectories. Omit the scheme, tag and digest. |
| `spec.version` | string | Yes | Exact package version, up to 128 characters. Accepts `X.Y.Z` with an optional prerelease suffix, such as `1.2.0-rc.1`. No leading `v` or version range. |
| `spec.namespace` | string | No | Immutable workload group. Omit for `default`, use a name such as `monitoring` to share a new namespace or choose `isolated` for a dedicated client. Omit on `Application/chomage`. |
| `spec.values` | object | No | Helm values that override chart defaults. The chart defines their meaning. |
| `spec.values.machine` | string | No | Name of a declared [Machine](machine.md), including a standalone host. The chart determines whether this affects Pod placement. |
| `spec.digest` | string | Required for `chomage`, optional for charts | OCI manifest digest. Uses `sha256:` followed by 64 lowercase hexadecimal digits. |

Package paths use lowercase letters, digits, dots and hyphens, with `/` between segments. With the registry prefix `ghcr.io/theking90000/chomage`, the path `charts/http` selects `ghcr.io/theking90000/chomage/charts/http`.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  namespace: monitoring
  package:
    registry: chomage
    name: charts/http
  version: 1.0.0
  values:
    message: Hello from Git
```

Any other Application with `spec.namespace: monitoring` shares this workload namespace. After bootstrap establishes the group and Registry, a Git commit suffices to add, update or remove ordinary releases there.

## Pins and updates

For an ordinary Application, the operator writes a single HelmRelease with an [inline OCIRepository](https://fluxcd.io/flux/components/helm/helmreleases/#chart-template). Flux manages the underlying source. Without a digest, the version is the exact OCI tag. A publisher can move a tag. With a digest, Flux fetches that manifest even when a newer build has the same version. The version describes the release and provides the starting point for [UpdatePolicy](update-policy.md).

For a manual upgrade, change the digest with the version or deliberately remove the digest to select by tag. Changing only the version of a pinned chart leaves the deployed artifact unchanged. A chart digest pins chart content. Pin container images independently in the chart or its values.

## Workload identity

**Choose placement before installation.** Applications in one namespace must trust one another. A chart that creates workloads can use the namespace's ServiceAccounts, Secrets and storage. Treat permission to change a chart or its values as access to the whole group. See [Kubernetes workload creation](https://kubernetes.io/docs/concepts/security/rbac-good-practices/#workload-creation).

| `spec.namespace` | Kubernetes target and Helm storage | Runtime identity |
| --- | --- | --- |
| Omitted or `default` | `chomage-work-default` | Chart or Kubernetes default |
| Named group, e.g. `monitoring` | `chomage-work-monitoring` | Chart or Kubernetes default |
| `isolated` | `chomage-app-<application name>` | Bootstrap creates `chomage-app-<Application UID>` |

Group names start with a lowercase letter, end with a lowercase letter or digit and contain up to 48 lowercase letters, digits or hyphens. The group is a logical name. Chomage derives the physical namespace and installer, so instance YAML needs no Namespace, RoleBinding or HelmRelease.

The Application and owned HelmRelease live in `chomage-apps`. Flux impersonates the bootstrap installer there whose name matches the target namespace. Only isolated Applications can receive [editor permissions](permission.md). For those, the operator assigns the runtime account to Deployments, StatefulSets and DaemonSets and disables token automount. Recreating an isolated Application requires bootstrap to authorize its new UID.

Changing placement can [cause Flux to uninstall the release](https://fluxcd.io/flux/components/helm/helmreleases/#target-namespace). Chomage rejects in-place changes, including adding an explicit default where the field was omitted. Plan a separate installation and data migration instead. See [upgrading to version 7](../gitops.md#platform-updates).

## Status

| Field | Type | Meaning |
| --- | --- | --- |
| `status.observedGeneration` | integer | Application generation evaluated by the controller. |
| `status.conditions` | list of objects | The `Ready` condition reports the result of reconciliation. |

Read the condition's **status** and **reason** together. Both observed generations must match `metadata.generation`. The CLI and dashboard show these states for a matching declaration.

| State | Ready | Examples |
| --- | --- | --- |
| Ready | `True` | `ReleaseReady` confirms the HelmRelease at the current generation and any selected digest. |
| Progressing | `Unknown` | `WaitingForHelm` or `Terminating`. Check the owned HelmRelease if progress stops. |
| Blocked | `False` | `BootstrapRequired` means the installer or isolated identity needs bootstrap. For `RegistryUnapproved`, review the source. For `ReleasePlacementConflict`, check the existing release before planning migration. |
| Failed | `False` | `ReleaseRejected`, `ReleaseNotReady` or `ReleaseStalled`. Inspect HelmRelease conditions and admission. |
| Unknown | `Unknown` or stale | `RegistryReadFailed` or `ReleaseWriteUnconfirmed`. The controller rechecks before writing. |

For example, Flux can successfully apply both a new public Registry and its Application while bootstrap approval is outstanding.

```text
NAME    READY   REASON
web     False   RegistryUnapproved
```

The previous release can continue serving during a blocked update. Application status describes delivery of the declared release. Check Pods separately for runtime health.
