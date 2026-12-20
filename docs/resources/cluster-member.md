# ClusterMember

A ClusterMember assigns one machine a role in the Kubernetes cluster. Its name identifies the assignment. Each machine can have at most one assignment.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.cluster` | string | Yes | Name of the instance's [Cluster](cluster.md). |
| `spec.machine` | string | Yes | Name of the [Machine](machine.md) that takes the role. |
| `spec.role` | string | Yes | `controlplane` runs the Kubernetes control plane and participates in etcd. `worker` runs workloads without joining etcd. |

An instance with any assigned roles requires at least one control plane. Installation requires a management network address for each member and a reachable WireGuard endpoint on at least one control plane.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata:
  name: beacon-workshop
spec:
  cluster: workshop
  machine: beacon
  role: controlplane
```
