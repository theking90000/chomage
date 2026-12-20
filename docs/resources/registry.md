# Registry

A Registry defines the common OCI repository prefix for Chomage release bundles, Helm charts and container images.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.repository` | string | Yes | Registry host, optional port and repository prefix, without a scheme, tag or digest. For example, `registry.example.org:5000/team/chomage`. |
| `spec.credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omission selects anonymous pulls. |

The platform bundle lives under `<repository>/releases/chomage`, charts under `<repository>/charts` and the operator image under `<repository>/images/operator`.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```
