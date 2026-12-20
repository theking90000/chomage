# Registry

A Registry names an OCI repository prefix and its optional pull credential.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.repository` | string | Yes | Registry host with an optional port and path prefix, without a scheme, tag or digest. For example, `registry.example.org:5000/team/chomage`. |
| `spec.credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omission selects anonymous pulls. |

An [Application](application.md) selects the registry by name and appends `spec.package.name` to this prefix. Several registries can share a host and use different credentials.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```
