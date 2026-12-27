# Reconcile Talos enrollment

**Proposal.** Consider [one Machine](machine.md) and
[two ordinary members](network.md#two-declared-peers).
Enrollment is complete when a fresh process can authenticate to Talos over
WireGuard and verify the installed boot on the intended disk. Stop there.
Cluster membership, etcd bootstrap and Kubernetes are outside this task.

The Machine declaration describes optional provisioning access. It never
requests enrollment. How to select a target, its node and client members,
and its credentials for enrollment remains unresolved.

## Reach both ends

Read the [current views](network.md#can-i-use-this-status) of the node and
client members. Require distinct addresses and keys. For the example the
reconciler opens an in-memory WireGuard peer as `10.68.0.2` and dials only
`10.68.0.1:50000` through it. The outer packets go to
`192.0.2.10:51820/udp`. The client checks the Talos CA and private address,
and supplies its own client certificate.

The local peer needs no answer from the target to start. Build the client
inside enrollment, disable proxies and automatic RPC retries, and close
it after use. Never fall back to the host route to port 50000. Use a
dedicated declared member when an existing WireGuard client already uses
the chosen identity. A name, IP or successful handshake grants no API role.
For this first implementation require the node to advertise a direct
endpoint on UDP 51820. Block unsupported routes before touching the guest.

## One pass on one target

The [reconciler](../packages/talos/reconcile.go) observes again on every pass,
including after a timeout. No row requires that a previous row ran.

| What the reconciler observes | Smallest action |
| --- | --- |
| Missing trust, stale topology or incomplete inventory | Withhold the affected write. Report `Unknown`. |
| The permanent tunnel accepts TCP but TLS or the API read fails | Stop with `Unknown`. Never switch to [a provisioning connection](../packages/talos/transport.go). |
| Conflicting hardware, credentials, boot evidence or member assignments | Report `Blocked`. Never try a weaker identity. |
| [Installed Talos](../packages/talos/observe.go) matches the target and desired network | Return `Converged` after verification. SSH can be gone. |
| Same installed node, new peers to add | [Preview and apply the additions](../packages/talos/peers.go) without rebooting. Read back the result. |
| Talos is installing or waiting for reboot | Report `Blocked` while waiting for the external change. |
| Private maintenance boot, unchanged disk, exact erase approval | [Recheck and send the full configuration once](../packages/talos/install.go). |
| Eligible provisional Debian boot, no prior or pending installation, authorized handoff and recoverable private access | [Boot Talos into private maintenance](../packages/talos/provision.go) without an install directive. |
| Neither path proves the current boot, or an earlier write could still be active | Report `Unknown`. Preserve the target. |

A missing approval or known unsupported target is `Blocked`. A changed
condition requests `Pending` for the whole group. Read back whenever possible.
A lost response calls for observation, never replay. Return execution errors
and cancellation to [Base](../base/base.go). Never poll inside this subtree.

## What makes a write safe?

**Boot into RAM.** Only inspect SSH when there is positive authority to
enroll a provisional target. A timeout reaching Talos cannot establish
that condition. Verify the pinned SSH server before authenticating.
Use its reported socket and live routes to identify the guest uplink. Bind
the inspected boot ID, hardware UUID, MAC, firmware, architecture, whole
disk, capacity and partition layout to the target. Reject existing Talos
state, additional writable disks, pending boots or a changed identity.
Debian 13 on KVM is the first supported source.

Verify the pinned kernel and initramfs sizes and digests. Under the guest's
exclusive handoff guard, recheck the same inventory on a second channel,
the exact bytes, current declaration and authority immediately before a
one-shot GRUB boot or kexec. Keep workstation material in memory. Never
put permanent credentials on the provisional disk.

Both methods should boot the same restricted maintenance image. Preserve
the observed DHCP or static uplink by MAC. Use only the selected pair of
private addresses with separate, short-lived WireGuard keys for this boot.
Reuse no permanent private keys in the image. Require a direct path for
this pair. A relay must never gain access to the unauthenticated
[maintenance API](https://docs.siderolabs.com/talos/v1.14/getting-started/getting-started).

**Install.** Recover the approved boot's private connection, authenticate
the temporary peer, and pin the maintenance certificate through that channel.
Verify maintenance mode, a new stable boot ID, the pinned release, hardware,
uplink, completed disk discovery, exact old partitions and absence of a
system disk. Recheck the boot, ownership and explicit disk approval at
dispatch. A reused approval, expired attempt or uncertain previous dispatch
cannot justify another install.

Generate and locally validate the [complete Talos configuration](../packages/talos/config.go) in memory.
Use the permanent member view and key, private certificate address,
recoverable machine secrets and one
[unattended install selector](https://docs.siderolabs.com/talos/v1.14/configure-your-talos-cluster/lifecycle-management/unattended-install)
matching exactly the approved disk. Pin the installer image by digest.
Talos machinery v1.14.8 supports generating configuration with
[`DisableKubernetes().DisableEtcd()`](https://github.com/siderolabs/talos/blob/e3d06c54ff647f9d532478881b710e6d02f25853/pkg/machinery/config/generate/generate_test.go#L446-L470).
No cluster declaration is required for this proposal.

**Check the result.** Through the permanent peer and mutual TLS, compare
boot ID before and after the read, version, hardware UUID, MAC, system
disk, capacity, installed image and phase, active addresses, peers, routes
and ingress policy. A RAM boot, accepted RPC or handshake alone proves too
little. A previous verification never authorizes a new operation.

For a live edit preserve unrelated configuration and the verified management
path. Block an edit that could remove the only working path until recovery
is proven.

On both boots, deny unsolicited ingress by default. Allow UDP 51820 on the
uplink and TCP 50000 only inside the private path from the selected /32.
The [Talos firewall](https://docs.siderolabs.com/talos/v1.14/networking/ingress-firewall)
uses source ranges. A source range alone cannot prove tunnel ingress.
Require an independent uplink filter covering early boot and spoofed sources
where necessary. If exposure cannot be constrained, withhold the handoff.

## Restart with no local state

Before handoff, the target binding, boot credentials, trust roots, approval
and evidence preventing duplicate dispatch must survive loss of Resources.
If the process dies after the reboot, recover the restricted peer and inspect
maintenance. If it dies after applying the configuration, check installed
Talos first. If neither check succeeds, withhold all further writes. A
return to Debian alone cannot authorize replacement of an enrolled node.
Withdrawal of a Machine never authorizes disk erasure.

## What is still missing?

The code intentionally leaves `// TODO: not designed` at each unresolved
interaction. Network and Talos cannot compile until these contracts exist.

| Before | Evidence needed |
| --- | --- |
| Publishing or accepting topology | Complete source inventory and the current authorized status writer. The local [Resources server](../packages/resources/server/server.go) shares a privileged identity. |
| Contacting a machine | Authenticated assignment of the exact key versions and observation rights, including exclusive use of the client peer. |
| Booting or installing | Durable identity and disk binding, recoverable temporary peers, verified uplink protection and separate one-use authorizations for handoff and erasure. |
| Editing an installed node | Authority to read secrets and exclusive authority to update the verified baseline. Peer removal and rotation remain blocked. |

The provisional [Debian checks and transfer](../packages/talos/internal/debian)
are private implementation details. The first target is a Debian 13 KVM
guest with an IPv4 uplink, MTU of at least 1500 and a pinned Ed25519 SSH
server. The current comparison requires the observed uplink address to
survive the reboot. Neither boot method has been exercised on a guest here.

## What to keep from main

| Implementation at [`50dda71`](https://github.com/theking90000/chomage/tree/50dda719f013a6e45713c3150af62e6f42613e29/infrastructure) | Keep | Change |
| --- | --- | --- |
| `machines/debian/inspect.go`, `ramboot.go` | Pinned SSH, bounded inspection and guarded transfer | Separate the dialed address from the guest socket. Give kexec the same restricted boot as GRUB. |
| `machines/debian/grub.go` | Maintenance identity checks and one configuration RPC | Recover the attempt after a restart. Remove the wait loop. |
| `networking/management/management.go` | Userspace WireGuard and restricted destinations | Take both members from declarations. Drop the implicit operator. |
| `machines/commission/talos.go`, `machines/peering/no_reboot.go` | Installed evidence and conditional live edits | Drop cluster commissioning, workflow callbacks and polling. |
