# Machines and clusters

A machine provides compute and storage. A cluster gives several machines a common identity and a Kubernetes API. The **control plane** manages the cluster. **Workers** provide additional capacity for applications.

## Installation boundary

Chomage installs Talos Linux, a dedicated operating system for Kubernetes. **Installation erases the system disk**, including existing containers and their data. Preserve your data elsewhere and arrange independent console access before starting.

For automatic installation over SSH, use a physical or virtual Linux machine that can boot the standard Talos metal image for amd64 or arm64. Check that the image supports your storage, Ethernet and firmware before proceeding. A machine that needs a custom board image or additional drivers falls outside this installation path.

- **Boot** — The running kernel must support `kexec_file_load`. Check for `CONFIG_KEXEC_FILE=y` in `/proc/config.gz` or `/boot/config-$(uname -r)`. The kernel must report lockdown off, kexec enabled and no image already loaded. Active swap or Secure Boot blocks installation.
- **Host** — Use a stable hardware UUID, a single writable disk with a plain root partition and only optional boot partitions. A 64-bit UEFI system needs a FAT EFI partition mounted at `/boot/efi`. Chomage needs systemd with kexec support, Python 3.11 or newer, iproute2, util-linux and a memory-backed `/run`. Allow 1 GiB of available RAM and 160 MiB free on `/run` for staging.
- **Network** — Use one reachable IPv4 uplink with a single default route and an MTU of at least 1500. Chomage uses DHCP unless the uplink is explicitly configured as static in `/etc/network/interfaces` or `/etc/network/interfaces.d/`. For a static address, check that `/etc/resolv.conf` lists reachable IPv4 nameservers. Stop if the machine relies on a static address defined only in another network manager, such as Netplan.

Before applying, check the running kernel on the server. Look for `CONFIG_KEXEC_FILE=y`, then two zeros for the disabled and loaded flags.

```sh
if test -r /proc/config.gz; then
  gzip -dc /proc/config.gz | grep '^CONFIG_KEXEC_FILE='
else
  grep '^CONFIG_KEXEC_FILE=' "/boot/config-$(uname -r)"
fi
cat /proc/sys/kernel/kexec_load_disabled /sys/kernel/kexec_loaded
```

From a trusted console, record the Ed25519 host fingerprint with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` and inspect the disks with `lsblk -b -o NAME,SIZE,TYPE,MOUNTPOINTS`. Compare the SHA256 fingerprint, root disk and byte count with the installation prompts. Stop if they differ. Chomage checks the layout before installation.

## Declare a server

Run `chomage machine add` in the cluster repository. Select the control plane role for the first machine. For another server, choose a worker to add capacity. Supply the SSH address and user (`root` or an account with passwordless `sudo -n`). Authorize the generated public key in that user's `~/.ssh/authorized_keys`, or supply an existing private key without a passphrase.

The [WireGuard endpoint](networking.md) is the address and UDP port peers can reach once the machine boots into Talos. For example, replace the example address in `192.0.2.10:51820` with the public IPv4 of your server or forwarding router. Allow that traffic at the hosting provider or router. SSH and WireGuard can use different addresses.

**Approving the boot stops the running services.** Trust the host and any relay before proceeding. The maintenance image in RAM contains the machine’s WireGuard private key.

[Apply the commit](setup.md#apply-your-changes) with `chomage-k8s`. Approve inspection, verify the fingerprint and approve the boot into Talos maintenance. **Confirm the disk separately before erasing it.** Chomage checks the installed Talos boot over WireGuard before reporting `Converged`. See [installation and recovery](resources/talos.chomage.dev/talos-enrollment.md#installation-and-recovery) if interrupted.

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
