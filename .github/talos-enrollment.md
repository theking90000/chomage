# TalosEnrollment

[TalosEnrollment](../packages/talosenrollment/enrollment.go) maintains its
[cluster-scoped definition](../packages/talosenrollment/crds/talosenrollments.yaml)
and reconciles Talos on the declared machines. It owns the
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
```

```text
TalosEnrollment "install-beacon"
  +-- machine ------------> Machine "beacon"
  +-- configuration ------> TalosConfiguration "beacon-os"
  |                             +-- cluster --> Cluster "harbor"
  |                                               +-- accessFrom --> NetworkMember "laptop"
  +-- network.member -----> NetworkMember "beacon-backbone"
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

network.ClientFromContext(ctx, accessFrom) --> member IP, TCP 50000
                                                         |
talos.ClientTLS(ctx, configuration, member IP, 10m) ----> Talos client
```

[Current](talos-configuration.md#read-a-configuration) supplies the cluster
identity, discovery service and machine type. Enrollment adds the private certificate address,
hostname, pinned installer, disk selector, physical uplink, WireGuard peers,
routes and ingress rules. The target's view determines the WireGuard routes.
Changing only `Cluster.spec.accessFrom` requires no host write.

[ClientTLS](talos.md) resolves the selected Cluster's CA and issues an
in-memory Talos admin certificate. A caller needs explicit access to that
signing key. There is no talosconfig file. Enrollment verifies the server
certificate against the same CA and the target's private IP. It shares the
[management device](network.md#userspace-connections) with Kubernetes
clients across rounds. A TLS failure or denied Talos read stops that target.

| Operation | Credential resolved with the caller's identities |
|---|---|
| Render native documents | Cluster secret, trustd token, Talos CA pair and any selected etcd CA and Kubernetes bundle |
| Issue the client certificate | Talos CA pair |
| Open the private route | `accessFrom` member's WireGuard key |
| Render the installed interface | Target member's WireGuard key |
| Inspect a provisional host | `Machine.spec.provisioning.ssh.key` |

### Cluster ingress

The [firewall](../packages/talosenrollment/firewall.go) defaults to
blocking ingress. In addition to WireGuard peer access on TCP 50000 and the
WireGuard transport, only installed control-plane configurations receive
the following rules. A rule with no eligible sources is omitted.

| TCP port | Service | Allowed sources |
|---|---|---|
| 50000 | Talos API via `talos.default` | Declared pod subnets on Kubernetes control planes with Talos API access enabled |
| 50001 | trustd | Other nodes in this cluster |
| 2379, 2380 | etcd | Other control planes in this cluster |
| 6443 | Kubernetes API | Every routed WireGuard member and the declared Kubernetes pod subnets |

Enrollment matches declared machines by Cluster reference, role and
network. It uses individual routed `/32` addresses from one Network
revision. It never waits for a peer to boot. These rules do not start
etcd or Kubernetes. Workers and temporary GRUB boots receive none of them.

On Kubernetes nodes, including workers, enrollment also allows TCP
10250 from Kubernetes control planes and UDP 4789 from Kubernetes nodes.
Both rules use routed WireGuard addresses in the same cluster. Flannel
uses VXLAN over `wg0` with the WireGuard transport MTU.

On Kubernetes control planes, `KubeTalosAPIAccessConfig` allows
`os:admin` ServiceAccounts in `chomage-system`. The operator chart
mounts the Secret issued by Talos. Each `talos.ClientFromContext(ctx)`
reads the current projection and targets `talos.default:50000` over mutual
TLS. Close the client at the end of the reconciliation.

The 6443 rule includes management clients and members reached through
relays. Kubernetes control planes also allow the selected
`KubernetesConfiguration.spec.podSubnets` so pods such as CoreDNS can
reach the API through the Kubernetes Service.
The API still authenticates and authorizes each request.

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

## Cluster reconciliation

The [configuration references](talos-configuration.md#configuration-references)
leave the TalosEnrollment CRD unchanged. The
[reconciler](../packages/talosenrollment/enrollment.go) makes one
[bootstrap decision](../packages/talosenrollment/etcd.go) per Cluster
after checking the individual machines.

```text
TalosEnrollment.Reconcile
    |
    +-- List enrollments and resolve declarations
    +-- Group by Cluster and identify control planes
    |
    +-- For each machine
    |     +-- Combine talos.Current with its WireGuard view
    |     +-- Compute API addresses and reconcile the configuration
    |
    +-- For each Cluster with etcd enabled
          +-- Observe the expected members together
          +-- Bootstrap if empty and verify the resulting cluster
