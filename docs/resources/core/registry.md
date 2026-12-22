# Registry

A Registry is a source of OCI packages. Several [Applications](application.md) can share the same Registry.

Run `chomage` to approve the Registry. Flux can then pull charts from it and the updater can check for new releases.

**Approval covers all charts under the repository prefix, including future releases.** When you declare an [Application](application.md), Flux can install the [resource definitions it supplies](application.md#resources-supplied-by-an-application) across the cluster. Choose a prefix you trust for that purpose.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```

For the [`welcome` Application](application.md#example), Chomage combines the repository prefix with `charts/http`. Flux pulls the chart from `ghcr.io/theking90000/chomage/charts/http`.

## [Spec](../../../applications/core/crds/registries.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `repository` | string | Yes | Registry host with an optional port and path prefix, without a scheme, tag or digest. |
| `credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omit for anonymous pulls. |

Every ordinary Application can use an approved Registry. Use a read-only credential scoped to the packages you intend to share. Configure [private container image pulls](https://kubernetes.io/docs/concepts/containers/images/#specifying-imagepullsecrets-on-a-pod) separately through the chart.

Approval covers the repository prefix and the credential reference. To change either, declare a new Registry and approve it before switching Applications. To rotate the credential under the same Key or withdraw a Registry, update Git and run `chomage`.

## Status

The updater checks each Registry even when no Application uses it. `Ready=True` means the repository is approved and any required credentials have passed the updater’s local checks. The registry can still be unreachable or deny access to a particular package.
