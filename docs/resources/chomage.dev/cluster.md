# Cluster

Cluster defines the Talos identity and management connection shared by [TalosConfigurations](../talos.chomage.dev/talos-configuration.md). Configurations reference `metadata.name`. Talos identifies the cluster by `spec.id`.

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

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `id` | `string` | Required. Talos cluster identifier. |
| `accessFrom` | `string` | Required. Name of the [NetworkMember](../networking.chomage.dev/network-member.md) used for Talos and Kubernetes API access. |
| `secret` | `string` | Required. [Credential](../credentials.chomage.dev/credential.md) name for the Talos cluster secret. |
| `trustdToken` | `string` | Required. Credential name for the Talos trustd token. |
| `talosCA` | `string` | Required. Credential name for the Talos CA certificate and signing key. |

## Management access

```text
Cluster/grove
  +-- accessFrom --> NetworkMember/desk
                          |
                          +--> cedar
                          +--> pine
```

The management member must share a network with the enrolled machines. No [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) may claim it as its own member.

[API definition](../../../packages/talos/crds/clusters.yaml)
