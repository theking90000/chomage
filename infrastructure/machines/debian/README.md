# Debian inspection and Talos RAM boot

## Read-only inspection

If the provider console displays an OpenSSH fingerprint, first use `VerifyHost(ctx, address, port, fingerprint)` with the independently verified Ed25519 host fingerprint. Use the `SHA256:` token, its [unpadded base64 SHA-256 digest](https://pkg.go.dev/golang.org/x/crypto/ssh#FingerprintSHA256), or the Ed25519 `ssh-keygen -lf` line. Only invalid syntax prompts for a correction. A host mismatch stops the operation. This lookup accepts a single canonical IPv4 address. It checks the signed host key, stops the SSH exchange before client authentication, and returns the canonical public key only on a match. It has a 12-second overall limit. The Talos maintenance API uses a separate certificate fingerprint.

`Discover` and `Inspect` accept a canonical IP address, port (default 22), independently verified Ed25519 host public key and unencrypted SSH identity supplied in memory. Use the canonical OpenSSH public line without a comment or trailing newline. The caller owns the credential buffer.

- `Discover` reports candidate hardware facts and checks each supplied pin. Confirm candidates independently before recording the machine.
- `Inspect` requires architecture, firmware, hardware UUID, provisioning interface name, active MAC, whole disk path and exact disk capacity. The interface must be unique by name and MAC. A duplicate or inactive default route stops inspection.

An empty user selects `root`. The only other option is `debian` with existing passwordless `sudo -n` access. Neither path changes privileges or consults SSH aliases, agents or interactive authentication. The [inventory script](inspect.sh) checks the [SSH connection tuple](https://manpages.debian.org/trixie/openssh-client/ssh.1.en.html) against an established TCP socket and the client verifies the destination IP and port. `Facts.SSHPeerIPv4` records the source seen at the server, including NAT. It is empty for IPv6 connections.

Inspection has a five-second dial limit and a 25-second overall limit. Stderr, output above 1 MiB, incomplete records and nonzero exits fail. Use `errors.Is` to distinguish invalid pins, an unreachable endpoint, authentication failure, identity mismatch, incomplete evidence and an unsupported machine. A failure returns zero facts. A successful observation grants no authority to alter the machine.

Supported guests run Debian 13 KVM with amd64 BIOS or arm64 UEFI, a plain root partition and GPT or MBR. The root mount's device number selects the whole disk. Kernel partition offsets and capacities are checked against the block inventory. Routes cover the active link's IPv4 and IPv6 main tables. Missing lockdown and UEFI Secure Boot evidence is reported as unknown.

## Disruptive operation

`BootRAM` interrupts Debian, disconnects SSH and requests a single Talos maintenance boot. The caller must authorize that interruption on the specific boot, exclude concurrent administrators or other reboot managers, confirm DHCPv4 reachability from the same IPv4 and arrange independent console access. A changed NAT source can leave the maintenance API unreachable. The caller must verify the new endpoint's identity out of band before trusting it.

Supply a fully pinned `Target`, the previously observed `ExpectedBootID`, the server-observed `AdminIPv4` as a single /32 and an exact supported version. This operation has a five-minute limit. It never downloads files, installs packages, modifies the bootloader, alters network settings, provisions disks or supplies machine credentials.

1. Call `request.Pin(facts)` on the verified inspection before requesting authorization. Keep the returned request. It captures the actual SSH host key, user and port, the administrative peer, interface, prefix, gateway, routes, disk layout, firmware, boot ID, kernel state, release and generated kernel arguments. A pinned request cannot be rebound. An unpinned request cannot boot.
2. Show the machine, network, boot and intended release to the operator. After approval, use the returned request's `Release()` to fetch the [catalogued assets](../../bootstrap/artifacts/README.md) and set `CacheDir`. The catalog pins SHA-256 digests and sizes. It does not authenticate publisher signatures.
3. Use `request.Preflight(latest)` on a fresh inspection before recording the durable reservation. The full normalized inventory must still match. Only available RAM may vary, subject to the budget. The SSH transport facts and request pins stay in memory and cannot be recovered from serialized observations.
4. After confirming the reservation, set `VerifyReservation` to a one-use check of the exact newly published revision and Keyring. Call `BootRAM` once with that same request. The live handoff repeats the identity checks and verifies runtime tools, tmpfs capacity and both transferred images.

The following conditions apply to the RAM boot.

- The only writable storage is the Debian root disk with a Linux root and optional EFI and BIOS boot partitions. The GPT root may use the generic Linux data type or the [architecture-specific Linux root type](https://uapi-group.org/specifications/specs/discoverable_partitions_specification/) matching the guest. Unexpected storage, prior Talos state, swap, active or unknown lockdown and active or unknown UEFI Secure Boot block the operation.
- The guest needs two SSH session channels, Python 3.11+ with its standard library, running systemd 257, inactive kexec units, a readable running kernel config under `/boot` with `CONFIG_KEXEC_FILE=y`, an empty kernel load slot and permission to load the images. Existing security restrictions remain in effect.
- A scheduled shutdown, queued systemd job, existing handoff guard or uncertain state blocks the boot. Let unrelated startup jobs finish before requesting a fresh inspection.
- The combined images fit within 128 MiB. Before staging, available memory must cover 512 MiB plus three times the combined image size. After staging, it must cover 512 MiB plus twice the size. The root-owned tmpfs at `/run` must support anonymous temporary files with at least 32 MiB remaining after staging.

[The helper](ramboot.py) receives the images over the existing SSH connection and verifies the size and SHA-256 of both read-only file descriptors. It runs from the installed interpreter and creates no executable files. It returns the image digests and a SHA-256 digest of the complete transfer manifest including the boot arguments. After a second full inspection the client sends the matching digest as part of the final instruction. The helper rechecks the active IP, interface, MAC, prefix and default gateway immediately before loading the kernel. These checks cannot guarantee the next DHCP lease. An exclusive guard in `/run/chomage-ram-boot` protects the transition. A dispatched attempt or abrupt process termination can leave it in place until the next boot.

The helper creates this root-owned directory atomically before staging. While holding it, the client verifies the reservation once and matches the guard's device and inode on a second SSH channel. The helper rechecks the same guard before the first possible kernel write. It removes its own guard only on a clean exit before that write. Even a failed load keeps the guard. Never remove a stale guard manually. Use independent console evidence and the [interrupted boot procedure](../../bootstrap/installation/README.md#interrupted-ram-boot) before considering another attempt.

For a guest whose only non-loopback interface is `eth0`, the handoff sets [`net.ifnames=0`](https://docs.siderolabs.com/talos/v1.14/reference/kernel) so Talos keeps the legacy name. The [pinned installer](https://github.com/siderolabs/talos/blob/v1.14.8/internal/pkg/install/install.go) carries this setting across disk installation. Bootstrap stops if another interface makes that choice ambiguous. It leaves predictable names such as `ens3` alone. Maintenance still requires the approved link name, MAC and management address.

The [early configuration](https://docs.siderolabs.com/talos/v1.14/reference/kernel) sets [default ingress to block](https://docs.siderolabs.com/talos/v1.14/reference/configuration/network/networkdefaultactionconfig) and adds a [single TCP 50000 rule](https://docs.siderolabs.com/talos/v1.14/reference/configuration/network/networkruleconfig) for the approved source. Its non-secret YAML occupies a single [Zstandard raw block](https://www.rfc-editor.org/rfc/rfc8878.html#section-3.1.1.2) before base64 encoding. The command line also requests a halt if Talos detects an existing installation. No arbitrary kernel arguments are accepted.

The helper uses only [kexec_file_load](https://man7.org/linux/man-pages/man2/kexec_load.2.html) with flags zero. Linux assigns syscall numbers [320 on amd64](https://github.com/torvalds/linux/blob/v6.12/arch/x86/entry/syscalls/syscall_64.tbl) and [294 on arm64](https://github.com/torvalds/linux/blob/v6.9/include/uapi/asm-generic/unistd.h). After checking the loaded state and syncing, it requests [systemctl kexec](https://manpages.debian.org/trixie/systemd/systemctl.1.en.html). Systemd 257 [recognizes a preloaded kernel](https://github.com/systemd/systemd/blob/v257/src/systemctl/systemctl-start-special.c#L17-L30) and [supports shutdown without kexec-tools](https://github.com/systemd/systemd/blob/v257/src/shutdown/shutdown.c#L570-L586).

## Interpreting the result

- A nil result means systemd accepted a request. Independently verify the boot and firewall. A failed shutdown handoff may return to Debian.
- Check `errors.Is(err, debian.ErrHandoffUnconfirmed)` first. The operation may have loaded a kernel or begun rebooting. Do not retry automatically, unload a kernel, or assume another reboot is safe. Inspect through the independent console. A loaded image may affect the next reboot.
- Earlier failures include the inspection errors above, artifact cache or integrity errors, `ErrPrerequisite` and `ErrStaging`. Inspect the current boot again before any newly authorized attempt.

Tests use synthetic inventories, ephemeral keys, an in-memory SSH pair and a simulated helper with fake files, systemd and kernel calls. Optional local checks validate the generated firewall with zstd and talosctl v1.14.8. No test boots a machine.
