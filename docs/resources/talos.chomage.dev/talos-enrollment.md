# TalosEnrollment

TalosEnrollment binds one [Machine](../chomage.dev/machine.md) to a Talos role and a WireGuard member. It declares the installation and ongoing configuration that the enrollment agent reconciles on that host.

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: node01
spec:
  machine: node01
  configuration: control
  network:
    member: node01
```

## spec

| Field | Type | Contract |
| --- | --- | --- |
| `machine` | `string` | Required. Machine name. Selects the provisioning target and installed hostname. |
| `configuration` | `string` | Required. [TalosConfiguration](talos-configuration.md) name. Selects the cluster, role and components. |
| `network.member` | `string` | Required. [NetworkMember](../networking.chomage.dev/network-member.md) name. Selects the host's WireGuard address, key and peers. |

## Exclusive claims

```text
TalosEnrollment/node01
  +--> Machine/node01
  +--> TalosConfiguration/control
  +--> NetworkMember/node01
```

Each Machine and NetworkMember can belong to only one enrollment. Competing claims block the affected enrollments. A TalosConfiguration can be shared.

The selected member must be distinct from [Cluster.spec.accessFrom](../chomage.dev/cluster.md) and on the same network.

## Installation

Supply SSH access through the Machine for initial provisioning. **Installing Talos permanently erases the system disk and requires explicit approval.** The agent manages the installed system through the Talos API over WireGuard.

## Installing through a relay

Declare the relay and dependent machines together. Chomage follows the management member’s WireGuard route. When that route uses a relay, provisioning waits for authenticated access and a working WireGuard configuration on the relay. The relay can still be waiting for etcd or Kubernetes. It must have a TalosEnrollment using the same management member.

For a relayed GRUB boot, the guest and workstation use their existing WireGuard identities and routes. The relay configuration stays unchanged. No spare addresses are required in your network. Both hosts need outbound UDP connectivity to the relay, and the relay must forward traffic between them.

**The GRUB image on the Debian disk contains the guest’s WireGuard private key.** Protect the disk and its snapshots. If you abandon the installation, treat any retained boot image as a copy of that key. The maintenance API uses a separate authenticated tunnel. Its local range `169.254.253.0/30` must not overlap the guest uplink. Disk erasure still requires separate approval.

## WireGuard updates

Chomage compares the declared topology with the configuration stored on the machine. An additive update can proceed while live peers are still catching up. Chomage checks the machine and interface identity, addresses and route conflicts before applying a change. Removing a stored peer, changing its endpoint or withdrawing an allowed IP requires confirmed withdrawal and recovery access. Removing a member from Git alone does not authorize that change.

Once the stored configuration matches, Chomage waits for the live peers and routes to match before reporting convergence. Peer diagnostics identify the peer by its expected allowed IPs. A peer without a configured endpoint can learn one at runtime, but its persistent keepalive must remain disabled.

[API definition](../../../packages/talosenrollment/crds/talosenrollments.yaml)
