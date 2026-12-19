# First control plane commissioning

This package implements one transition from an installed Talos v1.14.8
control plane to a Kubernetes v1.37.1 cluster with a verified system UID.
It accepts one enrolled metal machine with one management IPv4 address
and an optional first WireGuard hub.
Unassigned worker declarations can wait in the inventory during initial
commissioning. The consent proof covers the complete inventory, so editing
any waiting declaration invalidates it. A cluster with a system UID or a
worker join checkpoint cannot enter this flow or dispatch etcd bootstrap.
The caller supplies a private temporary directory containing the two initial
clients. The helper validates both CA pins, certificates, roles and endpoints
and builds the native Talos and Kubernetes clients from the verified bytes. It has no install,
upgrade, snapshot restore, reset, Git or Flux operation.

## Caller contract

1. While the durable checkpoint is `installing`, call `Check` to read the
   installed system. Compare `proof.BootID()` with the original Debian
   boot ID when available. They must differ.
2. Keep the proof in process, obtain explicit consent and durably checkpoint
   `starting-etcd` under exclusive control of the instance. The only allowed
   intent change is the pending phase. `proof.Recheck` can verify the staged
   target again before final confirmation.
3. Call `Bootstrap` once with a callback to recheck the published reservation.
   It repeats the checks, consumes the proof across copies, calls the verifier
   and, if successful, issues one [single-node bootstrap command](https://github.com/siderolabs/talos/blob/v1.14.8/cmd/talosctl/cmd/talos/bootstrap.go).
   A successful return means the API acknowledged the request.
4. Use only `Ready` after dispatch or when resuming at `starting-etcd`.
   It verifies Talos health, one healthy voting member, the Kubernetes
   [readiness endpoint](https://kubernetes.io/docs/reference/using-api/health-checks/),
   release, node identity, matching Linux boot ID, control plane taint and
   node health. It returns the same active `kube-system` UID observed before
   and after reading the node. The caller must commit that UID before
   ordinary reconciliation.

Bound the read-only polling loop with a context and check `errors.Is` for
`ErrPending`. A TLS or connectivity failure can also keep a read pending.
Never loop over `Bootstrap`. `ErrAmbiguous` includes a lost reply and an
interrupted command. Keep the checkpoint and investigate through read-only
observations if the cluster never becomes ready.

## Management and node addresses

The physical uplink and the initial SSH connection use `Machine.spec.address`. After
installation, Talos and Kubernetes clients use `Config.ClientAddress`.
When the hub has an enrolled operator this must be the hub's private
WireGuard address. Otherwise it remains the management address. Talos RPC
metadata, etcd status and directory listings must identify the same client
target. In either Tunnel mode `Config.NodeAddress` selects the private hub
address for etcd and Kubernetes node identity. The public UDP endpoint
supplies the WireGuard listener port and may have a different IP behind NAT.

Commissioning checks the observed [LinkStatus](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/resources/network/link_status.go)
of `wg0` against the enrolled key, configured port, MTU 1420 and zero firewall
mark. A hub without an operator must report an explicit empty peer list.
With an operator, the hub must report exactly its public key, its single
allowed /32 and the matching static kernel route through `wg0` sourced
from the hub address. The operator endpoint can be unknown or roam across
IPv4 addresses and ports. No persistent keepalive is allowed on the hub.
Commissioning requires the kernel interface
flags `UP,POINTTOPOINT,RUNNING,NOARP,LOWER_UP`. The
[Talos node address controller](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/network/node_address.go)
accepts operational states `up` and `unknown` on virtual links.
The [ethtool carrier bit](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/network/link_status.go)
can be false there. The sole tunnel [AddressStatus](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/machinery/resources/network/address_status.go)
must identify the same interface by name and index and report the assigned
permanent local /32. The checks run again before bootstrap and around
Kubernetes readiness reads.

The [Talos etcd controller](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/etcd/spec.go)
must advertise the tunnel address and bind peer traffic to it exclusively.
Client listeners must contain exactly `127.0.0.1` followed by that address.
The sole member's peer and client URLs and the Kubernetes node's single
`InternalIP` must also use the tunnel address. These observations establish
local configuration and identity. They cannot prove NAT reachability,
future peer handshakes or packet forwarding.

## Evidence and limits

Talos [preserves the waiting-for-reboot phase](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/unattended_install.go)
until the installed boot. The helper checks that status and the configured
installer digest against the release catalogue. The authenticated OS reports this value.
Independent measured-boot attestation lies outside this check.

The [service controller](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/v1alpha1/service.go)
publishes running services only. Before dispatch, the helper also requires
the [machine health report](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/controllers/runtime/machine_status.go)
to identify etcd as missing, an explicit initial
[preparation event](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/system/service_runner.go),
no local member, and an empty default data directory on verified storage.
After Talos times out joining a cluster and releases the service mount,
Chomage verifies the backing directory and parent mounts directly.
A running etcd service or an existing member selects readiness checks only,
even while Kubernetes is unavailable.
The [API server](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go)
and [service bootstrap](https://github.com/siderolabs/talos/blob/v1.14.8/internal/app/machined/pkg/system/services/etcd.go)
both ignore directory listing errors in their bootstrap guards. This helper
requires successful listings, including a parent directory type check because
the [remote walker](https://github.com/siderolabs/talos/blob/v1.14.8/pkg/archiver/walker.go)
follows a symlink at the root.

The checks establish current observable state. They cannot establish disk
history after erasure, detect every alternate writer, or make independent
reads atomic with an RPC. The caller must prevent concurrent installation,
rollback to an earlier checkpoint and reuse of the initial signing roots.
A lost proof cannot be rebuilt from `starting-etcd`. Unsupported layouts,
missing evidence and unexpected API responses stop the transition.

Tests use synthetic keys and API transcripts. The real client binaries only
generate or read local configuration and print client versions. The full
dispatch and readiness drill uses local command substitutes.
