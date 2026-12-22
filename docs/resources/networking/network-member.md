# NetworkMember

A NetworkMember connects a [Machine](../core/machine.md) or another device to a [Network](network.md). A machine can belong to several networks, with a separate address and [Key](../core/key.md) on each.

Run `chomage` to apply membership changes to the cluster machines. A removed peer may still connect until the CLI removes its key from each affected machine. For a device outside the cluster, [export its WireGuard configuration](../../cli/export.md#connect-a-device-to-wireguard) and install it on the device.

## Example

The laptop initiates a connection to the public endpoint of `beacon`. Both peers use their private addresses to communicate over `backbone`.

```yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: beacon-backbone
spec:
  network: backbone
  machine: beacon
  address: 10.68.0.1
  endpoint: 192.0.2.10:51820
  key: beacon-backbone-wireguard
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: laptop
spec:
  network: backbone
  address: 10.68.0.2
  key: laptop-wireguard
```

Use [`chomage create networkmember`](../../cli/create.md) to create a membership and its encrypted WireGuard Key together.

## [Spec](../../../applications/networking/crds/networkmembers.yaml)

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `network` | string | Yes | Name of the Network. |
| `address` | string | Yes | Unique private IPv4 address in the subnet, without a prefix length. |
| `key` | string | Yes | Name of a `wireguard` Key dedicated to this membership. |
| `machine` | string | No | Name of the Machine. Omit for a device such as `laptop`. |
| `endpoint` | string | For relays | Unique public IPv4 address and UDP port in `IP:port` form. Omit for an outbound-only peer. |
| `relay` | boolean | No | Allow this peer to forward traffic between outbound-only peers. Defaults to `false`. |
| `routes` | list of strings | No | Private IPv4 prefixes reachable through this peer, such as `192.168.1.0/24`. |

## Endpoint and relay selection

Every network needs at least one reachable endpoint. Two peers connect directly if either advertises one. Two outbound-only peers need a relay. If several peers offer to relay traffic, Chomage initially selects the one with the lowest private address.

A relay can read the traffic it forwards. Choose a peer you trust. If you have several relays, you can [switch between them automatically](../../cli/watch.md).

## Advertise a route

To make a private LAN reachable through a member, add its prefix to `routes`. The member forwards traffic to the LAN. Unless it’s already the LAN gateway, configure the LAN router to send traffic for the WireGuard subnet back through that member’s LAN address. Chomage leaves the router and NAT configuration to you.
