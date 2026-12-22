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
| `mode` | string | `Notify` reports available updates. `Automatic` also requests the change in Git. Isolated Applications require `Notify`. |

### Release selection

Choose one track. Flux evaluates it separately for each Application.

| Track | Eligible artifact |
| --- | --- |
| `semver: patch` | Highest stable version in the current major and minor |
| `semver: minor` | Highest stable version in the current major |
| `semver: stable` | Highest stable version across all majors |
| `semver: "1.x"` or `semver: ">=1.4.0 <2.0.0"` | Highest stable version satisfying the range |
| `tag: main` | Artifact currently selected by this OCI tag, including new digests of the same version |

Flux applies [semantic version constraints](https://fluxcd.io/flux/components/image/imagepolicies/#semver) to stable tags such as `1.2.3`. When you follow a tag such as `main`, the updater reads the version from the release metadata. A new build can change the digest alone or both the version and the digest.

The updater keeps the current pin if it can’t verify the selected release, if the version is older or if the digest of a pinned stable tag has changed. It reports the reason in the policy’s status and checks again on the next reconciliation.

Automatic updates require the current release to be ready and the editor to have write access to the repository. To pause updates, switch to `Notify` or remove the policy. The versions and digests already in Git stay in place.

Anyone who can change an automatic policy can influence which code runs in the affected applications.

## Platform authority

To let the updater select a new Chomage release in Git, include `chomage` in an automatic UpdatePolicy.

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
```

Commit and push the policy, then run `chomage` to grant the updater permission to change the version and digest of `Application/chomage` in Git.

To revoke the permission, switch to `Notify`, remove `chomage` from the policy or delete the policy. Commit and push the change, then run `chomage` again.

By default, you still run `chomage` to deploy the selected release. To let the operator deploy it, enable [`Cluster.spec.operator.selfUpdate`](../core/cluster.md#spec) and run `chomage`.

The official distribution includes the [editor](../../applications/editor.md), which can write to your private repository. Review who can select a bundle before delegating deployment.

## Status

`status.applications` reports the current and available versions and digests for each Application. `Published` confirms that the editor committed the change. Check the [Application’s status](../core/application.md#status) to see whether it has been deployed.

If an automatic update is ready to publish and the editor is unavailable, the updater reports `EditorUnavailable`. It keeps the available version and digest in status and retries automatically. `Notify` works without the editor.
