# Network

Network defines the WireGuard address space and the scope for peer discovery. Membership consists of all [NetworkMembers](network-member.md) whose `spec.network` references the Network by name.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: prod-net
spec:
  subnet: 10.68.0.0/24
```

## spec

`networking.chomage.dev/v1` · Cluster scope · `networks`

| Field | Type | Contract |
| --- | --- | --- |
| `subnet` | string | Canonical RFC 1918 IPv4 CIDR with a prefix length of at most 30. Required · min length `1` · max length `18` |

## Address allocation

```text
Network/prod-net     10.68.0.0/24
  +-- workstation    10.68.0.1
  +-- node01         10.68.0.2
  +-- node02         10.68.0.3
```

Assign addresses explicitly on each member. The network and broadcast addresses are reserved. For Talos enrollment, keep this subnet disjoint from the host uplink, pod and service networks.

[API definition](../../../packages/network/crds/networks.yaml)
