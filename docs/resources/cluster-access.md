# ClusterAccess

ClusterAccess specifies which control plane APIs a [NetworkMember](network-member.md#example) can reach over the cluster’s management network.

The API still authenticates the client and checks its permissions. Use [KubernetesAccess](kubernetes-access.md) to specify what the client can do in Kubernetes.

Run `chomage` to apply changes to the Talos firewall. If you remove a grant, the peer retains any access it has through other grants or cluster membership.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: ClusterAccess
metadata:
  name: laptop-api
spec:
  cluster: workshop
  networkMember: laptop
  apis: [kubernetes]
```

Once the CLI applies this grant, `laptop` can reach the Kubernetes API at the control plane’s private address.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `cluster` | string | Yes | Name of the [Cluster](cluster.md). |
| `networkMember` | string | Yes | Name of a peer on the management network. Access covers only the peer’s private address. |
| `apis` | list of strings | Yes | One or both of `kubernetes` (TCP 6443) and `talos` (TCP 50000). |
