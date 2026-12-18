# First installation

The normal command in a new protected instance is `bootstrap`. It can enroll one disposable Debian guest, install a fresh Talos control plane and continue into the ordinary platform observer. The installation flow has been exercised against simulated machines. A real unattended installation still needs an independent lab trial.

**Installing Talos will replace the Debian system. All data on the selected disk can be lost.** Keep a tested backup and console recovery route, and exclude other writers, reboots, disk changes and concurrent administration throughout the installation. Recovery of a previous cluster or snapshot requires a separate plan. A first installation creates a fresh authority.

## Starting conditions

- Linux with Git, OpenSSH, `talosctl` v1.14.8, `kubectl-1.37`, Flux v2.10.2, a private interactive terminal and a writable tmpfs at `/dev/shm`. The chosen Kubernetes release is v1.37.1.
- An [initialized](../scaffold/README.md) private repository with a clean, published `main`. Register the Keyring's `publisher` for writing and `flux` for reading. The URL can be SSH or HTTPS at the origin. Bootstrap verifies publication over pinned SSH.
- A fresh Debian 13 KVM guest with one plain system disk, amd64 BIOS or arm64 UEFI, DHCPv4, stable address and management source, working independent console and provider reinstall access. Install the `machine` public key on the guest as `debian` with existing passwordless sudo or as `root`. The [Debian checks](../../machines/debian/README.md) include storage, firmware, kernel loading state, swap, helper requirements and memory.
- A reachable Git host and the [pinned upstream releases](../artifacts/README.md). Workstation boot downloads are cached under the user cache directory. Talos needs access to its installer and component images. Verify capacity and available addresses before enabling applications.

For a first hub that should use a private cluster network, add one [Machine](../../../docs/resources/machine.md) and one [Tunnel](../../../docs/resources/tunnel.md) before enrollment. The offline plan distinguishes the management address, public UDP listener and private node address. Without a Tunnel, a standalone control plane uses the existing direct networking path. Moving an installed host to a tunnel requires a separately reviewed migration.

## Typical workflow

```sh
bootstrap init workshop
cd workshop
bootstrap
```

The interactive initializer offers to publish the first commit after key registration. It never creates a remote repository. `bootstrap --plan` in a draft describes the next checkpoint offline. The normal command unlocks the Keyring, verifies Git, and asks for the first machine name, address, account and public Ed25519 host fingerprint. Obtain that fingerprint in the provider console with `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. Only enter the `SHA256:…` token. Never trust a fingerprint obtained through the connection being verified.

The [Machine resource](../../../docs/resources/machine.md) can already be present in any YAML stream. A name, role and address suffice for discovery. An SSH user, port, hostname, architecture and firmware can be specified in advance. Bootstrap records verified facts in that same document. For a fully pinned first machine include `spec.hostname`, hardware identity and complete provisioning details. A mismatched or partial identity stops enrollment.

The operator reviews the actual machine, disk and observed SSH source. Confirm the guest has DHCPv4 service on that uplink after a reboot. There are distinct approvals for identity enrollment, the one-time RAM boot, destructive disk installation, first etcd initialization and the completed trust binding. Each approval covers its corresponding commit on `main`. When the guest enters [maintenance](../../machines/maintenance/README.md), enter the current public base64 certificate fingerprint from the provider console. The Debian host key cannot authenticate this stage.

## Durable recovery points

The Cluster and Keyring change together in a fast-forward Git commit. The first checkpoint can also add or complete a Machine and record the first public peer in a declared Tunnel. The operator controls the filenames and neighboring documents. Each commit is verified independently using the Flux reader before the next machine operation. Credentials, command lines for private material and machine installation YAML are never stored as plaintext in Git.

| Stored checkpoint | Meaning on a later invocation |
|---|---|
| No trust | Read and verify enrollment, then create the first platform signers |
| `prepared` | Reinspect the pinned Debian machine before offering the RAM boot |
| `booting` | Verify Talos maintenance mode at the console. If Debian is running, the operator can explicitly request the recovery check below |
| `installing` | Authenticate the installed Talos system and require positive proof that etcd is fresh. Never repeat the disk request |
| `starting-etcd` | Read health and identity only. Never dispatch another etcd bootstrap |
| Bound system UID | Observe the existing platform and reconcile the authorized Flux installation and binding |

The phases are reservations. An interrupted operation may have been accepted even when the caller saw an error. A local Git commit alone is insufficient to authorize a write. If publication fails, keep the local checkout and review the proposed fast-forward on retry. If Git history diverges, stop and inspect both histories. Never reset a pending operation by editing the UID, removing a phase, checking out an old revision or deleting the Keyring.

If the expected next state never appears, examine the provider console and preserve the Git history. In particular a crash between reservation and dispatch can require operator intervention. Proof of a fresh etcd data directory is valid for one installed boot and one process. See [commissioning](../../machines/commission/README.md) and [credential recovery](../../../docs/recovery.md).

## Interrupted RAM boot

On a new `bootstrap` invocation at `booting`, the maintenance fingerprint is still the normal next input. A failed Talos connection never triggers an SSH fallback. Stop if a handoff might still be running, another administrator has access, or the result of a previous write remains uncertain.

Use the following recovery path only when the independent console confirms the previous handoff never started or the guest has since rebooted into the enrolled Debian system.

1. At the fingerprint prompt type `check debian beacon`, substituting your Machine name. In the provider console, run `cat /proc/sys/kernel/random/boot_id`. Enter that UUID. Bootstrap verifies the current Git revision and Keyring, matches the console UUID to a pinned SSH inspection and checks the guest is idle. No machine settings change.
2. Review the machine and address again. To interrupt this specific Debian boot once, type `retry boot beacon` with the same Machine name. Press Enter to stop instead. The initial `boot beacon` approval cannot authorize recovery.
3. Bootstrap rechecks the guest after fetching the images. It publishes and independently verifies a fresh fast-forward on `main`, resealing the same Keyring without changing credentials or advancing trust. Only this invocation can consume that reservation. Publishing a retained local commit after a failed push never dispatches its handoff.
4. The helper holds an exclusive [guest guard](../../machines/debian/README.md) while bootstrap checks that the exact reservation is still current and repeats the live inventory. On success, use the new maintenance fingerprint from the console. Installation and etcd initialization retain their separate approvals and can never be retried through this path.

The checkout lock protects one local directory. Competing clones can supersede an earlier reservation, and only one helper can hold the guest guard on that boot. Git and the guest cannot form an atomic transaction. Keep other writers and reboot mechanisms stopped throughout. Never delete a guard, unload a kernel, or force a reboot to bypass a refusal.

## Verification

The local integration tests exercise the real native credential generator and local Git commit path. They simulate hardware, SSH, Git publication and cluster responses. They cover successful enrollment, interruption and process loss, identity drift during consent, a competing Git update, and cancellation. The [Debian](../../machines/debian/), [maintenance](../../machines/maintenance/) and [commissioning](../../machines/commission/) transports have their own bounded tests. They never issue a real reboot, disk write or etcd bootstrap.
