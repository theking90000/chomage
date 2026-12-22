# ClusterMember

A ClusterMember declares that a [Machine](machine.md) belongs to the [Cluster](cluster.md).

Run `chomage` to enroll the machine. The first control plane establishes the cluster. Additional machines join it as control planes or workers.

## Example

This declaration makes `beacon` a control plane.

```yaml
apiVersion: chomage.dev/v1
kind: ClusterMember
metadata:
  name: beacon
spec:
  machine: beacon
  role: controlplane
```

Each cluster member needs an address on the management network. `beacon` gets its address from its [membership in `backbone`](../networking/network-member.md#example).

## [Spec](../../../applications/core/crds/clustermembers.yaml)

Declare at most one ClusterMember per machine. At least one control plane must have a reachable WireGuard endpoint.

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `machine` | string | Yes | Name of the Machine. |
| `role` | string | Yes | `controlplane` runs the Kubernetes control plane and participates in etcd. A `worker` runs workloads without joining etcd. |
