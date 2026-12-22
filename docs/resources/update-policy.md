# UpdatePolicy

An UpdatePolicy specifies which releases to follow for one or more [Applications](application.md) and whether to update them automatically.

The updater checks each Application’s [Registry](registry.md) for eligible releases. In `Notify` mode, it reports available updates in the policy’s status. In `Automatic` mode, it also asks the [editor](../../applications/chomage/editor/README.md) to commit the new version and digest to Git. The update then follows the same path as an edit you make yourself.

## Example

```yaml
apiVersion: chomage.dev/v1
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

## Spec

All four fields are required.

| Field | Type | Description |
| --- | --- | --- |
| `applications` | list of strings | Names of the Applications to follow. Each Application can belong to one policy. |
| `track` | object | A semantic version constraint or an OCI tag. |
| `interval` | string | Time between checks, such as `10m` or `12h`. |
| `mode` | string | `Notify` or `Automatic`. Isolated Applications require `Notify`. |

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

Grant permission to change automatic policies only to clients you trust to choose the code that runs in the target namespaces.

## Platform authority

For Chomage itself, two [Cluster](cluster.md#spec) settings control how far an automatic update proceeds.

- `spec.updater.platform` lets the updater request a new version and digest in Git.
- `spec.operator.selfUpdate` lets the operator apply the digest selected in Git.

Both default to `false`. Run `chomage` to grant or revoke either permission. With only the first enabled, you still run `chomage` to deploy the selected release.

## Status

`status.applications` reports the current and available versions and digests for each Application. `Published` confirms that the editor committed the change. Check the [Application’s status](application.md#status) to see whether it has been deployed.
