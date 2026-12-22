# NetworkMember

A NetworkMember describes one WireGuard peer on a [Network](network.md). Its private address identifies the peer inside the tunnel. Its optional endpoint is where other peers can initiate a connection.

A [Machine](machine.md) can join several networks, with a separate NetworkMember and [Key](key.md) for each. You can also add a device such as a laptop by omitting `machine`.

Run `chomage` to apply membership changes to the cluster machines. For an external device, [export its WireGuard configuration](../../infrastructure/networking/README.md#export-a-client-configuration) and install it on the device.

## Example

The laptop initiates a connection to the public endpoint of `beacon`. Both peers use their private addresses to communicate over `backbone`.

```yaml
apiVersion: chomage.dev/v1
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
apiVersion: chomage.dev/v1
kind: NetworkMember
metadata:
  name: laptop
spec:
  network: backbone
  address: 10.68.0.2
  key: laptop-wireguard
```

Use `chomage create networkmember` to create a membership and its encrypted WireGuard Key together.

## Spec

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `network` | string | Yes | Name of the Network. |
| `address` | string | Yes | Unique private IPv4 address in the subnet, without a prefix length. |
| `key` | string | Yes | Name of a `wireguard` Key dedicated to this membership. |
| `machine` | string | No | Name of the Machine. Peers without a cluster role are managed externally. |
| `endpoint` | string | For relays | Unique public IPv4 address and UDP port in `IP:port` form. Omit for an outbound-only peer. |
| `relay` | boolean | No | Allow this peer to forward traffic between outbound-only peers. Defaults to `false`. |
| `routes` | list of strings | No | Private IPv4 prefixes reachable through this peer, such as `192.168.1.0/24`. |

## Endpoint and relay selection

Every network needs at least one reachable endpoint. Two peers connect directly if either advertises one. Two outbound-only peers need a relay. If several peers offer to relay traffic, Chomage initially selects the one with the lowest private address.

A relay can read the traffic it forwards. Choose a peer you trust.
