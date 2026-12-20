# Debian inspection and Talos RAM boot

## Read-only inspection

Use `HostFingerprint(ctx, address, port)` to read the public Ed25519 fingerprint before authentication. First-use trust can accept an active interceptor. For an independent check compare a trusted OpenSSH fingerprint or a complete `ssh-keygen` line. `VerifyHost` repeats the signed key exchange on a fresh connection. Only the exact accepted key is eligible for discovery.

`Discover` and `Inspect` accept a canonical IP address, port (default 22), accepted Ed25519 host public key and unencrypted SSH identity supplied in memory. Use the canonical OpenSSH public line without a comment or trailing newline. The caller owns the credential buffer.

- `Discover` reports candidate hardware facts and checks each supplied pin. Confirm candidates independently before recording the machine.
- `Inspect` requires architecture, firmware, hardware UUID, provisioning interface name, active MAC, whole disk path and exact disk capacity. The interface must be unique by name and MAC. A duplicate or inactive default route stops inspection.

An empty user selects `root`. The only other option is `debian` with existing passwordless `sudo -n` access. Neither path changes privileges or consults SSH aliases, agents or interactive authentication. The [inventory script](inspect.sh) checks the [SSH connection tuple](https://manpages.debian.org/trixie/openssh-client/ssh.1.en.html) against an established TCP socket and the client verifies the destination IP and port. `Facts.SSHPeerIPv4` records the source seen at the server, including NAT. It is empty for IPv6 connections.

Inspection has a five-second dial limit and a 25-second overall limit. Stderr, output above 1 MiB, incomplete records and nonzero exits fail. Use `errors.Is` to distinguish invalid pins, an unreachable endpoint, authentication failure, identity mismatch, incomplete evidence and an unsupported machine. A failure returns zero facts. A successful observation grants no authority to alter the machine.

Supported guests run Debian 13 KVM with amd64 BIOS or arm64 UEFI, a plain root partition and GPT or MBR. The root mount's device number selects the whole disk. Kernel partition offsets and capacities are checked against the block inventory. Routes cover the active link's IPv4 and IPv6 main tables. Missing lockdown and UEFI Secure Boot evidence is reported as unknown.

For a static IPv4 uplink, inspection looks for a single `iface <device> inet static` declaration for the SSH interface in `/etc/network/interfaces` or `/etc/network/interfaces.d/*`. It uses the active IPv4 address, prefix and default gateway, plus up to eight distinct unicast IPv4 nameservers from `/etc/resolv.conf`. A conflicting DHCP lease, ambiguous declaration or lack of a usable resolver stops enrollment. A local DNS stub alone is insufficient. Other guests still need DHCPv4.

The installer rechecks these observations before handoff. For an off-subnet gateway it creates a direct host route to the gateway before the default route. A later member admission recovers the uplink from the authenticated Talos configuration and verifies that the peer update preserves it. No network observations are written to Git.

## Disruptive operation

**BootRAM can erase the selected disk.** It transfers the verified kernel, stock initramfs and private configuration to the approved Debian guest over authenticated SSH. It then requests one kexec into Talos, which has enough configuration to install itself. Confirm uplink connectivity, provider recovery, exclusive administrative access and backups before the erase decision.

Supply a fully pinned `Target`, the previously observed `ExpectedBootID`, the server-observed `AdminIPv4` as a single /32 and an exact supported version. The local workstation needs `/usr/bin/mksquashfs` with tar, PAX extended attributes and Zstandard support. The guest handoff has a five-minute limit.

1. Call `request.Pin(facts)` on the verified inspection before requesting authorization. Keep the returned request. It captures the actual SSH host key, user and port, the administrative peer, interface, prefix, gateway, routes, disk layout, firmware, boot ID, kernel state, release and generated kernel arguments. A pinned request cannot be rebound. An unpinned request cannot boot.
2. Use the pinned request's `Release()` to select the installer. Verify the generated configuration against the target, role, disk, signers, network and installer. Ask for explicit approval to erase the displayed disk on that machine and boot.
3. Recheck the published revision and fetch the [catalogued assets](../../bootstrap/artifacts/README.md). Set `CacheDir`. The catalog pins SHA-256 digests and sizes. It does not authenticate publisher signatures.
4. Use `request.Preflight(latest)` on a fresh inspection. The full normalized inventory must still match. Only available RAM may vary, subject to the budget. Recheck the revision and set `MachineConfig` and a one-shot `VerifyReservation` callback. Clear the bytes on return. Approval and request pins stay in memory.

The following conditions apply to the RAM boot.

- The only writable storage is the Debian root disk with a Linux root and optional EFI and BIOS boot partitions. The GPT root may use the generic Linux data type or the [architecture-specific Linux root type](https://uapi-group.org/specifications/specs/discoverable_partitions_specification/) matching the guest. Unexpected storage, prior Talos state, swap, active or unknown lockdown and active or unknown UEFI Secure Boot block the operation.
- An empty virtual optical drive can appear as `rom` with `RO=0`. Inspection allows it only when Linux reports `CDS_NO_DISC` for the same device and there are no partitions, filesystem or mounts. The handoff rechecks this evidence before booting.
- The guest needs two SSH session channels, Python 3.11+ with its standard library, running systemd 257, inactive kexec units, a readable running kernel config under `/boot` with `CONFIG_KEXEC_FILE=y`, an empty kernel load slot and permission to load the images. Existing security restrictions remain in effect.
- A scheduled shutdown, queued systemd job, existing handoff guard or uncertain state blocks the boot. Let unrelated startup jobs finish before requesting a fresh inspection.
- The combined images fit within 128 MiB. Before staging, available memory must cover 512 MiB plus three times the combined image size. After staging, it must cover 512 MiB plus twice the size. The root-owned tmpfs at `/run` must support anonymous temporary files with at least 32 MiB remaining after staging.

[The helper](ramboot.py) receives the images over the existing SSH connection and verifies the size and SHA-256 of both read-only file descriptors. It runs from the installed interpreter and creates no executable files. It returns the image digests and a SHA-256 digest of the complete transfer manifest including the boot arguments. After a second full inspection the client sends the matching digest as part of the final instruction. The helper rechecks the active IP, interface, MAC, prefix and default gateway immediately before loading the kernel. These checks cannot guarantee the next DHCP lease. An exclusive guard in `/run/chomage-ram-boot` protects the transition. A dispatched attempt or abrupt process termination can leave it in place until the next boot.

The helper creates this root-owned directory atomically before staging. While holding it, the client rechecks the published revision once and matches the guard's device and inode on a second SSH channel. The helper rechecks the same guard before the first possible kernel write. It removes its own guard only on a clean exit before that write. Even a failed load keeps the guard. Never remove a stale guard manually. Use independent console evidence and the [interrupted boot procedure](../../bootstrap/installation/README.md#recovery-after-interruption) before considering another attempt.

For a guest whose only non-loopback interface is `eth0`, the handoff sets [`net.ifnames=0`](https://docs.siderolabs.com/talos/v1.14/reference/kernel) so Talos keeps the legacy name. The [pinned installer](https://github.com/siderolabs/talos/blob/v1.14.8/internal/pkg/install/install.go) carries this setting across disk installation. Bootstrap stops if another interface makes that choice ambiguous. It leaves predictable names such as `ens3` alone. Maintenance still requires the approved link name, MAC and management address.

The [embedded layer builder](internal/embedded/embedded.go) uses the [upstream Talos image format](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/imager/embed.go). It sends tar on stdin to a local SquashFS builder with an anonymous memory descriptor for output. Only a pinned stock archive can receive the additional [Linux initramfs member](https://cdn.kernel.org/doc/html/latest/driver-api/early-userspace/buffer-format.html). The layer contains the native machine configuration at `/usr/local/etc/talos/config.yaml`, owned by root with mode `0400` and the Talos state SELinux label. It never enters Git, the image cache or the kernel command line in plaintext. Keep the workstation trusted and protect swap and crash dumps.

[Talos configuration acquisition](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/config/acquire.go#L388-L416) checks persisted state first, then the embedded layer. A complete layer supplies the installation configuration. A constant fallback `talos.config.early` policy blocks inbound connections if the layer is absent. Bootstrap has no public maintenance API workflow.

The helper uses only [kexec_file_load](https://man7.org/linux/man-pages/man2/kexec_load.2.html) with flags zero. Linux assigns syscall numbers [320 on amd64](https://github.com/torvalds/linux/blob/v6.12/arch/x86/entry/syscalls/syscall_64.tbl) and [294 on arm64](https://github.com/torvalds/linux/blob/v6.9/include/uapi/asm-generic/unistd.h). After checking the loaded state and syncing, it requests [systemctl kexec](https://manpages.debian.org/trixie/systemd/systemctl.1.en.html). Systemd 257 [recognizes a preloaded kernel](https://github.com/systemd/systemd/blob/v257/src/systemctl/systemctl-start-special.c#L17-L30) and [supports shutdown without kexec-tools](https://github.com/systemd/systemd/blob/v257/src/shutdown/shutdown.c#L570-L586).

## Interpreting the result

A successful return means the guest accepted a reboot request. A disconnect at dispatch can also signal a successful handoff. In either case verify the installed Talos API with the enrolled client and CA, then match the boot and hardware. A timeout alone cannot authorize an additional request. See [installation and recovery](../../bootstrap/installation/README.md#recovery-after-interruption).

The helper and image packaging have focused offline checks. The embedded boot and installation still require a lab trial.
