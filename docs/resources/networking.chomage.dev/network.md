# Network

A Network sets aside a range of private addresses for WireGuard connections.

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: home
spec:
  subnet: 10.70.0.0/24
```

| Field | What to supply |
| --- | --- |
| `subnet` | A private IPv4 network written as its starting address and prefix length. |

In this example `10.70.0.1` through `10.70.0.254` are available to members. The first and last addresses of the range are reserved. Keep the range separate from your existing networks.

Use a range inside `10.0.0.0/8`, `172.16.0.0/12` or `192.168.0.0/16`. The longest allowed prefix is `/30`, which leaves two usable addresses.

Add a [NetworkMember](network-member.md) for each connection. There is no list of members to maintain on the Network itself.

[Private networking](../../guides/network.md) · [API definition](../../../packages/network/crds/networks.yaml)
