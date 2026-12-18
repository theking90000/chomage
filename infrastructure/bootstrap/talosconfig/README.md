# Offline Talos machine configuration

This package calls the local [Talos 1.14 CLI](https://docs.siderolabs.com/talos/v1.14/reference/cli)
on Linux. It requires `talosctl` reporting `v1.14.8`, procfs and sealable
anonymous memory files. The caller must trust the binary resolved from
`PATH` and independently verify its provenance. A matching version string
alone does not authenticate the executable.

## API and custody

1. For a **new cluster**, call `NewSecrets(ctx, Version)` once. Protect the
   native export in the instance's encrypted recovery archive before using
   it. For subsequent runs and recovery, supply the existing export. A new
   export creates a different cluster identity.
2. Call `Generate(ctx, Request)` for each node. Set `Name`, `Hostname`,
   `Role` (`controlplane` or `worker`), `NodeCount`, `Endpoint` (an IP for the
   Kubernetes API on TCP 6443), `TalosVersion`, `KubernetesVersion`, `Disk`,
   `Installer`, `Secrets` and the network fields below. `AdditionalSANs` adds
   management IPs to the machine certificate and, on control planes, the API
   certificate. Each call returns one strictly validated machine configuration.
3. Use `InitialClients(ctx, Request)` once for the installing operator.
   It returns `intent.Trust` with the two certificate fingerprints, a Talos
   client and a Kubernetes client. The system UID remains empty until the
   caller authenticates the new cluster and binds the real `kube-system` UID.
   This call uses the cluster name, control plane role, versions, secrets
   and endpoint. Supply a verified control plane IP serving both APIs.
   For a tunnel deployment, construct a separate client request with the
   operator-reachable management IP as `Endpoint`. The machine request
   uses the hub's private tunnel IP as its Kubernetes endpoint.
   A Kubernetes-only load balancer will not work. Preserve both clients
   inside the encrypted recovery archive for retries. `TalosClient(ctx,
   Request)` issues just the Talos credential when needed separately.

The Talos client has the `os:admin` role. The Kubernetes profile follows
the [Talos 1.14.8 generator](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/kubeconfig/generate.go)
and [default identity and lifetime](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/constants/constants.go)
with common name `admin`, organization `system:masters`, and an ECDSA
P-256 client certificate valid for up to 365 days from issuance, capped by
the CA expiry. Clock skew allowance is at most 10 seconds. These credentials
grant full administrative power. Never issue them to a workload or dashboard.

All three results and the mesh patch are **private**. Control plane
configurations include cluster signers. Workers get public trust roots,
join credentials and their own WireGuard key. Keep all of these materials
out of logs, command arguments, unencrypted Git files and dashboards.
The package uses anonymous descriptors and pipes, suppresses tool diagnostics
and creates no named credential files. The caller owns the returned buffers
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

### Enrollment checkpoints

`TunnelMesh(c)` validates the full inventory and builds the network for
enrolled machines, including a pending join. Waiting declarations get no
routes or permissions. Workers sharing a public NAT source contribute one
transport /32 at the hub. Only the hub's enrolled administrator receives
operator access to the hub APIs.

Use `InstallationRequest(c, private)` for the first control plane and
`WorkerRequest(c, private)` for the worker named by `trust.joining`.
The worker requires an existing system UID and a `prepared`, `booting`
or `installing` checkpoint. Supply only that target's WireGuard private
key. Set the returned request's `Secrets` to the authenticated cluster
export, call `Generate` and clear the private patch promptly. Never
initialize etcd during a worker join.

At the maintenance boundary, `VerifySingle` and `VerifyWorker` require
`booting` or `installing`. They rebuild the network from the inventory
and check the target's public key before comparing the generated documents.
The worker verifier checks both CA fingerprints, the worker's own addresses,
the installer and disk, and the limited worker configuration. The public
inventory has no digest of the private join tokens. Verify the encrypted
Keyring and checkpoint before generation and pass the resulting bytes
directly to maintenance. Authenticate the live system UID separately.

## Network modes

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

For a **fresh tunnel hub**, set `NodeCount` to 1, use the same address for
`Endpoint` and `MeshIP`, and put the physical management IPv4 address in
`AdditionalSANs`. Set `AdminIPv4` to the enrolled operator source /32.
The mesh requires `AdminAPI` enabled, that same admin source, the pod subnet
and no other API or transport sources. Its WireGuard interface has a key,
a listen port and a /32 address from first boot. Leave peers and tunnel
routes absent. The only configured ingress exceptions are TCP 50000 from
the admin and TCP 6443 from the admin and pods. WireGuard and VXLAN get
no ingress exceptions until a peer is explicitly configured.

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

## Adding a worker to an existing Tunnel

Call `PlanPeerChange(ctx, c, name, private, secrets)` for each already
enrolled host at the authenticated `Prepared` worker checkpoint. Supply
that host's WireGuard key and the original cluster signing export. The
planner rejects the joining machine and waiting declarations. It uses
`JoinNetworks` to regenerate the two inventories offline, checks the
Talos and Kubernetes CA pins, and runs native validation on both results.

Every existing host gains the new worker's /32 route and VXLAN source.
The hub gains a peer, trustd and Kubernetes API sources, and a WireGuard
source only when the NAT egress is new. Existing workers add the /32 to
the allowed IPs of their existing hub peer. The planner subtracts exactly
those additions from the new documents and checks every remaining field
against the previous documents.

`PeerChange.Payload` is the full **private** desired configuration.
Clear it after use. The caller owns authorization, live identity checks,
active and persistent readbacks, dispatch and postconditions. Use
`ConfigDigest` on each complete raw machine YAML stream after removing
the transport envelope. Compare with `Previous` and `Desired`. Stop on
unrecognized drift, incomplete or redacted data, or ambiguous state.
The planner never takes live data as a generation input.

`ConfigDigest` accepts up to 1 MiB and 96 documents with one v1alpha1
machine root and unique kind/name identities. It hashes the sorted-key
JSON representation of those documents with SHA-256. Comments and
document or mapping order may vary. Sequence order, scalar types and
all values must match. Ambiguous scalar forms, duplicate keys, aliases,
directives and explicit document end markers are rejected. Only the
generator validates the native schema.

## Offline checks

`go test -count=1 -v ./infrastructure/bootstrap/talosconfig` uses synthetic
inputs. Integration tests skip if the CLI is absent. Generation removes
the native automatic hostname and control plane Flannel defaults before
applying the replacement [strategic merge patch](https://docs.siderolabs.com/talos/v1.14/configure-your-talos-cluster/system-configuration/patching).
It checks the resulting documents and runs
`talosctl validate --strict --mode metal` before returning bytes. These
checks do not establish that a host will boot or be reachable.
