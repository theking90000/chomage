# Cluster

Cluster defines the Talos identity and management connection shared by [TalosConfigurations](../talos.chomage.dev/talos-configuration.md). Configurations reference `metadata.name`. Talos identifies the cluster by `spec.id`.

```yaml
apiVersion: chomage.dev/v1
kind: Cluster
metadata:
  name: prod
spec:
  accessFrom: workstation
  id: "<Talos cluster ID>"
  secret: prod-secret
  trustdToken: prod-trust
  talosCA: prod-talos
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
Cluster/prod
  +-- accessFrom --> NetworkMember/workstation
                          |
                          +--> node01
                          +--> node02
```

The management member must share a network with the enrolled machines. No [TalosEnrollment](../talos.chomage.dev/talos-enrollment.md) may claim it as its own member.

## Control plane scale-down

Chomage does not yet support scaling down the control plane. Support is planned. Removing a control plane node from Git does not remove its etcd membership and can block reconciliation.

[API definition](../../../packages/talos/crds/clusters.yaml)
