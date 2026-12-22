# Network

A Network connects machines and other devices over [WireGuard](../../integrations/wireguard.md). Declare a [NetworkMember](network-member.md) for each device you want to connect.

Run `chomage` to configure and verify WireGuard on the cluster machines. The Network controller continuously compares the network you declare in Git with the configuration the CLI last verified.

## Example

```yaml
apiVersion: networking.chomage.dev/v1
kind: Network
metadata:
  name: backbone
spec:
  subnet: 10.68.0.0/24
```

Members of `backbone` can use addresses from `10.68.0.1` through `10.68.0.253`. Chomage reserves the highest usable address, `10.68.0.254`, for recovery.

## [Spec](../../../applications/networking/crds/networks.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subnet` | string | Yes | Private IPv4 network in CIDR notation. The smallest supported subnet is a `/30`. |

Choose a subnet within `10.0.0.0/8`, `172.16.0.0/12` or `192.168.0.0/16`. It must be disjoint from other networks, advertised routes and the Kubernetes Pod and Service ranges (`10.244.0.0/16` and `10.96.0.0/12`).

## Status

`Ready=True` means the declared network matches the last configuration verified by the CLI. `BootstrapRequired` means the CLI needs to apply and verify the current declaration.

This check covers the network configuration. It cannot tell you whether two peers are currently connected.
