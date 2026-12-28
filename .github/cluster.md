# Cluster

A [Cluster](../packages/talos/crds/clusters.yaml) declares the Talos
identity shared by its machines. The operator can declare it before
any machine boots and recover it from a different workstation.

```text
TalosConfiguration "beacon-os" ---+
                                  +--> Cluster "harbor"
TalosConfiguration "quay-os" -----+       |
                                          +-- id
                                          +-- accessFrom --> NetworkMember "laptop"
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
  accessFrom: laptop
  id: 2Q5PVnBhK8c9r3qWJv8E5cRXywOTKlLjjDQ8Zuwc7vU=
  secret: harbor-secret
  trustdToken: harbor-trustd
  talosCA: harbor-ca
```

All five fields are required. `metadata.name` selects the Cluster in this
inventory. `spec.id` is the Talos cluster ID. Preserve it across rebuilds.
`spec.accessFrom` names the management [NetworkMember](network.md) for
Talos and Kubernetes. Reserve it for management on the cluster's dedicated
network. It cannot also be assigned to an enrolled machine.
The other three fields name [Credentials](credentials.md) in the same
inventory.

To migrate, move `network.accessFrom` from the enrollments to
`Cluster.spec.accessFrom` and remove `network.kubernetesClients`.
Each enrollment keeps its own `network.member`. The control planes allow
TCP 6443 from every routed member of this network.

| Field | Value after decryption |
|---|---|
| `secret` | Talos cluster secret, the base64 text encoding 32 bytes. |
| `trustdToken` | The Talos trustd token, six lowercase letters or digits, a dot and sixteen lowercase letters or digits. |
| `talosCA` | The native `certs.os` YAML value from the Talos secrets bundle. Its `crt` and `key` fields hold the base64-encoded PEM certificate and signing key. |

[`talos.Current`](talos-configuration.md#read-a-configuration) trims
surrounding whitespace from the secret and token. Supply the CA pair
as one YAML document with `crt` and `key` at the top level.

These are the [Talos 1.15.0 generation inputs](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/config/generate/secrets/bundle.go#L390-L475)
with Kubernetes and etcd disabled. The operator supplies them and preserves
the encrypted values and recovery identities independently of Resources.
Losing access to an existing secret must never generate a replacement.

## Ownership

The [Talos reconciler](talos.md#resource-definitions) maintains the
Cluster definition. The operator owns each declaration. A Cluster has
no membership list or status.

Each [TalosConfiguration](talos-configuration.md) selects one Cluster.
For example, `beacon-os` and `quay-os` can use different machine types
while sharing `harbor`. Adding either configuration leaves `harbor`
unchanged. [TalosEnrollment](talos-enrollment.md) checks for competing
claims on a machine before contacting hosts.

Removing a Cluster leaves its machines and Credentials intact. Consumers
report the missing dependency. Changing a reference cannot authorize
moving an installed machine to a different cluster or replacing its CA.
