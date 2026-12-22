# ClusterAccess

ClusterAccess lets a [member of the management network](network-member.md) connect to the cluster’s Kubernetes or Talos API.

Run `chomage` to apply changes to the Talos firewall. Removing a grant leaves any access through other grants or cluster membership intact.

## Example

```yaml
apiVersion: networking.chomage.dev/v1
kind: ClusterAccess
metadata:
  name: laptop-api
spec:
  cluster: workshop
  networkMember: laptop
  apis: [kubernetes]
```

This grant lets Alice reach the Kubernetes API from her laptop. Her [KubernetesAccess](../core/kubernetes-access.md#example) determines what she can do once she authenticates.

## [Spec](../../../applications/networking/crds/clusteraccesses.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `cluster` | string | Yes | Name of the [Cluster](../core/cluster.md). |
| `networkMember` | string | Yes | Name of a peer on the management network. Access covers only the peer’s private address. |
| `apis` | list of strings | Yes | One or both of `kubernetes` (TCP 6443) and `talos` (TCP 50000). |
