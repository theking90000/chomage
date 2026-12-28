# TalosEnrollment

**Reconciliation plan.** [TalosEnrollment](../packages/talosenrollment/enrollment.go)
maintains one [cluster-scoped definition](../packages/talosenrollment/crds/talosenrollments.yaml).
An operator selects a machine, its configuration and two WireGuard
identities. Convergence currently means the API serves the expected
definition. No machine is contacted.

The proposed host reconciler would keep that machine booting standalone
Talos from the intended disk and manageable over WireGuard. Kubernetes,
etcd and cluster membership are outside its scope.

Suppose the original workstation is lost and the machine no longer offers
SSH. A fresh run on a replacement workstation must be able to identify the
same host using recovered declarations, credentials and trusted evidence.
If the installation matches, the run must converge without writing anything.

The sections below give the implementation order. Each pass starts from
current observations, regardless of which actions ran before it.

## 1. Publish the definition

The operator owns the declaration. All four references are required.
The name of the enrollment can differ from the machine name.

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: beacon
spec:
  machine: beacon
  configuration: beacon-os
  network:
    member: beacon-backbone
    accessFrom: laptop
```

```text
TalosEnrollment "beacon"
  |
  +-- machine ------------> Machine "beacon"
  +-- configuration ------> TalosConfiguration "beacon-os"
  |                             +-- cluster --> Cluster "harbor"
  |
  +-- network.member -----> NetworkMember "beacon-backbone" --+
  |                                                           +--> Network "backbone"
  +-- network.accessFrom -> NetworkMember "laptop" -----------+
```

`configuration` names a proposed [TalosConfiguration](talos-configuration.md).
It selects the [Cluster](cluster.md) and supplies native Talos documents.
The enrollment CRD accepts the reference before that definition exists.

`member` selects the identity installed on the host. `accessFrom` selects
the identity the reconciler uses to reach it. The schema requires distinct
member names. No name or address carries an administrator role.

[chomage-k8s](../distribution/chomage-k8s/main.go) runs TalosEnrollment
and Network as independent children of the same [Identity](identity.md)
group. Both receive the unlocked age identities. Maintaining the definition
works with an empty set. [resources.Definitions](../packages/resources/definitions.go)
returns `Pending` after a change. The next pass checks the stored definition
and discovery. At convergence it writes nothing.

## 2. Verify an existing installation

Add the host pass after the definition with `compose.Sequential`.
Use `resources.ClientFromContext(ctx)` to list enrollments and read each
referenced [Machine](../packages/machine/machine.go) on each pass.
Before acting, check the complete list for competing claims on the same
machine or installed member. Block all conflicting claims. A machine can
belong to only one cluster at a time. Several targets can share an
`accessFrom` member. Continue checking independent targets.

Obtain native documents for `spec.configuration` through the proposed
`talosconfiguration.Current(ctx, name)` reader. Enrollment alone combines
them with the machine's verified installation and network settings and
writes to the host. It never writes to the referenced declarations.
An unavailable configuration leaves the installation untouched.

Read both views with [network.Current](../packages/network/reconcile.go).
Require the same network and revision. A partial publication leaves the
target unresolved. When Network publishes a change, its `Pending` result
gives enrollment another pass. A revision describes Network's observations.
It cannot establish that an entire source commit has been published.

### Use the two views

```text
Configuring the machine

  native documents + verified host settings + member view and key
                         |
                         v
              Native Talos configuration
                         |
                         v
              Persistent and live settings

Reaching the machine from TalosEnrollment

  accessFrom view + matching key
               |
               v
  Userspace WireGuard ---> TCP to member's private address
                                      |
                                      v
                            Open connection + TLS settings
                                      |
                                      v
                                Talos client <----> Talos API
