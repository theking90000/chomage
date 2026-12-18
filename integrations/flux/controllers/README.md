# First Flux controller installation

`controllers.Run(ctx, cfg, controllers.Options{...})` prepares a fresh
installation in `flux-system`. It can resume an interrupted installation
created by this helper. The separate [delivery package](../delivery)
handles Git access and application reconciliation.

## Calling the helper

- Supply fully validated inventory, both CA fingerprints, the actual
  `kube-system` UID and Flux `v2.10.2`. Set dedicated `TALOSCONFIG` and
  `KUBECONFIG` files for the verified operator profile. The helper uses
  [observe](../../../infrastructure/machines/observe) for fresh platform
  evidence, identity and capacity. Unknown Flux state is expected before
  the initial CRDs exist. Other blockers still stop installation.
- Use `Options.PlanOnly` to read current evidence and inspect `Result.Proposed`.
  This mode sends no create requests, including dry runs. A real install
  requires `Options.Authorize`, a callback receiving the config and exact
  list of creates. No credential grants implicit approval. An already
  verified installation needs no approval or writes.
- By default, source-controller and kustomize-controller request 64 MiB
  each and tolerate the control plane taint. To use helm-controller,
  configure `Cluster.spec.charts` before the first installation. Bootstrap
  uses that setting to enable `Options.Helm`. The third controller adds
  another 64 MiB request. The check counts available 64 MiB slots per
  node after existing requests. This estimates scheduling capacity only.
  Each native container has a 1 GiB limit. Actual usage, CPU, other taints
  and concurrent workload changes can still prevent a healthy deployment.
- Check the returned error and `Result.Verified`. The latter requires
  established CRDs and one updated, ready and available replica per selected
  deployment at its current generation. The operation has a five-minute
  deadline or the caller's shorter context deadline. `Applied` records
  confirmed creates and `Pending` describes an outstanding rollout.

## Release and privileges

The local [Flux installer](https://fluxcd.io/flux/cmd/flux_install/) runs
only in export mode. Its [v2.10.2 implementation](https://github.com/fluxcd/flux2/blob/v2.10.2/cmd/flux/install.go)
can use embedded manifests without a remote version argument. The helper
checks the CLI version and the SHA-256 of the entire exported byte stream
before decoding it. [manifests.go](manifests.go) pins both supported
exports. The images use upstream version tags. Verify executable and
registry provenance independently.

The two-controller export contains 22 resources. The Helm variant contains
25. The helper removes ClusterRoleBinding subjects for omitted components
and applies the [Flux tenant restrictions](https://fluxcd.io/flux/installation/configuration/multitenancy/)
for cross-namespace references, remote Kustomize bases and service-account
defaults. Kustomize and optionally Helm still receive the upstream
**cluster-admin** binding. The source controller can read Secrets across
namespaces. Restrict access to controller pods, service accounts and Flux
resources accordingly. NetworkPolicy enforcement depends on the active CNI.

## Interruption and conflict handling

Namespace, policies, schemas, identities and bindings precede deployments.
The helper checks the live `kube-system` UID and, once known, the
`flux-system` namespace UID before every create. Requests use the explicit
profile through `kubectl-1.37`, strict field validation and a
[server-side dry run](https://kubernetes.io/docs/reference/using-api/api-concepts/#dry-run)
before the real POST. There is no update, takeover, upgrade, delete or
automatic rollback operation.

Only a contiguous prefix of the expected objects is eligible for resumption.
Each must carry the cluster UID, export fingerprint, namespace binding and
expected [field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/).
The helper checks complete manifests including RBAC subjects, pod templates
and selected API defaults. It rejects foreign controller sets, partial
lists, unexpected objects and pre-existing Flux custom resources during
an incomplete install. Before granting privileges it lists each established
resource across all namespaces at the served storage version declared by
its pinned CRD. Flux v2.10.2 uses `helm.toolkit.fluxcd.io/v2` for HelmRelease
and `v1` for the other seven resources. A failed list or unexpected API
version stops installation without falling back to another version.

Switching Helm mode requires a separate migration. A two-controller install
has a different export fingerprint and both shared ClusterRoleBindings
would need an additional subject. The create-only installer refuses this
change before authorization, dry runs or writes.

Kubernetes cannot atomically create this whole set. Concurrent changes or
admission mutations can leave an interrupted install requiring review.
Field-manager metadata is evidence of workflow ownership and can be
imitated by a privileged cluster actor. Run against a trusted control
plane, prevent conflicting writers and inspect any conflict before retrying.

## Offline tests

`go test -count=1 -v ./integrations/flux/controllers` checks the real local
CLI export when available. It exercises installation, interruption,
resumption, privilege changes and conflicts with a simulated Kubernetes
API. It never uses live cluster credentials. A real rollout and admission
behavior remain to be verified on an authorized fresh cluster.
