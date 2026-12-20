# Application

An Application selects a package version and supplies values for its Helm release.

`metadata.name` names the HelmRelease and the Helm release. It must be unique among Applications and at most 48 characters long. The platform reserves `chomage`, `chomage-crds`, `chomage-operator` and `chomage-editor`. Only `Application/chomage` selects the [platform bundle](../gitops.md#platform-updates).

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.package` | object | Yes | OCI package location. |
| `spec.package.registry` | string | Yes | Name of the [Registry](registry.md) that supplies the repository prefix and optional pull credential. |
| `spec.package.name` | string | Yes | Path relative to that prefix, including any subdirectories. Omit the scheme, tag and digest. |
| `spec.version` | string | Yes | Exact package version, up to 128 characters. Accepts `X.Y.Z` with an optional prerelease suffix, such as `1.2.0-rc.1`. No leading `v` or version range. |
| `spec.values` | object | No | Helm values that override chart defaults. The chart defines their meaning. |
| `spec.values.machine` | string | No | Name of a declared [Machine](machine.md), including a standalone host. The chart determines whether this affects Pod placement. |
| `spec.digest` | string | For a platform bundle | OCI manifest digest. Uses `sha256:` followed by 64 lowercase hexadecimal digits. |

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

## Workload identity

For a new application, commit the declaration and run `chomage`. Bootstrap creates the restricted namespace `chomage-app-<name>`, its runtime ServiceAccount `chomage-app` and an installer scoped to this namespace. For private registries it supplies the image pull credential. An application awaiting its installer reports `BootstrapRequired`.

The Application and its owned HelmRelease stay together in the Cluster's `workloadNamespace`. Flux impersonates the installer named `chomage-app-<name>` there. It installs resources and stores release history in the application's namespace. The operator assigns the runtime account to Deployments, StatefulSets and DaemonSets with token automount disabled.

Commit chart version and values changes to update an installed application. A [Permission](permission.md) changes editor access independently of the workload. On removal Kubernetes collects the HelmRelease. Run bootstrap after Helm finishes uninstalling to retire the identities and grants. The namespace stays in place to preserve unrelated data.

## Status

| Field | Type | Meaning |
| --- | --- | --- |
| `status.observedGeneration` | integer | Application generation evaluated by the controller. |
| `status.conditions` | list of objects | The `Ready` condition reports the result of reconciliation. |

`Ready=True` with `ReleaseReady` means the HelmRelease is ready at its current generation. `ReleaseRejected` means a write was refused. `ReleaseWriteUnconfirmed` means its outcome is unknown.
