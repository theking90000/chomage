# Registry

A Registry names an OCI repository prefix and its optional pull credential.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.repository` | string | Yes | Registry host with an optional port and path prefix, without a scheme, tag or digest. For example, `registry.example.org:5000/team/chomage`. |
| `spec.credential` | string | No | Name of a [Key](key.md) of type `registry` for the same host and port. Omission selects anonymous pulls. |

An [Application](application.md) selects the registry by name and appends `spec.package.name` to this prefix. Several registries can share a host and use different credentials.

## Trust and access

Run `chomage` after declaring a Registry. Bootstrap approves the repository prefix and prepares any private login before the first Application uses it. Treat every declared Registry as available to ordinary Applications. Use a read-only token scoped to the approved packages. The chart login stays in the declaration namespace for Flux and the updater. For private workload images, arrange a separate [image pull Secret](https://kubernetes.io/docs/concepts/containers/images/#specifying-imagepullsecrets-on-a-pod) in the target namespace and reference it through chart values. Keep plaintext credentials out of Git.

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

## Status

The updater reports a `Ready` condition even when no Application uses the Registry. Compare `status.observedGeneration` with `metadata.generation`. The check covers local approval, ownership and the format and host of a required login. A successful check does not establish remote reachability, authentication or chart availability.

| Ready | Reason | Action |
| --- | --- | --- |
| `True` | `RegistryApproved` | Bootstrap approval and any required local login passed verification. |
| `False` | `RegistryUnapproved` | Review the repository and credential in Git, check `chomage --plan` and run `chomage` to approve a new Registry. |
| `False` | `CredentialsMissing`, `CredentialsInvalid` | Check the declared login and bootstrap projection. |
| `False` | `RegistryInvalid`, `RegistryOwnershipConflict`, `ApprovalOwnershipConflict` | Check the declaration, Flux ownership and bootstrap resources before attempting a repair. |
| `Unknown` | `ApprovalReadFailed`, `CredentialsReadFailed` | The updater will retry. Check read access if the condition persists. |

Registry changes trigger a fresh check. The updater also rechecks bootstrap resources by name every 30 seconds. Unchanged observations leave status untouched.