```

The [peer classification](../packages/talosenrollment/kubernetes.go)
supplies ingress and API addresses. Read each enrollment's role,
Cluster and optional configuration references with `talos.LookupConfiguration`.
Group by the referenced Cluster, even when the machines use different
TalosConfigurations. Check that the members agree on the etcd and
Kubernetes references they share. Conflicting claims block the affected
group. Continue work on independent machines and clusters.

### Kubernetes API endpoints

For each Kubernetes node, select control planes in the same Cluster
using the same [KubernetesConfiguration](kubernetes-configuration.md).
Resolve their `network.member` references through `network.Current` on
the same network and revision. Include the local control plane's own
address and each remote member's routed WireGuard address, including
routes through relays. Deduplicate and sort the addresses. Keep the
address set stable across outages. A declaration and a route suffice
to configure a peer before it boots.

Follow [the endpoint selection on main](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/infrastructure/bootstrap/talosconfig/talos.go#L165-L170)
when finalizing `KubeClusterConfig.endpoint` on every node.

| Declared API servers | Native endpoint | Local records |
|---|---|---|
| One | The server's WireGuard IP over HTTPS, e.g. `https://10.68.0.1:6443` | None required |
| Two or more | `https://api.chomage.invalid:6443` | One [StaticHostConfig](https://docs.siderolabs.com/talos/v1.15/reference/configuration/network/statichostconfig) per IP mapping the same name |

These [local records](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/infrastructure/bootstrap/talosconfig/api_hosts.go#L15-L41)
work before cluster DNS starts. Include the endpoint host in the API
serving certificates. When adding a server, [preserve the verified service
account issuer](https://github.com/theking90000/chomage/blob/300a158e2b1867d0486b99550f97833b9a6e7cd7/infrastructure/bootstrap/talosconfig/patch.go#L191-L196)
on every control plane, including the new one. Changing the API address
must never rotate the issuer or signing key.
If the set is empty or incomplete, retain existing settings and report
the missing input. Never overwrite an unrelated URL or host record.

Render [KubePrismConfig](https://docs.siderolabs.com/talos/v1.15/configure-your-talos-cluster/system-configuration/kubeprism)
on every Kubernetes node with `port: 7445` and `readinessCheck: true`.
KubePrism supplies local clients with a load balancer on `127.0.0.1:7445`.
It checks `/readyz` across the cluster endpoint, discovered API servers
and the local API server where present. Preserve the Talos default
that permits this readiness check. External clients use
[their own WireGuard routes](kubernetes-configuration.md#rendering-and-access).

### Machine configuration

For both installation and later passes, combine `talos.Current` with the
machine and its current member view. Use the member's WireGuard `/32` for
the [etcd address selectors and Kubernetes node IP](https://docs.siderolabs.com/talos/v1.15/networking/multihoming)
where those components are enabled. Advertise the API server on that
private address. Check for overlapping network ranges and validate the
combined documents before applying them.

The [comparison](../packages/talosenrollment/verify.go) checks the
[machine-specific documents](../packages/talosenrollment/components.go)
alongside discovery, ingress and WireGuard. It preserves the installer,
host identity and unrelated documents. It can enable components, update
component images and add API hosts. A conflicting issuer, trust material,
encryption configuration or established network range blocks the edit.
All edits use the same preview, fresh checks, apply and readback path.

For example, adding both references to `beacon-os` should configure the
already installed `beacon` through its Talos API. This change never invokes
Debian provisioning or authorizes another disk erase. [Talos may accept a
configuration before a running service picks it up](https://docs.siderolabs.com/talos/v1.15/configure-your-talos-cluster/system-configuration/editing-machine-configuration).
Report a required restart or disruptive change explicitly. Removing a
reference alone cannot authorize data loss or a change of cluster identity.

Enrollment remains the only writer of the Talos machine configuration.
Verify the local settings without waiting for etcd quorum or Kubernetes
readiness. A member waiting to join can already be configured correctly.

### Etcd bootstrap and health

The expected members are the Cluster's control plane enrollments with
an [EtcdConfiguration](etcd-configuration.md). Skip this check for
standalone Talos. Use the existing authenticated Talos route to each
member to verify its boot, machine identity, configuration and advertised
peer address. Read [EtcdMembershipStatus](https://docs.siderolabs.com/talos/v1.15/troubleshooting/troubleshooting)
on each one. Compare live membership and etcd status on running members.
Bootstrap requires no Kubernetes API access.

| Observation | Decision |
|---|---|
| An existing member, learner or evidence of prior membership | Verify the existing cluster. Talos handles [joining additional members](https://docs.siderolabs.com/talos/v1.15/learn-more/control-plane). |
| Partial inventory, unreachable member, uncertain identity or outstanding request | Return `Unknown` with the affected target. |
| Conflicting settings, denied access or a member leaving or already removed | Report `Blocked`. Preserve the members and data. |
| Every expected member is verified empty and waiting to join | Recheck the group and initialize one member. |

The last case requires a complete, nonempty group. Every member must
report [`joining`](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/resources/etcd/membership_phase.go)
with no member ID, launch decision, data, recovery snapshot or bootstrap
request. The [Talos 1.15 join loop](https://github.com/siderolabs/talos/blob/v1.15.0/internal/app/machined/pkg/controllers/etcd/membership.go#L816-L850)
can report no discovered endpoints or an initial member-list timeout
while waiting for the first peer. Only these two waiting conditions can
accompany verified empty storage. Other errors prevent initialization.
For example, if `quay` is joining and `beacon` is unreachable, the state
of `beacon` is unknown. Never initialize `quay` to repair that outage.

Choose the lexicographically first Machine name in the full group.
Recheck declarations, routes, boot IDs and membership immediately before
dispatch. A change invalidates the decision. Send one asynchronous
[bootstrap request](https://github.com/siderolabs/talos/blob/v1.15.0/internal/pkg/etcd/requests.go#L40-L95)
without an interactive prompt or stored flag. Return `Pending` for fresh
observations even after a lost reply. Never switch targets on timeout.
Inspect the request and its effects before considering another write.
Run a single initializer per Cluster. Independent processes choosing
the same member could still send competing requests.

Talos [status and member list](https://github.com/siderolabs/talos/blob/v1.15.0/internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go#L2406-L2457)
omit etcd's numeric cluster ID. Enrollment verifies the Talos cluster ID,
etcd CA, exact voter IDs, peer and client URLs, service health, leader
and Raft term across all expected voters. Unexpected members are preserved
and reported. For Kubernetes, verify KubePrism health and the
[static pod status](https://github.com/siderolabs/talos/blob/v1.15.0/pkg/machinery/resources/k8s/static_pod_status.go)
of the API server, controller manager and scheduler through Talos.
Loss of quorum or Kubernetes readiness cannot justify bootstrap.
Merge these observations with the machine results. Waiting alone never
drives another round. At convergence write nothing.

**Recovery consequence.** If all members lose their data and satisfy
the empty condition, this policy creates a fresh, empty cluster.
[Restoring a snapshot](https://docs.siderolabs.com/talos/v1.15/build-and-extend-talos/cluster-operations-and-maintenance/disaster-recovery)
requires separate intent and must take precedence over initialization.
An omitted enrollment never authorizes eviction, reset or erasure.

## First installation

[Provisioning](../packages/talosenrollment/provision.go) pins kernel
and initramfs sizes and SHA-256 digests from the [Talos v1.15.0 release](https://github.com/siderolabs/talos/releases/tag/v1.15.0).
The metal installer uses the Linux platform manifest digest from the
[Image Factory index](https://factory.talos.dev/v2/metal-installer/376567988ad370138ad8b2698212367b8edcb69b5fd68c80be1f2ec7d603b4ba/manifests/v1.15.0).
This path supports Debian 13 KVM guests on amd64 or arm64, a single plain
root disk and a verified IPv4 uplink. Enrollment applies the machine type
from `talos.Current` in any order. Kubernetes nodes need the declared
control plane addresses. The control planes can still be offline.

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
    +-- GRUB --> approve one boot --> maintenance over wg0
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
reviewing the hardware UUID, uplink MAC, disk capacity and selected
configuration. Changed observations invalidate the action.

Before provisioning, Enrollment asks Network which published peer routes
the target address. A direct peer has no dependency. An indirect peer
must have its own enrollment using the same management member. Check
authenticated access and the relay's live WireGuard configuration before
inspection and again before dispatch. Neither etcd nor Kubernetes health
is required. Each pass still visits independent enrollments.

[GRUB](../packages/talosenrollment/maintenance.go) uses the declared wg0
identity, peers and routes. The maintenance API allows only the management
member’s /32. The management network, including any relay, is trusted.
The guest’s WireGuard private key is in the boot image on the Debian disk.
Keep the workstation key, cluster credentials and installation directives
out of that image.

Talos checks the normal cluster certificate first. Only the Talos
maintenance certificate name and the declared IP qualify for a pinned
connection without client credentials over the trusted network.

On every maintenance run, select the single writable, unlayered disk
and check that Talos has no installed system disk or STATE partition.
Use the active physical uplink, address configuration, gateway and
resolvers to preserve DHCP or static IPv4. Render the installation
configuration from those observations and the current declarations.

After explicit erase approval, observe the same boot again. Changes to
the selected disk, partition layout, uplink or installation plan stop
the write. Never replay an approval after a lost response. A fresh
process starts from current observations and asks for fresh approval.
No inspection record or approval is stored in the GRUB image.
