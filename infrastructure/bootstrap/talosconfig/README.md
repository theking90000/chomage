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

## Network modes

- **One node** requires a control plane, the physical `Link` and an
  `AdminIPv4` /32. Use DHCP by leaving `IPv4` and `Gateway4` unset or supply
  both for static addressing. A gateway outside the local prefix gets a
  direct /32 route before the default route. `Resolvers` can set IPv4 DNS
  addresses. The ingress policy defaults to block. Only the admin /32 gets
  TCP 50000. TCP 6443 allows that admin, the endpoint /32 and the pod range.
  TCP 10250 allows the endpoint /32. Flannel uses
  [host-gw](https://github.com/flannel-io/flannel/blob/master/Documentation/backends.md)
  without VXLAN or WireGuard. The control plane keeps its `NoSchedule`
  taint. Ordinary workloads require a worker or an explicit toleration.
- **Two or more nodes** require the private IPv4 `MeshIP` and the exact
  `NetworkPatch` returned by [networking.Mesh.Render](../../networking/README.md)
  for that node. Leave the single-node network fields unset. Use pod subnet
  `10.244.0.0/16` and service subnet `10.96.0.0/12`. The
  [node address and etcd bindings](https://docs.siderolabs.com/talos/v1.14/networking/multihoming)
  use the node's tunnel /32. Control planes advertise their tunnel IP for
  Kubernetes and configure [Flannel](https://docs.siderolabs.com/talos/v1.14/reference/configuration/kubernetes/kubeflannelcniconfig)
  with VXLAN on `wg0`, using the mesh MTU and overlay port. Plan a coordinated
  network migration before expanding a single-node cluster.

The [Talos ingress firewall](https://docs.siderolabs.com/talos/v1.14/networking/ingress-firewall)
has built-in exceptions and filters host input by source, protocol and port.
It cannot establish that a packet arrived through WireGuard. Enforce
anti-spoofing and block plain cluster traffic on public links upstream.
Keep mutual TLS enabled. Verify first-boot connectivity, the actual source
addresses, lease renewal, tunnel forwarding, MTU and API access separately.

## Offline checks

`go test -count=1 -v ./infrastructure/bootstrap/talosconfig` uses synthetic
inputs. Integration tests skip if the CLI is absent. Generation removes
the native automatic hostname and control plane Flannel defaults before
applying the replacement [strategic merge patch](https://docs.siderolabs.com/talos/v1.14/configure-your-talos-cluster/system-configuration/patching).
It checks the resulting documents and runs
`talosctl validate --strict --mode metal` before returning bytes. These
checks do not establish that a host will boot or be reachable.
