# Tunnel

**Historical only.** A Tunnel recorded a WireGuard hub, its subnet and explicit peer assignments. The CRD retains stored objects for inspection and rejects new declarations. Current instances use [Network](network.md) and [NetworkMember](network-member.md).

## Spec

The requirements below describe the historical format. The offline loader accepts at most one Tunnel in a collection without Key or Network resources.

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.hub` | string | Yes | Machine name of the single control plane serving as the WireGuard hub. |
| `spec.endpoint` | string | Yes | Hub's public IPv4 address and UDP port in `IP:port` form. Ports 53, 68 and 4789 are excluded. |
| `spec.subnet` | string | Yes | Private IPv4 address pool in CIDR form, with the same prefix restrictions as a [Network](network.md#spec). |
| `spec.peers` | map of objects | No | Peer assignments keyed by machine name, including the hub. |
| `spec.peers.<name>.address` | string | Per peer | Unique host IPv4 address in the subnet. |
| `spec.peers.<name>.publicKey` | string | Per peer | Unique base64-encoded WireGuard public key. |
| `spec.peers.<name>.source` | string | Conditional | Fixed public IPv4 source for UDP traffic. Absent on the hub. Other peers require a source unless an operator peer is present. |
| `spec.operator` | object | No | Separate workstation recovery peer. Requires an assigned hub peer. |
| `spec.operator.address` | string | With operator | Highest usable host address in the subnet. |
| `spec.operator.publicKey` | string | With operator | Independent base64-encoded WireGuard public key for recovery. |
| `spec.operator.source` | string | Omit | The stored schema includes this field. The offline loader rejects a fixed source for the operator. |

## Historical example

```yaml
apiVersion: chomage.dev/v1
kind: Tunnel
metadata:
  name: backbone
spec:
  hub: beacon
  endpoint: 192.0.2.10:51820
  subnet: 10.68.0.0/24
```
