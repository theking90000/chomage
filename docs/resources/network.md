# Network

A Network defines a private IPv4 subnet for a group of WireGuard peers. Each [NetworkMember](network-member.md) has a fixed address in that subnet.

When you run `chomage`, the CLI configures and verifies WireGuard on the cluster machines that belong to the network. The Chomage operator continuously compares the declared network with the configuration the CLI last verified.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Network
metadata:
  name: backbone
spec:
  subnet: 10.68.0.0/24
```

Members of `backbone` can use addresses from `10.68.0.1` through `10.68.0.253`. Chomage reserves the highest usable address, `10.68.0.254`, for recovery.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subnet` | string | Yes | Private IPv4 network in CIDR notation. The smallest supported subnet is a `/30`. |

Choose a subnet within `10.0.0.0/8`, `172.16.0.0/12` or `192.168.0.0/16`. It must be disjoint from other networks, advertised routes and the Kubernetes Pod and Service ranges (`10.244.0.0/16` and `10.96.0.0/12`).

## Status

`Ready=True` means the declared network matches the last verification. If you change a member’s address, routes or [Key](key.md), the operator reports `BootstrapRequired`. Run `chomage` to apply and verify the change.

`status.verifiedPlan` identifies the configuration the CLI verified. `status.verifiedPlanRecordedAt` records when that value last changed. The operator cannot infer live connectivity or [API access](cluster-access.md) from this record.
