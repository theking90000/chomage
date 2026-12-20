# Application

An Application selects a Helm chart, its exact version and optional values. The reserved name [`chomage`](#reserved-application) selects the platform bundle.

`metadata.name` names both the ordinary HelmRelease and the Helm release. It must be unique across both application kinds and at most 48 characters long. The names `chomage`, `chomage-operator` and `chomage-crds` are reserved for the platform.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.package` | string | Yes | Chart name in the configured chart repository. Follows the [resource naming rules](README.md#document-fields). The packages `chomage`, `operator` and `chomage-crds` are reserved. |
| `spec.version` | string | Yes | Exact chart or platform release version, up to 128 characters. Accepts `X.Y.Z` with an optional prerelease suffix, such as `1.2.0-rc.1`. No leading `v` or version range. |
| `spec.values` | object | No | Helm values that override chart defaults. The chart defines their meaning. The platform bundle accepts no overrides. |
| `spec.values.machine` | string | No | Name of a declared [Machine](machine.md), including a standalone host. The chart determines whether this affects Pod placement. |
| `spec.digest` | string | Platform only | OCI manifest digest of the platform bundle. Required for `Application/chomage` and forbidden on ordinary applications, even as an empty string. |

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: welcome
spec:
  package: http
  version: 1.0.0
  values:
    message: Hello from Git
```

## Reserved Application

Installation requires an Application with both name and package set to `chomage`. The version identifies the release. The digest selects the exact bundle at `<registry>/releases/chomage` and consists of `sha256:` followed by 64 lowercase hexadecimal digits. Changing the version alone leaves the selected bundle unchanged.

The digest below is illustrative.

```yaml
apiVersion: chomage.dev/v1
kind: Application
metadata:
  name: chomage
spec:
  package: chomage
  version: 1.4.0
  digest: sha256:3123b628d1f74f01a8a5306c4846697a80f6c099d8cf80ddc0aae7dca5ec989c
```

## Status

| Field | Type | Meaning |
| --- | --- | --- |
| `status.observedGeneration` | integer | Application generation evaluated by the controller. |
| `status.conditions` | list of objects | The [Ready condition](README.md#status-conditions) reports HelmRelease health for an ordinary application or digest selection for the platform. |

For an ordinary application, `Ready=True` with `ReleaseReady` means the matching HelmRelease is ready at its current generation. `ReleaseRejected` means a write was refused. `ReleaseWriteUnconfirmed` means its outcome is unknown.

For the platform, `SourceReconciled` confirms digest selection only. `BootstrapManaged` leaves selection to bootstrap. `AwaitingDelegation` indicates missing permissions. `WaitingForGit` indicates an unconfirmed sync. [Rollout health](../gitops.md#operator) is checked separately.
