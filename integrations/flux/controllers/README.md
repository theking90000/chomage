# Flux controller installation and Helm enrollment

`controllers.Run(ctx, cfg, controllers.Options{...})` prepares a fresh
installation in `flux-system`. It can resume its own interrupted installation
or add Helm to its own healthy two-controller installation. The separate
[delivery package](../delivery) handles Git access and workload permissions.

## Calling the helper

- Supply fully validated inventory, both CA fingerprints, the actual
  `kube-system` UID and Flux `v2.10.2`. Supply `Options.Access` from the verified
  session’s temporary Talos and Kubernetes clients. The helper uses
  [observe](../../../infrastructure/machines/observe) for fresh platform
  evidence, identity and capacity. Unknown Flux state is expected before
  the initial CRDs exist. Other blockers still stop installation.
- Use `Options.PlanOnly` to read current evidence and inspect `Result.Proposed`.
  This mode sends only reads, without server-side dry runs. A real change
  requires `Options.Authorize`, a callback receiving the config and exact
  list of proposed changes. Bootstrap checks the session trust and the
  published revision in this callback. A verified installation needs no writes.
- By default, source-controller and kustomize-controller request 64 MiB
  each and tolerate the control plane taint. To use helm-controller,
  select a Registry or set `Cluster.spec.charts`. Bootstrap
  uses the resolved chart URL to enable `Options.Helm`. The third controller adds
  another 64 MiB request. The check counts available 64 MiB slots per
  node after existing requests. This estimates scheduling capacity only.
  Each native container has a 1 GiB limit. Actual usage, CPU, other taints
  and concurrent workload changes can still prevent a healthy deployment.
- Check the returned error and `Result.Verified`. The latter requires
  established CRDs and one updated, ready and available replica per selected
  deployment at its current generation. The operation has a five-minute
  deadline or the caller's shorter context deadline. `Applied` records
  confirmed changes and `Pending` describes an outstanding rollout.

## Release and privileges

The binary embeds the two Flux v2.10.2 exports as gzip files. To reproduce
them with the pinned CLI, run these commands from this directory.

```sh
flux install --export --components=source-controller,kustomize-controller --toleration-keys=node-role.kubernetes.io/control-plane | gzip -n -9 > base.yaml.gz
flux install --export --components=source-controller,kustomize-controller,helm-controller --toleration-keys=node-role.kubernetes.io/control-plane | gzip -n -9 > helm.yaml.gz
```

[manifests.go](manifests.go) checks the SHA-256 of each decompressed
export before decoding it. The images use upstream version tags.

The two-controller export contains 22 resources. The Helm variant contains
25. The helper removes ClusterRoleBinding subjects for omitted components
and applies the [Flux tenant restrictions](https://fluxcd.io/flux/installation/configuration/multitenancy/)
for cross-namespace references, remote Kustomize bases and service-account
defaults. Kustomize and optionally Helm still receive the upstream
**cluster-admin** binding. The source controller can read Secrets across
namespaces. Restrict access to controller pods, service accounts and Flux
resources accordingly. NetworkPolicy enforcement depends on the active CNI.

## Fresh installation

Namespace, policies, schemas, identities and bindings precede deployments.
The helper checks the live `kube-system` UID and, once known, the
`flux-system` namespace UID before every create. Requests use the explicit
profile through `client-go`, strict field validation and a
[server-side dry run](https://kubernetes.io/docs/reference/using-api/api-concepts/#dry-run)
before the real POST. Fresh installation is create-only.

Chomage compares the full inventory by kind and name, then creates missing
objects in dependency order. Each surviving object must carry the cluster
UID, export fingerprint, namespace binding and
expected [field ownership](https://kubernetes.io/docs/reference/using-api/server-side-apply/).
The helper checks complete manifests including RBAC subjects, pod templates
and selected API defaults. It rejects foreign controller sets, partial
lists and unexpected objects. During repair, existing Flux custom resources
must match the bootstrap-owned bindings for this instance. Before granting
privileges it lists each established
resource across all namespaces at the served storage version declared by
its pinned CRD. Flux v2.10.2 uses `helm.toolkit.fluxcd.io/v2` for HelmRelease
and `v1` for the other seven resources. A failed list or unexpected API
version stops installation without falling back to another version.

## Adding Helm to an existing two-controller installation

Set `Cluster.spec.charts` and review the plan. Enrollment requires the
exact healthy two-controller installation for this instance at the same
release, including exclusive ownership of the binding subjects and the
export annotations. Both the original and the Helm exports are verified.
The existing GitRepository and Kustomization may both be absent or both
match the generated binding, including its current translation, ownership
and known schema defaults. A different mapping needs separate review.
Unrelated Flux resources, a waiting HelmRelease, unexpected controller pods
or an incomplete API response block activation.

Approve the remaining steps together for this run. They execute in order.

1. Create the HelmRelease CRD and wait for it to be established.
2. Create the `flux-system/helm-controller` service account.
3. Add that account to the `crd-controller-flux-system` binding.
4. Add it to the `cluster-reconciler-flux-system` binding, granting
   **cluster-admin**.
5. Create the pinned helm-controller Deployment and verify readiness.

Only the two shared bindings receive JSON patches. Each tests the UID,
resource version, previous export annotation, role reference and subjects
before replacing the subject list and export annotation. The other 20
existing objects keep their original fingerprints. Enrollment rechecks
identity, capacity and inventory after approval and after each dry run.
Each write requires readback before the next step. A fully verified run
performs no writes.

## Interruption and conflict handling

An ambiguous reply stops the run. Review the live resources and rerun the
plan. Only an exact prefix can resume and remaining changes require fresh
approval. If step 4 succeeded, the account already has **cluster-admin**
even if the Deployment failed. Restrict its use and review the binding
before proceeding. Removing the charts setting does not revoke privileges.
There is no automatic rollback, downgrade, deletion or release upgrade.
Rollback requires a separately reviewed change accounting for live Helm
workloads, credentials and any grants already made.

Kubernetes cannot atomically change this whole set. Concurrent changes or
admission mutations can leave an interrupted install requiring review.
Field-manager metadata is evidence of workflow ownership and can be
imitated by a privileged cluster actor. Run against a trusted control
plane, prevent conflicting writers and inspect any conflict before retrying.

## Offline tests

`go test -count=1 -v ./integrations/flux/controllers` checks the embedded
controller exports. It exercises installation, interruption,
resumption, privilege changes and conflicts with a simulated Kubernetes
API. It never uses live cluster credentials. Real rollout and admission
behavior remain to be verified on an authorized cluster.
