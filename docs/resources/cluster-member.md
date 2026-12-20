# ClusterMember

A ClusterMember assigns a machine a role in the instance's [Cluster](cluster.md). Each machine can have at most one assignment.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.machine` | string | Yes | Name of the [Machine](machine.md) that takes the role. |
| `spec.role` | string | Yes | `controlplane` runs the Kubernetes control plane and participates in etcd. `worker` runs workloads without joining etcd. |

An instance with any assigned roles requires at least one control plane. Each installed member uses its private address on the cluster's management network. At least one control plane needs a reachable WireGuard endpoint.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata:
  name: beacon
spec:
  machine: beacon
  role: controlplane
```
