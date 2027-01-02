# TalosEnrollment

TalosEnrollment binds one [Machine](../chomage.dev/machine.md) to a Talos role and a WireGuard member. It declares the installation and ongoing configuration that Chomage reconciles on that host.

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

`talos.chomage.dev/v1` · Cluster scope · `talosenrollments`

| Field | Type | Contract |
| --- | --- | --- |
| `machine` | string | Machine name. Selects the provisioning target and installed hostname. Required · min length `1` · max length `253` |
| `configuration` | string | [TalosConfiguration](talos-configuration.md) name. Selects the cluster, role and components. Required · min length `1` · max length `253` |
| `network` | object | Management network assignment. Required |
| `network.member` | string | [NetworkMember](../networking.chomage.dev/network-member.md) name. Selects the host's WireGuard address, key and peers. Required · min length `1` · max length `253` |

## Exclusive claims

```text
TalosEnrollment/node01
  +--> Machine/node01
  +--> TalosConfiguration/control
  +--> NetworkMember/node01
```

Each Machine and NetworkMember can belong to only one enrollment. Competing claims block the affected enrollments. A TalosConfiguration can be shared.

The selected member must be distinct from [Cluster.spec.accessFrom](../chomage.dev/cluster.md) and on the same network.

## Installation and recovery

Supply SSH access through the Machine for [initial provisioning](../../machines.md#installation-boundary). **Back up the system disk and arrange console access first.** Installation permanently erases that disk.

**Trust the Linux host, management network and any relay.** The in-memory boot image contains the machine’s WireGuard private key. The maintenance API accepts traffic from the management address. Declare any relay with its own enrollment and management member. Chomage verifies the relay’s live network before booting a dependent machine.

1. Approve `INSPECT` to check the Linux machine over SSH. If kexec file loading is unavailable, provisioning stops.
2. Verify the SSH fingerprint and machine identity before approving `BOOT`. This interrupts the running system and starts Talos maintenance in memory. Chomage uses the same WireGuard identity during maintenance and after installation.
3. Check the disk path and byte count before approving `ERASE`. Chomage checks the boot, disk, partitions and uplink again before submitting the installation to Talos.

If you decline `ERASE` and no installation has started, reboot from the console to return to the original system disk. The maintenance image lives in RAM.

If interrupted, rerun `chomage-k8s` with the same declarations. An installed system uses the Talos API directly. In maintenance, check the disk again because a new run has no saved SSH inspection. Each installation attempt requires explicit approval. If Linux still reports a pending handoff or a loaded kernel, inspect the console before retrying.

## Move a control plane to a worker

Change one enrollment at a time. Keep at least two healthy control planes after the change. With only two voters, etcd cannot tolerate another failure. Prefer three.

**Back up etcd and local data and evacuate workloads first.** Talos removes the local etcd replica and reboots the machine. Chomage does not drain the node, reinstall Talos or format the system disk.

Select a worker [TalosConfiguration](talos-configuration.md) for the same cluster and Kubernetes configuration. Change only the enrollment’s `spec.configuration`. Leave the shared control plane configuration and network member in place.

```diff
 spec:
   machine: node01
-  configuration: control
+  configuration: worker
   network:
     member: node01
```

Run `chomage-k8s`. It checks the worker configuration and voting membership, then transfers leadership if needed. Verify the machine and member ID before typing the displayed `DEMOTE` confirmation.

Once the remaining voters confirm removal, Chomage stages the worker configuration and reboots. It waits for the worker to become Ready before removing Talos-owned control plane markers and updating the other machines’ API endpoints and firewall rules.

If you decline `ERASE` and no installation has started, reboot from the console to return to the original system disk. The maintenance image lives in RAM.

If interrupted, rerun `chomage-k8s` with the same declaration. Avoid a manual reboot between leaving etcd and staging the worker configuration. The previous boot configuration still selects the control plane role during that interval.

## WireGuard updates

Chomage compares the declared topology with the configuration stored on the machine. An additive update can proceed while live peers are still catching up. Chomage checks the machine and interface identity, addresses and route conflicts before applying a change. Removing a stored peer, changing its endpoint or withdrawing an allowed IP requires confirmed withdrawal and recovery access. Removing a member from Git alone does not authorize that change.

Once the stored configuration matches, Chomage waits for the live peers and routes to match before reporting convergence. Peer diagnostics identify the peer by its expected allowed IPs. A peer without a configured endpoint can learn one at runtime, but its persistent keepalive must remain disabled.

[API definition](../../../packages/talosenrollment/crds/talosenrollments.yaml)
