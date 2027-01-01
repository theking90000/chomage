# Machines and clusters

A machine provides compute and storage. A cluster gives several machines a common identity and a Kubernetes API. The **control plane** manages the cluster. **Workers** provide additional capacity for applications.

## Installation boundary

Chomage installs Talos Linux, a dedicated operating system for Kubernetes. **Installation erases the system disk**, including existing containers and their data. Preserve your data elsewhere and arrange independent console access before starting.

For automated provisioning over SSH, use a Debian 13 KVM guest with a single writable system disk without storage layers, a stable hardware UUID and a reachable IPv4 uplink. Supported firmware is 64-bit UEFI on amd64 or arm64, or BIOS on amd64. Use a simple disk layout with the root and firmware partitions. On the guest, `systemd-detect-virt` should report KVM and `cat /etc/os-release` should identify Debian 13. Check the VM settings for architecture and firmware.

From a trusted console, record the Ed25519 host fingerprint with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` and inspect the disks with `lsblk -b -o NAME,SIZE,TYPE,MOUNTPOINTS`. Compare the SHA256 fingerprint, root disk and byte count with the installation prompts. Stop if they differ. Chomage checks the layout before installation.

The guest needs a single default route, uplink MTU of at least 1500 and either GRUB one-shot boot or kexec file loading. Active swap, Secure Boot or kernel lockdown blocks installation. Choose a guest that meets these requirements.

## Declare a server

Run `chomage machine add` in the cluster repository. Select the control plane role for the first machine. For another server, choose a worker to add capacity. Supply the SSH address and user (`root` or `debian` with passwordless `sudo -n`). Authorize the generated public key in that user's `~/.ssh/authorized_keys`, or supply an existing private key without a passphrase.

The [WireGuard endpoint](networking.md) is the address and UDP port peers can reach once the machine boots into Talos. For example, replace the example address in `192.0.2.10:51820` with the public IPv4 of your VM or forwarding router. Allow that traffic at the hosting provider or router. SSH and WireGuard can use different addresses.

## How a machine joins

The CLI creates linked declarations. For example, `node01.yaml` can contain the following assignment.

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

- [Machine](resources/chomage.dev/machine.md) identifies the SSH target.
- [NetworkMember](resources/networking.chomage.dev/network-member.md) supplies its private address and key.
- [TalosConfiguration](resources/talos.chomage.dev/talos-configuration.md) selects the role and [Cluster](resources/chomage.dev/cluster.md). Multiple machines can share this configuration.
- [TalosEnrollment](resources/talos.chomage.dev/talos-enrollment.md) binds these three names. Each machine and network member belongs to at most one enrollment.

Changing a shared [KubernetesConfiguration](resources/kubernetes.chomage.dev/kubernetes-configuration.md) affects every role that references it. Review those references before [applying the commit](setup.md#apply-your-changes).
