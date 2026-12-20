# ClusterAccess

A ClusterAccess permits one peer to connect to selected control plane APIs. The grant covers network traffic only. API authentication and authorization still apply. Use [KubernetesAccess](kubernetes-access.md) to grant a client permissions and export its kubeconfig.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.cluster` | string | Yes | Name of the [Cluster](cluster.md) hosting the APIs. |
| `spec.networkMember` | string | Yes | Name of a [NetworkMember](network-member.md) on the cluster's management network. The source is that peer's private IPv4 address (`/32`). Advertised LAN routes are excluded. |
| `spec.apis` | list of strings | Yes | One or both of `kubernetes` (TCP 6443) and `talos` (TCP 50000). Each value can appear once. |

Grants for the same peer combine. Removing a grant leaves access from other grants, cluster membership and recovery rules intact. Bootstrap applies firewall changes, including revocations.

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
