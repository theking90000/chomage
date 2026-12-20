# Registry

A Registry names an OCI repository prefix and its optional pull credential.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.repository` | string | Yes | Registry host with an optional port and path prefix, without a scheme, tag or digest. For example, `registry.example.org:5000/team/chomage`. |
| `spec.credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omission selects anonymous pulls. |

An [Application](application.md) selects the registry by name and appends `spec.package.name` to this prefix. Several registries can share a host and use different credentials.

## Trust and access

Run `chomage` after declaring a Registry. Bootstrap approves the repository prefix and prepares any private login before the first Application uses it. Treat every declared Registry as available to ordinary Applications. Use a read-only token scoped to packages those workloads may access. A workload can read a pull Secret mounted into its Pod.

Bootstrap projects credential rotations and withdraws approvals and logins for removed Registries. An existing approval is pinned to its repository and credential reference. To switch either, declare a new Registry, run bootstrap, then move the Applications. A change to the platform source requires [separate review](../gitops.md#platform-updates).

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Registry
metadata:
  name: chomage
spec:
  repository: ghcr.io/theking90000/chomage
```
