# Cluster

A Cluster gives a group of Talos machines a shared identity. It also names the private connection you use to manage them.

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: grove
spec:
  accessFrom: desk
  id: "<Talos cluster ID>"
  secret: grove-secret
  trustdToken: grove-trust
  talosCA: grove-talos
```

`metadata.name` is the name other Chomage resources use to refer to the cluster. `spec.id` is the Talos cluster identifier.

```text
TalosConfiguration
  "control" --+
              +--> Cluster "grove"
  "worker" ---+
```

| Field | Meaning |
| --- | --- |
| `id` | Talos cluster identifier shared by all machines in the cluster. |
| `accessFrom` | Name of the [NetworkMember](../networking.chomage.dev/network-member.md) used to manage the cluster. Reserve this member for management. |
| `secret` | Name of the [Credential](../credentials.chomage.dev/credential.md) containing the Talos cluster secret. |
| `trustdToken` | Name of the Credential containing the token machines use to authenticate with the Talos trust service. |
| `talosCA` | Name of the Credential containing the certificate and signing key used to issue Talos certificates. |

Each [TalosConfiguration](../talos.chomage.dev/talos-configuration.md) refers to the same Cluster by name. A [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) assigns one of those configurations to a machine.

[API definition](../../../packages/talos/crds/clusters.yaml)
