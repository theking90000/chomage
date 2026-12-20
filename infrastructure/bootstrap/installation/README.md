# First installation

Start in a protected instance checkout. Run `chomage` or its equivalent `bootstrap`. The same command handles an empty inventory, a declared guest, an interrupted operation or an installed cluster.

**Answering yes to disk erasure authorizes replacement of the displayed Debian disk. All existing data on that disk can be lost.** Verify backups, provider reinstall access, exact machine identity and exclusive administration first. Stop before this decision to keep Debian online.

## Starting conditions

- Linux with Git, OpenSSH, a private terminal and writable tmpfs at `/dev/shm`. Install `squashfs-tools` with `/usr/bin/mksquashfs` supporting tar, PAX xattrs and Zstandard. The pinned Kubernetes version is v1.37.1.
- An [initialized](../scaffold/README.md) private repository on `main`. Register the `git-bootstrap` public key for CLI writes and `git-reader` for reads. The Git origin may use SSH or HTTPS. Bootstrap uses pinned SSH for publication and readback.
- A fresh Debian 13 KVM guest, one plain system disk, a stable SSH path and either DHCPv4 or a [static IPv4 uplink configured with ifupdown](../../machines/debian/README.md#read-only-inspection). Use 64-bit UEFI with Secure Boot off on amd64 or arm64. Legacy BIOS also works on amd64. Register the `machine` public key for `debian` with passwordless sudo or for `root`. See [guest requirements](../../machines/debian/README.md).
- Access to [verified boot assets](../artifacts/README.md), installer images and component registries. The first [NetworkMember](../../../docs/resources/network-member.md) needs a reachable public WireGuard UDP endpoint.

## Typical workflow

```sh
chomage init workshop
cd workshop
chomage create registry
chomage create machine
chomage create network
chomage create networkmember
chomage create clustermember
chomage --plan
chomage
```

1. Register the public keys shown during init. [Select the platform release](../../../docs/gitops.md#registry) on the selected Registry or commit a reviewed version and digest yourself. Until then, `chomage --plan` and `chomage` report the missing pin before contacting any machine. Create a [Machine](../../../docs/resources/machine.md) with `spec.provisioning.address` set to the Debian SSH target, a Network and a NetworkMember. The first `chomage create network` sets `Cluster.spec.network` in the same edit. Handwritten YAML must name the management network explicitly before installation. Set the member's private IP and a reachable UDP endpoint. Choose the `controlplane` role on the ClusterMember.
2. Each edit shows the exact patch for approval, including the encrypted WireGuard key when adding a member. Handwritten YAML works anywhere in the repository. Commit and push your edits before reconciliation.
3. Run `chomage` from a clean checkout matching remote `main`. Git access is read-only. Chomage checks Talos and Kubernetes. A fresh Debian install requires a successful SSH inspection. Compare the displayed SSH fingerprint with an independent source, especially on first use. Check the target address, disk and [selected boot method](../../machines/debian/README.md#boot-method). For GRUB, verify the displayed UDP endpoint is reachable from the workstation and keep the CLI running through the reboot. **Answering yes authorizes erasing that disk.**
4. Chomage verifies Talos after boot, initializes etcd only on a verified empty control plane, then reconciles Flux against the same revision.

## Recovery after interruption

An installed machine can omit `spec.provisioning`. Bootstrap identifies its physical interface through the `uplink0` alias or a pinned MAC. Without a provisioning address, failed private access stops the operation before SSH.

If SSH disconnected during the disk handoff, check the guest console and allow time for Talos to start. The CLI checks Talos without repeating the disk request. An unresolved Debian handoff guard blocks a new attempt. Leave it in place and verify the boot and disk independently. A new disk handoff requires fresh inspection and approval.

For GRUB, the console should show image verification followed by Talos. The CLI has five minutes to verify maintenance access through a temporary WireGuard peer. A timeout before the installation request leaves the full cluster configuration on the workstation. If the guest returns to Debian, inspect `/boot/grub/chomage`, `/boot/grub/custom.cfg` and the private flag with `grub-editenv /boot/grub/chomage/once list`. If the flag reads `ch_once=spent` and the Debian disk is intact, a new run can [verify and archive the spent entry](../../machines/debian/README.md#boot-method) after fresh approval. Pending or unrecognized staging blocks another attempt. Never rearm the flag. If the CLI reported sending the installation configuration, verify the installed state before any recovery action.

Run `chomage` again to observe the current state. The CLI rediscovers the machine and cluster. If it cannot establish identity or verify a safe operation, it stops. An unreachable machine does not authorize an install. Git stores declarations and encrypted keys. Installation progress stays out of the repository.

On a verified boot from STATE, Talos can expose only the active `v1alpha1` MachineConfig at version 1. Chomage accepts that initial configuration without writing anything to establish persistence. During its own trial it expects the next version on the same boot. After saving a change it requires matching active and persistent records. If a trial was interrupted, allow five minutes for rollback and inspect `chomage talosctl --nodes <private-ip> get machineconfig`. A later active version alone cannot establish what was saved, so a new run stops.

## Adding control planes

Start with a running control plane. Add two [ClusterMembers](../../../docs/resources/cluster-member.md) with role `controlplane`, separate Machines, and separate management NetworkMembers. A joining control plane can be outbound only. For workstation failover, keep at least two control planes with reachable WireGuard endpoints. Keep the existing Cluster and its Keys. Commit and push, then run `chomage --plan` and `chomage`. Check the identity and disk of each Debian guest before approving erasure.

The installer compares Kubernetes registration with Talos hardware, the local etcd IDs and the voting list. It prepares the existing hosts for one member at a time. Talos joins using the existing cluster credentials. Only the original single-node installation can initialize etcd. During the two-voter transition both machines must stay healthy. Wait for all three voters before taking any host down.

Talos can apply the control-plane label after Kubernetes registers a Node. Chomage repeats the read-only checks while the joining control plane awaits that label. A missing label on an existing control plane or a control-plane label on a worker stops admission.

After an interruption run the same command again. A verified Talos installation awaiting registration goes through the read-only join checks. If membership, identity or quorum cannot be confirmed, restore connectivity and inspect `chomage talosctl etcd members` before proceeding.

## Adding workers and peers together

You can commit a worker, a laptop NetworkMember and the laptop's ClusterAccess grant together. Run `chomage --plan` to see the next required work. It checks existing hosts without contacting Debian or sending Talos configuration requests. If changes are needed before a join, the plan reports that dependency. Run `chomage` to reconcile the revision.

1. The CLI authenticates the control plane and registered workers. It compares their live peers, routes and stored configurations with the declared network for those hosts. It applies supported independent edits, including grant removals, without rebooting and verifies the result before checking the new worker.
2. A host may already have the pending worker's route and peer configuration. The CLI preserves that assignment on that host and resumes the same worker first. Otherwise, reachable relays precede outbound clients. Both plan and apply break ties by machine name. Conflicting identities, unrecognized routes or differing active and persistent records stop admission.
3. For a fresh Debian worker the CLI requests disk approval. It prepares only the remaining hosts, one at a time, using a five-minute Talos trial. It verifies network and cluster health on the same boot before persisting each edit. It checks the entire membership again before the disk handoff and verifies the worker's new boot and registration afterward.

If interrupted during a trial, allow Talos to roll back before rerunning. If the disk handoff lost its reply, the CLI checks Talos. A new destructive request always requires a fresh inspection and approval. Independent network changes can already be in effect if you decline the installation.

On a new computer, clone the private repository and supply the same passphrase. Use `chomage recovery check` to verify credentials offline. No restore step is needed for normal use.
