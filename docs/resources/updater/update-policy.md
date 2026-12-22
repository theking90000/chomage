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

All four fields are required.

| Field | Type | Description |
| --- | --- | --- |
| `applications` | list of strings | Names of the Applications to follow. Each Application can belong to one policy. |
| `track` | object | A semantic version constraint or an OCI tag. |
| `interval` | string | Time between checks, such as `10m` or `12h`. |
| `mode` | string | `Notify` reports available updates. `Automatic` also requests the change in Git. Isolated Applications and Applications with an [ApplicationAPI](../core/application-api.md) require `Notify`. |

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

Two independent [Cluster](../core/cluster.md#spec) settings control how Chomage updates itself.

- `spec.updater.platform` lets the updater request a new version and digest in Git.
- `spec.operator.selfUpdate` lets the operator apply the digest selected in Git.

The selected bundle includes the [editor](../../applications/editor.md), which can write to your private repository. Review who can select a bundle before delegating deployment.

Both settings default to `false`. Run `chomage` to grant or revoke either permission. With only the first enabled, you still run `chomage` to deploy the selected release.

## Status

`status.applications` reports the current and available versions and digests for each Application. `Published` confirms that the editor committed the change. Check the [Application’s status](../core/application.md#status) to see whether it has been deployed.
