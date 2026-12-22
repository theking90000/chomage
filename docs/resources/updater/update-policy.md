# UpdatePolicy

An UpdatePolicy determines how one or more [Applications](../core/application.md) receive updates.

The [updater](../../applications/updater.md) checks each Application’s [Registry](../core/registry.md) for new releases. If you enable automatic updates, the updater asks the [editor](../../applications/editor.md) to commit the new version and digest to Git. The update then follows the same path as an edit you make yourself.

## Example

```yaml
apiVersion: updater.chomage.dev/v1
kind: UpdatePolicy
metadata:
  name: welcome-updates
spec:
  applications: [welcome]
  track:
    semver: minor
  interval: 12h
  mode: Automatic
```

With `welcome` at version `1.0.0`, the updater checks every 12 hours for the latest stable release in the `1.x` series.

## [Spec](../../../applications/updater/crds/updatepolicies.yaml)

The first four fields are required.

| Field | Type | Description |
| --- | --- | --- |
| `applications` | list of strings | Names of the Applications to follow. Each Application can belong to one policy. |
| `track` | object | A semantic version constraint or an OCI tag. |
| `interval` | string | Time between checks, such as `10m` or `12h`. |
| `mode` | string | `Notify` reports available updates. `Automatic` also requests the change in Git. Isolated Applications require `Notify`. |
| `allowPlatformUpdate` | boolean | Allow the updater to request changes to the Chomage version and digest in Git. Defaults to `false`. |

### Release selection

Choose one track. The updater evaluates it separately for each Application.

| Track | Eligible artifact |
| --- | --- |
| `semver: patch` | Highest stable version in the current major and minor |
| `semver: minor` | Highest stable version in the current major |
| `semver: stable` | Highest stable version across all majors |
| `semver: "1.x"` or `semver: ">=1.4.0 <2.0.0"` | Highest stable version satisfying the range |
| `tag: main` | Artifact currently selected by this OCI tag, including new digests of the same version |

Automatic updates require the current release to be ready and the editor to have write access to the repository. To pause updates, switch to `Notify` or remove the policy. The versions and digests already in Git stay in place.

Anyone who can change an automatic policy can influence which code runs in the affected applications.

## Platform authority

To let the updater select a new Chomage release in Git, set `allowPlatformUpdate` to `true` on the automatic policy that includes `chomage`.

```yaml
apiVersion: updater.chomage.dev/v1
kind: UpdatePolicy
metadata:
  name: chomage
spec:
  applications: [chomage]
  track:
    semver: patch
  interval: 12h
  mode: Automatic
  allowPlatformUpdate: true
```

Edit this permission directly in Git. Remove `allowPlatformUpdate` when switching to `Notify` or removing `chomage` from the policy. Run `chomage` to grant or revoke the permission, including after deleting the policy.

By default, you still run `chomage` to deploy the selected release. To let the operator deploy it, enable [`Cluster.spec.operator.selfUpdate`](../core/cluster.md#spec) and run `chomage`.

The selected bundle includes the [editor](../../applications/editor.md), which can write to your private repository. Review who can select a bundle before delegating deployment.

## Status

`status.applications` reports the current and available versions and digests for each Application. `Published` confirms that the editor committed the change. Check the [Application’s status](../core/application.md#status) to see whether it has been deployed.
