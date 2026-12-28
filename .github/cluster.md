# Cluster

**Design proposal.** An operator should be able to enroll a second machine
in the same Talos cluster as the first, even from a new workstation.
Declare the shared identity once. A cluster can exist before any machine boots.

```text
TalosConfiguration "beacon-os" ---+
                                  +--> Cluster "harbor"
TalosConfiguration "quay-os" -----+       |
                                          +-- id
                                          +-- secret ------> Credential "harbor-secret"
                                          +-- trustdToken -> Credential "harbor-trustd"
                                          +-- talosCA -----> Credential "harbor-ca"
```

## Declaration

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: harbor
spec:
  id: 2Q5PVnBhK8c9r3qWJv8E5cRXywOTKlLjjDQ8Zuwc7vU=
  secret: harbor-secret
  trustdToken: harbor-trustd
  talosCA: harbor-ca
```

All four fields are required. `metadata.name` selects the Cluster in this
inventory. `spec.id` is the Talos cluster ID. Preserve it across rebuilds.
The other three fields name [Credentials](credentials.md) in the same
inventory.

| Field | Value after decryption |
|---|---|
| `secret` | Talos cluster secret, the base64 text encoding 32 bytes. |
| `trustdToken` | The Talos trustd token used to establish machine trust. |
| `talosCA` | The native `certs.os` YAML value from the Talos secrets bundle, with `crt` and `key` for the CA certificate and signing key. |

These are the [Talos 1.14.8 generation inputs](https://github.com/siderolabs/talos/blob/e3d06c54ff647f9d532478881b710e6d02f25853/pkg/machinery/config/generate/secrets/bundle.go#L474-L565)
with Kubernetes and etcd disabled. The operator supplies them and preserves
the encrypted values and recovery identities independently of Resources.
Losing access to an existing secret must never generate a replacement.

## Ownership

Like [Machine](machine.md), Cluster maintains only its cluster-scoped
definition. The operator owns each declaration. The definition converges
when the API serves the expected schema. Cluster needs no decryption
access, membership list, status or connection to a host.

Each [TalosConfiguration](talos-configuration.md) selects one Cluster.
For example, `beacon-os` and `quay-os` can use different machine types
while sharing `harbor`. Adding either configuration leaves `harbor`
unchanged. [TalosEnrollment](talos-enrollment.md) checks that only one
enrollment claims a given machine.

Removing a Cluster leaves its machines and Credentials intact. Consumers
report the missing dependency. Changing a reference cannot authorize
moving an installed machine to a different cluster or replacing its CA.
