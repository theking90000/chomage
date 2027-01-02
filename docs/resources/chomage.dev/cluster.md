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

`chomage.dev/v1` · Cluster scope · `clusters`

| Field | Type | Contract |
| --- | --- | --- |
| `accessFrom` | string | Name of the [NetworkMember](../networking.chomage.dev/network-member.md) used for Talos and Kubernetes API access. Required · min length `1` · max length `253` |
| `id` | string | Talos cluster identifier. Required · min length `1` |
| `secret` | string | [Credential](../credentials.chomage.dev/credential.md) name for the Talos cluster secret. Required · min length `1` · max length `253` |
| `trustdToken` | string | Credential name for the Talos trustd token. Required · min length `1` · max length `253` |
| `talosCA` | string | Credential name for the Talos CA certificate and signing key. Required · min length `1` · max length `253` |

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

To keep a machine in the cluster, [move it to a worker role](../talos.chomage.dev/talos-enrollment.md#move-a-control-plane-to-a-worker). Deleting its enrollment leaves the etcd member in place and can block reconciliation.

[API definition](../../../packages/talos/crds/clusters.yaml)
