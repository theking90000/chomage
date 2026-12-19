# First installation

Start in a protected instance checkout. Run `chomage` or its equivalent `bootstrap`. The same command handles an empty inventory, a declared guest, an interrupted operation or an installed cluster.

**Answering yes to disk erasure authorizes replacement of the displayed Debian disk. All existing data on that disk can be lost.** Verify backups, provider reinstall access, exact machine identity and exclusive administration first. Stop before this decision to keep Debian online.

## Starting conditions

- Linux with Git, OpenSSH, `talosctl` v1.14.8, `kubectl-1.37`, Flux v2.10.2, a private terminal and writable tmpfs at `/dev/shm`. Install `squashfs-tools` with `/usr/bin/mksquashfs` supporting tar, PAX xattrs and Zstandard. The pinned Kubernetes version is v1.37.1.
- An [initialized](../scaffold/README.md) private repository on `main`. Register the `publisher` public key for Git writes and `flux` for reads. The Git origin may use SSH or HTTPS. Bootstrap uses pinned SSH for publication and readback.
- A fresh Debian 13 KVM guest, one plain system disk, amd64 BIOS or arm64 UEFI, working DHCPv4 and a stable SSH path. Register the `machine` public key for `debian` with passwordless sudo or for `root`. See [guest requirements](../../machines/debian/README.md).
- Access to [verified boot assets](../artifacts/README.md), installer images and component registries. A [Tunnel](../../../docs/resources/tunnel.md) requires reachable UDP on the public hub endpoint.

## Typical workflow

```sh
chomage init workshop
cd workshop
chomage create machine
chomage
```

1. Register the public keys shown during init. Use `chomage create machine` for a guided [Machine](../../../docs/resources/machine.md) declaration. Choose the optional [Tunnel](../../../docs/resources/tunnel.md) at the same time. Review the diff before approving the commit and push.
2. Alternatively, write a Machine in any YAML file and commit and push it yourself. A standalone Machine can use the existing signers to issue temporary clients. For new Tunnel peers use `chomage publish` to generate and publish their encrypted keys with the YAML. A missing or mismatched key from an existing set is an error.
3. Run `chomage` from a clean checkout matching remote `main`. Git access is read-only. Chomage checks Talos and Kubernetes. A fresh Debian install requires a successful SSH inspection. Compare the displayed SSH fingerprint with an independent source, especially on first use. Check the target address and disk. **Answering yes erases that disk.**
4. Chomage verifies Talos after boot, initializes etcd only on a verified empty control plane, then reconciles Flux against the same revision.

After interruption, run `chomage` again. The CLI rediscovers the machine and cluster. If it cannot establish identity or verify a safe operation, it stops. An unreachable machine does not authorize an install. Git stores declarations and encrypted keys. Installation progress stays out of the repository.

On a new computer, clone the private repository and supply the same passphrase. Use `chomage recovery check` to verify credentials offline. No restore step is needed for normal use.
