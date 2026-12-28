# TalosConfiguration

A [TalosConfiguration](../packages/talos/crds/talosconfigurations.yaml)
selects a Talos cluster and machine type. [TalosEnrollment](talos-enrollment.md)
references it alongside the machine and WireGuard peers.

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
Talos CA signing key. A worker receives the public CA certificate and
generates its own private key. Its [Talos controller](https://github.com/siderolabs/talos/blob/e3d06c54ff647f9d532478881b710e6d02f25853/internal/app/machined/pkg/controllers/secrets/api.go#L353-L435)
uses the token to request a server certificate from `trustd`. This affects
when the worker can serve the API. It imposes no installation order.

The [Talos reconciler](talos.md#resource-definitions) maintains both
definitions. It does not render configurations or write status.

## Read a configuration

[`talos.Current`](../packages/talos/current.go) renders a named configuration
on demand using the caller's Resources access and age identities.

```go
documents, err := talos.Current(ctx, "beacon-os")
if err != nil {
    return err
}
defer clear(documents)
```

The result contains two native YAML documents, the `v1alpha1` machine
configuration and `DiscoveryIdentityConfig`. The caller owns the bytes.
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
using the caller's age identities. The [renderer](../packages/talos/render.go)
checks the Talos CA certificate and matching private key, includes the
key only for a control plane and validates the encoded documents locally.
It generates no credentials, installation instructions or network settings.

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

Before returning, `Current` resolves the three Credentials again and
compares their plaintext. It also checks the UID and resource version
of both declarations. A change discards the result. These reads cannot
lock the inventory. Enrollment must read again before dispatch and
discard a plan based on different inputs.

A missing or terminating dependency, invalid material or denied read
returns no configuration. Identify the operation and resource in the
error. Enrollment preserves the host and continues with independent
targets. Deleting a configuration cannot authorize erasure.

## Access boundary

Resolving the CA pair gives the process its signing key, even when the
resulting worker configuration contains only the certificate. Restrict
that operation to a caller trusted to issue certificates. Enrollment uses
[`talos.ClientTLS`](../packages/talos/auth.go) to issue its own client
certificate for the selected cluster. Other callers with independently
supplied TLS credentials can use `talos.NewClient` directly.
