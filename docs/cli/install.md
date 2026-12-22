# Install your first control plane

The first control plane establishes your Kubernetes cluster. Chomage installs [Talos Linux](../components/talos-linux.md) on the machine, then configures [Flux](../components/flux.md) to follow your private repository.

**Installing Talos replaces Debian and can erase all data on the selected disk.** Verify your backups and make sure you can reach the console and reinstall through your provider. Keep exclusive control of the machine throughout installation.

## Before you start

- [Build the CLI](README.md#getting-started) and prepare Git, OpenSSH, a private terminal and `mksquashfs` with tar, PAX extended attributes and Zstandard support.
  - Linux requires writable tmpfs at `/dev/shm` and `/usr/bin/mksquashfs` from `squashfs-tools`.
  - On Apple silicon, [prepare tmpfs](README.md#temporary-credentials-on-macos) and run `brew install squashfs` for `/opt/homebrew/bin/mksquashfs`.
- Prepare a fresh Debian 13 KVM guest with one system disk, SSH access and DHCPv4 or a [static IPv4 address](../../infrastructure/machines/debian/README.md#read-only-inspection). Use 64-bit UEFI with Secure Boot off on amd64 or arm64. Legacy BIOS also works on amd64.
- Check access to the [Talos boot assets](../../infrastructure/bootstrap/artifacts/README.md), installer images and component registries. The workstation must be able to reach the control plane’s WireGuard endpoint over UDP.

## Prepare the instance

1. [Initialize your private repository and select a Chomage release](init.md).
2. Add the `machine` public key to the Debian account you’ll use for installation, either `debian` with passwordless sudo or `root`. [`chomage recovery check`](recovery-check.md) displays the key again.
3. [Declare the control plane](create.md#declare-your-first-control-plane). If you write the YAML yourself, set the Cluster’s management network, the Machine’s Debian SSH address and the NetworkMember’s private address and reachable endpoint. Commit and push your declarations to `main`.

## Install Talos

From the instance checkout, review the [plan](plan.md).

```sh
chomage --plan
```

When the plan asks you to verify Debian, start the installation.

```sh
chomage
```

Check the SSH fingerprint against an independent source. Verify the target address, system disk and [boot method](../../infrastructure/machines/debian/README.md#boot-method) before approving disk erasure. For GRUB, verify that the displayed UDP endpoint is reachable. Keep the CLI running through the reboot.

The CLI verifies the installed system and initializes etcd only after confirming that it is empty. When the CLI reports `Platform ready`, check the Git revision and [list the nodes](kubectl.md).

## If installation stops

A lost SSH connection can mean the machine has already rebooted. Check the console and allow time for Talos to start. If the CLI sent the installation configuration, verify the boot and disk before taking further action. Leave any [Debian installation guard](../../infrastructure/machines/debian/README.md#disruptive-operation) in place.

- **Talos started through GRUB.** The CLI has five minutes to verify maintenance access through a temporary WireGuard peer. If it times out before sending the installation request, the cluster configuration is still on your workstation.
- **GRUB returned to Debian.** Inspect `/boot/grub/chomage`, `/boot/grub/custom.cfg` and the result of `grub-editenv /boot/grub/chomage/once list`. If `ch_once=spent` and the Debian disk is intact, a new run can verify and archive the entry after approval. Never rearm it. Stop if the entry is pending or unfamiliar.
- **A Talos configuration change was interrupted.** Allow five minutes for rollback. Inspect `chomage talosctl --nodes <private-ip> get machineconfig`. If the CLI cannot verify which configuration was saved, investigate before retrying.

Run `chomage` again to continue. It checks the current state before resuming. An unreachable machine alone never justifies reinstalling it. A new disk operation requires a fresh inspection and approval.

## Add a worker

Keep the existing Cluster and Keys. Declare a Machine, a NetworkMember on the management network and a ClusterMember with the `worker` role. Review `chomage --plan`, then run `chomage`.

The CLI can apply independent network changes before asking to install the worker. If you also added a laptop, its access may already be in effect when you decline disk erasure. After an interruption, the CLI checks the existing peers and resumes a partially prepared join first.

## Add control planes

To grow from one control plane to three, declare two more machines with separate management addresses and the `controlplane` role. Keep at least two reachable WireGuard endpoints if you want the workstation to be able to switch between them.

Review the plan and run `chomage`. Verify each target before approving installation. The machines join one at a time. Both voters must stay healthy during the transition through two members. Wait for all three voters before taking a machine offline.

If a join stops, restore connectivity and [check etcd membership](talosctl.md) before resuming. Use the [replacement procedure](replace-control-plane.md) only for permanent hardware failure.
