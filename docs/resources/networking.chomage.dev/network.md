# Network

Network defines the WireGuard address space and the scope for peer discovery. Membership consists of all [NetworkMembers](network-member.md) whose `spec.network` references the Network by name.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: home
spec:
  subnet: 10.70.0.0/24
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `subnet` | `string` | Required. Canonical RFC 1918 IPv4 CIDR with a prefix length of at most 30. |

## Address allocation

```text
Network/home       10.70.0.0/24
  +-- desk         10.70.0.1
  +-- cedar        10.70.0.2
  +-- pine         10.70.0.3
```

Assign addresses explicitly on each member. The network and broadcast addresses are reserved. For Talos enrollment, keep this subnet disjoint from the host uplink, pod and service networks.

[API definition](../../../packages/network/crds/networks.yaml)
