# Cluster

A [Cluster](../packages/talos/crds/clusters.yaml) declares the Talos
identity shared by its machines. The operator can declare it before
any machine boots and recover it from a different workstation.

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
| `trustdToken` | The Talos trustd token, six lowercase letters or digits, a dot and sixteen lowercase letters or digits. |
| `talosCA` | The native `certs.os` YAML value from the Talos secrets bundle. Its `crt` and `key` fields hold the base64-encoded PEM certificate and signing key. |

[`talos.Current`](talos-configuration.md#read-a-configuration) trims
surrounding whitespace from the secret and token. Supply the CA pair
as one YAML document with `crt` and `key` at the top level.

These are the [Talos 1.14.8 generation inputs](https://github.com/siderolabs/talos/blob/e3d06c54ff647f9d532478881b710e6d02f25853/pkg/machinery/config/generate/secrets/bundle.go#L474-L565)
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
unchanged. The [enrollment plan](talos-enrollment.md) assigns the check
for competing claims on a machine to TalosEnrollment.

Removing a Cluster leaves its machines and Credentials intact. Consumers
report the missing dependency. Changing a reference cannot authorize
moving an installed machine to a different cluster or replacing its CA.
