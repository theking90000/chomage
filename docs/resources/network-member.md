# NetworkMember

A NetworkMember describes one WireGuard peer on one network. Its private address identifies the peer inside the tunnel. Its optional endpoint is where other peers can initiate a connection.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.network` | string | Yes | Name of the [Network](network.md) containing the peer. |
| `spec.address` | string | Yes | Unique private IPv4 host address in the subnet, without a prefix length. The network, broadcast and reserved recovery addresses are unavailable. |
| `spec.key` | string | Yes | Name of a [Key](key.md) of type `wireguard` dedicated to this membership. The name `recovery-wireguard` is reserved. |
| `spec.machine` | string | No | Name of a [Machine](machine.md). A machine can join each network once. Omission represents an external peer. A machine without a cluster role is also managed externally. |
| `spec.endpoint` | string | For relays | Unique public IPv4 address and UDP port in `IP:port` form. Omission makes the peer outbound only. Valid ports are 1–65535 except 53, 68 and 4789. Each interface on a machine needs a distinct port. |
| `spec.relay` | boolean | No | Allows this peer to forward traffic between outbound peers. Defaults to `false`. A relay can read the forwarded traffic inside the tunnel. |
| `spec.routes` | list of strings | No | Private IPv4 prefixes reachable through this peer, in canonical CIDR form, including `/32` host routes. Defaults to none. Advertising a route does not require relay permission. |

Routes must be disjoint from all other advertised routes, network pools and the Kubernetes [Pod and Service ranges](network.md#spec). Only members of this network receive them.

## Example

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
  relay: true
  routes: [192.168.1.0/24]
```

## Endpoint and relay selection

A usable network needs at least one reachable endpoint. Two peers connect directly if either advertises one. Two outbound-only peers require a relay. The eligible relay with the lowest private IPv4 address is the initial choice.

Each peer's address contributes a single `/32` to WireGuard's `AllowedIPs`. Its advertised routes use the same next hop.
