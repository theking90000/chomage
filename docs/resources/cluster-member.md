# ClusterMember

A ClusterMember assigns a [Machine](machine.md) a role in the [Cluster](cluster.md). Each machine can have at most one role.

When you run `chomage`, the CLI enrolls the machine using its private address on the cluster’s management network. The first control plane establishes the cluster. Subsequent control planes and workers join it.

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

The [NetworkMember for `beacon`](network-member.md#example) gives it an address on `backbone`. The CLI needs a reachable WireGuard endpoint on at least one control plane.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `machine` | string | Yes | Name of the Machine. |
| `role` | string | Yes | `controlplane` runs the Kubernetes control plane and participates in etcd. A `worker` runs workloads without joining etcd. |
