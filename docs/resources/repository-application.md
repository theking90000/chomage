# RepositoryApplication

A RepositoryApplication declares a Helm release with read or write access to the private instance repository. An instance can have at most one such release. It runs in `chomage-repository`.

`metadata.name` names the release and its runtime service account. It must be unique across both application kinds and at most 48 characters long. Reserved names are `default`, `chomage-install`, `chomage`, `chomage-operator` and `chomage-crds`.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.package` | object | Yes | OCI package location. |
| `spec.package.registry` | string | Yes | Name of the [Registry](registry.md) that supplies the repository prefix and optional pull credential. |
| `spec.package.name` | string | Yes | Path relative to that prefix, including any subdirectories. Omit the scheme, tag and digest. |
| `spec.version` | string | Yes | Exact chart version in `X.Y.Z` form with an optional prerelease suffix. Maximum 128 characters, without a leading `v`. |
| `spec.access` | string | Yes | `read` supplies the `git-reader` credential. `write` also supplies the separate `git-writer` credential for pushes. |
| `spec.chartDigest` | string | Yes | OCI manifest digest of the Helm chart. |
| `spec.values` | object | Yes in Git | Restricted chart settings. The CRD accepts an open object, but instance validation requires a pinned image and permits only the settings below. |

### Chart values

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.values.image.repository` | string | Yes | Registry-qualified image path without scheme, tag or digest. Maximum 255 characters. |
| `spec.values.image.digest` | string | Yes | OCI digest of the container image. Both digests use `sha256:` followed by 64 lowercase hexadecimal digits. |
| `spec.values.resources` | object | For delivery | Container resource requests and limits. The chart defines supported quantities. |
| `spec.values.resources.requests.memory` | string | For delivery | Explicit memory request for the placement check, in whole positive mebibytes such as `32Mi`. |
| `spec.values.scratchSize` | string | No | Size of the temporary working volume. The dashboard chart defaults to `128Mi`. |
| `spec.values.tolerateControlPlane` | boolean | No | Allows placement on a control plane. Defaults to `false`, which requires a worker. |

The platform supplies the Git credentials, binding and pull secrets. **Removing the declaration leaves the protected release and Git grant in place.** Revocation requires [separate review](../gitops.md#repository-access).

## Example

The chart and image digests are illustrative. The [dashboard chart](../../applications/chomage/dashboard/chart/values.yaml) supplies the remaining resource defaults.

```yaml
apiVersion: chomage.dev/v1
kind: RepositoryApplication
metadata:
  name: console
spec:
  package:
    registry: chomage
    name: charts/console
  version: 1.0.0
  access: read
  chartDigest: sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  values:
    image:
      repository: ghcr.io/theking90000/chomage/images/console
      digest: sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
    resources:
      requests:
        memory: 32Mi
```