```

Resolve keys only when needed with
[`credentials.Resolve(ctx, credentials.Ref{Name: name})`](../packages/credentials/credentials.go).
It reads the current Credential using Resources and the age identities
already in the context. Clear returned bytes after use.

| Operation | Credential name | Check |
|---|---|---|
| Open the [userspace network](network.md#userspace-connections) | `accessFrom` view's `Key` | `wireguard.Open` checks the private key against the published public key. |
| Render the host interface | `member` view's `Key` | Match the derived public key to the view before rendering. |
| Inspect a provisional host | `Machine.spec.provisioning.ssh.key` | Verify the independently trusted SSH host key on every connection. |

Share one device across connections from the same source member and
revision. Dial the target's private address on TCP 50000 using `DialTCP`.
Pass the open connection and TLS settings to [talos.NewClient](talos.md).
Verify the server identity and present the authorized client certificate.
Close clients before the device. After connection loss, open a fresh
connection through the selected peer and observe again.

Changing only `accessFrom` changes which peer initiates the connection.
It grants no Talos privileges and creates no firewall rule. If the target's
topology and access policy still match, this edit requires no host writes.
If the selected member is unavailable, the reconciler reports the problem
and never silently substitutes another member.

### Prove the installed boot

Start with authenticated Talos observations. To verify a matching host,
enrollment needs neither SSH nor a separate lookup of the host's WireGuard
private key. Network already derives its public key. Read the boot ID
before and after the checks. Compare the hardware UUID, uplink MAC,
installed image and phase, system disk and capacity, system volumes, active
and persistent configuration, and live WireGuard address, peers and routes.
Temporary media can run the same release.

The [Talos client](../packages/talos/client.go) exposes `Version` and
`Apply`. The other observations need a public read contract in the Talos
library, which owns SDK access. Test a fresh run against a matching
installation, a RAM boot of the same version and a boot that changes
during observation. Only the first can converge.

## 3. Correct an owned difference

```text
  Desired installation + fresh observations
                    |
                    v
  Can we establish identity and current state? --- no ---> Preserve the host
                    |
                   yes
                    v
  Do all managed conditions match? -------------- yes --> Converged
                    |
                    no
                    v
  Recheck intent, ownership, authority and preconditions
                    |
             change justified
                    v
  Apply the smallest correction and observe again
```

| Observation | Response |
|---|---|
| A managed peer or route differs | Preserve unrelated settings and a working management path. Validate the candidate locally and preview with `NoReboot`. Block changes that would cut off the only recovery path. |
| The installed release differs | Require a supported upgrade and recovery path. Preserve the installation if either is missing. |
| The API is unreachable and current state is unknown | Report `Unknown`. A failed connection cannot justify provisioning. |
| A permission or approval is missing | Report `Blocked` with the operation and target. |

Immediately before a write, recheck the enrollment and Machine identities
and versions, desired documents, both views, relevant credentials, authority,
boot ID and observed configuration. Discard a stale plan. After applying
the change, read back stored and live settings, including after a lost
reply. Verify that the next matching pass makes no writes.

Merge target results with `compose.Merge`. A change or immediately available
work requests another whole round with `Pending`. Waiting for a reboot or
approval alone never requests a round. Report execution failures and
cancellation as errors.

Confirmed withdrawal of a `TalosEnrollment` stops management and leaves the
installation intact. A missing reference is an unresolved dependency.
An empty startup inventory or failed read cannot establish withdrawal.

## 4. Provision a verified Debian host

Use SSH only with independent authority to inspect a provisional machine.
The [Machine](machine.md) address and port can be forwarded. Identify the
actual uplink on the guest. Preserve DHCP or the observed static address,
gateway and DNS. Check the boot, firmware, architecture, hardware, disk
layout and any pending handoff before proposing a boot change.

Bind explicit erase approval to the verified machine, disk and exact
change. Recheck the target under the guest's exclusive guard before
dispatch. A lost reply can mean installation has started. After interruption,
observe the installed or maintenance boot again. Never repeat an erase on
the strength of an earlier approval. Test interruption on both sides of
dispatch and recovery from a different workstation.

## What to reuse from main

The [installation code at `300a158`](https://github.com/theking90000/chomage/tree/300a158e2b1867d0486b99550f97833b9a6e7cd7/infrastructure)
combines enrollment with cluster bootstrap. Port the following checks and
their relevant tests independently of Git, the cluster profile and the
interactive installer.

| Source under `infrastructure/` | Adaptation for enrollment |
|---|---|
| `machines/commission/talos.go`, `machines/observe/talos.go` | Keep installed boot and hardware checks. Omit etcd, node registration and quorum checks. |
| `machines/peering/native.go`, `machines/peering/no_reboot.go` | Compare active and saved configuration on one boot, preview, recheck and verify the write. Use the selected peer directly. |
| `bootstrap/installation/enroll.go`, `machines/debian/` | Retain pinned SSH, disk and uplink inspection, GRUB and kexec preflight and the guarded transfer. Replace the installer wait loop with fresh observations. |
| `bootstrap/artifacts/release.go`, `bootstrap/talosconfig/` | Keep architecture-specific kernel, initramfs and installer pins. Build and validate standalone native documents in memory. |

## Decisions before managing hosts

- How should the enrollment select the release, whole disk and trusted
  hardware identity?
- How is an authorized Talos API client certificate and key supplied
  independently of the cluster signing key? Who may inspect the host,
  change configuration or authorize a boot?
- GRUB on `main` boots a temporary private network before sending the
  install configuration. Its kexec path embeds the full configuration.
  How should a fresh process verify continuity across either handoff,
  recover temporary access and establish whether erase approval was spent
  after losing the in-memory inventory?
