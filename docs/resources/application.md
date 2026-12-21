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
  package:
    registry: chomage
    name: charts/http
  version: 1.0.0
  values:
    message: Hello from Git
```

## Pins and updates

For an ordinary Application, the operator writes a single HelmRelease with an [inline OCIRepository](https://fluxcd.io/flux/components/helm/helmreleases/#chart-template). Flux manages the underlying source. Without a digest, the version is the exact OCI tag. A publisher can move a tag. With a digest, Flux fetches that manifest even when a newer build has the same version. The version describes the release and provides the starting point for [UpdatePolicy](update-policy.md).

For a manual upgrade, change the digest with the version or deliberately remove the digest to select by tag. Changing only the version of a pinned chart leaves the deployed artifact unchanged. A chart digest pins chart content. Pin container images independently in the chart or its values.

## Workload identity

Commit and push an Application that uses a [trusted Registry](registry.md). Flux applies the declaration and the [provisioner](../gitops.md#application-provisioning) creates a restricted namespace named `chomage-app-<name>`, a runtime ServiceAccount named `chomage-app-<Application UID>` and a scoped Helm installer. For private registries it copies the approved pull credential. Ordinary installs require no CLI run.

The Application reports the selected [Registry's blocker](registry.md#status) before waiting for its installer. Both controllers watch the Registry and installer, so approval or a repair can resume delivery without another Application edit. If the provisioner cannot verify an existing installer boundary, it replaces the ready signal on its own account with a diagnostic. It never creates or adopts an account just to report an error.

The Application and its owned HelmRelease stay together in `chomage-apps`. Flux impersonates the installer named `chomage-app-<name>` there. It installs resources and stores release history in the application's namespace. The operator assigns the runtime account to Deployments, StatefulSets and DaemonSets with token automount disabled.

Commit the chart selection and values together to update an installed application. A [Permission](permission.md) changes editor access independently of the workload. On removal Kubernetes collects the HelmRelease. After Helm finishes uninstalling, the provisioner removes the installer binding, accounts and managed pull credential. It retains the namespace and any remaining data. Run bootstrap to revoke obsolete editor grants. Recreating an Application with the same name gives it a new runtime account.

## Status

| Field | Type | Meaning |
| --- | --- | --- |
| `status.observedGeneration` | integer | Application generation evaluated by the controller. |
| `status.conditions` | list of objects | The `Ready` condition reports the result of reconciliation. |

Read the condition's **status** and **reason** together. Both observed generations must match `metadata.generation`. The CLI and dashboard show these states for a matching declaration.

| State | Ready | Examples |
| --- | --- | --- |
| Ready | `True` | `ReleaseReady` confirms the HelmRelease at the current generation and any selected digest. |
| Progressing | `Unknown` | `WaitingForInstaller`, `WaitingForUninstall` or `WaitingForHelm`. Check the named controller if progress stops. |
| Blocked | `False` | `RegistryUnapproved`, `MachineNotFound` or `InstallerBindingConflict`. Resolve the prerequisite in the message. |
| Failed | `False` | `ReleaseRejected`, `ReleaseNotReady` or `ReleaseStalled`. Inspect HelmRelease conditions and admission. |
| Unknown | `Unknown` or stale | `RegistryReadFailed` or `ReleaseWriteUnconfirmed`. The controller rechecks before writing. |

For example, Flux can successfully apply both a new public Registry and its Application while bootstrap approval is outstanding.

```text
NAME    READY   REASON
web     False   RegistryUnapproved
```

The previous release can continue serving during a blocked update. Application status describes delivery of the declared release. Check Pods separately for runtime health.
