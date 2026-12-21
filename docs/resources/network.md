# Network

A Network defines the private IPv4 address pool for one WireGuard network. Members have fixed addresses within the pool.

## Spec

| Field | Type | Required | Meaning |
| --- | --- | --- | --- |
| `spec.subnet` | string | Yes | Canonical IPv4 network in CIDR form, wholly within `10.0.0.0/8`, `172.16.0.0/12` or `192.168.0.0/16`. The smallest supported subnet is a `/30`. |

The subnet must be disjoint from other network pools, advertised routes, the Pod range (`10.244.0.0/16`) and the Service range (`10.96.0.0/12`).

The network and broadcast addresses are unavailable. The highest usable host address is reserved for recovery. In `10.68.0.0/24`, members can use `10.68.0.1` through `10.68.0.253`. Recovery reserves `10.68.0.254`.

## Example

```yaml
apiVersion: chomage.dev/v1
kind: Network
metadata:
  name: backbone
spec:
  subnet: 10.68.0.0/24
```

## Status

| Field | Type | Meaning |
| --- | --- | --- |
| `status.verifiedPlan` | string | Fingerprint of the last topology verified by bootstrap. Covers the network name, subnet, management network selection, member declarations, machine roles, and encrypted WireGuard keys. |
| `status.verifiedPlanRecordedAt` | timestamp | UTC time when bootstrap recorded this fingerprint. Rechecking an unchanged plan leaves the time intact. An absent timestamp means the age is unknown. |
| `status.observedGeneration` | integer | Network generation evaluated by the controller. |
| `status.conditions` | list of objects | The `Ready` condition compares the declared topology with the last verification. Live handshakes and API firewall grants are outside this check. |

| Ready | Reason | Meaning |
| --- | --- | --- |
| `True` | `VerifiedByBootstrap` | The declared topology matches the last verified plan. |
| `False` | `InvalidNetwork` | The topology is invalid, such as two outbound peers without a relay. |
| `False` | `InvalidMembership` | A participating machine has an invalid or conflicting cluster assignment. |
| `False` | `DependencyNotReady` | Check Flux sync and the missing declaration or reachable endpoint. |
| `False` | `BootstrapRequired` | Run `chomage` to reconcile and verify the current topology. |
| `Unknown` | `DependencyReadFailed` | The controller cannot currently compare the topology with the last verified plan. It retries automatically. |
| `Unknown` | `NoManagedMembers` | The network has no peer with a cluster role. |
