# First installation

Start in a protected instance checkout. Run `chomage` or its equivalent `bootstrap`. The same command handles an empty inventory, a declared guest, an interrupted operation or an installed cluster.

**The `erase` decision authorizes replacement of the displayed Debian disk. All existing data on that disk can be lost.** Verify backups, provider reinstall access, exact machine identity and exclusive administration first. Stop before this decision to keep Debian online.

## Starting conditions

- Linux with Git, OpenSSH, `talosctl` v1.14.8, `kubectl-1.37`, Flux v2.10.2, a private terminal and writable tmpfs at `/dev/shm`. Install `squashfs-tools` with `/usr/bin/mksquashfs` supporting tar, PAX xattrs and Zstandard. The pinned Kubernetes version is v1.37.1.
- An [initialized](../scaffold/README.md) private repository with a clean `main`. Register the `publisher` public key for Git writes and `flux` for reads. The Git origin may use SSH or HTTPS. Bootstrap uses pinned SSH for publication and readback.
- A fresh Debian 13 KVM guest, one plain system disk, amd64 BIOS or arm64 UEFI, working DHCPv4 and a stable SSH path. Register the `machine` public key for `debian` with passwordless sudo or for `root`. See [guest requirements](../../machines/debian/README.md).
- Access to [verified boot assets](../artifacts/README.md), installer images and component registries. A [Tunnel](../../../docs/resources/tunnel.md) requires reachable UDP on the public hub endpoint.

## Typical workflow

```sh
chomage init workshop
cd workshop
chomage
```

1. Install the printed public keys. The first run offers a [Machine](../../../docs/resources/machine.md) and an optional Tunnel. For portable administration keep the default Tunnel choice. You can also declare them by hand or with `chomage create machine` and `chomage create tunnel`. Each wizard writes a local commit before remote discovery.
2. Review publication on `main`. Bootstrap shows the guest's SSH Ed25519 fingerprint before authentication. Paste a trusted fingerprint for independent verification, or accept first-use trust with `y`. An active interceptor during first use could receive the private installation configuration. Press Enter to stop. A changed host key blocks authentication.
3. Review the hardware, SSH account, disk and network. `enroll <name>` records the [Key resources](../../../docs/resources/key.md), issues the two platform clients from the signers created at init and publishes the enrollment. Debian stays online.
4. **`erase <name> <disk>` authorizes a single reboot and disk installation.** Bootstrap verifies the pinned images and records the installation reservation. It sends a native Talos configuration to the verified Debian guest in RAM over SSH. Talos consumes it on first boot and installs itself. No manual Talos fingerprint or public maintenance connection is needed.
5. On the first control plane, bootstrap authenticates the installed system and requires evidence that etcd is empty. `initialize <cluster>` creates the sole etcd voter. Once Kubernetes is ready, `bind <cluster>` records the verified `kube-system` UID. Normal platform observation and GitOps reconciliation can then begin.

## Worker enrollment

Add a [worker](../../../docs/resources/machine.md#new-worker) alongside the hub or later. Bootstrap handles an interrupted target first, then waiting workers in name order. Each receives an individual WireGuard key. [Review the peer changes](../../../docs/resources/tunnel.md#adding-workers) on existing machines before approving the new disk. Workers join the existing platform and never initialize etcd.

## Durable recovery points

The public inventory and encrypted key changes share a Git commit. The Flux reader must confirm the remote revision. An approval for a particular operation expires with that invocation. Rerun `chomage` from the current revision after interruption.

| Cluster trust | Allowed continuation |
|---|---|
| Empty | Complete declarations, then verify SSH and discover hardware. |
| `prepared` | Recheck Debian and review the exact disk approval. |
| `installing` | Observe the installed guest. Only fresh proof of the original pinned Debian boot path allows a separate `retry erase` request. The remote handoff guard and disk layout checks still apply. |
| `starting-etcd` | Observe Kubernetes readiness. Never automatically repeat etcd initialization. |
| Bound UID | Observe the live platform, reconcile GitOps or enroll a waiting worker. |

A timeout or failed Talos request cannot authorize another install. If the guest no longer has the enrolled SSH identity and cannot authenticate as the installed node, investigate provider state. Never discard an active reservation to get another disk prompt. A missing Machine during a pending operation requires restoring the matching Cluster, Machine, Tunnel and Key documents together. Git history can recover credential snapshots, while restoring old disk contents, etcd or application data requires their respective backups.

The native embedded installation path still needs a real lab trial. See the [verification record](../../../docs/progress.md).
