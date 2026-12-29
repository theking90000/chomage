# NetworkMember

NetworkMember declares one WireGuard identity and its routing parameters on a [Network](network.md). The Network agent publishes the resulting peer configuration in `status`.

```yaml
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: workstation
spec:
  network: prod-net
  address: 10.68.0.1
  key: workstation-wireguard
---
apiVersion: networking.chomage.dev/v1
kind: NetworkMember
metadata:
  name: node01
spec:
  network: prod-net
  address: 10.68.0.2
  key: node01-wireguard
  endpoint: 192.0.2.10:51820
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `network` | `string` | Required. Network name. |
| `address` | `string` | Required. Unique host IPv4 address within the subnet, without a prefix length. |
| `key` | `string` | Required. [Credential](../credentials.chomage.dev/credential.md) name for the WireGuard private key. The derived public key must be unique within the network. |
| `endpoint` | `string` | Reachable IPv4 address and UDP port outside the subnet, unique within the network. Omit for outbound-only members. |
| `relay` | `boolean` | Set `true` to allow relaying between outbound-only members. Requires an endpoint. |

## Routing

```text
Direct          workstation --------> node01
Relayed         workstation --> node02 <-- node01
```

A pair connects directly when either member has an endpoint. Two outbound-only members require a relay. If several qualify, the relay with the lowest private IPv4 address is selected.

## status

| Field | Meaning |
| --- | --- |
| `revision` | Shared revision of the network's published member configurations. |
| `publicKey` | Public key derived from `spec.key`. |
| `topology.address` | Local address as a `/32`. |
| `topology.peers[]` | Peer public key, endpoint when present, and routed destinations in `allowedIPs`. |

Status describes the computed topology. It does not report live handshakes or reachability.

[API definition](../../../packages/network/crds/networkmembers.yaml)
