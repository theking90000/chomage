# TalosEnrollment

[TalosEnrollment](../packages/talosenrollment/enrollment.go) maintains its
[cluster-scoped definition](../packages/talosenrollment/crds/talosenrollments.yaml)
and reconciles standalone Talos on the declared machines. It owns the
installation and management network on each host. It leaves the source
declarations untouched. Removing an enrollment stops management and
preserves the machine.

## Declaration

```yaml
apiVersion: talos.chomage.dev/v1
kind: TalosEnrollment
metadata:
  name: install-beacon
spec:
  machine: beacon
  configuration: beacon-os
  network:
    member: beacon-backbone
    accessFrom: laptop
```

```text
TalosEnrollment "install-beacon"
  +-- machine ------------> Machine "beacon"
  +-- configuration ------> TalosConfiguration "beacon-os"
  |                             +-- cluster --> Cluster "harbor"
  +-- network.member -----> NetworkMember "beacon-backbone" --+
  |                                                           +--> Network "backbone"
  +-- network.accessFrom -> NetworkMember "laptop" -----------+
```

The operator owns the references. [Inventory](../packages/talosenrollment/inventory.go)
checks every enrollment for competing claims before contacting a host.
Each machine and installed member may have only one enrollment. Multiple
targets can share the same client member. Using an installed member as a
client would run two WireGuard devices with the same private key.

[Identity](identity.md) supplies age identities in the pass context.
[Network](network.md) publishes a public view for each member.
Enrollment reads both with `network.Current` and requires the same network
and revision. A missing dependency or incomplete publication preserves
that host and allows work on independent targets to continue.

## Installed access

```text
talos.Current(ctx, configuration) + inspected host + member view and key
                                    |
                                    v
                         Native machine configuration

accessFrom view and key --> Userspace WireGuard --> member IP, TCP 50000
                                                         |
talos.ClientTLS(ctx, configuration, member IP, 10m) ----> Talos client
```

