# Offline Talos machine configuration

This package generates and validates configuration in memory using the Talos v1.14.8 Go SDK pinned in `go.mod`.

## API and custody

1. During init, [the profile package](../profile/bundle.go) calls `NewSecrets` once and `SplitSecrets` separates the long-lived credentials into individually encrypted [Keys](../../../docs/resources/core/key.md). Recovery reconstructs the native export from those same keys. Generating new roots would create a different cluster identity.
2. Each unlocked session calls `InitialClients` with that export, the cluster name, control plane role, versions and verified private control plane IP serving both APIs. The result includes both CA fingerprints, a Talos client and a Kubernetes client. The clients live in the temporary session. The installer observes the `kube-system` UID through the authenticated Kubernetes API. Neither the clients nor this observation belongs in Git.
3. Build the target request using the [installation view](#in-memory-installation-views). Supply the original export, node identity and role, versions, count, API endpoint, disk, digest-pinned installer and network configuration. `Generate(ctx, Request)` returns one strictly validated machine configuration. `AdditionalSANs` adds management IPs to the machine certificate and, on control planes, the API certificate.

The Talos client has the `os:admin` role. The Kubernetes profile follows
the [Talos 1.14.8 generator](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/kubeconfig/generate.go)
and [default identity and lifetime](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/constants/constants.go)
with common name `admin`, organization `system:masters`, and an ECDSA
P-256 client certificate valid for up to 365 days from issuance, capped by
the CA expiry. Clock skew allowance is at most 10 seconds. These credentials
grant full administrative power. Never issue them to a workload or dashboard.

The export, client credentials, machine configuration and mesh patch are **private**. Control plane
configurations include cluster signers. Workers get public trust roots,
join credentials and their own WireGuard key. Keep all of these materials
out of logs, command arguments, unencrypted Git files and dashboards.
The package keeps private data in memory and suppresses SDK diagnostics that could include configuration. The caller owns the returned buffers
and should clear them promptly. This does not protect against privileged
process inspection, swap or memory dumps, or guarantee erasure of Go copies.

## Installation boundary

Generation does not install, apply, reset or bootstrap anything. The
[unattended install document](https://docs.siderolabs.com/talos/v1.14/reference/configuration/runtime/unattendedinstallconfig)
must contain exactly a digest-pinned installer image, one literal whole-disk
path selector and `wipe: false`. **Applying this configuration can still
destroy data.** The caller must verify the image digest and platform, confirm
the current disk identity, size and intended use against fresh machine
inventory and obtain authorization before any installation. This package
cannot check physical devices, fetch images or infer permission.

### In-memory installation views

`TunnelMesh(c)` validates the full inventory and builds the network for
enrolled machines, including a pending join. Waiting declarations get no
routes or permissions. For [static Debian uplinks](../../machines/debian/README.md#read-only-inspection), the installer binds the observed IPv4 prefix, gateway and nameservers to the generated configuration. The operator peer has its own private /32 for hub API access. Workers initiate authenticated UDP sessions through NAT.

Use `InstallationRequest(c, private)` for the first control plane and
`WorkerRequest(c, private)` for the worker selected in memory.
The installer derives the worker target, current operation and observed system UID in memory. Those values never enter the instance YAML. Supply only that target's WireGuard private
key. Set the returned request's `Secrets` to the authenticated cluster
export, call `Generate` and clear the private patch promptly. Never
initialize etcd during a worker join.

Before the SSH handoff, `VerifySingle` and `VerifyWorker` require
`installing`. They rebuild the network from the inventory
and check the target's public key before comparing the generated documents.
The worker verifier checks both CA fingerprints, the worker's own addresses,
the installer and disk, and the limited worker configuration. The public
inventory has no digest of the private join tokens. Verify the encrypted
Key resources and installation target before generation and pass the resulting bytes
to the in-memory Talos embedded configuration builder. Authenticate the live system UID separately.

## Network modes

Live installation uses the private management network. The lower-level generator retains standalone rendering for offline validation.

- **Standalone mode** requires one control plane, the physical `Link` and an
  `AdminIPv4` /32. Use DHCP by leaving `IPv4` and `Gateway4` unset or supply
  both for static addressing. A gateway outside the local prefix gets a
  direct /32 route before the default route. `Resolvers` can set IPv4 DNS
  addresses. The ingress policy defaults to block. Only the admin /32 gets
  TCP 50000. TCP 6443 allows that admin, the endpoint /32 and the pod range.
  TCP 10250 allows the endpoint /32. Flannel uses
  [host-gw](https://github.com/flannel-io/flannel/blob/master/Documentation/backends.md)
  without VXLAN or WireGuard. The control plane keeps its `NoSchedule`
  taint. Ordinary workloads require a worker or an explicit toleration.
- **Tunnel mode** requires the node's private IPv4 `MeshIP` and the exact
  `NetworkPatch` returned by [networking.Mesh.Render](../../networking/README.md).
  The patch supplies the uplink, routes and DNS settings. Leave `Link`,
  `IPv4`, `Gateway4` and `Resolvers` unset. Set `Endpoint` to the hub's
  tunnel IP on every node. The
  [node address and etcd bindings](https://docs.siderolabs.com/talos/v1.14/networking/multihoming)
  use the node's tunnel /32. Keep it separate from pod subnet
  `10.244.0.0/16` and service subnet `10.96.0.0/12`. External cluster
  discovery is disabled to keep physical addresses out of the discovered
  control plane endpoints. Local KubePrism remains enabled.

For the first control plane, `NodeCount` is 1 and `Endpoint` equals `MeshIP`.
Managed installations use the node's private WireGuard IP as the explicit
certificate SAN. Kubernetes clients verify `kubernetes.default.svc` over the
private connection. Adding a peer preserves any existing SAN for the
verified uplink. The operator address is a separate private /32.
Bootstrap sets `AdminIPv4` to this address. The exact operator public key
and route must appear once on the hub and never as a worker peer.
Only the hub's WireGuard UDP port receives a public IPv4 exception.
The operator can reach TCP 50000 and 6443 through the private network.
Pods retain access to Kubernetes. The first worker introduces the
additional overlay and trust traffic.

The hub already configures [Flannel](https://docs.siderolabs.com/talos/v1.14/reference/configuration/kubernetes/kubeflannelcniconfig)
with VXLAN on `wg0`, UDP 4789 and transport MTU 1420. Preserve these values
when adding peers. Each peer requires explicit tunnel routes, allowed IPs
and firewall rules. A worker's `AdditionalSANs` may describe only its own
management addresses. The worker's certificate request excludes the
hub's public and tunnel addresses. A standalone configuration stays on
`host-gw`. This generator does not convert an installed cluster or
orchestrate worker enrollment.

The [Talos ingress firewall](https://docs.siderolabs.com/talos/v1.14/networking/ingress-firewall)
has built-in exceptions and filters host input by source, protocol and port.
It cannot establish that a packet arrived through WireGuard. Enforce
anti-spoofing and block plain cluster traffic on public links upstream.
Keep mutual TLS enabled. Verify first-boot connectivity, the actual source
addresses, lease renewal, tunnel forwarding, MTU and API access separately.

## Control plane endpoint

With several control planes, nodes use `https://api.chomage.invalid:6443`. [Static host entries](api_hosts.go) resolve the name to their private addresses before CoreDNS is available. The Kubernetes service account issuer identifies the tokens issued by the cluster. Preserve the verified issuer when changing the endpoint, even if it contains an earlier server address.

## Adding a member to a management network

A joining control plane uses the existing Cluster signers, an installed private endpoint and its own private etcd peer address. Its management peer and node rules include the other control planes. A worker never receives the signing keys. Every admission preserves the installed hosts’ existing verified Kubernetes endpoints.

[Installation](../../../docs/cli/install.md#add-a-worker) verifies the existing membership and reconciles independent network changes first. `JoinNetworks` derives the two memberships used for admission checks. Only authenticated Talos reads establish the previous host configuration.

`PlanPeerChange` receives the active configuration of one verified host, its WireGuard key, the original signing export and the private keys for additional networks. It checks both CA pins and generates the native desired configuration. The same `networkEdit` calculation as an ordinary no-reboot edit verifies the stored interface, peers, routes, UDP rules, additional networks and explicit API grants. Admission also checks the exact new VXLAN, trustd and Kubernetes sources. Every other field must match. A fully prepared host needs no payload.

The [peering client](../../machines/peering/) checks boot identity and the available configuration digests. On a verified boot from STATE, it accepts the initial active `v1alpha1` MachineConfig at version 1. A trial requires the next version on the same boot. After a save, both active and persistent digests must match the desired configuration. See [interrupted installation](../../../docs/cli/install.md#if-installation-stops). It dispatches only the generated **private** payload during admission. Clear the observation and payload after use. Stop on unrecognized drift, incomplete or redacted data, or ambiguous state.

`ConfigDigest` accepts up to 1 MiB and 96 documents with one v1alpha1
machine root and unique kind/name identities. It hashes the sorted-key
JSON representation of those documents with SHA-256. Comments and
document or mapping order may vary. Sequence order, scalar types and
all values must match. Ambiguous scalar forms, duplicate keys, aliases,
directives and explicit document end markers are rejected. Only the
generator validates the native schema.

## Offline checks

`go test -count=1 -v ./infrastructure/bootstrap/talosconfig` uses synthetic
inputs. Generation removes
the native automatic hostname and control plane Flannel defaults before
applying the replacement [strategic merge patch](https://docs.siderolabs.com/talos/v1.14/configure-your-talos-cluster/system-configuration/patching).
It checks the resulting documents and calls the SDK’s strict local metal validation before returning bytes. These
checks do not establish that a host will boot or be reachable.
