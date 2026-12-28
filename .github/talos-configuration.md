# TalosConfiguration

**Design proposal.** An operator selects the Talos identity and machine
type independently of the disk, provisioning connection and WireGuard
peers. [TalosEnrollment](talos-enrollment.md) consumes the resulting
native configuration and owns the writes to the machine.

Each arrow follows a reference in the inventory.

```text
TalosEnrollment "beacon"
    |
    +-- machine ------------> Machine "beacon"
    +-- network.member -----> NetworkMember "beacon-backbone"
    +-- network.accessFrom -> NetworkMember "laptop"
    +-- configuration ------> TalosConfiguration "beacon-os"
                                  |
                                  +-- cluster --> Cluster "harbor"
```

## Declaration

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosConfiguration
metadata:
  name: beacon-os
spec:
  cluster: harbor
  type: controlplane
```

The operator owns this cluster-scoped declaration. Both fields are
required. `cluster` names a [Cluster](cluster.md) in the same inventory.
`type` selects the native Talos machine type, `controlplane` or `worker`.
This example uses `controlplane` to let the machine issue Talos API
certificates while Kubernetes and etcd are disabled.

The [Talos machine type](https://github.com/siderolabs/talos/blob/e3d06c54ff647f9d532478881b710e6d02f25853/pkg/machinery/config/types/v1alpha1/v1alpha1_validation.go#L149-L189)
determines which secrets can reach a host. A control plane requires the
Talos CA signing key. A worker must receive only the public CA certificate
and needs a reachable issuer. Never promote a worker to obtain access.

## What enrollment consumes

The reconciler maintains only the TalosConfiguration definition. It
converges when Resources serves the expected schema. Enrollment can then
read the selected configuration without waiting for a status update.

The proposed reader in the TalosConfiguration package has this signature.

```go
func Current(ctx context.Context, name string) ([]byte, error)
```

It returns a stream of native Talos YAML documents in the caller's
process. The caller owns the bytes and clears them after use.
No plaintext configuration is published in Resources.

```text
TalosConfiguration + Cluster + referenced Credentials
                          |
                  Current(ctx, name)
                          |
                 native Talos documents
                          |
                          v
Machine observations --> Enrollment <-- current member view and key
                          |
                  validate and compare
                          |
                     Talos API
```

The reader fetches both declarations from Resources on each call.
It resolves required values with
[`credentials.Resolve(ctx, ref)`](../packages/credentials/credentials.go)
using the caller's age identities. It checks the inputs and uses the
[Talos library](talos.md) for native encoding. The same inputs must give
equivalent documents across runs. Clear intermediate secrets and omit
their contents from diagnostics.

| Owner | Contribution to the final configuration |
|---|---|
| TalosConfiguration | One native `v1alpha1` root with the machine type, trustd token and role-appropriate CA material, plus the cluster discovery identity. |
| TalosEnrollment | Verified installation target and image, physical uplink, WireGuard interface, routes and management access for this machine. |

Enrollment adds the host's private address to the certificate names in
the existing root. It must preserve the identity supplied by the reader.
[`talos.Build`](../packages/talos/config.go) combines distinct documents
and rejects competing roots. Validate the final configuration before
applying any change. Only enrollment opens a connection to the machine.

## Freshness and failure

Recheck the declarations and resolved inputs before returning the
configuration. If the Cluster changes during a read, discard the result.
Enrollment reads again before dispatch and discards a plan based on
different inputs. A change to a Credential can matter even if the
TalosConfiguration declaration is unchanged.

A missing or terminating dependency, invalid material or denied read
returns no configuration. Identify the operation and resource in the
error. Enrollment preserves the host and continues with independent
targets. Deleting a configuration cannot authorize erasure.

## Access boundary

Resolving the CA pair gives the process its signing key, even when the
resulting worker configuration contains only the certificate. Restrict
that operation to a caller trusted to issue certificates. An observer
connecting to an installed host needs its own client credentials and
the public CA certificate. It should never need to render a control
plane configuration just to open a connection.