[Current](talos-configuration.md#read-a-configuration) supplies the cluster
identity, discovery service and machine type. Enrollment adds the private certificate address,
hostname, pinned installer, disk selector, physical uplink, WireGuard peers,
routes and ingress rules. The target's view determines the WireGuard routes.
Changing only `accessFrom` requires no host write.

[ClientTLS](talos.md) resolves the selected Cluster's CA and issues an
in-memory Talos admin certificate. A caller needs explicit access to that
signing key. There is no talosconfig file. Enrollment verifies the server
certificate against the same CA and the target's private IP. It shares one
[userspace device](network.md#userspace-connections) per source member and
revision during a pass. A TLS failure or denied Talos read stops that target.

| Operation | Credential resolved with the caller's identities |
|---|---|
| Render native documents | Cluster secret, trustd token and Talos CA pair |
| Issue the client certificate | Talos CA pair |
| Open the private route | `accessFrom` member's WireGuard key |
| Render the installed interface | Target member's WireGuard key |
| Inspect a provisional host | `Machine.spec.provisioning.ssh.key` |

### Control-plane ingress

The [firewall](../packages/talosenrollment/firewall.go) defaults to
blocking ingress. In addition to the Talos API on TCP 50000 and the
WireGuard transport, only installed control-plane configurations receive
the following rules. A rule with no eligible sources is omitted.

| TCP port | Service | Allowed WireGuard sources |
|---|---|---|
| 50001 | trustd | Other nodes in this cluster |
| 2379, 2380 | etcd | Other control planes in this cluster |
| 6443 | Kubernetes API | Other nodes in this cluster and explicitly named clients |

Enrollment matches declared machines by Cluster reference, role and
network. It uses individual routed `/32` addresses from one Network
revision. It never waits for a peer to boot. These rules do not start
etcd or Kubernetes. Workers and temporary GRUB boots receive none of them.

On a control plane, set `spec.network.kubernetesClients: [laptop]` to
allow that NetworkMember to reach TCP 6443. The list defaults to empty.
`accessFrom` grants no such permission. The API still authenticates and
authorizes each request.

[Talos ingress rules](https://docs.siderolabs.com/talos/v1.15/reference/configuration/network/networkruleconfig)
match source addresses, protocol and destination port. They cannot bind a
rule to `wg0`. Block spoofed tunnel addresses and direct cluster traffic
on the physical network upstream.

### Verification and updates

A fresh process can [verify an installation](../packages/talosenrollment/verify.go)
with the recovered declarations and credentials. It needs no SSH access or
separate lookup of the target's private key for a matching installation.
The authenticated [observations](../packages/talos/observe.go) must come
from one boot. Check the installed phase, image, system disk, STATE and
EPHEMERAL partitions, role, hostname, cluster identity, configured uplink
MAC and live WireGuard link, peers, addresses and routes.

During a handoff the inspected hardware UUID, MAC, disk, capacity and boot
IDs also bind the observation to the approved guest. These pins live in
memory. After a restart the inventory contains no independent hardware UUID
or disk serial. The installed identity rests on the declared cluster and
member keys and their agreement with the authenticated host.

The active and saved configurations must agree. On an initial installed
boot Talos may expose only active version 1. A staged change or trial
prevents an edit. Enrollment can add peers and routes, reconcile the
default discovery service and update its named firewall rules even
when the routes stay unchanged. It preserves unrelated documents and previews with
`NoReboot`, rechecks the boot, live network, current declarations and
credentials, applies once and reads back over a new connection. A later
pass verifies the live effect. Peer withdrawal, identity replacement,
release changes and moves between clusters require separate recovery
evidence. Enrollment leaves them blocked.

## Proposed control plane and worker updates

The [configuration references](talos-configuration.md#proposed-configuration-references)
require no change to the TalosEnrollment CRD. Enrollment remains the only
reconciler that writes a Talos machine configuration.

For both installation and later passes, combine `talos.Current` with the
machine and its current member view. Use the member's WireGuard `/32` for
the [etcd address selectors and Kubernetes node IP](https://docs.siderolabs.com/talos/v1.15/networking/multihoming)
where those components are enabled. Verify the local address selection
against that same view. The shared Kubernetes API endpoint remains the one
declared in [KubernetesConfiguration](kubernetes-configuration.md).
Check for overlapping network ranges before applying the configuration.

The [current comparison](../packages/talosenrollment/verify.go) handles
discovery, ingress and WireGuard changes. Extend it to compare the
fields and documents supplied by the Talos renderer. Preserve the
observed installer, host identity, unrelated settings and any unrecognized
documents. Reject conflicting ownership or an unsafe change. Use the
existing preview, fresh checks, apply and readback path.

For example, adding both references to `beacon-os` should configure the
already installed `beacon` through its Talos API. This change never invokes
Debian provisioning or authorizes another disk erase. [Talos may accept a
configuration before a running service picks it up](https://docs.siderolabs.com/talos/v1.15/configure-your-talos-cluster/system-configuration/editing-machine-configuration).
Report a required restart or disruptive change explicitly. Removing a
reference alone cannot authorize data loss or a change of cluster identity.

Enrollment verifies local configuration without waiting for etcd quorum,
Kubernetes readiness or another machine. [TalosControlPlane](talos-control-plane.md)
observes the resulting machines independently. An etcd member waiting to
join can already have the correct machine configuration.

## First installation

[Provisioning](../packages/talosenrollment/provision.go) pins kernel
and initramfs sizes and SHA-256 digests from the [Talos v1.15.0 release](https://github.com/siderolabs/talos/releases/tag/v1.15.0).
The metal installer uses the Linux platform manifest digest from the
[Image Factory index](https://factory.talos.dev/v2/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba/manifests/v1.15.0).
This path supports Debian 13 KVM guests on amd64 or arm64, a single plain
root disk and a verified IPv4 uplink. Enrollment applies the machine type
from `talos.Current` in any order. It never requires another machine to
exist or checks cluster readiness. The current implementation installs
standalone Talos.

A worker can be installed first. Its [Talos API certificate controller](https://github.com/siderolabs/talos/blob/v1.15.0/internal/app/machined/pkg/controllers/secrets/api.go#L264-L295)
observes discovered control planes and requests a certificate from
`trustd` over the configured network. Declare the WireGuard peers before
installation so the worker can reach a control plane when it comes online.
If that API is unavailable after dispatch, the installation remains
`Unknown`. Other targets continue. A later pass verifies the machine
without repeating an erase or checking the health of its cluster.

A private API timeout leaves the installation unknown. With optional
[provisioning access](machine.md#optional-provisioning-access), the
operator can explicitly authorize inspection on the controlling terminal.
Supply an SSH Credential in `spec.provisioning.ssh.key`. The prompt identifies
the SSH endpoint and the requested account, either `root` or `debian` with
`sudo -n`.

The optional `ssh.hostKey` pins the server's OpenSSH Ed25519 public key
without a comment. A mismatch stops inspection. If omitted, enrollment
observes the server key in a signed handshake and requires the same key
on a fresh connection before authenticating. The pin lasts only for this
handoff. A consistent first-use key alone cannot establish who owns the
server. Check the displayed SHA-256 fingerprint against the guest console
before approving a boot or disk erasure.

The inspector checks the guest's SSH socket. A forwarded address can differ
from the actual uplink. Preserve DHCP or the observed static address,
gateway and DNS. Reject ambiguous storage, overlapping routes, active
swap and unresolved boot operations.

```text
Pinned Debian inspection
    |
    +-- GRUB --> approve one boot --> temporary private maintenance
    |                                  |
    |                        verify new boot and disk
    |                                  |
    |                           approve erasure --> apply once
    |
    +-- kexec --> approve erasure --> boot full configuration in RAM
```

The [transfer](../packages/talosenrollment/internal/debian/boot.go) checks
kernel and initramfs sizes and SHA-256 digests, then verifies the staged
bytes and the inspected inventory under the guest's exclusive guard.
Erasure requires typing the machine, disk and current boot ID after
reviewing the SSH fingerprint, hardware UUID, uplink MAC, disk capacity
and selected configuration. Changed evidence invalidates the action.

[GRUB](../packages/talosenrollment/maintenance.go) requires a direct UDP
endpoint for the target. Its one-shot image contains only the uplink and
disposable WireGuard peers. Temporary UDP ingress is restricted to the
source IPv4 seen by the guest over SSH. The temporary peer authenticates
the maintenance connection. Enrollment pins its TLS certificate and checks
the new boot, hardware and original partitions again before sending the
installation configuration.

A lost reply can mean the handoff succeeded. Subsequent passes inspect
the host and never reuse an erase approval. A dispatched change requests
another round. Waiting for a reboot or human input alone does not. If
temporary access is lost, inspect the guest console. A new process can
verify a completed installation directly. An unfinished maintenance boot
requires returning to the inspected provisional OS for fresh approval.
