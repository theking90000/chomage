# First control plane commissioning

This package implements one transition from an installed Talos v1.14.8
control plane to a Kubernetes v1.37.1 cluster with a verified system UID.
It accepts one enrolled metal machine with one explicit IPv4 endpoint.
The caller supplies a private temporary directory containing the two initial
clients. The helper validates both CA pins, certificates, roles and endpoints
and passes sealed copies to the pinned local clients. It has no install,
upgrade, snapshot restore, reset, Git or Flux operation.

## Caller contract

1. While the durable checkpoint is `installing`, call `Check` to read the
   installed system. Compare `proof.BootID()` with the earlier maintenance
   boot ID when available. They must differ.
2. Keep the proof in process, obtain explicit consent and durably checkpoint
   `starting-etcd` under exclusive control of the instance. The only allowed
   intent change is the pending phase. `proof.Recheck` can verify the staged
   target again before final confirmation.
3. Call `Bootstrap` once. It repeats the checks, consumes the proof across
   copies, and issues one [single-node bootstrap command](https://github.com/siderolabs/talos/blob/v1.14.8/cmd/talosctl/cmd/talos/bootstrap.go).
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
no local member, and a mounted, empty default data directory.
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
missing evidence and changed CLI formats stop the transition.

Tests use synthetic keys and API transcripts. The real client binaries only
generate or read local configuration and print client versions. The full
dispatch and readiness drill uses local command substitutes.
