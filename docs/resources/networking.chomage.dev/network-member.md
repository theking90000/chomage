# NetworkMember

NetworkMember declares one WireGuard identity and its routing parameters on a [Network](network.md). Chomage publishes the resulting peer configuration in `status`.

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

`networking.chomage.dev/v1` · Cluster scope · `networkmembers`

| Field | Type | Contract |
| --- | --- | --- |
| `network` | string | Name of the [Network](network.md). Required · min length `1` · max length `253` |
| `address` | string | Unique host IPv4 address within the subnet, without a prefix length. Required · min length `1` · max length `15` |
| `key` | string | [Credential](../credentials.chomage.dev/credential.md) name for the WireGuard private key. The derived public key must be unique within the network. Required · min length `1` · max length `253` |
| `endpoint` | string | Reachable IPv4 address and UDP port outside the subnet, unique within the network. Omit for outbound-only members. Optional · min length `1` · max length `21` |
| `relay` | boolean | Set `true` to allow relaying between outbound-only members. Requires an endpoint. Optional |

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

Reported fields under `status`.

| Field | Type | Constraints |
| --- | --- | --- |
| `revision` | string | — |
| `publicKey` | string | — |
| `topology` | object | — |
| `topology.address` | string | — |
| `topology.peers` | object[] | — |
| `topology.peers[].publicKey` | string | — |
| `topology.peers[].endpoint` | string | — |
| `topology.peers[].allowedIPs` | string[] | — |

[API definition](../../../packages/network/crds/networkmembers.yaml)
